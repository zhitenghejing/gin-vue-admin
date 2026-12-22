package sitecontrol

import (
	"errors"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	system "github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type API struct {
	cleanupWake chan struct{}
	service     Service
	admins      operatorPolicy
	vpn         *vpnConfig
	hub         *vpnHub
	vpnServers  *vpnServerCatalog
	portal      *customerPortal
	certIssuer  *siteCertificateIssuer
}

type Overview struct {
	AlertPublicOrigin   string               `json:"alertPublicOrigin"`
	AlertVPNOrigin      string               `json:"alertVpnOrigin"`
	AlertVPNEnabled     bool                 `json:"alertVpnEnabled"`
	Cleanup             map[string]int64     `json:"cleanup"`
	AutoConnect         bool                 `json:"autoConnect"`
	OnboardingGuide     string               `json:"onboardingGuide,omitempty"`
	CertificateIssuance bool                 `json:"certificateIssuance"`
	Tenants             []Tenant             `json:"tenants"`
	Sites               []Site               `json:"sites"`
	People              []Person             `json:"people"`
	Engineers           []EngineerCandidate  `json:"engineers"`
	Assignments         []CustomerAssignment `json:"assignments"`
	Grants              []Grant              `json:"grants"`
	Invites             []Invitation         `json:"invites"`
	EmployeeOpenings    []EmployeeOpening    `json:"employeeOpenings"`
	WechatEnabled       bool                 `json:"wechatEnabled"`
	OfficialEnabled     bool                 `json:"officialEnabled"`
	CustomerPortal      string               `json:"customerPortal,omitempty"`
}

func readJSON(c *gin.Context, dst any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := c.ShouldBindJSON(dst); err != nil {
		return ErrInvalid
	}
	return nil
}

func errBrief(err error) string {
	switch {
	case errors.Is(err, ErrWechatInUse), errors.Is(err, errSiteEnrollmentOrigin), errors.Is(err, errSiteLAN), errors.Is(err, errSiteRemote), errors.Is(err, errSitePool), errors.Is(err, errAutoDisabled), errors.Is(err, errSiteCertificatePair), errors.Is(err, ErrInvalid), errors.Is(err, ErrDenied), errors.Is(err, ErrConflict), errors.Is(err, ErrUnavailable), errors.Is(err, errVPNHubUnavailable),
		errors.Is(err, errVPNTunnelAddress), errors.Is(err, errVPNAddressInUse),
		errors.Is(err, errCustomerVPNConfigured), errors.Is(err, errCustomerVPNOnline),
		errors.Is(err, errEmployeeBusy), errors.Is(err, errEmployeePassword), errors.Is(err, errEmployeeSiteUpgrade):
		return err.Error()
	case errors.Is(err, system.ErrCustomerIdentityConflict):
		return system.ErrCustomerIdentityConflict.Error()
	case errors.Is(err, system.ErrIdentityUsernameTaken):
		return system.ErrIdentityUsernameTaken.Error()
	case errors.Is(err, system.ErrCustomerProfileRejected):
		return system.ErrCustomerProfileRejected.Error()
	case errors.Is(err, system.ErrCustomerPasswordRejected):
		return system.ErrCustomerPasswordRejected.Error()
	case errors.Is(err, system.ErrIdentityUnavailable):
		return system.ErrIdentityUnavailable.Error()
	case errors.Is(err, system.ErrSiteClientPermission), errors.Is(err, system.ErrSiteClientConflict):
		return err.Error()
	case errors.Is(err, system.ErrIdentityDenied):
		return ErrDenied.Error()
	case errors.Is(err, gorm.ErrRecordNotFound):
		return "找不到对应记录"
	default:
		return "站点权限操作未完成"
	}
}

func writeResult(c *gin.Context, value any, err error) {
	c.Header("Cache-Control", "no-store")
	if err != nil {
		response.FailWithMessage(errBrief(err), c)
		return
	}
	response.OkWithData(value, c)
}

