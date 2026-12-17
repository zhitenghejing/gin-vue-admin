package sitewechat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestEmployeeWechatBindings(t *testing.T) {
	ctx := context.Background()
	r, id := testRegistry(t)
	require.NoError(t, r.DB.AutoMigrate(&sitecontrol.Audit{}, &sitecontrol.Grant{}))
	var person sitecontrol.Person
	require.NoError(t, r.DB.First(&person, "id = ?", id).Error)
	person.TenantID = uuid.NewString()
	require.NoError(t, r.DB.Save(&person).Error)
	e := endpoint{registry: r, config: configuration{Issuer: person.Issuer, MiniAppID: "mini"}}
	mini := miniIdentityBinding{AppID: "mini", OpenID: "secret-wechat-123456", Issuer: person.Issuer, Subject: person.Subject}
	require.NoError(t, r.DB.Create(&mini).Error)
	require.NoError(t, r.DB.Create(&miniIdentityBinding{AppID: "other", OpenID: mini.OpenID, Issuer: person.Issuer, Subject: person.Subject}).Error)
	require.NoError(t, r.DB.Create(&miniIdentityBinding{AppID: "mini", OpenID: "unrelated-openid", Issuer: person.Issuer, Subject: "platform"}).Error)
	official := binding{Channel: sitecontrol.Notify, AppID: "official", OpenID: "secret-public-123456", PersonID: id}
	require.NoError(t, r.DB.Create(&official).Error)
	grant := sitecontrol.Grant{ID: uuid.NewString(), PersonID: id, TenantID: person.TenantID, SiteID: uuid.NewString(), Channel: sitecontrol.Mobile, Active: true}
	require.NoError(t, r.DB.Create(&grant).Error)
	for _, session := range []miniSession{
		{Digest: "wx", AppID: mini.AppID, Issuer: mini.Issuer, Subject: mini.Subject, OpenID: mini.OpenID},
		{Digest: "password", AppID: mini.AppID, Issuer: mini.Issuer, Subject: mini.Subject, SSO: true},
		{Digest: "other", AppID: "other", Issuer: mini.Issuer, Subject: mini.Subject, OpenID: mini.OpenID},
	} {
		require.NoError(t, r.DB.Create(&session).Error)
	}
	rows, err := e.employeeBindings(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	data, err := json.Marshal(rows)
	require.NoError(t, err)
	require.NotContains(t, string(data), "secret-")
	require.NotContains(t, string(data), mini.Subject)
	require.Equal(t, id, rows[0].PersonID)
	mobile := bindingUnlinkInput{PersonID: id, TenantID: person.TenantID, Version: rows[0].Version}
	wrong := mobile
	wrong.TenantID = uuid.NewString()
	require.ErrorIs(t, e.unlinkEmployee(ctx, 9, wrong), ErrBinding)
	wrong = mobile
	wrong.Version = "old"
	require.ErrorIs(t, e.unlinkEmployee(ctx, 9, wrong), ErrBinding)
	require.NoError(t, e.unlinkEmployee(ctx, 9, mobile))
	var sessions []miniSession
	require.NoError(t, r.DB.Order("digest").Find(&sessions).Error)
	require.Len(t, sessions, 2)
	require.Equal(t, "other", sessions[0].Digest)
	require.Equal(t, "password", sessions[1].Digest)
	require.NoError(t, r.DB.First(&official).Error)
	require.NoError(t, r.DB.First(&grant, "id = ? AND active = ?", grant.ID, true).Error)
	rows, err = e.employeeBindings(ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
	mini.CreatedAt = mini.CreatedAt.Add(time.Second)
	require.NoError(t, r.DB.Create(&mini).Error)
	require.ErrorIs(t, e.unlinkEmployee(ctx, 9, mobile), ErrBinding)
	require.NoError(t, r.DB.First(&mini).Error)
	var count int64
	require.NoError(t, r.DB.Model(&miniIdentityBinding{}).Where("app_id = ?", "other").Count(&count).Error)
	require.EqualValues(t, 1, count)
	require.NoError(t, r.DB.Model(&sitecontrol.Audit{}).Where("actor_id = ? AND tenant_id = ? AND person_id = ?", 9, person.TenantID, id).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestWechatAdminRequiresOperator(t *testing.T) {
	t.Setenv("GVA_SITE_CONTROL_ENABLED", "false")
	t.Setenv("GVA_SITE_WECHAT_CONFIG", "")
	for _, handler := range []gin.HandlerFunc{endpoint{}.listEmployeeBindings, endpoint{}.unlinkBinding, endpoint{}.listUserBindings, endpoint{}.unlinkUserBinding} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}"))
		handler(c)
		require.Contains(t, rec.Body.String(), "仅授权管理员")
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	}
}
