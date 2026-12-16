package siteofficial

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitechannel"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitewechat"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Setting struct {
	SiteID     string `json:"siteId" gorm:"size:36;primaryKey"`
	AppID      string `json:"appId" gorm:"size:64;not null"`
	TemplateID string `json:"templateId" gorm:"size:100;not null"`
	Enabled    bool   `json:"enabled" gorm:"not null"`
}

func (Setting) TableName() string { return "site_official_settings" }

type Delivery struct {
	ID        string    `json:"-" gorm:"size:64;primaryKey"`
	SiteID    string    `json:"siteId" gorm:"size:36;index"`
	AlertID   int64     `json:"alertId"`
	RuleID    int64     `json:"ruleId"`
	PersonID  string    `json:"personId" gorm:"size:36"`
	Status    string    `json:"status" gorm:"size:16;index:site_official_pending"`
	Detail    string    `json:"detail" gorm:"size:255"`
	ExpiresAt time.Time `json:"expiresAt" gorm:"index"`
	NextAt    time.Time `json:"-" gorm:"index:site_official_pending"`
	UpdatedAt time.Time `json:"updatedAt" gorm:"index"`
	Attempts  uint      `json:"attempts"`
}

func (Delivery) TableName() string { return "site_official_deliveries" }

type Consent struct {
	AppID     string `gorm:"size:64;primaryKey"`
	OpenID    string `gorm:"size:128;primaryKey"`
	Allowed   bool   `gorm:"not null"`
	UpdatedAt time.Time
}

func (Consent) TableName() string { return "site_official_consents" }