func (a API) actor(c *gin.Context, admin bool) (Actor, error) {
	claims, err := utils.GetClaims(c)
	if err != nil || claims == nil {
		return Actor{}, ErrDenied
	}
	actor, err := a.service.Actor(c.Request.Context(), claims.BaseClaims.ID, claims.SessionID)
	if err != nil {
		return Actor{}, err
	}
	if actor.authorityID != claims.AuthorityId {
		return Actor{}, ErrDenied
	}
	if !admin {
		return actor, nil
	}
	if !a.admins.allows(actor.ID, actor.authorityID) {
		return Actor{}, ErrDenied
	}
	return actor, nil
}

// overview godoc
// @Tags SiteControl
// @Summary 查看客户、站点、员工和授权
// @Description 操作员返回完整 Overview；明确授权 overview 及三项业务动作之一的角色返回 delegated=true 的受限视图，仅包含本人创建的客户及已授权动作所需数据。
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=Overview}
// @Router /site-control/overview [get]
func (a API) overview(c *gin.Context) {
	if _, err := a.actor(c, true); err != nil {
		a.delegatedOverview(c)
		return
	}
	ctx := c.Request.Context()
	db := a.service.DB.WithContext(ctx)
	engineers, err := a.service.Engineers(ctx)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	alertBind := strings.TrimSpace(os.Getenv("GVA_SITE_ALERT_VPN_BIND"))
	alertOrigin, err := AlertVPNOrigin(alertBind)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	data := Overview{
		AlertVPNOrigin:      alertOrigin,
		AlertPublicOrigin:   configuredOrigin("GVA_SITE_ALERT_PUBLIC_ORIGIN", enrollmentOrigin(global.GVA_CONFIG.Identity.RedirectURL)),
		AlertVPNEnabled:     alertBind != "",
		AutoConnect:         a.service.automation != nil,
		CertificateIssuance: a.certIssuer.available(),
		Tenants:             []Tenant{}, Sites: []Site{}, People: []Person{}, Assignments: []CustomerAssignment{}, Engineers: engineers,
		Grants: []Grant{}, Invites: []Invitation{}, EmployeeOpenings: []EmployeeOpening{},
		WechatEnabled:   channelEnabled(db, Mobile),
		OfficialEnabled: channelEnabled(db, Notify),
	}
	data.Cleanup = map[string]int64{}
	var pending []struct {
		Problem string
		Total   int64
	}
	if err := db.Model(&identityResource{}).Select("problem, count(*) as total").Where("pending = ?", true).Group("problem").Scan(&pending).Error; err != nil {
		writeResult(c, nil, err)
		return
	}
	for _, item := range pending {
		key := item.Problem
		if key == "" {
			key = "pending"
		}
		data.Cleanup[key] = item.Total
	}
	if data.AutoConnect {
		data.OnboardingGuide = onboardingGuideURL()
	}
	if a.portal != nil {
		data.CustomerPortal = a.portal.origin + a.portal.path
	}
	for _, collection := range []any{&data.Tenants, &data.Sites, &data.Assignments, &data.Grants, &data.Invites} {
		if err := db.Find(collection).Error; err != nil {
			writeResult(c, nil, err)
			return
		}
	}
	if err := loadOverviewPeople(db, &data); err != nil {
		writeResult(c, nil, err)
		return
	}
	var installed []siteInstallation
	if err := db.Omit("sealed").Find(&installed).Error; err != nil {
		writeResult(c, nil, err)
		return
	}
	installs := make(map[string]siteInstallation, len(installed))
	for _, row := range installed {
		installs[row.SiteID] = row
	}
	sites := make(map[string]Site, len(data.Sites))
	var registeredSites []string
	if err := db.Model(&siteOIDC{}).Where("ready = ?", true).Pluck("site_id", &registeredSites).Error; err != nil {
		writeResult(c, nil, err)
		return
	}
	registered := make(map[string]bool, len(registeredSites))
	for _, id := range registeredSites {
		registered[id] = true
	}
	var exports []nativeOIDCClient
	if err := db.Select("site_id", "origin", "remote_origin").Where("ready = ? AND remote_secret <> ?", true, "").Find(&exports).Error; err != nil {
		writeResult(c, nil, err)
		return
	}
	exported := make(map[[3]string]bool)
	for _, r := range exports {
		exported[[3]string{r.SiteID, r.Origin, r.RemoteOrigin}] = true
	}
	now := time.Now()
	for i := range data.Sites {
		site := &data.Sites[i]
		site.Healthy, site.GatewayHealthy = siteFresh(*site, now), gatewayFresh(*site, now)
		site.OIDCReady = registered[site.ID]
		if row, ok := installs[site.ID]; ok {
			row.describe(site)
			site.RemoteSSOExported = exported[[3]string{site.ID, site.LocalOrigin, site.RemoteOrigin}]
		}
		site.LocalWebScopeReady = localWebScopeReady(*site, now)
		sites[site.ID] = *site
	}
	people := make(map[string]Person, len(data.People))
	for _, person := range data.People {
		people[person.ID] = person
	}
	for i := range data.Grants {
		grant := &data.Grants[i]
		site := sites[grant.SiteID]
		person := people[grant.PersonID]
		if employeeScopeInvalid(site, person, *grant) {
			grant.Synced = false
			grant.AccessState = "employee-scope"
			continue
		}
		grant.Synced = site.ReadyVersion >= grant.SiteVersion && slices.Contains(site.ReadyGrantIDs, grant.ID) &&
			(grant.WebScope != SiteLocalWebScope || site.LocalWebScopeReady)
		grant.MappingFailed = siteFresh(site, now) && grantMappingFailed(site, *grant)
		switch {
		case grant.Channel == Web && person.Kind == Employee && (!grant.Active || !person.Active || person.PasswordResetPending || grant.Consent != site.Consent || !now.Before(grant.EndsAt) || now.Before(grant.StartsAt)):
			grant.Synced = false
			grant.AccessState = "inactive"
		case !site.ChannelEnabled(grant.Channel) || grant.Channel == Mobile && !data.WechatEnabled || grant.Channel == Notify && !data.OfficialEnabled:
			grant.AccessState = "disabled"
		case !site.Healthy:
			grant.AccessState = "offline"
		case grant.MappingFailed:
			grant.AccessState = "mapping-error"
		case grant.Channel == Web && !site.GatewayHealthy:
			grant.AccessState = "gateway"
		case !grant.Synced:
			grant.AccessState = "syncing"
		case grantReady(site, *grant, now) != nil:
			grant.AccessState = "scope"
		default:
			grant.AccessState = "synced"
		}
		if grant.Channel == Web && person.Kind == Employee && grant.AccessState != "synced" {
			grant.Synced = false
		}
	}
	writeResult(c, data, nil)
}

