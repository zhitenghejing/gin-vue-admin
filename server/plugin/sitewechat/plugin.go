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
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitechannel"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	plugin "github.com/flipped-aurora/gin-vue-admin/server/utils/plugin/v2"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
	"golang.org/x/time/rate"
)

type configuration struct {
	MiniAppID    string    `json:"miniAppId"`
	MiniSecret   string    `json:"miniSecret"`
	EnableSSO    bool      `json:"enableSSO"`
	Origin       string    `json:"origin"`
	Issuer       string    `json:"issuer"`
	ClientID     string    `json:"clientId"`
	ClientSecret string    `json:"clientSecret"`
	RequiredACR  string    `json:"requiredACR"`
	SitesFile    string    `json:"sitesFile"`
	LocalUserID  uuid.UUID `json:"localUserId"`
}

type endpoint struct {
	registry      Registry
	control       sitecontrol.Service
	sites         *sitechannel.Client
	config        configuration
	provider      *oidc.Provider
	oauth         oauth2.Config
	http          *http.Client
	oidcHTTP      *http.Client
	bindingURL    string
	official      map[string]bool
	identity      func(context.Context, string, string) (string, error)
	localAttempts *rate.Limiter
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
		cfg.ClientID == "" || cfg.ClientSecret == "" || cfg.MiniAppID == "" || len(cfg.MiniAppID) > 80 ||
		!cfg.EnableSSO && cfg.MiniSecret == "" && cfg.LocalUserID == uuid.Nil || cfg.SitesFile == "" {
		return cfg, errors.New("小程序需要独立 HTTPS 绑定入口、OIDC Client、AppID 及已配置的登录方式")
	}
	return cfg, nil
}

