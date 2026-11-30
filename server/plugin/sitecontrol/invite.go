package sitecontrol

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type InviteInput struct {
	ID            string `json:"id" gorm:"size:36;primaryKey"`
	TenantID      string `json:"tenantId" gorm:"size:36;not null;index"`
	Username      string `json:"username" gorm:"size:160;not null"`
	Email         string `json:"email" gorm:"size:254;not null"`
	FirstName     string `json:"firstName" gorm:"size:120;not null"`
	LastName      string `json:"lastName" gorm:"size:120;not null"`
	LocalUsername string `json:"localUsername" gorm:"size:160"`
}

type Invitation struct {
	InviteInput
	State string `json:"state" gorm:"size:24;not null"`
}

func (Invitation) TableName() string { return "site_control_invitations" }

type IdentityInvite func(ctx context.Context, businessID, username, email, first, last string) (issuer, subject string, err error)

func (s Service) Invite(ctx context.Context, actor uint, input InviteInput, provider IdentityInvite) (Invitation, error) {
	if !idOK(input.ID) || !idOK(input.TenantID) || !textField(&input.Username, 160) ||
		!textField(&input.Email, 254) || !textField(&input.FirstName, 120) ||
		!textField(&input.LastName, 120) || utf8.RuneCountInString(input.LocalUsername) > 160 {
		return Invitation{}, ErrInvalid
	}
	address, err := mail.ParseAddress(input.Email)
	if err != nil || address.Address != input.Email || address.Name != "" {
		return Invitation{}, ErrInvalid
	}
	input.LocalUsername = strings.TrimSpace(input.LocalUsername)
	invite := Invitation{InviteInput: input, State: "pending"}
	db := s.DB.WithContext(ctx)
	err = db.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lock(tx).First(&tenant, "id = ?", input.TenantID).Error; err != nil {
			return err
		}
		if err := uniqueLegacyName(tx, input.TenantID, input.ID, input.LocalUsername); err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&invite).Error; err != nil {
			return err
		}
		if err := tx.First(&invite, "id = ?", input.ID).Error; err != nil {
			return err
		}
		if invite.InviteInput != input {
			return ErrConflict
		}
		return nil
	})
	if err != nil || invite.State == "invited" {
		return invite, err
	}
	issuer, subject, providerErr := provider(ctx, input.ID, input.Username, input.Email, input.FirstName, input.LastName)
	if providerErr != nil {
		query := db.Model(&Invitation{}).Where("id = ? AND state <> ?", invite.ID, "invited")
		if err := query.Update("state", "delivery-failed").Error; err != nil {
			return Invitation{}, err
		}
		if err := db.First(&invite, "id = ?", input.ID).Error; err != nil {
			return Invitation{}, err
		}
		return invite, nil
	}
	issuerURL, err := canonicalHTTPS(issuer)
	if err != nil || len(issuerURL.String()) > 255 || !textField(&subject, 191) {
		return invite, ErrUnavailable
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lock(tx).First(&tenant, "id = ?", input.TenantID).Error; err != nil {
			return err
		}
		if err := lock(tx).First(&invite, "id = ?", input.ID).Error; err != nil {
			return err
		}
		if invite.State == "invited" {
			return nil
		}
		var person Person
		existing := tx.First(&person, "issuer = ? AND subject = ?", issuer, subject).Error
		switch {
		case errors.Is(existing, gorm.ErrRecordNotFound):
			if err := uniqueLegacyName(tx, input.TenantID, input.ID, input.LocalUsername); err != nil {
				return err
			}
			person = Person{ID: input.ID, Name: input.FirstName + " " + input.LastName,
				Kind: Employee, TenantID: input.TenantID, Issuer: issuer, Subject: subject,
				LocalUsername: input.LocalUsername, Active: true}
			if err := tx.Create(&person).Error; err != nil {
				return err
			}
		case existing != nil:
			return existing
		case person.ID != input.ID || person.TenantID != input.TenantID:
			return ErrConflict
		}
		if err := tx.Model(&Site{}).Where("tenant_id = ?", input.TenantID).
			Update("version", gorm.Expr("version + 1")).Error; err != nil {
			return err
		}
		invite.State = "invited"
		if err := tx.Model(&invite).Update("state", invite.State).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "person.invite", PersonID: input.ID})
	})
	return invite, err
}
