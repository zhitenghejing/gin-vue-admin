package system

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"

	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// VerifySubject validates an explicitly selected subject in the platform's
// configured realm before it is used for a business identity.
func (r *identityRuntime) VerifySubject(ctx context.Context, issuer, subject string) error {
	if issuer != r.cfg.Issuer || subject == "" || len(subject) > 191 {
		return ErrIdentityDenied
	}
	_, err := r.directory.User(ctx, subject)
	return err
}

// SubjectActivation returns the directory state separately from the site's
// business approval or readiness. It does not expose provider credentials.
func (r *identityRuntime) SubjectActivation(ctx context.Context, issuer, subject string) (string, error) {
	if issuer != r.cfg.Issuer || subject == "" || len(subject) > 191 {
		return "", ErrIdentityDenied
	}
	remote, err := r.directory.User(ctx, subject)
	if errors.Is(err, ErrIdentityDenied) {
		return "disabled", nil
	}
	if err != nil {
		return "", err
	}
	if slices.Contains(remote.RequiredActions, "UPDATE_PASSWORD") {
		return "pending", nil
	}
	return "active", nil
}

// MobileIdentity checks an administrator-created account without provisioning
// a console user or changing site permissions.
func (r *identityRuntime) MobileIdentity(ctx context.Context, issuer, subject string) (string, error) {
	username, _, err := r.MobileProfile(ctx, issuer, subject)
	return username, err
}

func (r *identityRuntime) MobileProfile(ctx context.Context, issuer, subject string) (username, displayName string, err error) {
	if issuer != r.cfg.Issuer || subject == "" || len(subject) > 191 {
		return "", "", ErrIdentityDenied
	}
	user, err := r.directory.User(ctx, subject)
	if err != nil {
		return "", "", err
	}
	if slices.Contains(user.RequiredActions, "UPDATE_PASSWORD") {
		return "", "", ErrIdentityDenied
	}
	return user.Username, strings.TrimSpace(user.LastName + " " + user.FirstName), nil
}
func (r *identityRuntime) checkConsoleAdmission(ctx context.Context, accountID uint) error {
	var admission model.ConsoleAdmission
	err := r.db.WithContext(ctx).First(&admission, "identity_account_id = ? AND active = ?", accountID, true).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrIdentityDenied
	}
	return err
}

// SetCompanyConsoleAdmission acts on an explicitly bound platform account. Scoped
// console revocation does not disable the account or end its Keycloak sessions.
func (r *identityRuntime) SetCompanyConsoleAdmission(ctx context.Context, userID uint, active bool) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockManagedAdmin(tx, userID); err != nil {
			return err
		}
		var account model.IdentityAccount
		if err := tx.First(&account, "admin_user_id = ? AND issuer = ?", userID, r.cfg.Issuer).Error; err != nil {
			return err
		}
		if active && account.CustomerEmployee {
			return ErrIdentityDenied
		}
		admission := model.ConsoleAdmission{IdentityAccountID: account.ID, Active: active, UpdatedAt: time.Now()}
		if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&admission).Error; err != nil {
			return err
		}
		if active {
			return nil
		}
		return tx.Model(&model.AuthSession{}).Where("identity_account_id = ? AND kind = ? AND revoked_at IS NULL", account.ID, identityAdmin).
			Update("revoked_at", admission.UpdatedAt).Error
	})
}

// InviteCustomer creates a realm identity without creating a platform
// administrator. A previous attempt may be recovered only when its controlled
// business reference matches the identifier stored on that remote user.
func (r *identityRuntime) InviteCustomer(ctx context.Context, businessID, username, email, first, last string) (string, string, error) {
	directory, ok := r.directory.(*keycloakDirectory)
	if !ok {
		return "", "", ErrIdentityUnavailable
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || username == "" || businessID == "" ||
		len(username) > 120 || len(businessID) > 80 || strings.TrimSpace(first) == "" || strings.TrimSpace(last) == "" {
		return "", "", errors.New("开户需要有效的用户名、姓名与邮箱")
	}
	query := url.Values{"username": {username}, "exact": {"true"}, "max": {"2"}, "briefRepresentation": {"false"}}
	var found []directoryUser
	if _, _, err = directory.request(ctx, http.MethodGet, "/users?"+query.Encode(), nil, &found); err != nil {
		return "", "", err
	}
	var account directoryUser
	switch len(found) {
	case 0:
		account, err = directory.Create(ctx, directoryUser{
			Username: username, FirstName: first, LastName: last, Email: email, Enabled: true,
			RequiredActions: []string{"UPDATE_PASSWORD"}, Attributes: map[string][]string{customerBusinessIDAttribute: {businessID}},
		})
		if err != nil {
			return "", "", err
		}
	case 1:
		account = found[0]
		if !customerOwnsDirectoryUser(account, businessID) || !account.Enabled || account.Email != email {
			return "", "", errors.New("身份账号已存在，请核验后显式绑定")
		}
	default:
		return "", "", errors.New("身份账号存在冲突")
	}
	if err := requireNotCompanyIdentity(r.db.WithContext(ctx), r.cfg.Issuer, account.ID); err != nil {
		return "", "", err
	}
	_, _, err = directory.request(ctx, http.MethodPut, "/users/"+url.PathEscape(account.ID)+"/execute-actions-email",
		[]string{"UPDATE_PASSWORD"}, nil)
	return r.cfg.Issuer, account.ID, err
}
