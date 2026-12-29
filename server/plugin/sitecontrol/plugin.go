package sitecontrol

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	plugin "github.com/flipped-aurora/gin-vue-admin/server/utils/plugin/v2"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Plugin struct{}

const (
	alertMenuName   = "site-control-alerts"
	alertRootName   = "site-control-notifications"
	alertPolicyName = "site-control-alert-policies"
)

func init() {
	plugin.Register(Plugin{})
}

func idSet(raw string) map[uint]bool {
	items := make(map[uint]bool)
	for _, token := range strings.Split(raw, ",") {
		if value, err := strconv.ParseUint(strings.TrimSpace(token), 10, 32); err == nil && value != 0 {
			items[uint(value)] = true
		}
	}
	return items
}

type operatorPolicy struct {
	byRole bool
	users  map[uint]bool
}

func configuredOperators() operatorPolicy {
	raw := strings.TrimSpace(os.Getenv("GVA_SITE_CONTROL_ADMIN_USER_IDS"))
	// Never turn an invalid explicit list into role-based access.
	return operatorPolicy{byRole: raw == "", users: idSet(raw)}
}

func (p operatorPolicy) allows(userID, roleID uint) bool {
	if p.byRole {
		return roleID == identity.SuperAdminAuthorityID
	}
	return p.users[userID]
}

func operatorMenu(name string) bool {
	switch name {
	case "site-control-manage", "site-control-audit", "site-control-wechat", alertMenuName, alertRootName, alertPolicyName:
		return true
	}
	return false
}

// FilterSessionMenus narrows the role menu for a company session. Two users
// sharing one role may have different access under an explicit operator list.
// Selected business and alert menus remain visible only with exact action policies.
func FilterSessionMenus(menus []identity.SysMenu, userID, roleID uint) []identity.SysMenu {
	if configuredOperators().allows(userID, roleID) {
		return menus
	}
	return filterDelegatedMenus(menus, roleID)
}