type Event struct {
	AlertID   int64     `json:"alertId"`
	RuleID    int64     `json:"ruleId"`
	PersonIDs []string  `json:"personIds"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type Eligibility struct {
	Eligible bool `json:"eligible"`
	Alert    struct {
		RuleName string `json:"ruleName"`
	} `json:"alert"`
}

type service struct {
	db       *gorm.DB
	control  sitecontrol.Service
	registry sitewechat.Registry
	apps     map[string]App
	provider *Provider
	channels *sitechannel.Client
}

func key(siteID string, alertID, ruleID int64, personID string) string {
	canonical := siteID + "\n" + strconv.FormatInt(alertID, 10) + "\n" + strconv.FormatInt(ruleID, 10) + "\n" + personID + "\nnotify"
	hash := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(hash[:])
}

func (s service) enqueue(ctx context.Context, site sitecontrol.Site, event Event, now time.Time) error {
	if !site.ChannelEnabled(sitecontrol.Notify) {
		return sitecontrol.ErrDenied
	}
	var config Setting
	err := s.db.WithContext(ctx).First(&config, "site_id = ? AND enabled = ?", site.ID, true).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return sitecontrol.ErrDenied
	}
	if err != nil {
		return err
	}
	if event.AlertID <= 0 || event.RuleID <= 0 || !event.ExpiresAt.After(now) ||
		event.ExpiresAt.After(now.Add(24*time.Hour)) || len(event.PersonIDs) == 0 || len(event.PersonIDs) > 500 {
		return sitecontrol.ErrInvalid
	}
	targets := make([]Delivery, 0, len(event.PersonIDs))
	seen := make(map[string]bool, len(event.PersonIDs))
	for _, personID := range event.PersonIDs {
		if _, err := uuid.Parse(personID); err != nil || len(personID) != 36 {
			return sitecontrol.ErrInvalid
		}
		if seen[personID] {
			continue
		}
		seen[personID] = true
		targets = append(targets, Delivery{ID: key(site.ID, event.AlertID, event.RuleID, personID), SiteID: site.ID,
			AlertID: event.AlertID, RuleID: event.RuleID, PersonID: personID, Status: "pending", NextAt: now, ExpiresAt: event.ExpiresAt.UTC()})
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&targets, 50).Error
}

func (s service) worker(settings sitecontrol.ChannelSettings) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		apps, err := currentApps(s.db.WithContext(ctx), settings)
		if err == nil && len(apps) > 0 {
			s.apps = apps
			s.processNext(ctx)
		}
		cancel()
	}
}

func (s service) processNext(ctx context.Context) {
	now := time.Now().UTC()
	db := s.db.WithContext(ctx)
	// A crashed worker may have completed the external send. Preserve that uncertainty.
	db.Model(&Delivery{}).Where("status = ? AND updated_at < ?", "sending", now.Add(-time.Minute)).
		Updates(map[string]any{"status": "uncertain", "detail": "发送确认超时"})
	db.Model(&Delivery{}).Where("status = ? AND expires_at <= ?", "pending", now).
		Updates(map[string]any{"status": "expired", "detail": "告警通知已过期"})
	for i := 0; i < 10 && ctx.Err() == nil; i++ {
		var d Delivery
		if err := db.Order("next_at,id").First(&d, "status = ? AND next_at <= ? AND expires_at > ?",
			"pending", now, now).Error; err != nil {
			return
		}
		claimed := db.Model(&Delivery{}).Where("id = ? AND status = ? AND next_at <= ? AND expires_at > ?",
			d.ID, "pending", now, now).Updates(map[string]any{"status": "sending", "attempts": gorm.Expr("attempts + 1")})
		if claimed.Error != nil {
			return
		}
		if claimed.RowsAffected != 1 {
			continue
		}
		d.Attempts++
		status, detail := s.deliver(ctx, d)
		outcome := map[string]any{"status": status, "detail": detail}
		if status == "pending" {
			outcome["next_at"] = time.Now().Add(time.Duration(min(d.Attempts, 5)) * 10 * time.Second).UTC()
		}
		// Complete the queue transition even if an upstream request used up the dispatch deadline.
		commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		_ = s.db.WithContext(commit).Model(&Delivery{}).Where("id = ? AND status = ?", d.ID, "sending").Updates(outcome).Error
		cancel()
	}
}

func (s service) deliver(ctx context.Context, d Delivery) (string, string) {
	site, grant, err := s.control.ChannelSite(ctx, d.PersonID, d.SiteID, sitecontrol.Notify)
	if errors.Is(err, sitecontrol.ErrUnavailable) {
		return "pending", "站点授权尚未确认"
	}
	if errors.Is(err, sitecontrol.ErrDenied) {
		return "suppressed", "接收权限已关闭"
	}
	if err != nil {
		return "pending", "接收权限暂无法确认"
	}
	var config Setting
	err = s.db.WithContext(ctx).First(&config, "site_id = ? AND enabled = ?", site.ID, true).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "suppressed", "公众号投递已关闭"
	}
	if err != nil {
		return "pending", "投递配置暂无法确认"
	}
	app, ok := s.apps[config.AppID]
	template, known := app.template(config.TemplateID)
	if !ok || !known {
		return "suppressed", "公众号或模板配置已失效"
	}
	openID, err := s.registry.LookupPerson(ctx, "notify", app.AppID, d.PersonID)
	if err != nil || openID == "" {
		return "suppressed", "公众号尚未绑定"
	}
	var consent Consent
	err = s.db.WithContext(ctx).First(&consent, "app_id = ? AND open_id = ? AND allowed = ?", app.AppID, openID, true).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "suppressed", "未开通公众号告警接收"
	}
	if err != nil {
		return "pending", "公众号接收状态暂无法确认"
	}
	following, err := s.provider.following(ctx, app, openID)
	if err != nil {
		return "pending", "暂无法确认公众号关注状态"
	}
	if !following {
		return "suppressed", "公众号已取消关注"
	}
	var person sitecontrol.Person
	if err = s.db.WithContext(ctx).First(&person, "id = ?", d.PersonID).Error; err != nil {
		return "pending", "无法核对接收人"
	}
	var answer Eligibility
	err = s.channels.Call(ctx, site, grant, person, http.MethodPost, "/site/v17/machine/notify/eligibility", nil,
		struct {
			AlertID int64 `json:"alertId"`
		}{d.AlertID}, &answer)
	var response sitechannel.ResponseError
	if errors.As(err, &response) && (response.Status() == http.StatusNotFound || response.Status() == http.StatusForbidden) ||
		err == nil && !answer.Eligible {
		return "suppressed", "夜莺已关闭该告警的接收资格"
	}
	if err != nil {
		return "pending", "夜莺暂无法复核接收资格"
	}
	if !time.Now().Before(d.ExpiresAt) {
		return "expired", "告警通知已过期"
	}
	// Recheck the local channel just before the external send.
	latest, err := s.registry.LookupPerson(ctx, "notify", app.AppID, d.PersonID)
	var latestConsent, enabled int64
	if countErr := s.db.WithContext(ctx).Model(&Consent{}).
		Where("app_id = ? AND open_id = ? AND allowed = ?", app.AppID, openID, true).Count(&latestConsent).Error; countErr != nil {
		return "pending", "无法复核公众号接收状态"
	}
	if countErr := s.db.WithContext(ctx).Model(&Setting{}).
		Where("site_id = ? AND enabled = ? AND app_id = ? AND template_id = ?", site.ID, true, config.AppID, config.TemplateID).
		Count(&enabled).Error; countErr != nil {
		return "pending", "无法复核公众号模板状态"
	}
	if err != nil || latest != openID || latestConsent != 1 || enabled != 1 {
		return "suppressed", "公众号授权已变更"
	}
	_, current, err := s.control.ChannelSite(ctx, d.PersonID, d.SiteID, sitecontrol.Notify)
	if errors.Is(err, sitecontrol.ErrDenied) || err == nil && current.Version != grant.Version {
		return "suppressed", "接收权限已变更"
	}
	if err != nil {
		return "pending", "无法复核最新站点授权"
	}
	ref, err := s.registry.CreateAlertReference(ctx, site.ID, d.PersonID, d.AlertID, d.ExpiresAt)
	if err != nil {
		return "pending", "无法创建告警详情引用"
	}
	summary := "运维告警"
	if template.IncludeRuleName && answer.Alert.RuleName != "" {
		summary = answer.Alert.RuleName
	}
	err = s.provider.send(ctx, app, template, openID, summary, ref, d.ID)
	if err == nil {
		return "sent", "公众号已确认接收请求"
	}
	var unknown uncertainSend
	if errors.As(err, &unknown) {
		return "uncertain", unknown.Error()
	}
	if errors.Is(err, errProvider) {
		return "pending", "公众号平台暂不可用"
	}
	return "failed", err.Error()
}
