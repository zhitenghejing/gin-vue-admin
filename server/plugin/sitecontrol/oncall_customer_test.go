package sitecontrol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/stretchr/testify/require"
)

func TestNationalScheduleAndCustomerOverrides(t *testing.T) {
	a := afterPolicy()
	a.Exceptions = map[string]string{}
	for _, tc := range []struct {
		date string
		rest bool
	}{
		{"2026-02-14", false}, {"2026-02-16", true}, {"2026-09-20", false}, {"2026-10-10", false},
		{"2027-01-31", false}, {"2027-02-05", true}, {"2027-02-14", false}, {"2027-10-09", false}, {"2027-06-09", true},
	} {
		now, err := time.ParseInLocation("2006-01-02 15:04", tc.date+" 10:00", beijing)
		require.NoError(t, err)
		_, rest := a.period(now.UTC())
		require.Equal(t, tc.rest, rest, tc.date)
		if rest {
			a.Exceptions[tc.date] = "work"
		} else {
			a.Exceptions[tc.date] = "holiday"
		}
		_, rest = a.period(now.UTC())
		require.Equal(t, !tc.rest, rest, tc.date)
		delete(a.Exceptions, tc.date)
		_, rest = a.period(now.Add(9 * time.Hour))
		require.True(t, rest)
	}
	a.IgnoreNational = true
	_, rest := a.period(time.Date(2027, 2, 5, 12, 0, 0, 0, beijing))
	require.False(t, rest)
}