func (Plugin) Register(engine *gin.Engine) {
	if !strings.EqualFold(os.Getenv("GVA_SITE_CONTROL_ENABLED"), "true") {
		return
	}
	if !global.GVA_CONFIG.Identity.Enabled || !global.GVA_CONFIG.Identity.RequireCompanyAdmission {
		zap.L().Error("site control requires Keycloak company admission")
		return
	}
	admins := configuredOperators()
	if !admins.byRole && len(admins.users) == 0 {
		zap.L().Error("site control has no configured administrator")
		return
	}
	service := Service{DB: global.GVA_DB, Issuer: global.GVA_CONFIG.Identity.Issuer}
	if err := service.Migrate(); err != nil {
		zap.L().Error("site control migration failed", zap.Error(err))
		return
	}
	companyMenus, err := registerAccess(global.GVA_DB, admins, idSet(os.Getenv("GVA_SITE_CONTROL_VIEW_ROLE_IDS")))
	if err != nil {
		zap.L().Error("site control menu or policy registration failed", zap.Error(err))
		return
	}
	enrollmentFile := strings.TrimSpace(os.Getenv("GVA_SITE_VPN_CONFIG"))
	vpn, err := loadVPNConfig(enrollmentFile)
	if err != nil {
		zap.L().Error("site VPN enrollment is disabled", zap.Error(err))
	}
	service.onCall, err = loadCallGateway(strings.TrimSpace(os.Getenv("GVA_ONCALL_CONFIG")))
	if err != nil {
		zap.L().Error("on-call gateway disabled, check GVA_ONCALL_CONFIG")
	}
	if err := service.migrateCallPolicies(); err != nil {
		zap.L().Error("could not migrate some customer phone policies, recheck credentials", zap.Error(err))
	}
	service.startOnCall()
	api := API{service: service, admins: admins, vpn: vpn, cleanupWake: service.startCleanup()}
	if os.Getenv("GVA_SITE_CONTROL_TLS_BIND") != "" {
		api.certIssuer, err = loadSiteCertificateIssuer(os.Getenv("GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE"), os.Getenv("GVA_SITE_CONTROL_TLS_CLIENT_CA_KEY_FILE"))
		if err != nil {
			zap.L().Error("site client certificate issuance is unavailable, check client CA and signing key permissions")
		}
	}
	dir := strings.TrimSpace(os.Getenv("GVA_SITE_VPN_HUB_CONTROL"))
	if filepath.IsAbs(dir) {
		api.hub = &vpnHub{dir: dir}
	}
	if file := strings.TrimSpace(os.Getenv("GVA_SITE_VPN_SERVER_PROFILES")); file != "" {
		if dir != "" || enrollmentFile != "" {
			zap.L().Error("shared VPN server profiles require their own management and enrollment configuration")
		} else if api.vpnServers, err = loadVPNServerCatalog(file); err != nil {
			zap.L().Error("shared VPN server profiles are unavailable", zap.Error(err))
		} else {
			api.vpn = api.vpnServers.enrollment
		}
	}
	base := global.GVA_CONFIG.System.RouterPrefix + "/site-control"
	api.portal, err = loadCustomerPortal(strings.TrimSpace(os.Getenv("GVA_SITE_CUSTOMER_OIDC_CONFIG")), base+"/customer")
	if err != nil {
		zap.L().Error("customer site portal configuration is invalid")
	}
	automation, autoErr := loadSiteAutomation(strings.TrimSpace(os.Getenv("GVA_SITE_AUTOMATION_CONFIG")), api.vpn, api.certIssuer, global.GVA_CONFIG.Identity.RedirectURL)
	if autoErr != nil {
		zap.L().Error("automatic site onboarding disabled, check private config, VPN pool and machine TLS")
	} else if automation != nil {
		api.service.automation = automation
		engine.GET(base+"/onboarding-guide", api.guide)
		manager := newGatewayManager(api.service, api.siteACR())
		manager.consoleACR = global.GVA_CONFIG.Identity.ConsoleMFAACR
		configuredGateways.Store(manager)
	}
	if api.portal != nil && err == nil {
		api.registerCustomerPortal(engine)
	}
	company := engine.Group(base, middleware.JWTAuth())
	company.GET("/my-sites", api.mySites)
	company.POST("/launch", api.launch)
	admin := company.Group("", middleware.CasbinHandler())
	admin.GET("/overview", api.overview)
	admin.GET("/audit", api.audit)
	admin.GET("/alerts", api.listAlerts)
	admin.GET("/alerts/oncall", api.getOnCall)
	admin.POST("/alerts/oncall", api.saveOnCall)
	admin.POST("/alerts/oncall/adjust", api.adjustOnCall)
	admin.POST("/alerts/oncall/preview", api.rehearseOnCall)
	admin.POST("/alerts/oncall/delete", api.deleteOnCall)
	admin.POST("/alerts/oncall/lookup", api.lookupPhone)
	admin.POST("/alerts/oncall/prefix", api.correctPhone)
	admin.POST("/alerts/oncall/update", api.updatePhoneData)
	admin.POST("/alerts/oncall/test", api.testOnCall)
	admin.GET("/alerts/oncall/test", api.getTestDials)
	engine.POST(base+"/alerts/oncall/callback", api.onCallCallback)
	api.registerCall123Callback(engine)
	admin.POST("/alerts/read", api.readAlerts)
	admin.POST("/alerts/handling", api.saveAlertHandling)
	admin.POST("/alerts/token", api.rotateAlertToken)
	admin.GET("/person-status", api.personStatus)
	admin.GET("/grant-history", api.grantHistory)
	admin.POST("/tenant", api.tenant)
	admin.POST("/tenant/delete", api.deleteCustomer)
	admin.GET("/vpn/customers", api.customerVPN)
	admin.POST("/site", api.site)
	admin.POST("/site/delete", api.deleteSite)
	admin.POST("/site/certificates", api.issueSiteCertificates)
	admin.POST("/site/oidc", api.provisionSiteOIDC)
	admin.POST("/site/oidc/native", api.nativeOIDC)
	admin.GET("/site/oidc", api.downloadSiteOIDC)
	admin.POST("/person", api.person)
	admin.POST("/invite", api.invite)
	admin.POST("/employee", api.openEmployee)
	admin.POST("/employee/delete", api.deleteEmployee)
	admin.POST("/employee/reset-password", api.resetEmployeePassword)
	admin.POST("/assignment", api.assignment)
	admin.POST("/grant", api.grant)
	admin.POST("/grant/customer", api.saveCustomerGrants)
	admin.POST("/revoke", api.revoke)
	admin.GET("/vpn/status", api.getVPNStatus)
	admin.POST("/vpn/code", api.createVPNCode)
	admin.GET("/vpn/hub", api.getVPNHub)
	admin.POST("/vpn/hub", api.saveVPNHub)
	admin.POST("/vpn/hub/server", api.selectVPNServer)
	admin.POST("/vpn/hub/disconnect", api.disconnectVPNHub)
	admin.POST("/vpn/hub/sites", api.createVPNHubSite)
	admin.POST("/vpn/hub/sites/delete", api.deleteVPNHubSite)
	engine.POST(base+"/alerts/ingest", api.ingestAlert)

	if api.vpn != nil {
		connector := engine.Group(global.GVA_CONFIG.System.RouterPrefix + "/site-vpn")
		connector.POST("/enroll", api.vpnEnroll)
		connector.POST("/renew", api.vpnRenew)
	}

	agent := engine.Group(base+"/agent", api.machineAuth(false))
	agent.GET("/snapshot", api.snapshot)
	agent.POST("/ack", api.acknowledge)
	gateway := engine.Group(base+"/gateway", api.machineAuth(true))
	gateway.POST("/consume", api.consume)
	gateway.POST("/check", api.check)
	gateway.POST("/health", api.gatewayHealth)
	system.RegisterCompanyMenus(companyMenus[0], companyMenus[1])
}

