package siteofficial

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitechannel"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitewechat"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	plugin "github.com/flipped-aurora/gin-vue-admin/server/utils/plugin/v2"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Plugin struct{}

func init() {
	plugin.Register(Plugin{})
}

func (Plugin) Register(engine *gin.Engine) {
	path := strings.TrimSpace(os.Getenv("GVA_SITE_OFFICIAL_CONFIG"))

	if !strings.EqualFold(os.Getenv("GVA_SITE_CONTROL_ENABLED"), "true") ||
		!global.GVA_CONFIG.Identity.Enabled || !global.GVA_CONFIG.Identity.RequireCompanyAdmission {
		zap.L().Error("site official account requires company and site admission")
		return
	}
	var err error
	var apps map[string]App
	if path != "" {
		apps, err = loadApps(path)
	}
	if err != nil {
		zap.L().Error("site official account configuration rejected")
		return
	}
	prefix := global.GVA_CONFIG.System.RouterPrefix
	bindingAvailable := slices.ContainsFunc(engine.Routes(), func(route gin.RouteInfo) bool {
		return route.Method == http.MethodGet && route.Path == prefix+"/site-wechat/bind"
	})
	if !bindingAvailable {
		zap.L().Error("公众号需要微信绑定入口")
		return
	}
	bindingApps := strings.Split(os.Getenv("GVA_SITE_WECHAT_OFFICIAL_APP_IDS"), ",")
	for appID := range apps {
		if !slices.ContainsFunc(bindingApps, func(value string) bool { return strings.TrimSpace(value) == appID }) {
			zap.L().Error("公众号 AppID 未登记到 GVA_SITE_WECHAT_OFFICIAL_APP_IDS")
			return
		}
	}
	channels := sitechannel.ManagedOnly()
	if path := os.Getenv("GVA_SITE_CHANNEL_CONFIG"); path != "" {
		channels, err = sitechannel.Load(path)
	}
	if err != nil {
		zap.L().Error("site official account secure transport configuration rejected")
		return
	}
	db := global.GVA_DB
	if err := db.AutoMigrate(&Setting{}, &Delivery{}, &Consent{}, &BrowserState{}, &BrowserSession{}); err != nil {
		zap.L().Error("site official account migration failed", zap.Error(err))
		return
	}
	a := api{service: service{
		db: db, apps: apps, channels: channels, provider: newProvider(),
		control: sitecontrol.Service{DB: db}, registry: sitewechat.Registry{DB: db},
	}}
	redirect, err := url.Parse(global.GVA_CONFIG.Identity.RedirectURL)
	if err != nil || redirect.Scheme != "https" || redirect.Host == "" {
		zap.L().Error("公众号需要中控 HTTPS 地址")
		return
	}
	settings := sitecontrol.ChannelSettings{Service: a.control, Channel: sitecontrol.Notify, CheckChange: checkSiteTemplates, Origin: "https://" + redirect.Host, AutoOIDC: strings.TrimSpace(os.Getenv("GVA_SITE_WECHAT_CONFIG")) == ""}
	for _, app := range apps {
		settings.Defaults = append(settings.Defaults, sitecontrol.ChannelApp{AppID: app.AppID, Label: app.Label, Enabled: true, Secret: app.secret, Origin: app.Origin, MiniAppID: app.MiniAppID, Templates: app.Templates})
	}
	admin := engine.Group(prefix+"/site-control/official", middleware.JWTAuth(), middleware.CasbinHandler())
	admin.GET("/settings", settings.Read)
	admin.POST("/settings", settings.Handle)
	admin.GET("/overview", a.withApps(settings, api.overview))
	admin.POST("/site", a.withApps(settings, api.update))
	engine.POST(prefix+"/site-control/agent/events", a.withApps(settings, api.ingest))

	public := engine.Group(prefix + "/site-official")
	public.GET("/start", a.withApps(settings, api.start))
	public.GET("/callback", a.withApps(settings, api.callback))
	public.GET("/binding", a.withApps(settings, api.binding))
	public.POST("/redeem", a.withApps(settings, api.redeem))
	public.POST("/consent", a.withApps(settings, api.consent))
	go a.worker(settings)
}

type api struct{ service }

