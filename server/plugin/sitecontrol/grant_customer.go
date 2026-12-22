package sitecontrol

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type CustomerGrantInput struct {
	SelectedGroupIDs    []int64   `json:"selectedGroupIds,omitempty" swaggerignore:"true"` // Reject individual scope on the batch route.
	ExpectedSiteVersion uint64    `json:"expectedSiteVersion"`
	ExpectedGroups      []int64   `json:"expectedGroups"`
	ExpectedPeople      []string  `json:"expectedPeople"`
	WebScope            string    `json:"webScope"`
	TenantID            string    `json:"tenantId"`
	SiteID              string    `json:"siteId"`
	Channel             string    `json:"channel"`
	StartsAt            time.Time `json:"startsAt"`
	EndsAt              time.Time `json:"endsAt"`
}

type customerGrantResult struct {
	Saved   int `json:"saved"`
	Skipped int `json:"skipped"`
}

func (s Service) SaveCustomerGrants(ctx context.Context, actor uint, input CustomerGrantInput) (customerGrantResult, error) {
	if input.SelectedGroupIDs != nil {
		return customerGrantResult{}, fmt.Errorf("%w，批量授权须按完整清单确认，逐人选组请用单人授权", ErrInvalid)
	}
	now := time.Now()
	if !idOK(input.TenantID) || !idOK(input.SiteID) || input.StartsAt.IsZero() ||
		!input.StartsAt.Before(input.EndsAt) || !now.Before(input.EndsAt) ||
		input.Channel != Web && input.Channel != Mobile && input.Channel != Notify {
		return customerGrantResult{}, ErrInvalid
	}
	var result customerGrantResult
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := lock(tx).Where("tenant_id = ? AND kind = ? AND active = ? AND password_reset_pending = ?", input.TenantID, Employee, true, false)
		if input.Channel != Mobile {
			query = query.Where("issuer = ?", s.Issuer)
		}
		var employees []Person
		if err := query.Order("id").Find(&employees).Error; err != nil {
			return err
		}
		site, err := siteByID(lock(tx), input.SiteID)
		if err != nil || site.TenantID != input.TenantID || len(employees) == 0 {
			return ErrDenied
		}
		if input.ExpectedSiteVersion != 0 && site.Version != input.ExpectedSiteVersion {
			return ErrConflict
		}
		if input.Channel == Web {
			if err := validateEmployeeWeb(site, input.WebScope, input.ExpectedSiteVersion, input.ExpectedGroups); err != nil {
				return err
			}
		} else if input.WebScope != "" {
			return ErrInvalid
		}
		var added []string
		for _, employee := range employees {
			if err := scopeAllowed(tx, site, employee, input.Channel == Web); err != nil {
				if !errors.Is(err, ErrDenied) {
					return err
				}
				result.Skipped++
				continue
			}
			grantInput := GrantInput{SiteID: site.ID, PersonID: employee.ID, Channel: input.Channel, StartsAt: input.StartsAt, EndsAt: input.EndsAt}
			var prior Grant
			err := tx.First(&prior, "site_id = ? AND person_id = ? AND channel = ?", site.ID, employee.ID, input.Channel).Error
			if err == nil {
				// Batch addition never restores a revoked grant or changes an existing scope.
				result.Skipped++
				continue
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if input.ExpectedSiteVersion != 0 {
				grantInput.ExpectedSiteVersion = site.Version
				grantInput.ExpectedGroups = input.ExpectedGroups
				grantInput.WebScope = input.WebScope
				if input.Channel == Web {
					grantInput.SelectedGroupIDs = input.ExpectedGroups
				}
			}
			if _, err := saveGrantVersion(tx, actor, grantInput, employee, site); err != nil {
				return err
			}
			site.Version++
			result.Saved++
			added = append(added, employee.ID)
		}
		if input.ExpectedSiteVersion != 0 {
			slices.Sort(input.ExpectedPeople)
			slices.Sort(added)
			if !slices.Equal(added, input.ExpectedPeople) {
				return ErrConflict
			}
		}
		return nil
	})
	return result, err
}

// saveCustomerGrants godoc
// @Tags SiteControl
// @Summary 批量新增客户员工授权，跳过已有记录
// @Security ApiKeyAuth
// @Param data body CustomerGrantInput true "预览确认后的名单和范围"
// @Success 200 {object} response.Response{data=customerGrantResult}
// @Router /site-control/grant/customer [post]
func (a API) saveCustomerGrants(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input CustomerGrantInput
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	if input.ExpectedSiteVersion == 0 || len(input.ExpectedPeople) == 0 {
		writeResult(c, nil, ErrConflict)
		return
	}
	result, err := a.service.SaveCustomerGrants(c.Request.Context(), actor.ID, input)
	writeResult(c, result, err)
}
