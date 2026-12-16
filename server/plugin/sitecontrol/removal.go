package sitecontrol

import (
	"context"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type removalRequest struct {
	ID       string `json:"id"`
	TenantID string `json:"tenantId"`
}

// deleteSite godoc
// @Tags SiteControl
// @Summary 删除客户站点并撤销站点授权，保留客户、员工和派工
// @Security ApiKeyAuth
// @Param payload body removalRequest true "客户和站点 ID"
// @Success 200 {object} response.Response
// @Router /site-control/site/delete [post]
func (a API) deleteSite(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input removalRequest
	if err := readVPNRequest(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	a.removalResult(c, a.service.deleteSite(c.Request.Context(), a.vpn, a.enrollmentHub(), actor.ID, input))
}

// deleteEmployee godoc
// @Tags SiteControl
// @Summary 删除客户员工及其授权，核对并清理专属身份
// @Security ApiKeyAuth
// @Param payload body removalRequest true "客户和员工 ID"
// @Success 200 {object} response.Response
// @Router /site-control/employee/delete [post]
func (a API) deleteEmployee(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input removalRequest
	if err := readVPNRequest(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	a.removalResult(c, a.service.deleteEmployee(c.Request.Context(), actor.ID, input))
}

// Revoke first so immutable revisions and audit rows survive removal of the live grants.
func removeAccess(tx *gorm.DB, actor uint, condition string, id string) error {
	if err := revokeGrants(tx, actor, condition, id); err != nil {
		return err
	}
	ids := tx.Model(&Grant{}).Select("id").Where(condition, id)
	for _, row := range []any{&Launch{}, &LaunchReceipt{}} {
		if err := tx.Where("grant_id IN (?)", ids).Delete(row).Error; err != nil {
			return err
		}
	}
	return tx.Where(condition, id).Delete(&Grant{}).Error
}

func (s Service) deleteEmployee(ctx context.Context, actor uint, input removalRequest) error {
	if !idOK(input.ID) || !idOK(input.TenantID) {
		return ErrInvalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lock(tx).First(&tenant, "id = ?", input.TenantID).Error; err != nil {
			return err
		}
		person, err := personByID(lock(tx), input.ID)
		if err != nil {
			return err
		}
		if person.Kind != Employee || person.TenantID != tenant.ID {
			return ErrDenied
		}
		var pending int64
		if err := tx.Model(&EmployeeOpening{}).Where("id = ? AND state <> ?", person.ID, openingReady).Count(&pending).Error; err != nil {
			return err
		}
		if pending > 0 || person.PasswordResetPending {
			return errEmployeeBusy
		}
		if err := tx.Model(&Site{}).Where("tenant_id = ?", tenant.ID).Update("version", gorm.Expr("version + 1")).Error; err != nil {
			return err
		}
		if err := s.queueEmployees(tx, actor, tenant.ID, person.ID); err != nil {
			return err
		}
		if err := removeAccess(tx, actor, "person_id = ?", person.ID); err != nil {
			return err
		}
		if err := tx.Delete(&customerSiteSession{}, "person_id = ?", person.ID).Error; err != nil {
			return err
		}
		for _, row := range []any{&EmployeeOpening{}, &Invitation{}, &Person{}} {
			if err := tx.Where("id = ? AND tenant_id = ?", person.ID, tenant.ID).Delete(row).Error; err != nil {
				return err
			}
		}
		return recordAudit(tx, Audit{ActorID: actor, TenantID: tenant.ID, PersonID: person.ID, Action: "person.delete"})
	})
}

func (s Service) deleteSite(ctx context.Context, cfg *vpnConfig, hub *vpnHub, actor uint, input removalRequest) error {
	if !idOK(input.ID) || !idOK(input.TenantID) {
		return ErrInvalid
	}
	return s.withOfflineVPN(ctx, cfg, hub, input.TenantID, input.ID, func(tx *gorm.DB) error {
		if err := removeAccess(tx, actor, "site_id = ?", input.ID); err != nil {
			return err
		}
		if err := s.removeSiteCredentials(tx, tx.Model(&Site{}).Select("id").Where("id = ?", input.ID), actor); err != nil {
			return err
		}
		people := tx.Model(&Person{}).Select("id").Where("tenant_id = ?", input.TenantID)
		if err := tx.Where("person_id IN (?)", people).Delete(&customerSiteSession{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&Site{}, "id = ? AND tenant_id = ?", input.ID, input.TenantID).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, TenantID: input.TenantID, SiteID: input.ID, Action: "site.delete"})
	})
}

func (s Service) removeSiteCredentials(tx, sites *gorm.DB, actor uint) error {
	if err := s.queueSiteCleanup(tx, actor, sites); err != nil {
		return err
	}
	for _, record := range []any{&MachineIdentity{}, &vpnEnrollment{}, &alertSourceToken{}, &siteOIDC{}, &nativeOIDCClient{}, &siteInstallation{}} {
		if err := tx.Where("site_id IN (?)", sites).Delete(record).Error; err != nil {
			return err
		}
	}
	return nil
}