// Keep partial directory writes private. People registered directly or by
// invitation have no opening record and must remain visible.
func loadOverviewPeople(db *gorm.DB, data *Overview) error {
	unfinished := db.Model(&EmployeeOpening{}).Select("id").Where("state <> ?", openingReady)
	if err := db.Where("kind <> ? OR id NOT IN (?)", Employee, unfinished).Find(&data.People).Error; err != nil {
		return err
	}
	return db.Where("state = ?", openingReady).Find(&data.EmployeeOpenings).Error
}

type PersonStatus struct {
	Activation string `json:"activation"`
	Roster     string `json:"roster"`
}

// personStatus godoc
// @Tags SiteControl
// @Summary 核对院方人员在身份中心的激活及站点名册同步状态
// @Security ApiKeyAuth
// @Param id query string true "业务人员 ID"
// @Success 200 {object} response.Response{data=PersonStatus}
// @Router /site-control/person-status [get]
func (a API) personStatus(c *gin.Context) {
	if _, err := a.actor(c, true); err != nil {
		writeResult(c, nil, err)
		return
	}
	id := c.Query("id")
	if !idOK(id) {
		writeResult(c, nil, ErrInvalid)
		return
	}
	ctx := c.Request.Context()
	db := a.service.DB.WithContext(ctx)
	person, err := personByID(db, id)
	if err != nil || person.Kind != Employee {
		writeResult(c, nil, ErrDenied)
		return
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		writeResult(c, nil, ErrUnavailable)
		return
	}
	state, err := runtime.SubjectActivation(ctx, person.Issuer, person.Subject)
	if err != nil {
		writeResult(c, nil, ErrUnavailable)
		return
	}
	if person.PasswordResetPending {
		state = "reset-pending"
	}
	roster, err := a.service.EmployeeRosterStatus(ctx, person)
	writeResult(c, PersonStatus{Activation: state, Roster: roster}, err)
}

