package sitecontrol

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// A missing row uses the deployment's existing private file. Once edited, a
// disabled row must never fall back to credentials from that file.
type wechatSetting struct {
	Channel   string `gorm:"size:16;primaryKey"`
	Version   uint64 `gorm:"not null"`
	Enabled   bool
	Sealed    string `gorm:"type:text;not null" json:"-"`
	UpdatedAt time.Time
}

func (wechatSetting) TableName() string { return "site_wechat_settings" }

type WechatTemplate struct {
	ID              string `json:"id"`
	SummaryField    string `json:"summaryField"`
	IncludeRuleName bool   `json:"includeRuleName"`
}

type ChannelApp struct {
	AppID     string           `json:"appId"`
	Enabled   bool             `json:"enabled"`
	HasSecret bool             `json:"hasSecret"`
	Label     string           `json:"label,omitempty"`
	MiniAppID string           `json:"miniAppId,omitempty"`
	Templates []WechatTemplate `json:"templates,omitempty"`
	Secret    string           `json:"-"`
	Origin    string           `json:"-"`
}

type ChannelSettings struct {
	Service     Service
	Channel     string
	Defaults    []ChannelApp
	AutoOIDC    bool
	CheckChange func(*gorm.DB, string, ChannelApp) error
	Origin      string
}

type channelView struct {
	Version uint64       `json:"version"`
	Apps    []ChannelApp `json:"apps"`
}

type protectedApps struct {
	Apps    []ChannelApp
	Secrets map[string]string
	Origins map[string]string
}

func (a ChannelSettings) load(db *gorm.DB) (channelView, error) {
	var row wechatSetting
	var v channelView
	if err := db.Where("channel = ?", a.Channel).Limit(1).Find(&row).Error; err != nil {
		return v, err
	}
	v.Version = row.Version
	v.Apps = append([]ChannelApp{}, a.Defaults...)
	if row.Version > 0 {
		r, err := (&system.IdentityService{}).Runtime()
		if err != nil {
			return v, err
		}
		var data protectedApps
		if err = r.OpenSiteGateway("wechat-settings:"+a.Channel, row.Sealed, &data); err != nil {
			return v, err
		}
		v.Apps = data.Apps
		for i, app := range v.Apps {
			v.Apps[i].Secret = data.Secrets[app.AppID]
			v.Apps[i].Origin = data.Origins[app.AppID]
		}
	}
	for i := range v.Apps {
		v.Apps[i].HasSecret = v.Apps[i].Secret != ""
	}
	return v, nil
}

// Active returns an independent snapshot for one HTTP request or delivery batch.
func (a ChannelSettings) Active(db *gorm.DB) ([]ChannelApp, error) {
	v, err := a.load(db)
	if err != nil {
		return nil, err
	}
	active := make([]ChannelApp, 0, len(v.Apps))
	for _, app := range v.Apps {
		if app.Enabled {
			active = append(active, app)
		}
	}
	return active, nil
}

func channelEnabled(db *gorm.DB, channel string) bool {
	if db == nil {
		return false
	}
	var row wechatSetting
	if db.Select("version", "enabled").Where("channel = ?", channel).Limit(1).Find(&row).Error != nil {
		return false
	}
	if row.Version > 0 {
		return row.Enabled
	}
	key := "GVA_SITE_WECHAT_CONFIG"
	if channel == Notify {
		key = "GVA_SITE_OFFICIAL_CONFIG"
	}
	return strings.TrimSpace(os.Getenv(key)) != ""
}

type channelInput struct {
	Version   uint64           `json:"version"`
	Original  string           `json:"originalAppId"`
	AppID     string           `json:"appId"`
	Secret    string           `json:"secret"`
	Enabled   *bool            `json:"enabled"`
	Label     string           `json:"label"`
	MiniAppID string           `json:"miniAppId"`
	Templates []WechatTemplate `json:"templates"`
}

var ErrWechatInUse = errors.New("仍有站点使用原公众号或模板，请先调整站点的微信配置")

var wechatID = regexp.MustCompile(`^wx[[:alnum:]]{16}$`)
var wechatSecret = regexp.MustCompile(`^[[:alnum:]]{32}$`)
var wechatField = regexp.MustCompile(`^(keyword|thing|first)[0-9]{0,3}$`)

