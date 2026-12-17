package sitewechat

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestInternalUserWechatBindings(t *testing.T) {
	ctx := context.Background()
	r, _ := testRegistry(t)
	db := r.DB
	require.NoError(t, db.AutoMigrate(&model.IdentityAccount{}, &sitecontrol.Audit{}))
	user := model.SysUser{UUID: uuid.New(), Username: "platform", Enable: 1}
	other := model.SysUser{UUID: uuid.New(), Username: "same-name", Enable: 1}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&other).Error)
	e := endpoint{registry: r, config: configuration{Issuer: "https://sso.example/realms/pilot", Origin: "https://console.example", MiniAppID: "mini", LocalUserID: user.UUID}}
	account := model.IdentityAccount{Issuer: e.config.Issuer, Subject: "internal-sso", AdminUserID: user.ID}
	require.NoError(t, db.Create(&account).Error)
	require.NoError(t, db.Create(&model.IdentityAccount{Issuer: e.config.Issuer, Subject: "keycloak-subject", AdminUserID: other.ID, CustomerEmployee: true}).Error)
	sso := miniIdentityBinding{AppID: "mini", Issuer: e.config.Issuer, Subject: account.Subject, OpenID: "secret-platform"}
	local := miniIdentityBinding{AppID: "mini", Issuer: e.localIssuer(), Subject: user.UUID.String(), OpenID: "secret-local"}
	require.NoError(t, db.Create(&sso).Error)
	single, err := e.userBindings(ctx, []uint{user.ID})
	require.NoError(t, err)
	require.Len(t, single, 1)
	require.Equal(t, "sso", single[0].Method)
	require.NoError(t, db.Create(&local).Error)
	require.NoError(t, db.Create(&miniIdentityBinding{AppID: "mini", Issuer: e.config.Issuer, Subject: "keycloak-subject", OpenID: "secret-employee"}).Error)
	require.NoError(t, db.Create(&miniIdentityBinding{AppID: "other", Issuer: e.config.Issuer, Subject: account.Subject, OpenID: "secret-other"}).Error)
	for _, session := range []miniSession{
		{Digest: "wx", AppID: sso.AppID, Issuer: sso.Issuer, Subject: sso.Subject, OpenID: sso.OpenID},
		{Digest: "pwd", AppID: sso.AppID, Issuer: sso.Issuer, Subject: sso.Subject, SSO: true},
		{Digest: "local", AppID: local.AppID, Issuer: local.Issuer, Subject: local.Subject, OpenID: local.OpenID},
	} {
		require.NoError(t, db.Create(&session).Error)
	}
	rows, err := e.userBindings(ctx, []uint{other.ID})
	require.NoError(t, err)
	require.Empty(t, rows)
	rows, err = e.userBindings(ctx, []uint{user.ID, other.ID})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	data, err := json.Marshal(rows)
	require.NoError(t, err)
	require.NotContains(t, string(data), "secret-")
	require.NotContains(t, string(data), account.Subject)
	links := map[string]userBinding{}
	for _, row := range rows {
		require.Equal(t, user.ID, row.UserID)
		links[row.Method] = row
	}
	bad := links["sso"]
	bad.UserID = other.ID
	require.ErrorIs(t, e.unlinkUser(ctx, 9, 888, bad), ErrBinding)
	bad = links["sso"]
	bad.Method = "local"
	require.ErrorIs(t, e.unlinkUser(ctx, 9, 888, bad), ErrBinding)
	require.NoError(t, e.unlinkUser(ctx, 9, 888, links["sso"]))
	var sessions []miniSession
	require.NoError(t, db.Order("digest").Find(&sessions).Error)
	require.Len(t, sessions, 2)
	require.Equal(t, "local", sessions[0].Digest)
	require.Equal(t, "pwd", sessions[1].Digest)
	require.NoError(t, db.First(&account).Error)
	rows, err = e.userBindings(ctx, []uint{user.ID})
	require.NoError(t, err)
	require.Equal(t, []userBinding{links["local"]}, rows)
	require.NoError(t, e.unlinkUser(ctx, 9, 888, links["local"]))
	sso.CreatedAt = sso.CreatedAt.Add(time.Second)
	require.NoError(t, db.Create(&sso).Error)
	require.ErrorIs(t, e.unlinkUser(ctx, 9, 888, links["sso"]), ErrBinding)
	var count int64
	require.NoError(t, db.Model(&miniIdentityBinding{}).Count(&count).Error)
	require.EqualValues(t, 3, count)
	require.NoError(t, db.Model(&sitecontrol.Audit{}).Where("actor_id = ? AND action = ?", 9, "wechat.unlink.user").Count(&count).Error)
	require.EqualValues(t, 2, count)
}