// mySites godoc
// @Tags SiteControl
// @Summary 查看当前工程师负责的客户和站点
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=[]MySite}
// @Router /site-control/my-sites [get]
func (a API) mySites(c *gin.Context) {
	actor, err := a.actor(c, false)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	value, err := a.service.MySites(c.Request.Context(), actor)
	writeResult(c, value, err)
}

// tenant godoc
// @Tags SiteControl
// @Summary 保存托管客户
// @Security ApiKeyAuth
// @Param data body Tenant true "客户"
// @Success 200 {object} response.Response{data=Tenant}
// @Router /site-control/tenant [post]
func (a API) tenant(c *gin.Context) {
	actor, err := a.businessActor(c, "tenant")
	var input Tenant
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	if !a.admins.allows(actor.ID, actor.authorityID) && input.ID != "" {
		if err := a.service.ownedTenant(c.Request.Context(), actor.ID, input.ID); err != nil {
			writeResult(c, nil, err)
			return
		}
	}
	value, err := a.service.SaveTenant(c.Request.Context(), actor.ID, input)
	writeResult(c, value, err)
}

// site godoc
// @Tags SiteControl
// @Summary 保存客户站点
// @Security ApiKeyAuth
// @Param data body SiteInput true "站点"
// @Success 200 {object} response.Response{data=Site}
// @Router /site-control/site [post]
func (a API) site(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input SiteInput
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	if input.ID != "" && input.ExpectedVersion == 0 {
		writeResult(c, nil, ErrConflict)
		return
	}
	if input.MobileOnly {
		err = a.service.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
			return UpdateChannels(tx, actor.ID, input.ID, input.ExpectedVersion, input.MobileEnabled, nil, input.ConfirmRevocation)
		})
		writeResult(c, nil, err)
		return
	}
	value, err := a.service.SaveSite(c.Request.Context(), actor.ID, input)
	if err == nil && input.ID == "" {
		provisionErr := a.ensureSiteOIDC(c.Request.Context(), value.ID, actor.ID)
		if provisionErr != nil {
			c.Header("Cache-Control", "no-store")
			response.OkWithDetailed(value, "站点已保存，可继续配对。请在客户站点重试远程网关注册。"+errBrief(provisionErr), c)
			return
		}
		value.OIDCReady = true
	}
	writeResult(c, value, err)
}

// person godoc
// @Tags SiteControl
// @Summary 保存已核验身份的人员
// @Security ApiKeyAuth
// @Param data body PersonChange true "人员档案"
// @Success 200 {object} response.Response{data=Person}
// @Router /site-control/person [post]
func (a API) person(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input PersonChange
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	ctx := c.Request.Context()
	input.Issuer = strings.TrimSpace(input.Issuer)
	input.Subject = strings.TrimSpace(input.Subject)
	if input.Kind != Employee || input.Issuer != global.GVA_CONFIG.Identity.Issuer {
		writeResult(c, nil, ErrInvalid)
		return
	}
	if input.Active {
		runtime, err := (&system.IdentityService{}).Runtime()
		if err != nil {
			writeResult(c, nil, ErrUnavailable)
			return
		}
		if err := runtime.VerifySubject(ctx, input.Issuer, input.Subject); err != nil {
			writeResult(c, nil, ErrDenied)
			return
		}
	}
	var linked int64
	err = a.service.DB.WithContext(ctx).Model(&identity.IdentityAccount{}).
		Where("issuer = ? AND subject = ? AND admin_user_id <> 0", input.Issuer, input.Subject).
		Count(&linked).Error
	if err != nil || linked != 0 {
		writeResult(c, nil, ErrDenied)
		return
	}

	value, err := a.service.SavePersonChange(c.Request.Context(), actor.ID, input)
	writeResult(c, value, err)
}

// invite godoc
// @Tags SiteControl
// @Summary 邀请客户人员在 Keycloak 激活账号
// @Security ApiKeyAuth
// @Param data body InviteInput true "邀请"
// @Success 200 {object} response.Response{data=Invitation}
// @Router /site-control/invite [post]
func (a API) invite(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input InviteInput
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		writeResult(c, nil, ErrUnavailable)
		return
	}
	value, err := a.service.Invite(c.Request.Context(), actor.ID, input, runtime.InviteCustomer)
	writeResult(c, value, err)
}

