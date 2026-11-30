package sitewechat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitechannel"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	plugin "github.com/flipped-aurora/gin-vue-admin/server/utils/plugin/v2"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
)

type configuration struct {
	MiniAppID    string `json:"miniAppId"`
	MiniSecret   string `json:"miniSecret"`
	Origin       string `json:"origin"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	RequiredACR  string `json:"requiredACR"`
	SitesFile    string `json:"sitesFile"`
}

type endpoint struct {
	registry Registry
	control  sitecontrol.Service
	sites    *sitechannel.Client
	config   configuration
	provider *oidc.Provider
	oauth    oauth2.Config
	http     *http.Client
	official map[string]bool
}

type Plugin struct{}

func init() { plugin.Register(Plugin{}) }

func readConfig(path string) (configuration, error) {
	var cfg configuration
	file, err := os.Open(path)
	if err != nil {
		return cfg, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 || stat.Size() > 64<<10 {
		return cfg, errors.New("小程序配置需保存为私有 JSON 文件")
	}
	dec := json.NewDecoder(file)
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF {
		return cfg, errors.New("小程序配置格式无效")
	}
	origin, err := url.Parse(cfg.Origin)
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil || origin.Path != "" ||
		origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" || cfg.Issuer != global.GVA_CONFIG.Identity.Issuer ||
		cfg.ClientID == "" || cfg.ClientSecret == "" || cfg.MiniAppID == "" || cfg.MiniSecret == "" || cfg.SitesFile == "" {
		return cfg, errors.New("小程序需要独立 HTTPS 绑定入口、OIDC Client 和微信凭据")
	}
	return cfg, nil
}

func (Plugin) Register(engine *gin.Engine) {
	path := os.Getenv("GVA_SITE_WECHAT_CONFIG")
	if path == "" {
		return
	}
	if !strings.EqualFold(os.Getenv("GVA_SITE_CONTROL_ENABLED"), "true") ||
		!global.GVA_CONFIG.Identity.Enabled || !global.GVA_CONFIG.Identity.RequireCompanyAdmission {
		zap.L().Error("小程序需启用公司中控准入和站点权限")
		return
	}
	cfg, err := readConfig(path)
	if err != nil {
		zap.L().Error("小程序接入配置无效", zap.Error(err))
		return
	}
	sites, err := sitechannel.Load(cfg.SitesFile)
	if err != nil {
		zap.L().Error("小程序站点配置无效", zap.Error(err))
		return
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, client), cfg.Issuer)
	if err != nil {
		zap.L().Error("绑定页发现统一身份服务失败")
		return
	}
	e := endpoint{registry: Registry{DB: global.GVA_DB}, control: sitecontrol.Service{DB: global.GVA_DB}, sites: sites,
		config: cfg, provider: provider, http: client, official: map[string]bool{},
		oauth: oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, RedirectURL: cfg.Origin + "/api/site-wechat/bind/callback",
			Endpoint: provider.Endpoint(), Scopes: []string{oidc.ScopeOpenID}},
	}
	if err := e.registry.Migrate(); err != nil {
		zap.L().Error("微信绑定数据表无法初始化", zap.Error(err))
		return
	}
	for _, id := range strings.Split(os.Getenv("GVA_SITE_WECHAT_OFFICIAL_APP_IDS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			e.official[id] = true
		}
	}
	api := engine.Group(global.GVA_CONFIG.System.RouterPrefix + "/site-wechat")
	api.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("X-Content-Type-Options", "nosniff")
	})
	api.GET("/bind", e.startBinding)
	api.GET("/bind/callback", e.bindingCallback)
	api.POST("/bind/confirm", e.confirmBinding)
	api.POST("/mini/login", e.miniLogin)
	api.POST("/mini/link", e.miniLink)
	api.POST("/mini/unlink", e.miniUnlink)
	api.GET("/mini/sites", e.miniSites)
	api.GET("/mini/sites/:site/:resource", e.miniList)
	api.GET("/mini/sites/:site/:resource/:id", e.miniDetail)
	api.GET("/mini/alert-reference/:reference", e.miniAlertReference)
	engine.Group(global.GVA_CONFIG.System.RouterPrefix+"/site-control/wechat", middleware.JWTAuth(), middleware.CasbinHandler()).
		GET("/bindings", e.listBindings)
}

type bindingOverview struct {
	PersonID  string    `json:"personId"`
	Channel   string    `json:"channel"`
	AppID     string    `json:"appId"`
	CreatedAt time.Time `json:"createdAt"`
}

// listBindings godoc
// @Tags SiteWechat
// @Summary 查看微信绑定状态
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=[]bindingOverview}
// @Router /site-control/wechat/bindings [get]
func (e endpoint) listBindings(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if err := sitecontrol.RequireOperator(c, e.control); err != nil {
		response.FailWithMessage("仅授权管理员可以查看微信绑定", c)
		return
	}
	rows := []bindingOverview{}
	if err := e.registry.DB.WithContext(c.Request.Context()).Model(&binding{}).
		Select("person_id, channel, app_id, created_at").Order("created_at desc").Limit(300).Scan(&rows).Error; err != nil {
		response.FailWithMessage("微信绑定暂不可用", c)
		return
	}
	response.OkWithData(rows, c)
}