func (a api) withApps(settings sitecontrol.ChannelSettings, next func(api, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		apps, err := currentApps(a.db.WithContext(c.Request.Context()), settings)
		if err != nil {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		current := a
		current.apps = apps
		next(current, c)
	}
}

// Only live sites can depend on an old template. Removed sites may leave historical settings.
func checkSiteTemplates(db *gorm.DB, original string, app sitecontrol.ChannelApp) error {
	q := db.Model(&Setting{}).Where("enabled = ? AND app_id = ?", true, original).
		Where("site_id IN (?)", db.Model(&sitecontrol.Site{}).Select("id"))
	if app.AppID == original {
		ids := make([]string, 0, len(app.Templates))
		for _, template := range app.Templates {
			ids = append(ids, template.ID)
		}
		if len(ids) > 0 {
			q = q.Where("template_id NOT IN ?", ids)
		}
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return sitecontrol.ErrUnavailable
	}
	if count > 0 {
		return sitecontrol.ErrWechatInUse
	}
	return nil
}

func currentApps(db *gorm.DB, settings sitecontrol.ChannelSettings) (map[string]App, error) {
	entries, err := settings.Active(db)
	if err != nil {
		return nil, err
	}
	apps := make(map[string]App, len(entries))
	for _, entry := range entries {
		apps[entry.AppID] = App{AppID: entry.AppID, Label: entry.Label, Origin: entry.Origin, MiniAppID: entry.MiniAppID, secret: entry.Secret, Templates: entry.Templates}
	}
	return apps, nil
}

type AppOverview struct {
	AppID     string     `json:"appId"`
	Label     string     `json:"label"`
	StartURL  string     `json:"startUrl"`
	Templates []Template `json:"templates"`
}

type Overview struct {
	Apps       []AppOverview `json:"apps"`
	Settings   []Setting     `json:"settings"`
	Deliveries []Delivery    `json:"deliveries"`
}

// overview godoc
// @Tags SiteOfficial
// @Summary 查看公众号配置和投递状态
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=Overview}
// @Router /site-control/official/overview [get]
func (a api) overview(c *gin.Context) {
	header(c)
	if err := sitecontrol.RequireOperator(c, a.control); err != nil {
		response.FailWithMessage("仅授权管理员可以查看公众号配置", c)
		return
	}
	data := Overview{Apps: []AppOverview{}, Settings: []Setting{}, Deliveries: []Delivery{}}
	for _, app := range a.apps {
		data.Apps = append(data.Apps, AppOverview{AppID: app.AppID, Label: app.Label,
			StartURL: app.Origin + "/api/site-official/start?appId=" + app.AppID, Templates: app.Templates})
	}
	db := a.db.WithContext(c.Request.Context())
	if err := db.Find(&data.Settings).Error; err != nil {
		response.FailWithMessage("公众号配置不可用", c)
		return
	}
	if err := db.Order("updated_at desc").Limit(200).Find(&data.Deliveries).Error; err != nil {
		response.FailWithMessage("投递历史不可用", c)
		return
	}
	response.OkWithData(data, c)
}

type ChannelUpdate struct {
	Setting
	ExpectedVersion   uint64 `json:"expectedVersion"`
	MobileEnabled     bool   `json:"mobileEnabled"`
	ConfirmRevocation bool   `json:"confirmRevocation"`
}

// update godoc
// @Tags SiteOfficial
// @Summary 保存客户站点公众号及批准模板
// @Security ApiKeyAuth
// @Param data body ChannelUpdate true "站点配置"
// @Success 200 {object} response.Response{data=Setting}
// @Router /site-control/official/site [post]
func (a api) update(c *gin.Context) {
	header(c)
	if err := sitecontrol.RequireOperator(c, a.control); err != nil {
		response.FailWithMessage("仅授权管理员可以配置公众号", c)
		return
	}
	var config ChannelUpdate
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&config); err != nil || len(config.SiteID) != 36 {
		response.FailWithMessage("公众号配置无效", c)
		return
	}
	app, ok := a.apps[config.AppID]
	_, templateOK := app.template(config.TemplateID)
	if !ok || !templateOK {
		response.FailWithMessage("请选择已批准的公众号和模板", c)
		return
	}
	db := a.db.WithContext(c.Request.Context())
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := sitecontrol.UpdateChannels(tx, utils.GetUserID(c), config.SiteID, config.ExpectedVersion, config.MobileEnabled, &config.Enabled, config.ConfirmRevocation); err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&config.Setting).Error
	})
	if errors.Is(err, sitecontrol.ErrConflict) {
		response.FailWithMessage(err.Error(), c)
		return
	}
	if err != nil {
		response.FailWithMessage("保存失败，原有渠道与模板保持不变", c)
		return
	}
	response.OkWithData(config.Setting, c)
}

func (a api) ingest(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if len(a.apps) == 0 {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	site, err := a.control.AuthenticateSite(c.Request, false)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "未授权站点"})
		return
	}
	var event Event
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	if err := c.ShouldBindJSON(&event); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "告警事件格式无效"})
		return
	}
	err = a.enqueue(c.Request.Context(), site, event, time.Now().UTC())
	switch {
	case err == nil:
		c.Status(http.StatusAccepted)
	case errors.Is(err, sitecontrol.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"error": "未开通站点告警投递"})
	case errors.Is(err, sitecontrol.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": "告警事件参数无效或已过期"})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "告警投递队列暂不可用"})
	}
}
