package sitecontrol

import (
	"context"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type CustomerGrantInput struct {
	TenantID string    `json:"tenantId"`
	SiteID   string    `json:"siteId"`
	Channel  string    `json:"channel"`
	StartsAt time.Time `json:"startsAt"`
	EndsAt   time.Time `json:"endsAt"`
}

type customerGrantResult struct {
	Saved   int `json:"saved"`
	Skipped int `json:"skipped"`
}

func (s Service) SaveCustomerGrants(ctx context.Context, actor uint, input CustomerGrantInput) (customerGrantResult, error) {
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
				if prior.Active && now.Before(prior.EndsAt) {
					result.Skipped++
					continue
				}
				grantInput.GrantID, grantInput.ExpectedVersion, grantInput.UpdateScope = prior.ID, prior.Version, prior.WebScope != SiteLocalWebScope
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if _, err := saveGrantVersion(tx, actor, grantInput, employee, site); err != nil {
				return err
			}
			site.Version++
			result.Saved++
		}
		return nil
	})
	return result, err
}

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
	result, err := a.service.SaveCustomerGrants(c.Request.Context(), actor.ID, input)
	writeResult(c, result, err)
}