func (Plugin) Register(engine *gin.Engine) {
	path := os.Getenv("GVA_SITE_WECHAT_CONFIG")

	if !strings.EqualFold(os.Getenv("GVA_SITE_CONTROL_ENABLED"), "true") ||
		!global.GVA_CONFIG.Identity.Enabled || !global.GVA_CONFIG.Identity.RequireCompanyAdmission {
		zap.L().Error("小程序需启用公司中控准入和站点权限")
		return
	}
	cfg := configuration{Issuer: global.GVA_CONFIG.Identity.Issuer, EnableSSO: true}
	sites := sitechannel.ManagedOnly()
	if path != "" {
		var err error
		cfg, err = readConfig(path)
		if err != nil {
			zap.L().Error("小程序接入配置无效", zap.Error(err))
			return
		}
		sites, err = sitechannel.Load(cfg.SitesFile)
		if err != nil {
			zap.L().Error("小程序站点配置无效", zap.Error(err))
			return
		}
	} else {
		redirect, err := url.Parse(global.GVA_CONFIG.Identity.RedirectURL)
		if err != nil || redirect.Scheme != "https" || redirect.Host == "" {
			zap.L().Error("微信接入需要中控 HTTPS 地址")
			return
		}
		cfg.Origin = "https://" + redirect.Host
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	routePath := global.GVA_CONFIG.System.RouterPrefix + "/site-wechat"
	bindingURL := cfg.Origin + "/api/site-wechat/bind"
	e := endpoint{registry: Registry{DB: global.GVA_DB}, control: sitecontrol.Service{DB: global.GVA_DB, Issuer: cfg.Issuer}, sites: sites,
		config: cfg, http: client, official: map[string]bool{}, bindingURL: bindingURL,
		identity: checkMobileIdentity, localAttempts: rate.NewLimiter(rate.Every(6*time.Second), 5),
	}
	for _, id := range strings.Split(os.Getenv("GVA_SITE_WECHAT_OFFICIAL_APP_IDS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			e.official[id] = true
		}
	}
	settings := sitecontrol.ChannelSettings{Service: e.control, Channel: sitecontrol.Mobile, AutoOIDC: path == "", Origin: cfg.Origin}
	if cfg.MiniAppID != "" {
		settings.Defaults = []sitecontrol.ChannelApp{{Enabled: true, AppID: cfg.MiniAppID, Secret: cfg.MiniSecret, Origin: cfg.Origin}}
	}
	if err := e.registry.Migrate(); err != nil {
		zap.L().Error("微信绑定数据表无法初始化", zap.Error(err))
		return
	}
	if err := e.registry.migrateMiniBindings(cfg.Issuer, cfg.MiniAppID); err != nil {
		zap.L().Error("小程序历史绑定无法迁移", zap.Error(err))
		return
	}
	api := engine.Group(routePath)
	api.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("X-Content-Type-Options", "nosniff")
	})
	binding := e.bindingHandlers(settings)
	api.GET("/bind", binding(endpoint.startBinding))
	api.GET("/bind/callback", binding(endpoint.bindingCallback))
	api.POST("/bind/confirm", binding(endpoint.confirmBinding))
	api.GET("/bind/handoff", showMiniHandoff)
	api.GET("/bind/resume", showMiniResume)
	api.POST("/bind/resume", e.withMini(settings, endpoint.confirmMiniResume))
	api.GET("/mini/auth-options", e.withMini(settings, endpoint.miniAuthOptions))
	api.POST("/mini/password/login", e.withMini(settings, endpoint.miniPasswordLogin))
	api.POST("/mini/login", e.withMini(settings, endpoint.miniLogin))
	api.POST("/mini/sso/start", e.withMini(settings, endpoint.miniSSOStart))
	api.POST("/mini/sso/resume", e.withMini(settings, endpoint.miniSSOResume))
	api.POST("/mini/sso/exchange", e.withMini(settings, endpoint.miniSSOExchange))
	api.POST("/mini/link", e.withMini(settings, endpoint.miniLink))
	api.POST("/mini/unlink", e.withMini(settings, endpoint.miniUnlink))
	api.POST("/mini/logout", e.withMini(settings, endpoint.miniLogout))
	api.GET("/mini/profile", e.withMini(settings, endpoint.miniProfile))
	api.GET("/mini/sites", e.withMini(settings, endpoint.miniSites))
	api.GET("/mini/sites/:site/archives/:category", e.withMini(settings, endpoint.miniArchives))
	api.GET("/mini/sites/:site/archives/:category/:id", e.withMini(settings, endpoint.miniArchiveDetail))
	api.GET("/mini/sites/:site/archives/:category/:id/files/:file", e.withMini(settings, endpoint.miniArchiveFile))
	api.GET("/mini/sites/:site/cmdb/:section", e.withMini(settings, endpoint.miniInventory))
	api.GET("/mini/sites/:site/:resource", e.withMini(settings, endpoint.miniList))
	api.GET("/mini/sites/:site/:resource/:id", e.withMini(settings, endpoint.miniDetail))
	api.GET("/mini/alert-reference/:reference", e.withMini(settings, endpoint.miniAlertReference))
	admin := engine.Group(global.GVA_CONFIG.System.RouterPrefix+"/site-control/wechat", middleware.JWTAuth(), middleware.CasbinHandler())
	admin.GET("/settings", settings.Read)
	admin.POST("/settings", settings.Handle)
	admin.GET("/bindings", func(c *gin.Context) {
		current, err := e.currentChannels(settings, c)
		if err != nil {
			response.FailWithMessage("微信渠道暂不可用", c)
			return
		}
		current.listBindings(c)
	})
	admin.GET("/employee-bindings", e.withMini(settings, endpoint.listEmployeeBindings))
	admin.POST("/user-bindings", e.withMini(settings, endpoint.listUserBindings))
	admin.POST("/user-bindings/unlink", e.withMini(settings, endpoint.unlinkUserBinding))
	admin.POST("/bindings/unlink", e.withMini(settings, endpoint.unlinkBinding))
	admin.GET("/local-account", e.withMini(settings, endpoint.getLocalAccount))
	admin.POST("/local-account", e.withMini(settings, endpoint.saveLocalAccount))
}

func (e *endpoint) configureOIDC() error {
	client, err := system.IdentityHTTPClient(os.Getenv("GVA_IDENTITY_HTTP_PROXY"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, client), e.config.Issuer)
	if err != nil {
		return err
	}
	e.provider, e.oidcHTTP = provider, client
	e.oauth = oauth2.Config{ClientID: e.config.ClientID, ClientSecret: e.config.ClientSecret,
		RedirectURL: e.bindingURL + "/callback", Endpoint: provider.Endpoint(), Scopes: []string{oidc.ScopeOpenID}}
	return nil
}