type endpoint struct {
	Method string
	Path   string
	Label  string
}

var engineerEndpoints = []endpoint{
	{http.MethodGet, "/site-control/my-sites", "查看我的客户"},
	{http.MethodPost, "/site-control/launch", "启动夜莺访问"},
}

var adminEndpoints = []endpoint{
	{http.MethodPost, "/user/setConsoleAdmission", "设置公司账号中控准入"},
	{http.MethodGet, "/site-control/overview", "查看站点运营配置"},
	{http.MethodGet, "/site-control/audit", "查询站点访问审计"},
	{http.MethodGet, "/site-control/alerts", "查看报警消息"},
	{http.MethodGet, "/site-control/alerts/oncall", "查看报警电话排班"},
	{http.MethodPost, "/site-control/alerts/oncall", "设置报警电话排班"},
	{http.MethodPost, "/site-control/alerts/oncall/adjust", "启停报警策略或保存客户日历"},
	{http.MethodPost, "/site-control/alerts/oncall/preview", "试算报警电话策略"},
	{http.MethodPost, "/site-control/alerts/oncall/delete", "删除报警策略"},
	{http.MethodPost, "/site-control/alerts/oncall/lookup", "查询号段与拨号预览"},
	{http.MethodPost, "/site-control/alerts/oncall/prefix", "纠正报警电话号段"},
	{http.MethodPost, "/site-control/alerts/oncall/update", "更新报警电话号段库"},
	{http.MethodPost, "/site-control/alerts/oncall/test", "发起真实测试拨号"},
	{http.MethodGet, "/site-control/alerts/oncall/test", "查看测试拨号记录"},
	{http.MethodPost, "/site-control/alerts/read", "标记报警已读"},
	{http.MethodPost, "/site-control/alerts/handling", "保存报警处理记录"},
	{http.MethodPost, "/site-control/alerts/token", "生成夜莺报警上报密钥"},
	{http.MethodPost, "/site-control/tenant", "设置客户"},
	{http.MethodPost, "/site-control/tenant/delete", "删除离线或未配置 VPN 的客户"},
	{http.MethodGet, "/site-control/vpn/customers", "查看客户 VPN 配置和状态"},
	{http.MethodPost, "/site-control/site", "设置站点"},
	{http.MethodPost, "/site-control/site/delete", "删除客户站点"},
	{http.MethodPost, "/site-control/site/certificates", "签发站点客户端证书"},
	{http.MethodPost, "/site-control/site/oidc", "生成站点 OIDC 配置"},
	{http.MethodGet, "/site-control/site/oidc", "下载站点 OIDC 配置"},
	{http.MethodPost, "/site-control/site/oidc/native", "生成夜莺单点登录 TOML"},
	{http.MethodPost, "/site-control/person", "设置业务人员"},
	{http.MethodGet, "/site-control/person-status", "核对业务人员激活与名册同步"},
	{http.MethodPost, "/site-control/invite", "邀请客户员工"},
	{http.MethodPost, "/site-control/employee", "开通客户员工"},
	{http.MethodPost, "/site-control/employee/delete", "删除客户员工"},
	{http.MethodPost, "/site-control/employee/reset-password", "重置客户员工临时密码"},
	{http.MethodPost, "/site-control/assignment", "工程师派工"},
	{http.MethodPost, "/site-control/grant", "设置站点授权"},
	{http.MethodPost, "/site-control/grant/customer", "按客户批量设置站点授权"},
	{http.MethodGet, "/site-control/grant-history", "查看授权版本历史"},
	{http.MethodPost, "/site-control/revoke", "撤销站点授权"},
	{http.MethodGet, "/site-control/vpn/status", "查看站点 VPN 接入状态"},
	{http.MethodPost, "/site-control/vpn/code", "生成站点 VPN 接入码"},
	{http.MethodGet, "/site-control/vpn/hub", "查看 OpenVPN 服务和客户端"},
	{http.MethodPost, "/site-control/vpn/hub", "保存 OpenVPN 服务配置"},
	{http.MethodPost, "/site-control/vpn/hub/server", "测试并连接 OpenVPN 服务端"},
	{http.MethodPost, "/site-control/vpn/hub/disconnect", "断开 OpenVPN 客户端"},
	{http.MethodPost, "/site-control/vpn/hub/sites", "登记 VPN 站点及隧道地址"},
	{http.MethodPost, "/site-control/vpn/hub/sites/delete", "移除站点 VPN 接入"},
}