// openEmployee godoc
// @Tags SiteControl
// @Summary 为指定客户开户并设置首次登录临时密码
// @Security ApiKeyAuth
// @Param data body EmployeeOpeningInput true "客户人员及临时密码"
// @Success 200 {object} response.Response{data=EmployeeOpening}
// @Router /site-control/employee [post]
func (a API) openEmployee(c *gin.Context) {
	actor, err := a.businessActor(c, "employee")
	var input EmployeeOpeningInput
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	if !a.admins.allows(actor.ID, actor.authorityID) {
		if err := a.service.ownedTenant(c.Request.Context(), actor.ID, input.TenantID); err != nil {
			writeResult(c, nil, err)
			return
		}
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		writeResult(c, nil, ErrUnavailable)
		return
	}
	opening, err := a.service.OpenEmployee(c.Request.Context(), actor.ID, input, runtime)
	if err != nil && opening.ID != "" {
		c.Header("Cache-Control", "no-store")
		detail := struct {
			UsernameConflict bool `json:"usernameConflict,omitempty"`
		}{UsernameConflict: errors.Is(err, system.ErrIdentityUsernameTaken)}
		response.FailWithDetailed(detail, errBrief(err), c)
		return
	}
	writeResult(c, opening, err)
}

// resetEmployeePassword godoc
// @Tags SiteControl
// @Summary 为客户员工重置临时密码并撤销原会话
// @Security ApiKeyAuth
// @Param data body EmployeePasswordResetInput true "所属客户、人员及新临时密码"
// @Success 200 {object} response.Response
// @Router /site-control/employee/reset-password [post]
func (a API) resetEmployeePassword(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input EmployeePasswordResetInput
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		writeResult(c, nil, ErrUnavailable)
		return
	}
	err = a.service.ResetEmployeePassword(c.Request.Context(), actor.ID, input, runtime)
	writeResult(c, nil, err)
}

// assignment godoc
// @Tags SiteControl
// @Summary 保存工程师派工关系
// @Security ApiKeyAuth
// @Param data body CustomerAssignmentsInput true "客户派工名单及修改前的名单"
// @Success 200 {object} response.Response
// @Router /site-control/assignment [post]
func (a API) assignment(c *gin.Context) {
	actor, err := a.businessActor(c, "assignment")
	var input CustomerAssignmentsInput
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	if !a.admins.allows(actor.ID, actor.authorityID) {
		if err := a.service.ownedTenant(c.Request.Context(), actor.ID, input.TenantID); err != nil {
			writeResult(c, nil, err)
			return
		}
	}
	if input.ExpectedSiteVersion == nil {
		writeResult(c, nil, ErrConflict)
		return
	}
	err = a.service.SaveCustomerAssignments(c.Request.Context(), actor.ID, input)
	writeResult(c, nil, err)
}

// grant godoc
// @Tags SiteControl
// @Summary 开通或更新站点渠道授权
// @Security ApiKeyAuth
// @Param data body GrantInput true "授权"
// @Success 200 {object} response.Response{data=Grant}
// @Router /site-control/grant [post]
func (a API) grant(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input GrantInput
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	if input.ExpectedSiteVersion == 0 {
		writeResult(c, nil, ErrConflict)
		return
	}
	value, err := a.service.SaveGrant(c.Request.Context(), actor.ID, input)
	writeResult(c, value, err)
}

// grantHistory godoc
// @Tags SiteControl
// @Summary 查看站点授权版本与撤销记录
// @Security ApiKeyAuth
// @Param id query string true "授权 ID"
// @Param page query int false "页码"
// @Param pageSize query int false "每页条数"
// @Success 200 {object} response.Response{data=response.PageResult{list=[]GrantRevision}}
// @Router /site-control/grant-history [get]
func (a API) grantHistory(c *gin.Context) {
	if _, err := a.actor(c, true); err != nil {
		writeResult(c, nil, err)
		return
	}
	input := struct {
		ID       string `form:"id"`
		Page     int    `form:"page"`
		PageSize int    `form:"pageSize"`
	}{Page: 1, PageSize: 30}
	if err := c.ShouldBindQuery(&input); err != nil || input.Page < 1 || input.Page > 100000 || input.PageSize < 1 || input.PageSize > 100 {
		writeResult(c, nil, ErrInvalid)
		return
	}
	rows, total, err := a.service.GrantHistory(c.Request.Context(), input.ID, input.Page, input.PageSize)
	writeResult(c, response.PageResult{List: rows, Total: total, Page: input.Page, PageSize: input.PageSize}, err)
}

