package sitecontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	system "github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type delegationPolicy struct {
	Ptype string
	V0    string
	V1    string
	V2    string
}

func (delegationPolicy) TableName() string { return "casbin_rule" }

func TestDelegatedBusinessAndAlertBoundaries(t *testing.T) {
	s := openService(t)
	require.NoError(t, s.DB.AutoMigrate(&delegationPolicy{}))
	prior := global.GVA_DB
	global.GVA_DB = s.DB
	t.Cleanup(func() { global.GVA_DB = prior })
	t.Setenv("GVA_SITE_CONTROL_ADMIN_USER_IDS", "999999")
	api := API{service: s, admins: operatorPolicy{users: map[uint]bool{999999: true}}}
	manager := dispatchAccount(t, s, "manager", dispatchAccountOptions{})
	other := dispatchAccount(t, s, "other", dispatchAccountOptions{})
	engineer := dispatchAccount(t, s, "engineer", dispatchAccountOptions{})
	setRole := func(actor *Actor, role uint) {
		require.NoError(t, s.DB.Create(&identity.SysAuthority{AuthorityId: role, AuthorityName: "delegated"}).Error)
		require.NoError(t, s.DB.Create(&identity.SysUserAuthority{SysUserId: actor.ID, SysAuthorityAuthorityId: role}).Error)
		require.NoError(t, s.DB.Model(&identity.AuthSession{}).Where("id = ?", actor.SessionID).Update("authority_id", role).Error)
		actor.authorityID = role
	}
	setRole(&manager, 7001)
	setRole(&other, 7002)
	setRole(&engineer, 7003)
	policy := func(role uint, path, method string) {
		require.NoError(t, s.DB.Create(&delegationPolicy{"p", strconv.Itoa(int(role)), "/site-control/" + path, method}).Error)
	}
	for _, path := range []string{"tenant", "assignment", "employee"} {
		policy(7001, path, "POST")
	}
	policy(7001, "overview", "GET")
	policy(7003, "alerts", "GET")
	router := gin.New()
	var current Actor
	router.Use(func(c *gin.Context) {
		c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: current.ID, AuthorityId: current.authorityID}, SessionID: current.SessionID})
	})
	router.GET("/site-control/overview", api.overview)
	router.POST("/site-control/tenant", api.tenant)
	router.POST("/site-control/assignment", api.assignment)
	router.POST("/site-control/employee", api.openEmployee)
	router.GET("/site-control/alerts", api.listAlerts)
	router.POST("/site-control/alerts/read", api.readAlerts)
	router.POST("/site-control/alerts/handling", api.saveAlertHandling)
	router.POST("/site-control/alerts/token", api.rotateAlertToken)
	router.POST("/site-control/grant", api.grant)
	router.POST("/site-control/site", api.site)
	router.GET("/site-control/audit", api.audit)
	call := func(actor Actor, method, path string, input any) map[string]json.RawMessage {
		current = actor
		raw, err := json.Marshal(input)
		require.NoError(t, err)
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		var result map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
		return result
	}
	success := func(result map[string]json.RawMessage) { require.JSONEq(t, "0", string(result["code"])) }
	denied := func(result map[string]json.RawMessage) { require.NotEqual(t, "0", string(result["code"])) }
	result := call(manager, "POST", "/site-control/tenant", map[string]any{"name": "Owned", "createdBy": other.ID})
	success(result)
	var tenant Tenant
	require.NoError(t, json.Unmarshal(result["data"], &tenant))
	require.NoError(t, s.ownedTenant(context.Background(), manager.ID, tenant.ID))
	foreign, err := s.SaveTenant(context.Background(), other.ID, Tenant{Name: "Foreign"})
	require.NoError(t, err)
	legacy := Tenant{ID: uuid.NewString(), Name: "Legacy"}
	require.NoError(t, s.DB.Create(&legacy).Error)
	for _, id := range []string{foreign.ID, legacy.ID} {
		denied(call(manager, "POST", "/site-control/tenant", Tenant{ID: id, Name: "stolen"}))
		denied(call(manager, "POST", "/site-control/assignment", map[string]any{"tenantId": id, "expectedSiteVersion": 0, "adminUserIds": []uint{engineer.ID}}))
		denied(call(manager, "POST", "/site-control/employee", map[string]any{"tenantId": id, "id": uuid.NewString()}))
	}
	denied(call(other, "POST", "/site-control/tenant", Tenant{Name: "unauthorized"}))
	success(call(manager, "POST", "/site-control/assignment", map[string]any{"tenantId": tenant.ID, "expectedSiteVersion": 0, "adminUserIds": []uint{engineer.ID}, "expectedAdminUserIds": []uint{}}))
	overview := call(manager, "GET", "/site-control/overview", nil)
	success(overview)
	var scoped delegatedOverview
	require.NoError(t, json.Unmarshal(overview["data"], &scoped))
	require.Len(t, scoped.Tenants, 1)
	require.Empty(t, scoped.Employees)
	for _, field := range []string{"grants", "invites", "alertPublicOrigin", "customerPortal", "cleanup", "agentFingerprint", "subject", "issuer"} {
		require.NotContains(t, string(overview["data"]), `"`+field+`"`)
	}
	menus := []identity.SysMenu{{SysBaseMenu: identity.SysBaseMenu{Name: "site-control-manage"}}, {SysBaseMenu: identity.SysBaseMenu{Name: alertMenuName}}, {SysBaseMenu: identity.SysBaseMenu{Name: "site-control-audit"}}}
	require.Len(t, FilterSessionMenus(menus, manager.ID, 7001), 1)
	require.Equal(t, alertMenuName, FilterSessionMenus(menus, engineer.ID, 7003)[0].Name)
	require.Empty(t, FilterSessionMenus(menus, other.ID, 7002))
	nested := []identity.SysMenu{{SysBaseMenu: identity.SysBaseMenu{Name: alertRootName}, Children: []identity.SysMenu{
		menus[1], {SysBaseMenu: identity.SysBaseMenu{Name: alertPolicyName}},
	}}}
	visible := FilterSessionMenus(nested, engineer.ID, 7003)
	require.Len(t, visible, 1)
	require.Equal(t, alertRootName, visible[0].Name)
	require.Len(t, visible[0].Children, 1)
	require.Equal(t, alertMenuName, visible[0].Children[0].Name)
	require.Empty(t, FilterSessionMenus(nested, other.ID, 7002))
	for i, id := range []string{tenant.ID, tenant.ID, foreign.ID} {
		require.NoError(t, s.DB.Create(&alertMessage{ID: uuid.NewString(), TenantID: id, SiteID: uuid.NewString(), EventKey: strconv.Itoa(i), CustomerName: "same", RuleName: "test", Severity: 1, TriggeredAt: int64(i + 1),
			Calls: []onCallAttempt{{CSID: "123456789012345", Result: "calling"}}}).Error)
	}
	page := func(actor Actor) alertPage {
		result := call(actor, "GET", "/site-control/alerts?page=1&pageSize=1&q=same", nil)
		success(result)
		var out alertPage
		require.NoError(t, json.Unmarshal(result["data"], &out))
		return out
	}
	got := page(engineer)
	require.EqualValues(t, 2, got.Total)
	require.Len(t, got.List, 1)
	require.Equal(t, tenant.ID, got.List[0].TenantID)
	require.True(t, got.ReadOnly)
	require.Empty(t, got.List[0].Calls[0].CSID)
	denied(call(other, "GET", "/site-control/alerts?page=1&pageSize=1", nil))
	for _, path := range []string{"alerts/read", "alerts/handling", "alerts/token", "grant", "site"} {
		policy(7003, path, "POST")
		denied(call(engineer, "POST", "/site-control/"+path, map[string]any{}))
	}
	denied(call(manager, "GET", "/site-control/audit", nil))
	success(call(manager, "POST", "/site-control/assignment", map[string]any{"tenantId": tenant.ID, "expectedSiteVersion": 0, "adminUserIds": []uint{}, "expectedAdminUserIds": []uint{engineer.ID}}))
	got = page(engineer)
	require.Zero(t, got.Total)
	require.Empty(t, got.List)
	api.admins.users[other.ID] = true
	got = page(other)
	require.EqualValues(t, 3, got.Total)
	require.False(t, got.ReadOnly)
	require.Equal(t, "123456789012345", got.List[0].Calls[0].CSID)

	// Unassigned viewer with no engineer profile must receive an empty page.
	policy(7002, "alerts", "GET")
	delete(api.admins.users, other.ID)
	got = page(other)
	require.Zero(t, got.Total)
	require.Empty(t, got.List)
	// Removing exact permissions takes effect even if a broad wildcard remains.
	policy(7001, "*", "POST")
	require.NoError(t, s.DB.Where("v0 = ? AND v1 = ?", "7001", "/site-control/tenant").Delete(&delegationPolicy{}).Error)
	denied(call(manager, "POST", "/site-control/tenant", Tenant{Name: "permission removed"}))
	// Reuse the existing directory fixture for a successful customer-only opening.
	input := EmployeeOpeningInput{EmployeeBasics: EmployeeBasics{ID: uuid.NewString(), TenantID: tenant.ID, Username: "scoped.employee", FirstName: "员工", LastName: "客户"}, Password: "Test!InitialPassword"}
	directory := &employeeDirectoryFixture{profile: system.CustomerEmployeeIdentity{Issuer: testIssuer, Subject: "scoped-employee", Created: true}}
	require.NoError(t, s.ownedTenant(context.Background(), manager.ID, input.TenantID))
	opened, err := s.OpenEmployee(context.Background(), manager.ID, input, directory)
	require.NoError(t, err)
	require.Equal(t, openingReady, opened.State)
	require.Equal(t, 1, directory.prepareCalls)
	var grantCount int64
	require.NoError(t, s.DB.Model(&Grant{}).Count(&grantCount).Error)
	require.Zero(t, grantCount)
	overview = call(manager, "GET", "/site-control/overview", nil)
	success(overview)
	require.NoError(t, json.Unmarshal(overview["data"], &scoped))
	require.Len(t, scoped.Employees, 1)
	require.NoError(t, s.DB.Where("v0 = ? AND v1 = ?", "7001", "/site-control/employee").Delete(&delegationPolicy{}).Error)
	denied(call(manager, "POST", "/site-control/employee", input))
	overview = call(manager, "GET", "/site-control/overview", nil)
	success(overview)
	require.NoError(t, json.Unmarshal(overview["data"], &scoped))
	require.Empty(t, scoped.Employees)
	manager.authorityID = 7002
	denied(call(manager, "GET", "/site-control/overview", nil))
	require.NoError(t, s.DB.Model(&identity.AuthSession{}).Where("id = ?", engineer.SessionID).Update("revoked_at", s.DB.NowFunc()).Error)
	denied(call(engineer, "GET", "/site-control/alerts?page=1&pageSize=1", nil))
}