func (a ChannelSettings) merge(v *channelView, in channelInput) error {
	if in.Version != v.Version {
		return ErrConflict
	}
	in.AppID = strings.TrimSpace(in.AppID)
	in.Secret = strings.TrimSpace(in.Secret)
	if !wechatID.MatchString(in.AppID) || in.Enabled == nil {
		return errors.New("请填写有效的微信 AppID 和启用状态")
	}
	idx := -1
	for i, app := range v.Apps {
		if app.AppID == in.Original {
			idx = i
		} else if app.AppID == in.AppID {
			return errors.New("该 AppID 已存在")
		}
	}
	if in.Original != "" && idx < 0 || idx < 0 && (a.Channel == Mobile && len(v.Apps) > 0 || len(v.Apps) >= 32) {
		return ErrConflict
	}
	app := ChannelApp{AppID: in.AppID, Enabled: *in.Enabled, Secret: in.Secret, Origin: a.Origin}
	if idx >= 0 {
		prior := v.Apps[idx]
		app.Origin = prior.Origin
		if app.AppID == prior.AppID && app.Secret == "" {
			app.Secret = prior.Secret
		}
	}
	if in.Secret != "" && !wechatSecret.MatchString(in.Secret) || app.Secret == "" && (idx < 0 || in.AppID != in.Original) {
		return errors.New("首次配置或更换 AppID 时请填写对应的 32 位 AppSecret")
	}
	app.HasSecret = app.Secret != ""
	if a.Channel == Notify {
		app.Label = strings.TrimSpace(in.Label)
		app.MiniAppID = strings.TrimSpace(in.MiniAppID)
		app.Templates = in.Templates
		if app.Label == "" || len(app.Label) > 128 || !wechatID.MatchString(app.MiniAppID) || len(app.Templates) == 0 || len(app.Templates) > 32 {
			return errors.New("请填写公众号名称、关联小程序 AppID 和至少一个告警模板")
		}
		seen := map[string]bool{}
		for j, t := range app.Templates {
			t.ID = strings.TrimSpace(t.ID)
			if t.ID == "" || len(t.ID) > 100 || seen[t.ID] || !wechatField.MatchString(t.SummaryField) {
				return errors.New("模板 ID 缺失或重复，摘要字段应为 thing、keyword 或 first 及可选数字")
			}
			seen[t.ID] = true
			app.Templates[j] = t
		}
	}
	if idx >= 0 {
		v.Apps[idx] = app
	} else {
		v.Apps = append(v.Apps, app)
	}
	return nil
}

func (a ChannelSettings) save(db *gorm.DB, actor uint, v *channelView, in channelInput) error {
	r, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		return ErrUnavailable
	}
	data := protectedApps{Apps: v.Apps, Secrets: map[string]string{}, Origins: map[string]string{}}
	row := wechatSetting{Channel: a.Channel, Version: v.Version + 1}
	for _, app := range v.Apps {
		data.Secrets[app.AppID] = app.Secret
		data.Origins[app.AppID] = app.Origin
		row.Enabled = row.Enabled || app.Enabled
	}
	row.Sealed, err = r.SealSiteGateway("wechat-settings:"+a.Channel, data)
	if err != nil {
		return ErrUnavailable
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if v.Version == 0 {
			if err := tx.Create(&row).Error; err != nil {
				return ErrConflict
			}
		} else {
			result := tx.Model(&wechatSetting{}).Where("channel = ? AND version = ?", a.Channel, v.Version).Select("enabled", "version", "sealed", "updated_at").Updates(&row)
			if result.Error != nil {
				return ErrUnavailable
			}
			if result.RowsAffected != 1 {
				return ErrConflict
			}
		}
		if a.CheckChange != nil && in.Original != "" {
			for _, app := range v.Apps {
				if app.AppID == strings.TrimSpace(in.AppID) {
					if err := a.CheckChange(tx, in.Original, app); err != nil {
						return err
					}
					break
				}
			}
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "wechat.settings." + a.Channel})
	})
}

// readSettings godoc
// @Tags SiteControl
// @Summary 查询微信渠道配置和密钥设置状态
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=channelView}
// @Router /site-control/wechat/settings [get]
// @Router /site-control/official/settings [get]
func (a ChannelSettings) Read(c *gin.Context) { a.Handle(c) }

// Handle godoc
// @Tags SiteControl
// @Summary 保存微信渠道配置
// @Security ApiKeyAuth
// @Param data body channelInput true "应用配置，同一 AppID 留空密钥表示保留"
// @Success 200 {object} response.Response{data=channelView}
// @Router /site-control/wechat/settings [post]
// @Router /site-control/official/settings [post]
func (a ChannelSettings) Handle(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if RequireOperator(c, a.Service) != nil {
		response.FailWithMessage("仅授权管理员可以配置微信渠道", c)
		return
	}
	db := a.Service.DB.WithContext(c.Request.Context())
	v, err := a.load(db)
	if err != nil {
		response.FailWithMessage("微信配置读取失败，请检查密钥和数据库", c)
		return
	}
	if c.Request.Method == http.MethodPost {
		var input channelInput
		dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF {
			response.FailWithMessage("渠道配置格式错误", c)
			return
		}
		if err = a.merge(&v, input); err != nil {
			response.FailWithMessage(err.Error(), c)
			return
		}
		if *input.Enabled && a.AutoOIDC {
			if _, err := a.Service.WechatLogin(c.Request.Context(), true); err != nil {
				response.FailWithMessage("无法初始化微信绑定的 Keycloak 客户端，请检查统一认证和 create-client 权限", c)
				return
			}
		}
		if err = a.save(db, utils.GetUserID(c), &v, input); err != nil {
			writeResult(c, nil, err)
			return
		}
		v.Version++
	}
	response.OkWithData(v, c)
}