func TestCustomerCallSettingsAndProfiles(t *testing.T) {
	t.Setenv("GVA_SITE_ALERT_PUBLIC_ORIGIN", "https://dev4.example.test")
	t.Setenv("GVA_PREVIEW_BUILD_ID", "")
	f := automaticAPI(t)
	s := f.api.service
	ctx := t.Context()
	actor := dispatchAccount(t, s, "phone-engineer", dispatchAccountOptions{})
	assign := func(id string) error {
		return s.SaveCustomerAssignments(ctx, f.op.ID, CustomerAssignmentsInput{TenantID: id, AdminUserIDs: []uint{actor.ID}, ExpectedAdminUserIDs: []uint{}})
	}
	require.NoError(t, assign(f.tenant.ID))
	const phone = "13800001234"
	require.NoError(t, s.DB.Model(&identity.SysUser{}).Where("id = ?", actor.ID).Update("phone", phone).Error)
	p := onCallPolicy{Enabled: true, TenantID: f.tenant.ID, AfterHours: afterPolicy(), Gateway: &customerGateway{Endpoint: call123HTTP, EntID: "corp", CallerID: "caller"}, GatewayPassword: "dummy-one"}
	p.AfterHours.Contacts[0] = onCallContact{EngineerID: actor.ID}
	require.NoError(t, s.saveOnCall(ctx, f.op.ID, p))
	out, err := s.onCallSettings(ctx)
	require.NoError(t, err)
	require.Len(t, out.Policies, 1)
	var found bool
	for _, e := range out.Engineers {
		if e.AdminUserID == actor.ID {
			found = true
			require.Equal(t, phone, e.Phone)
		}
	}
	require.True(t, found)
	data, err := json.Marshal(out)
	require.NoError(t, err)
	require.NotContains(t, string(data), "dummy-one")
	require.NotContains(t, string(data), "gatewayPassword")
	require.NotEmpty(t, out.Policies[0].SealedPass)
	require.NotContains(t, string(data), out.Policies[0].SealedPass)
	require.Equal(t, phone, out.Policies[0].AfterHours.Contacts[0].Phone)
	require.Equal(t, "phone-engineer", out.Policies[0].AfterHours.Contacts[0].Name)
	p = out.Policies[0]
	p.AfterHours.Contacts[0].Phone = "13800009876"
	require.NoError(t, s.saveOnCall(ctx, f.op.ID, p))
	p, err = findPolicy(s.DB, p.TenantID)
	require.NoError(t, err)
	require.Equal(t, "13800009876", p.AfterHours.Contacts[0].Phone)
	var u identity.SysUser
	require.NoError(t, s.DB.First(&u, actor.ID).Error)
	require.Equal(t, phone, u.Phone)
	g, err := s.gatewayFor(p)
	require.NoError(t, err)
	require.Equal(t, "dummy-one", g.PassID)
	other, err := s.SaveTenant(ctx, f.op.ID, Tenant{Name: "Other"})
	require.NoError(t, err)
	q := p
	q.TenantID = other.ID
	q.Version = 0
	_, err = s.gatewayFor(q)
	require.Error(t, err)
	require.ErrorIs(t, s.saveOnCall(ctx, f.op.ID, q), ErrInvalid)
	require.NoError(t, assign(other.ID))
	q.GatewayPassword = "dummy-two"
	require.NoError(t, s.saveOnCall(ctx, f.op.ID, q))
	q, err = findPolicy(s.DB, q.TenantID)
	require.NoError(t, err)
	g, err = s.gatewayFor(q)
	require.NoError(t, err)
	require.Equal(t, "dummy-two", g.PassID)
	p.Gateway.Endpoint = "http://localhost/"
	require.ErrorIs(t, s.saveOnCall(ctx, f.op.ID, p), ErrInvalid)
	p.Gateway.Endpoint = call123HTTP
	p.AfterHours.Contacts[1].EngineerID = actor.ID
	p.AfterHours.Contacts[1].Level = 1
	require.ErrorIs(t, s.saveOnCall(ctx, f.op.ID, p), ErrInvalid)
	p.AfterHours.Contacts[1].Level = 2
	p.AfterHours.Contacts[1].Phone = p.AfterHours.Contacts[0].Phone
	require.NoError(t, s.saveOnCall(ctx, f.op.ID, p))
	t.Setenv("GVA_PREVIEW_BUILD_ID", "preview")
	g, err = s.gatewayFor(q)
	require.NoError(t, err)
	require.NotNil(t, g.client)
	require.Equal(t, call123, g.provider())
	require.Equal(t, "dummy-two", g.PassID)
	manual, err := s.testGateway(testDialInput{Gateway: q.Gateway}, q)
	require.NoError(t, err)
	require.NotNil(t, manual.client)
	require.Equal(t, g.PassID, manual.PassID)
	changed := *q.Gateway
	changed.EntID = "changed"
	_, err = s.testGateway(testDialInput{Gateway: &changed}, q)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestAlertMenuMigration(t *testing.T) {
	prev := global.GVA_DB
	t.Cleanup(func() { global.GVA_DB = prev })
	s := openService(t)
	global.GVA_DB = s.DB
	require.NoError(t, s.DB.AutoMigrate(&identity.SysBaseMenu{}, &identity.SysAuthorityMenu{}, &identity.SysApi{}))
	old := identity.SysBaseMenu{Name: alertMenuName, Path: "alerts", Meta: identity.Meta{Title: "报警消息"}}
	require.NoError(t, s.DB.Create(&old).Error)
	require.NoError(t, s.DB.Create(&identity.SysAuthorityMenu{MenuId: strconv.Itoa(int(old.ID)), AuthorityId: "7003"}).Error)
	for range 2 {
		_, err := registerAccess(s.DB, operatorPolicy{byRole: true}, map[uint]bool{9528: true})
		require.NoError(t, err)
	}
	var parent identity.SysBaseMenu
	require.NoError(t, s.DB.First(&parent, "name = ?", alertRootName).Error)
	require.Equal(t, "报警通知", parent.Title)
	var children []identity.SysBaseMenu
	require.NoError(t, s.DB.Where("parent_id = ?", parent.ID).Order("sort").Find(&children).Error)
	require.Len(t, children, 2)
	require.Equal(t, old.ID, children[0].ID)
	require.Equal(t, "报警历史", children[0].Title)
	require.Equal(t, "报警策略", children[1].Title)
	var menuIDs []string
	require.NoError(t, s.DB.Model(&identity.SysAuthorityMenu{}).Where("sys_authority_authority_id = ?", "7003").
		Pluck("sys_base_menu_id", &menuIDs).Error)
	require.ElementsMatch(t, []string{strconv.Itoa(int(old.ID)), strconv.Itoa(int(parent.ID))}, menuIDs)
}

func TestCustomerPolicyListStartsEmptyAndNeverInheritsCall123(t *testing.T) {
	s := openService(t)
	ctx := t.Context()
	s.onCall = &callGateway{Provider: call123, Endpoint: call123HTTP, EntID: "shared", PassID: "shared"}
	a, err := s.SaveTenant(ctx, 1, Tenant{Name: "A"})
	require.NoError(t, err)
	b, err := s.SaveTenant(ctx, 1, Tenant{Name: "B"})
	require.NoError(t, err)
	list := func() []onCallPolicy {
		out, err := s.onCallSettings(ctx)
		require.NoError(t, err)
		require.Len(t, out.Tenants, 2)
		return out.Policies
	}
	require.Empty(t, list())
	p := onCallPolicy{TenantID: a.ID, AfterHours: afterPolicy()}
	p.AfterHours.Contacts = make([]onCallContact, 3)
	require.NoError(t, s.saveOnCall(ctx, 1, p))
	require.ErrorIs(t, s.saveOnCall(ctx, 1, p), ErrConflict)
	require.Len(t, list(), 1)
	saved := list()[0]
	require.False(t, saved.Enabled)
	require.Nil(t, saved.Gateway)
	saved.AfterHours = afterPolicy()
	saved.Enabled = true
	require.ErrorIs(t, s.saveOnCall(ctx, 1, saved), ErrInvalid)
	_, err = s.gatewayFor(saved)
	require.ErrorIs(t, err, ErrUnavailable)
	p.TenantID = b.ID
	require.NoError(t, s.saveOnCall(ctx, 1, p))
	require.Len(t, list(), 2)
	require.NoError(t, s.deletePolicy(ctx, 1, policyRef{a.ID, saved.Version}))
	remaining := list()
	require.Len(t, remaining, 1)
	require.Equal(t, b.ID, remaining[0].TenantID)
	require.NoError(t, s.deletePolicy(ctx, 1, policyRef{b.ID, remaining[0].Version}))
	require.Empty(t, list())
}

func TestCustomerGatewayPrefillIsIndependent(t *testing.T) {
	t.Setenv("GVA_SITE_ALERT_PUBLIC_ORIGIN", "https://dev4.example.test")
	t.Setenv("GVA_PREVIEW_BUILD_ID", "preview")
	f := automaticAPI(t)
	s := f.api.service
	ctx := t.Context()
	runtime, err := (&system.IdentityService{}).Runtime()
	require.NoError(t, err)
	template, err := runtime.SealSiteGateway("oncall:customer-template:v1", map[string]string{"endpoint": "http://usk-k5.call123.net:9103/callmanager/call!internal", "entid": "test-account", "passid": "private-template", "callid": "caller", "csid": "voice", "ttscontent": "warn", "v": "002"})
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "template.sealed")
	require.NoError(t, os.WriteFile(path, []byte(template), 0600))
	// A customer created before the template was deployed must also see
	// editable defaults. Merely opening the editor cannot arm the policy.
	old, err := s.SaveTenant(ctx, f.op.ID, Tenant{Name: "Existing blank"})
	require.NoError(t, err)
	t.Setenv("GVA_ONCALL_TEMPLATE", "")
	require.NoError(t, s.saveOnCall(ctx, f.op.ID, onCallPolicy{TenantID: old.ID, AfterHours: afterPolicy()}))
	t.Setenv("GVA_ONCALL_TEMPLATE", path)
	editor, err := s.onCallSettings(ctx)
	require.NoError(t, err)
	require.Len(t, editor.Policies, 1)
	draft := editor.Policies[0]
	require.NotNil(t, draft.Gateway)
	require.Equal(t, call123HTTP, draft.Gateway.Endpoint)
	require.Empty(t, draft.GatewayPassword)
	blank, err := findPolicy(s.DB, old.ID)
	require.NoError(t, err)
	require.Nil(t, blank.Gateway)
	require.False(t, s.gatewayAvailable(blank))
	dial, err := s.testGateway(testDialInput{Gateway: draft.Gateway}, blank)
	require.NoError(t, err)
	require.Equal(t, "private-template", dial.PassID)
	draft.Gateway.EntID = "different-account"
	require.ErrorIs(t, s.saveOnCall(ctx, f.op.ID, draft), ErrInvalid)
	draft.Gateway.EntID = "test-account"
	require.NoError(t, s.saveOnCall(ctx, f.op.ID, draft))
	create := func(tenant string) onCallPolicy {
		p := onCallPolicy{TenantID: tenant, AfterHours: afterPolicy()}
		require.NoError(t, s.saveOnCall(ctx, f.op.ID, p))
		saved, err := findPolicy(s.DB, tenant)
		require.NoError(t, err)
		require.False(t, saved.Enabled)
		require.NotNil(t, saved.Gateway)
		require.Equal(t, "test-account", saved.Gateway.EntID)
		require.Equal(t, "caller", saved.Gateway.CallerID)
		require.Equal(t, "warn", saved.Gateway.TTSContent)
		require.NotEmpty(t, saved.SealedPass)
		return saved
	}
	first := create(f.tenant.ID)
	secondTenant, err := s.SaveTenant(ctx, f.op.ID, Tenant{Name: "Other"})
	require.NoError(t, err)
	second := create(secondTenant.ID)
	require.NotEqual(t, first.SealedPass, second.SealedPass)
	require.NoError(t, os.Remove(path))
	custom := *first.Gateway
	custom.CallerID = "test-caller"
	custom.TTSContent = "updated"
	g, err := s.testGateway(testDialInput{Gateway: &custom}, first)
	require.NoError(t, err)
	require.Equal(t, "private-template", g.PassID)
	require.Equal(t, "updated", g.TTSContent)
	first.Gateway = &custom
	first.GatewayPassword = "customer-password"
	require.NoError(t, s.saveOnCall(ctx, f.op.ID, first))
	out, err := s.onCallSettings(ctx)
	require.NoError(t, err)
	data, err := json.Marshal(out)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private-template")
	require.NotContains(t, string(data), "customer-password")
	for _, stored := range out.Policies {
		g, err = s.testGateway(testDialInput{Gateway: stored.Gateway}, stored)
		require.NoError(t, err)
		if stored.TenantID == first.TenantID {
			require.Equal(t, "customer-password", g.PassID)
		} else {
			require.Equal(t, "private-template", g.PassID)
			require.Equal(t, "https://dev4.example.test/oncall123/callback/companyPhone!notice.act", g.CallbackURL)
		}
	}
}