func registerAccess(db *gorm.DB, admins operatorPolicy, viewers map[uint]bool) ([2]uint, error) {
	var companyMenus [2]uint
	var adminRoles []uint
	if admins.byRole {
		adminRoles = []uint{identity.SuperAdminAuthorityID}
	} else {
		adminIDs := make([]uint, 0, len(admins.users))
		for id := range admins.users {
			adminIDs = append(adminIDs, id)
		}
		if err := db.Model(&identity.SysUser{}).Where("id IN (?) AND enable = ?", adminIDs, 1).Pluck("authority_id", &adminRoles).Error; err != nil {
			return companyMenus, err
		}
	}
	if len(adminRoles) == 0 {
		return companyMenus, ErrDenied
	}
	managers := make(map[uint]bool, len(adminRoles))
	for _, id := range adminRoles {
		viewers[id], managers[id] = true, true
	}
	ownedMenus := []identity.SysBaseMenu{
		{MenuLevel: 0, Path: "site-control", Name: "site-control", Sort: 20, Component: "view/routerHolder.vue",
			Meta: identity.Meta{Title: "托管中控", Icon: "set-up"}},
		{MenuLevel: 1, Path: "my-sites", Name: "site-control-my-sites", Sort: 1, Component: "plugin/site-control/view/my-sites.vue",
			Meta: identity.Meta{Title: "我的客户"}},
		{MenuLevel: 1, Path: "manage", Name: "site-control-manage", Sort: 2, Component: "plugin/site-control/view/manage.vue",
			Meta: identity.Meta{Title: "客户与站点"}},
		{MenuLevel: 1, Path: "audit", Name: "site-control-audit", Sort: 3, Component: "plugin/site-control/view/audit.vue",
			Meta: identity.Meta{Title: "访问审计"}},
		{MenuLevel: 0, Path: "notifications", Name: alertRootName, Sort: 21, Component: "view/routerHolder.vue",
			Meta: identity.Meta{Title: "报警通知", Icon: "bell"}},
		{MenuLevel: 1, Path: "history", Name: alertMenuName, Sort: 1, Component: "plugin/site-control/view/alerts.vue",
			Meta: identity.Meta{Title: "报警历史", Icon: "list"}},
		{MenuLevel: 1, Path: "policies", Name: alertPolicyName, Sort: 2, Component: "plugin/site-control/view/alert-policies.vue",
			Meta: identity.Meta{Title: "报警策略", Icon: "setting"}},
	}
	managementEndpoints := append([]endpoint{}, adminEndpoints...)
	ownedMenus = append(ownedMenus, identity.SysBaseMenu{MenuLevel: 1, Path: "wechat", Name: "site-control-wechat", Sort: 4,
		Component: "plugin/site-control/view/wechat.vue", Meta: identity.Meta{Title: "微信渠道"}})
	managementEndpoints = append(managementEndpoints,
		endpoint{http.MethodGet, "/site-control/wechat/settings", "查看小程序渠道配置"},
		endpoint{http.MethodPost, "/site-control/wechat/settings", "编辑小程序渠道配置"},
		endpoint{http.MethodGet, "/site-control/official/settings", "查看公众号渠道配置"},
		endpoint{http.MethodPost, "/site-control/official/settings", "编辑公众号渠道配置"},
		endpoint{http.MethodGet, "/site-control/wechat/bindings", "查看微信绑定"},
		endpoint{http.MethodPost, "/site-control/wechat/user-bindings", "查询内部用户微信绑定"},
		endpoint{http.MethodPost, "/site-control/wechat/user-bindings/unlink", "解除内部用户微信绑定"},
		endpoint{http.MethodGet, "/site-control/wechat/employee-bindings", "查询客户员工微信绑定"},
		endpoint{http.MethodPost, "/site-control/wechat/bindings/unlink", "解除客户员工微信绑定"},
		endpoint{http.MethodGet, "/site-control/wechat/local-account", "查看本地小程序账号"},
		endpoint{http.MethodPost, "/site-control/wechat/local-account", "登记本地小程序账号"},
		endpoint{http.MethodGet, "/site-control/official/overview", "查看公众号及通知状态"},
		endpoint{http.MethodPost, "/site-control/official/site", "配置站点公众号"},
	)
	err := db.Transaction(func(tx *gorm.DB) error {
		var notificationID uint
		for i := range ownedMenus {
			menu := &ownedMenus[i]
			if menu.Name == alertMenuName || menu.Name == alertPolicyName {
				menu.ParentId = notificationID
			} else if menu.MenuLevel > 0 {
				menu.ParentId = ownedMenus[0].ID
			}
			query := tx.Where("name = ?", menu.Name)
			if menu.Name == alertMenuName || menu.Name == alertRootName || menu.Name == alertPolicyName {
				query = query.Assign(map[string]any{"parent_id": menu.ParentId, "menu_level": menu.MenuLevel, "sort": menu.Sort, "title": menu.Title, "icon": menu.Icon, "path": menu.Path, "component": menu.Component})
			}
			if err := query.FirstOrCreate(menu).Error; err != nil {
				return err
			}
			if menu.Name == alertRootName {
				notificationID = menu.ID
			}
			if i < len(companyMenus) {
				companyMenus[i] = menu.ID
			}
			menuID := strconv.FormatUint(uint64(menu.ID), 10)
			if menu.Name == alertMenuName {
				// Existing roles selected history while it was a top-level menu.
				// Link only its new parent, without granting policy access.
				var historyRoles []string
				if err := tx.Model(&identity.SysAuthorityMenu{}).Where("sys_base_menu_id = ?", menuID).
					Pluck("sys_authority_authority_id", &historyRoles).Error; err != nil {
					return err
				}
				for _, role := range historyRoles {
					parent := identity.SysAuthorityMenu{MenuId: strconv.FormatUint(uint64(notificationID), 10), AuthorityId: role}
					if err := tx.Where(&parent).FirstOrCreate(&parent).Error; err != nil {
						return err
					}
				}
			}
			roles := viewers
			if operatorMenu(menu.Name) {
				roles = managers
			}
			for roleID := range roles {
				role := strconv.FormatUint(uint64(roleID), 10)
				relation := identity.SysAuthorityMenu{MenuId: menuID, AuthorityId: role}
				if err := tx.Where(&relation).FirstOrCreate(&relation).Error; err != nil {
					return err
				}
			}
		}
		for _, route := range append(append([]endpoint{}, engineerEndpoints...), managementEndpoints...) {
			api := identity.SysApi{Path: route.Path, Method: route.Method, ApiGroup: "托管中控", Description: route.Label}
			if err := tx.Where("path = ? AND method = ?", api.Path, api.Method).FirstOrCreate(&api).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return companyMenus, err
	}
	enforcer := utils.GetCasbin()
	if enforcer == nil {
		return companyMenus, ErrUnavailable
	}
	for roleID := range viewers {
		role := strconv.FormatUint(uint64(roleID), 10)
		routes := engineerEndpoints
		if managers[roleID] {
			routes = append(append([]endpoint{}, routes...), managementEndpoints...)
		}
		for _, route := range routes {
			if _, err := enforcer.AddPolicy(role, route.Path, route.Method); err != nil {
				return companyMenus, err
			}
		}
	}
	return companyMenus, nil
}
