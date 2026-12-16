package sitecontrol

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGrantRequiresExplicitSiteChannel(t *testing.T) {
	ctx := context.Background()
	for _, target := range []string{"person", "customer"} {
		t.Run(target, func(t *testing.T) {
			s := openService(t)
			s.Issuer = testIssuer
			input, directory, site := newEmployeeOpening(t, s)
			_, err := s.OpenEmployee(ctx, 1, input, directory)
			require.NoError(t, err)
			settings := SiteInput{ID: site.ID, TenantID: site.TenantID, Name: site.Name, Consent: site.Consent,
				RemoteOrigin: site.RemoteOrigin, AgentFingerprint: site.AgentFingerprint, GatewayFingerprint: site.GatewayFingerprint}
			_, err = s.SaveSite(ctx, 1, settings)
			require.NoError(t, err)
			ackReady(t, s, site.ID, []int64{1})
			start := time.Now()
			save := func(channel string) error {
				if target == "customer" {
					_, err := s.SaveCustomerGrants(ctx, 1, CustomerGrantInput{TenantID: site.TenantID, SiteID: site.ID,
						Channel: channel, StartsAt: start, EndsAt: start.Add(time.Hour)})
					return err
				}
				_, err := s.SaveGrant(ctx, 1, GrantInput{PersonID: input.ID, SiteID: site.ID,
					Channel: channel, StartsAt: start, EndsAt: start.Add(time.Hour)})
				return err
			}
			for channel, name := range map[string]string{Mobile: "小程序", Notify: "公众号"} {
				err := save(channel)
				require.ErrorIs(t, err, ErrDenied)
				require.Contains(t, errBrief(err), "未启用"+name)
				require.Contains(t, errBrief(err), "微信配置")
			}
			var count int64
			require.NoError(t, s.DB.Model(&Grant{}).Count(&count).Error)
			require.Zero(t, count)
			settings.MobileEnabled = true
			_, err = s.SaveSite(ctx, 1, settings)
			require.NoError(t, err)
			require.NoError(t, save(Mobile))
			var grant Grant
			require.NoError(t, s.DB.First(&grant, "person_id = ? AND site_id = ? AND channel = ?", input.ID, site.ID, Mobile).Error)
			require.Equal(t, []int64{1}, grant.GroupIDs)
			require.ErrorIs(t, save(Notify), ErrDenied)
		})
	}
}