func checkMobileIdentity(ctx context.Context, issuer, subject string) (string, error) {
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		return "", err
	}
	return runtime.MobileIdentity(ctx, issuer, subject)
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
	const currentBindings = `
		SELECT person_id, channel, app_id, created_at FROM site_wechat_bindings WHERE channel = ?
		UNION ALL
		SELECT COALESCE(p.id, ''), ?, b.app_id, b.created_at
		FROM site_wechat_mini_bindings b
		LEFT JOIN site_control_people p ON p.issuer = b.issuer AND p.subject = b.subject
		WHERE b.app_id = ? AND b.issuer IN (?, ?)
		ORDER BY created_at DESC LIMIT 300`
	if err := e.registry.DB.WithContext(c.Request.Context()).Raw(currentBindings,
		sitecontrol.Notify, sitecontrol.Mobile, e.config.MiniAppID, e.config.Issuer, e.localIssuer()).Scan(&rows).Error; err != nil {
		response.FailWithMessage("微信绑定暂不可用", c)
		return
	}
	response.OkWithData(rows, c)
}

// listEmployeeBindings godoc
// @Tags SiteWechat
// @Summary 查询已绑定小程序微信的客户员工
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=[]employeeBinding}
// @Router /site-control/wechat/employee-bindings [get]
func (e endpoint) listEmployeeBindings(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if err := sitecontrol.RequireOperator(c, e.control); err != nil {
		response.FailWithMessage("仅授权管理员可以查看员工微信绑定", c)
		return
	}
	rows, err := e.employeeBindings(c.Request.Context())
	if err != nil {
		response.FailWithMessage("微信绑定暂不可用", c)
		return
	}
	response.OkWithData(rows, c)
}

// unlinkBinding godoc
// @Tags SiteWechat
// @Summary 解除客户员工的小程序微信绑定
// @Security ApiKeyAuth
// @Param data body bindingUnlinkInput true "客户、员工及当前绑定版本"
// @Success 200 {object} response.Response
// @Router /site-control/wechat/bindings/unlink [post]
func (e endpoint) unlinkBinding(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if err := sitecontrol.RequireOperator(c, e.control); err != nil {
		response.FailWithMessage("仅授权管理员可以解除员工微信绑定", c)
		return
	}
	var input bindingUnlinkInput
	if miniBody(c, &input) != nil {
		response.FailWithMessage("微信解绑参数无效", c)
		return
	}
	err := e.unlinkEmployee(c.Request.Context(), utils.GetUserID(c), input)
	switch {
	case err == nil:
		response.Ok(c)
	case errors.Is(err, ErrBinding):
		response.FailWithMessage("员工或微信绑定已变更，请刷新后核对", c)
	default:
		response.FailWithMessage("微信解绑失败，请稍后重试", c)
	}
}

// listUserBindings godoc
// @Tags SiteWechat
// @Summary 查询当前页内部用户的小程序微信绑定
// @Security ApiKeyAuth
// @Param data body userBindingQuery true "当前页用户 ID"
// @Success 200 {object} response.Response{data=[]userBinding}
// @Router /site-control/wechat/user-bindings [post]
func (e endpoint) listUserBindings(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !sitecontrol.CanManageUserWechat(c) {
		response.FailWithMessage("仅授权管理员可以查看内部用户微信绑定", c)
		return
	}
	var input userBindingQuery
	if miniBody(c, &input) != nil || len(input.UserIDs) == 0 || len(input.UserIDs) > 100 {
		response.FailWithMessage("请选择当前页的用户", c)
		return
	}
	rows, err := e.userBindings(c.Request.Context(), input.UserIDs)
	if err != nil {
		response.FailWithMessage("微信绑定暂不可用", c)
		return
	}
	response.OkWithData(rows, c)
}