func TestMigratePreviewPolicies(t *testing.T) {
	t.Setenv("GVA_PREVIEW_BUILD_ID", "dev4")
	for _, tc := range []struct {
		name            string
		enabled, broken bool
	}{
		{"enabled", true, false}, {"disabled", false, false}, {"wrong-key", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, row := afterService(t)
			s.onCall = nil // no instance gateway is required
			p, err := findPolicy(s.DB, row.TenantID)
			require.NoError(t, err)
			p.Mode, p.Enabled = callPreview, tc.enabled
			runtime, err := (&system.IdentityService{}).Runtime()
			require.NoError(t, err)
			p.SealedPass, err = runtime.SealSiteGateway(p.credentialScope(), "legacy-password")
			require.NoError(t, err)
			if tc.broken {
				p.SealedPass = "not-sealed"
			}
			require.NoError(t, s.DB.Save(&p).Error)
			require.NoError(t, s.DB.Model(&row).Update("call_mode", callPreview).Error)
			err = s.migrateCallPolicies()
			if tc.broken {
				require.ErrorIs(t, err, ErrUnavailable)
				original, err := findPolicy(s.DB, p.TenantID)
				require.NoError(t, err)
				require.Equal(t, p.SealedPass, original.SealedPass)
				require.Equal(t, callPreview, original.Mode)
				require.False(t, s.gatewayAvailable(original))
				return
			}
			require.NoError(t, err)
			require.NoError(t, s.migrateCallPolicies())
			settings, err := s.onCallSettings(t.Context())
			require.NoError(t, err)
			require.False(t, settings.Preview)
			require.Equal(t, call123, settings.Provider)
			require.Len(t, settings.Policies, 1)
			next := settings.Policies[0]
			require.Equal(t, p.Enabled, next.Enabled)
			require.Equal(t, call123, next.Mode)
			require.Equal(t, p.Version+1, next.Version)
			require.Equal(t, p.AfterHours, next.AfterHours)
			require.NotEqual(t, p.SealedPass, next.SealedPass)
			g, err := s.gatewayFor(next)
			require.NoError(t, err)
			require.Equal(t, "legacy-password", g.PassID)
			require.NotNil(t, g.client)
			old := loadCallAlert(t, s, row.ID)
			require.Equal(t, callPreview, old.CallMode)
			require.Equal(t, "stopped", old.CallStatus)
			require.Nil(t, old.CallDue)
			var fresh alertMessage
			fresh.TenantID, fresh.Severity = p.TenantID, 1
			require.NoError(t, s.planCall(s.DB, &fresh, time.Now()))
			if tc.enabled {
				require.Equal(t, call123, fresh.CallMode)
				require.Equal(t, "delayed", fresh.CallStatus)
			} else {
				require.Nil(t, fresh.CallDue)
			}
		})
	}
}