type RevokeInput struct {
	ExpectedVersion uint64 `json:"expectedVersion"`
	GrantID         string `json:"grantId"`
}

// revoke godoc
// @Tags SiteControl
// @Summary 撤销站点渠道授权
// @Security ApiKeyAuth
// @Param data body RevokeInput true "授权 ID"
// @Success 200 {object} response.Response
// @Router /site-control/revoke [post]
func (a API) revoke(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input RevokeInput
	if err == nil {
		err = readJSON(c, &input)
	}
	if err == nil {
		if input.ExpectedVersion == 0 {
			err = ErrConflict
		} else {
			err = a.service.revokeVersion(c.Request.Context(), actor.ID, input.GrantID, input.ExpectedVersion)
		}
	}
	writeResult(c, nil, err)
}

type LaunchInput struct {
	SiteID string `json:"siteId"`
}

// launch godoc
// @Tags SiteControl
// @Summary 创建目标站点的一次性跳转引用
// @Security ApiKeyAuth
// @Param data body LaunchInput true "站点 ID"
// @Success 200 {object} response.Response{data=LaunchResult}
// @Router /site-control/launch [post]
func (a API) launch(c *gin.Context) {
	actor, err := a.actor(c, false)
	var input LaunchInput
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	value, err := a.service.StartLaunch(c.Request.Context(), actor, input.SiteID)
	writeResult(c, value, err)
}

func machineError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, ErrDenied), errors.Is(err, gorm.ErrRecordNotFound):
		status = http.StatusForbidden
	case errors.Is(err, ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, ErrUnavailable), errors.Is(err, errVPNHubUnavailable),
		errors.Is(err, errVPNTunnelAddress), errors.Is(err, errVPNAddressInUse),
		errors.Is(err, errCustomerVPNConfigured), errors.Is(err, errCustomerVPNOnline):
		status = http.StatusServiceUnavailable
	}
	c.JSON(status, gin.H{"error": errBrief(err)})
}

func (a API) machineAuth(gateway bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		site, err := a.service.AuthenticateSite(c.Request, gateway)
		if err != nil {
			machineError(c, err)
			c.Abort()
			return
		}
		c.Set("siteControlSiteID", site.ID)
		if gateway {
			c.Set("siteControlGatewayFingerprint", site.GatewayFingerprint)
		}
		c.Next()
	}
}

// snapshot godoc
// @Tags SiteControlMachine
// @Summary 用站点同步证书获取本站名册和授权版本
// @Success 200 {object} Snapshot
// @Router /site-control/agent/snapshot [get]
func (a API) snapshot(c *gin.Context) {
	value, err := a.service.Snapshot(c.Request.Context(), c.GetString("siteControlSiteID"))
	if err != nil {
		machineError(c, err)
		return
	}
	c.JSON(http.StatusOK, value)
}

