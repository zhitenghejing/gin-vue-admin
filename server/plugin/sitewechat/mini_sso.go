package sitewechat

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const miniLoginTTL = 5 * time.Minute

type miniLoginChallenge struct {
	Digest       string    `gorm:"size:64;primaryKey"`
	TicketDigest string    `gorm:"size:64;not null;uniqueIndex"`
	AppID        string    `gorm:"size:80;not null"`
	CodeDigest   string    `gorm:"size:64;not null"`
	ResumeDigest string    `gorm:"size:64;not null;default:''"`
	Confirmed    bool      `gorm:"not null;default:false"`
	Issuer       string    `gorm:"size:255"`
	Subject      string    `gorm:"size:191"`
	ExpiresAt    time.Time `gorm:"index;not null"`
}

func (miniLoginChallenge) TableName() string { return "site_wechat_mini_login_challenges" }

type miniSSOStartResult struct {
	Ticket    string    `json:"ticket"`
	Challenge string    `json:"challenge"`
	LoginURL  string    `json:"loginUrl"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type miniSSOExchangeInput struct {
	Ticket string `json:"ticket"`
	Code   string `json:"code"`
}

// miniSSOStart godoc
// @Tags SiteWechat
// @Summary 启动小程序统一登录并获取浏览器入口
// @Success 200 {object} response.Response{data=miniSSOStartResult}
// @Failure 503 {object} response.Response
// @Router /site-wechat/mini/sso/start [post]
func (e endpoint) miniSSOStart(c *gin.Context) {
	if !e.config.EnableSSO {
		miniError(c, http.StatusServiceUnavailable, "小程序统一登录未启用")
		return
	}
	now := time.Now().UTC()
	ticket, ticketErr := secret()
	challenge, challengeErr := secret()
	if ticketErr != nil || challengeErr != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法发起小程序登录")
		return
	}
	db := e.registry.DB.WithContext(c.Request.Context())
	row := miniLoginChallenge{Digest: digest(challenge), TicketDigest: digest(ticket), AppID: e.config.MiniAppID, ExpiresAt: now.Add(miniLoginTTL)}
	if db.Where("expires_at <= ?", now).Delete(&miniLoginChallenge{}).Error != nil || db.Create(&row).Error != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法发起小程序登录")
		return
	}
	query := url.Values{"channel": {sitecontrol.Mobile}, "login_challenge": {challenge}}
	miniOK(c, miniSSOStartResult{Ticket: ticket, Challenge: challenge, ExpiresAt: row.ExpiresAt,
		LoginURL: e.bindingURL + "?" + query.Encode()})
}

func (r Registry) completeMiniLogin(ctx context.Context, flow browserFlow, issuer, subject string) (string, error) {
	code, err := secret()
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	result := r.DB.WithContext(ctx).Model(&miniLoginChallenge{}).
		Where("digest = ? AND app_id = ? AND code_digest = '' AND expires_at > ?", flow.LoginChallenge, flow.AppID, now).
		Updates(map[string]any{"code_digest": digest(code), "issuer": issuer, "subject": subject, "expires_at": now.Add(miniLoginTTL)})
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected != 1 {
		return "", ErrBinding
	}
	return code, nil
}

func (e endpoint) exchangeMiniLogin(ctx context.Context, ticket, code string) (miniLoginResult, error) {
	if len(ticket) != 43 || len(code) != 43 {
		return miniLoginResult{}, ErrBinding
	}
	now := time.Now().UTC()
	db := e.registry.DB.WithContext(ctx)
	match := db.Where("ticket_digest = ? AND app_id = ? AND expires_at > ?", digest(ticket), e.config.MiniAppID, now).
		Where("code_digest = ? OR (confirmed = ? AND resume_digest = ?)", digest(code), true, digest(code))
	var row miniLoginChallenge
	if err := match.First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return miniLoginResult{}, ErrBinding
		}
		return miniLoginResult{}, err
	}
	if row.Issuer != e.config.Issuer || row.Subject == "" {
		return miniLoginResult{}, ErrBinding
	}
	username, err := e.identity(ctx, row.Issuer, row.Subject)
	if err != nil {
		return miniLoginResult{}, err
	}
	var session miniLoginResult
	err = db.Transaction(func(tx *gorm.DB) error {
		result := tx.Delete(&miniLoginChallenge{}, "digest = ? AND expires_at > ?", row.Digest, time.Now().UTC())
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrBinding
		}
		var link miniIdentityBinding
		err := tx.First(&link, "app_id = ? AND issuer = ? AND subject = ?", row.AppID, row.Issuer, row.Subject).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		session, err = e.createMiniSession(tx, row.Issuer, row.Subject, "", "", true)
		session.Bound, session.WechatBound, session.Username = true, link.OpenID != "", username
		return err
	})
	return session, err
}

// miniSSOExchange godoc
// @Tags SiteWechat
// @Summary 用网页自动返回的凭据换取小程序会话
// @Param data body miniSSOExchangeInput true "原请求的 ticket 和小程序网页自动交回的一次性凭据"
// @Success 200 {object} response.Response{data=miniLoginResult}
// @Failure 400 {object} response.Response
// @Failure 403 {object} response.Response
// @Failure 503 {object} response.Response
// @Router /site-wechat/mini/sso/exchange [post]
func (e endpoint) miniSSOExchange(c *gin.Context) {
	if !e.config.EnableSSO {
		miniError(c, http.StatusServiceUnavailable, "小程序统一登录未启用")
		return
	}
	var input miniSSOExchangeInput
	if miniBody(c, &input) != nil {
		miniError(c, http.StatusBadRequest, "小程序登录请求无效")
		return
	}
	session, err := e.exchangeMiniLogin(c.Request.Context(), input.Ticket, strings.TrimSpace(input.Code))
	if errors.Is(err, ErrBinding) || errors.Is(err, system.ErrIdentityDenied) {
		miniError(c, http.StatusForbidden, "登录请求已失效或账号当前不可用")
		return
	}
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "小程序会话暂不可用")
		return
	}
	miniOK(c, session)
}