func TestOnCallImmediateChanges(t *testing.T) {
	s, alarm := afterService(t)
	ctx := t.Context()
	before, err := findPolicy(s.DB, alarm.TenantID)
	require.NoError(t, err)
	start := policyRef{before.TenantID, before.Version}
	dates := map[string]string{"2027-02-05": "work", "2027-01-31": "holiday", "2027-01-17": "work", "2027-01-18": "holiday"}
	ref, err := s.adjustOnCall(ctx, 1, onCallAdjustment{policyRef: start, Exceptions: dates})
	require.NoError(t, err)
	require.Equal(t, start.Version+1, ref.Version)
	p, err := findPolicy(s.DB, alarm.TenantID)
	require.NoError(t, err)
	require.Equal(t, dates, p.AfterHours.Exceptions)
	require.Equal(t, before.SealedPass, p.SealedPass)
	require.Equal(t, before.AfterHours.Contacts, p.AfterHours.Contacts)
	require.True(t, p.Enabled)
	p.AfterHours.Days = []int{1, 2, 3, 4, 5}
	for date, kind := range dates {
		at, err := time.ParseInLocation("2006-01-02 15:04", date+" 10:00", beijing)
		require.NoError(t, err)
		label, rest := p.AfterHours.period(at)
		require.Equal(t, kind == "holiday", rest)
		require.Contains(t, label, map[string]string{"work": "客户调班", "holiday": "客户调休"}[kind])
	}
	active := loadCallAlert(t, s, alarm.ID)
	require.Equal(t, ref.Version, active.CallVersion)
	require.Equal(t, alarm.CallDue, active.CallDue)
	off, on := false, true
	for _, patch := range []onCallAdjustment{
		{policyRef: ref}, {policyRef: ref, Enabled: &off, Exceptions: dates},
		{policyRef: ref, Exceptions: map[string]string{"2027-02-29": "work"}},
		{policyRef: ref, Exceptions: map[string]string{"2027-02-28": "invalid"}},
	} {
		_, err = s.adjustOnCall(ctx, 1, patch)
		require.ErrorIs(t, err, ErrInvalid)
	}
	_, err = s.adjustOnCall(ctx, 1, onCallAdjustment{policyRef: start, Enabled: &off})
	require.ErrorIs(t, err, ErrConflict)
	ref, err = s.adjustOnCall(ctx, 1, onCallAdjustment{policyRef: ref, Enabled: &off})
	require.NoError(t, err)
	stopped := loadCallAlert(t, s, alarm.ID)
	require.Nil(t, stopped.CallDue)
	require.Equal(t, "stopped", stopped.CallStatus)
	p, err = findPolicy(s.DB, alarm.TenantID)
	require.NoError(t, err)
	require.False(t, p.Enabled)
	ref, err = s.adjustOnCall(ctx, 1, onCallAdjustment{policyRef: ref, Exceptions: map[string]string{}})
	require.NoError(t, err)
	_, err = s.adjustOnCall(ctx, 1, onCallAdjustment{policyRef: ref, Enabled: &on})
	require.NoError(t, err)
	p, err = findPolicy(s.DB, alarm.TenantID)
	require.NoError(t, err)
	require.True(t, p.Enabled)
	require.Empty(t, p.AfterHours.Exceptions)
	require.Nil(t, loadCallAlert(t, s, alarm.ID).CallDue)
}