// unlinkUserBinding godoc
// @Tags SiteWechat
// @Summary 解除内部用户的小程序微信绑定
// @Security ApiKeyAuth
// @Param data body userBinding true "用户、登录方式及当前绑定版本"
// @Success 200 {object} response.Response
// @Router /site-control/wechat/user-bindings/unlink [post]
func (e endpoint) unlinkUserBinding(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !sitecontrol.CanManageUserWechat(c) {
		response.FailWithMessage("仅授权管理员可以解除内部用户微信绑定", c)
		return
	}
	var input userBinding
	if miniBody(c, &input) != nil {
		response.FailWithMessage("微信解绑参数无效", c)
		return
	}
	err := e.unlinkUser(c.Request.Context(), utils.GetUserID(c), utils.GetUserAuthorityId(c), input)
	switch {
	case err == nil:
		response.Ok(c)
	case errors.Is(err, ErrBinding):
		response.FailWithMessage("用户或微信绑定已变更，请刷新后核对", c)
	case errors.Is(err, sitecontrol.ErrDenied):
		response.FailWithMessage("无权管理该用户", c)
	default:
		response.FailWithMessage("微信解绑失败，请稍后重试", c)
	}
}

// Each request uses a single app snapshot, including the session and OpenID lookups.
func (e endpoint) withMini(settings sitecontrol.ChannelSettings, next func(endpoint, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		apps, err := settings.Active(e.registry.DB.WithContext(c.Request.Context()))
		if err != nil || len(apps) != 1 {
			miniError(c, http.StatusServiceUnavailable, "小程序渠道未启用或配置暂不可用")
			return
		}
		current := e
		current.config.MiniAppID, current.config.MiniSecret = apps[0].AppID, apps[0].Secret
		next(current, c)
	}
}

func (e endpoint) currentChannels(settings sitecontrol.ChannelSettings, c *gin.Context) (endpoint, error) {
	db := e.registry.DB.WithContext(c.Request.Context())
	mini, err := settings.Active(db)
	if err != nil {
		return e, err
	}
	e.config.MiniAppID, e.config.MiniSecret = "", ""
	if len(mini) == 1 {
		e.config.MiniAppID, e.config.MiniSecret = mini[0].AppID, mini[0].Secret
	}
	official := sitecontrol.ChannelSettings{Channel: sitecontrol.Notify}
	for appID := range e.official {
		official.Defaults = append(official.Defaults, sitecontrol.ChannelApp{AppID: appID, Enabled: true})
	}
	apps, err := official.Active(db)
	if err != nil {
		return e, err
	}
	e.official = map[string]bool{}
	for _, app := range apps {
		e.official[app.AppID] = true
	}
	return e, nil
}

// Cache only the installation's OIDC discovery, never the editable WeChat credentials.
func (e endpoint) bindingHandlers(settings sitecontrol.ChannelSettings) func(func(endpoint, *gin.Context)) gin.HandlerFunc {
	var mu sync.Mutex
	cached := e
	prepare := func(c *gin.Context) (endpoint, error) {
		mu.Lock()
		defer mu.Unlock()
		if cached.provider == nil {
			if settings.AutoOIDC {
				client, err := e.control.WechatLogin(c.Request.Context(), false)
				if err != nil {
					return e, err
				}
				cached.config.ClientID, cached.config.ClientSecret, cached.config.RequiredACR = client.ClientID, client.ClientSecret, client.RequiredACR
			}
			if err := cached.configureOIDC(); err != nil {
				return e, err
			}
		}
		return cached, nil
	}
	return func(next func(endpoint, *gin.Context)) gin.HandlerFunc {
		return func(c *gin.Context) {
			current, err := e.currentChannels(settings, c)
			if err != nil || (current.config.MiniAppID == "" || !current.config.EnableSSO) && len(current.official) == 0 {
				c.String(http.StatusServiceUnavailable, "微信绑定未启用")
				return
			}
			active, err := prepare(c)
			if err != nil {
				c.String(http.StatusServiceUnavailable, "绑定服务暂不可用")
				return
			}
			active.official = current.official
			active.config.MiniAppID = current.config.MiniAppID
			next(active, c)
		}
	}
}