// acknowledge godoc
// @Tags SiteControlMachine
// @Summary 确认已同步的版本、业务组和有效授权
// @Param data body Ack true "同步结果"
// @Success 204
// @Router /site-control/agent/ack [post]
func (a API) acknowledge(c *gin.Context) {
	var value Ack
	err := readJSON(c, &value)
	if err == nil {
		err = a.service.Acknowledge(c.Request.Context(), c.GetString("siteControlSiteID"), value)
	}
	if err != nil {
		machineError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// consume godoc
// @Tags SiteControlMachine
// @Summary 用站点网关证书兑换当前身份的单次跳转凭证
// @Param data body ConsumeInput true "站点、凭证与网关确认的身份"
// @Success 200 {object} Decision
// @Router /site-control/gateway/consume [post]
func (a API) consume(c *gin.Context) {
	var input ConsumeInput
	if err := readJSON(c, &input); err != nil {
		machineError(c, err)
		return
	}
	value, err := a.service.Consume(c.Request.Context(), c.GetString("siteControlSiteID"), input)
	if err != nil {
		machineError(c, err)
		return
	}
	c.JSON(http.StatusOK, value)
}

// check godoc
// @Tags SiteControlMachine
// @Summary 重新核验跳转关联的中控会话及站点授权
// @Param data body Decision true "跳转兑换结果"
// @Success 204
// @Router /site-control/gateway/check [post]
func (a API) check(c *gin.Context) {
	var input Decision
	err := readJSON(c, &input)
	if err == nil {
		err = a.service.Check(c.Request.Context(), c.GetString("siteControlSiteID"), input)
	}
	if err == nil {
		runtime, runtimeErr := (&system.IdentityService{}).Runtime()
		if runtimeErr != nil {
			err = ErrUnavailable
		} else if runtime.VerifySubject(c.Request.Context(), input.Issuer, input.Subject) != nil {
			err = ErrDenied
		}
	}
	if err != nil {
		machineError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

type healthInput struct {
	Healthy       bool `json:"healthy"`
	LocalWebScope bool `json:"localWebScope,omitempty"`
}

// gatewayHealth godoc
// @Tags SiteControlMachine
// @Summary 签报网关到本站点的链路健康状态
// @Param data body healthInput true "站点健康"
// @Success 204
// @Router /site-control/gateway/health [post]
func (a API) gatewayHealth(c *gin.Context) {
	var input healthInput
	err := readJSON(c, &input)
	if err == nil {
		err = a.service.ReportGatewayHealth(c.Request.Context(), c.GetString("siteControlSiteID"),
			c.GetString("siteControlGatewayFingerprint"), input.Healthy, input.LocalWebScope)
	}
	if err != nil {
		machineError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

type AuditQuery struct {
	TenantID string `form:"tenantId"`
	SiteID   string `form:"siteId"`
	PersonID string `form:"personId"`
	From     string `form:"from"`
	To       string `form:"to"`
	Page     int    `form:"page"`
	PageSize int    `form:"pageSize"`
}

// audit godoc
// @Tags SiteControl
// @Summary 按人员、客户、站点或时间查看授权审计
// @Security ApiKeyAuth
// @Param data query AuditQuery false "审计筛选"
// @Success 200 {object} response.Response{data=response.PageResult{list=[]Audit}}
// @Router /site-control/audit [get]
func (a API) audit(c *gin.Context) {
	_, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	input := AuditQuery{Page: 1, PageSize: 30}
	if err := c.ShouldBindQuery(&input); err != nil || input.Page < 1 || input.Page > 100000 ||
		input.PageSize < 1 || input.PageSize > 100 {
		writeResult(c, nil, ErrInvalid)
		return
	}
	rows, total, err := a.service.AuditRows(c.Request.Context(), input)
	writeResult(c, response.PageResult{List: rows, Total: total, Page: input.Page, PageSize: input.PageSize}, err)
}

// RequireOperator applies the same operator policy and company session checks as site management.
func RequireOperator(c *gin.Context, service Service) error {
	if !strings.EqualFold(os.Getenv("GVA_SITE_CONTROL_ENABLED"), "true") {
		return ErrDenied
	}
	api := API{service: service, admins: configuredOperators()}
	_, err := api.actor(c, true)
	return err
}

// CanManageUserWechat requires both site operation and internal user management privileges.
func CanManageUserWechat(c *gin.Context) bool {
	if !strings.EqualFold(os.Getenv("GVA_SITE_CONTROL_ENABLED"), "true") || !channelEnabled(global.GVA_DB, Mobile) {
		return false
	}
	enforcer := utils.GetCasbin()
	if enforcer == nil {
		return false
	}
	role := strconv.FormatUint(uint64(utils.GetUserAuthorityId(c)), 10)
	for _, route := range []struct{ path, method string }{
		{"/user/getUserList", http.MethodPost},
		{"/user/setUserInfo", http.MethodPut},
		{"/site-control/wechat/user-bindings", http.MethodPost},
		{"/site-control/wechat/user-bindings/unlink", http.MethodPost},
	} {
		allowed, err := enforcer.Enforce(role, route.path, route.method)
		if err != nil || !allowed {
			return false
		}
	}
	return RequireOperator(c, Service{DB: global.GVA_DB, Issuer: global.GVA_CONFIG.Identity.Issuer}) == nil
}