func TestMigrateCall123Endpoint(t *testing.T) {
	s, row := afterService(t)
	p, err := findPolicy(s.DB, row.TenantID)
	require.NoError(t, err)
	p.Gateway.Endpoint = "http://usk-k5.call123.net:9103/callmanager/call!internal"
	runtime, err := (&system.IdentityService{}).Runtime()
	require.NoError(t, err)
	p.SealedPass, err = runtime.SealSiteGateway(p.credentialScope(), "legacy-password")
	require.NoError(t, err)
	require.NoError(t, s.DB.Save(&p).Error)
	require.NoError(t, s.migrateCallPolicies())
	next, err := findPolicy(s.DB, row.TenantID)
	require.NoError(t, err)
	require.Equal(t, "http://usk-k5.call123.net:9103/callmanager/v2/call/internal", next.Gateway.Endpoint)
	require.Equal(t, p.Version, next.Version)
	require.Equal(t, p.AfterHours, next.AfterHours)
	require.Equal(t, p.Enabled, next.Enabled)
	require.NotEqual(t, p.SealedPass, next.SealedPass)
	g, err := s.gatewayFor(next)
	require.NoError(t, err)
	require.Equal(t, "legacy-password", g.PassID)
	require.Equal(t, row.CallDue, loadCallAlert(t, s, row.ID).CallDue)
	require.NoError(t, s.migrateCallPolicies())
	again, err := findPolicy(s.DB, row.TenantID)
	require.NoError(t, err)
	require.Equal(t, next.SealedPass, again.SealedPass)
}
