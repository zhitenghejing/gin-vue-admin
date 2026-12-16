package system

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const customerBusinessIDAttribute = "gva_business_user_id"

var (
	ErrCustomerIdentityConflict = errors.New("该身份账号与当前客户开户记录不匹配")
	ErrCustomerPasswordRejected = errors.New("临时密码不符合身份中心密码策略")
	ErrCustomerProfileRejected  = errors.New("身份中心拒绝开户，请核对用户资料和临时密码策略")
)

type CustomerEmployeeIdentityInput struct {
	BusinessID string
	Username   string
	FirstName  string
	LastName   string
	Password   string `json:"-"`
}

type CustomerEmployeeIdentity struct {
	Issuer  string
	Subject string
	Enabled bool
	Created bool
}

// PrepareCustomerEmployee sets the temporary credential only when creating the
// directory user. Recovery never changes a credential, even if it differs from
// the value submitted during a retry.
func (r *identityRuntime) PrepareCustomerEmployee(ctx context.Context, data CustomerEmployeeIdentityInput) (CustomerEmployeeIdentity, error) {
	directory, ok := r.directory.(*keycloakDirectory)
	if !ok {
		return CustomerEmployeeIdentity{}, ErrIdentityUnavailable
	}
	data.Username, data.FirstName, data.LastName = strings.TrimSpace(data.Username), strings.TrimSpace(data.FirstName), strings.TrimSpace(data.LastName)
	if data.BusinessID == "" || len(data.BusinessID) > 80 || data.Username == "" || utf8.RuneCountInString(data.Username) > 120 ||
		data.FirstName == "" || utf8.RuneCountInString(data.FirstName) > 120 || data.LastName == "" || utf8.RuneCountInString(data.LastName) > 120 {
		return CustomerEmployeeIdentity{}, ErrCustomerProfileRejected
	}
	identity, found, err := r.findCustomerEmployee(ctx, directory, data.BusinessID, data.Username)
	if found || err != nil {
		return identity, err
	}

	if !validCustomerTemporaryPassword(data.Password) {
		return CustomerEmployeeIdentity{}, ErrCustomerPasswordRejected
	}
	created, status, err := directory.create(ctx, directoryUser{
		Username: data.Username, FirstName: data.FirstName, LastName: data.LastName,
		RequiredActions: []string{"UPDATE_PASSWORD"}, Attributes: map[string][]string{customerBusinessIDAttribute: {data.BusinessID}},
		Credentials: []directoryCredential{{Type: "password", Value: data.Password, Temporary: true}},
	})
	if err == nil && status == http.StatusCreated && len(created.ID) <= 191 {
		return CustomerEmployeeIdentity{Issuer: r.cfg.Issuer, Subject: created.ID, Created: true}, nil
	}
	if status == http.StatusBadRequest || status == http.StatusUnprocessableEntity {
		return CustomerEmployeeIdentity{}, ErrCustomerProfileRejected
	}
	// A previous request may have reached Keycloak without returning a result.
	// Look for its exact ownership marker and continue without changing its password.
	if status == http.StatusConflict || status == 0 || status >= 500 || status == http.StatusCreated {
		identity, found, lookupErr := r.findCustomerEmployee(ctx, directory, data.BusinessID, data.Username)
		if found || lookupErr != nil {
			return identity, lookupErr
		}
		if status == http.StatusConflict {
			return CustomerEmployeeIdentity{}, ErrIdentityUsernameTaken
		}
	}
	return CustomerEmployeeIdentity{}, ErrIdentityUnavailable
}

func (r *identityRuntime) findCustomerEmployee(ctx context.Context, directory *keycloakDirectory, businessID, username string) (CustomerEmployeeIdentity, bool, error) {
	query := url.Values{"username": {username}, "exact": {"true"}, "max": {"2"}, "briefRepresentation": {"false"}}
	var matches []directoryUser
	if _, _, err := directory.request(ctx, http.MethodGet, "/users?"+query.Encode(), nil, &matches); err != nil {
		return CustomerEmployeeIdentity{}, false, err
	}
	if len(matches) == 0 {
		return CustomerEmployeeIdentity{}, false, nil
	}
	user := matches[0]
	if len(matches) != 1 || !strings.EqualFold(user.Username, username) {
		return CustomerEmployeeIdentity{}, false, ErrCustomerIdentityConflict
	}
	if !customerOwnsDirectoryUser(user, businessID) {
		return CustomerEmployeeIdentity{}, false, ErrIdentityUsernameTaken
	}
	if err := requireNotCompanyIdentity(r.db.WithContext(ctx), r.cfg.Issuer, user.ID); err != nil {
		return CustomerEmployeeIdentity{}, false, err
	}
	return CustomerEmployeeIdentity{Issuer: r.cfg.Issuer, Subject: user.ID, Enabled: user.Enabled}, true, nil
}

func (r *identityRuntime) EnableCustomerEmployee(ctx context.Context, businessID, issuer, subject string) error {
	directory, ok := r.directory.(*keycloakDirectory)
	if !ok {
		return ErrIdentityUnavailable
	}
	if issuer != r.cfg.Issuer || subject == "" || len(subject) > 191 || businessID == "" || len(businessID) > 80 {
		return ErrCustomerIdentityConflict
	}
	if err := requireReservedCustomerIdentity(r.db.WithContext(ctx), issuer, subject); err != nil {
		return err
	}
	user, err := directory.User(ctx, subject)
	if err != nil && (!errors.Is(err, ErrIdentityDenied) || user.ID != subject) {
		return err
	}
	if !customerOwnsDirectoryUser(user, businessID) {
		return ErrCustomerIdentityConflict
	}
	if user.Enabled {
		return nil
	}
	_, _, err = directory.request(ctx, http.MethodPut, "/users/"+url.PathEscape(subject), map[string]bool{"enabled": true}, nil)
	return err
}

// ResetCustomerEmployeePassword is called for an approved customer roster
// member. It sets a new temporary credential and ends Keycloak sessions.
func (r *identityRuntime) ResetCustomerEmployeePassword(ctx context.Context, tx *gorm.DB, issuer, subject, password string) error {
	directory, ok := r.directory.(*keycloakDirectory)
	if !ok {
		return ErrIdentityUnavailable
	}
	if issuer != r.cfg.Issuer || subject == "" || len(subject) > 191 {
		return ErrCustomerIdentityConflict
	}
	if !validCustomerTemporaryPassword(password) {
		return ErrCustomerPasswordRejected
	}
	if err := requireReservedCustomerIdentity(tx, issuer, subject); err != nil {
		return err
	}
	if _, err := directory.User(ctx, subject); err != nil {
		return err
	}
	path := "/users/" + url.PathEscape(subject) + "/reset-password"
	status, _, err := directory.request(ctx, http.MethodPut, path, directoryCredential{Type: "password", Value: password, Temporary: true}, nil)
	if status == http.StatusBadRequest || status == http.StatusUnprocessableEntity {
		return ErrCustomerPasswordRejected
	}
	if err != nil {
		return err
	}
	return directory.EndSessions(ctx, subject)
}

func validCustomerTemporaryPassword(password string) bool {
	return utf8.ValidString(password) && utf8.RuneCountInString(password) >= 8 && len(password) <= 256
}

func customerOwnsDirectoryUser(user directoryUser, businessID string) bool {
	values := user.Attributes[customerBusinessIDAttribute]
	return user.ID != "" && len(user.ID) <= 191 && len(values) == 1 && values[0] == businessID
}

func requireNotCompanyIdentity(db *gorm.DB, issuer, subject string) error {
	var count int64
	if err := db.Unscoped().Model(&model.IdentityAccount{}).Where("issuer = ? AND subject = ? AND admin_user_id <> 0", issuer, subject).Count(&count).Error; err != nil {
		return ErrIdentityUnavailable
	}
	if count != 0 {
		return ErrCustomerIdentityConflict
	}
	return nil
}

func requireReservedCustomerIdentity(db *gorm.DB, issuer, subject string) error {
	var account model.IdentityAccount
	err := db.Select("id").First(&account, "issuer = ? AND subject = ? AND customer_employee = ? AND admin_user_id = 0", issuer, subject, true).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrCustomerIdentityConflict
	}
	if err != nil {
		return ErrIdentityUnavailable
	}
	return nil
}

// ReserveCustomerEmployeeIdentity claims the stable identity in the same
// transaction that writes the roster. A competing company bind locks this row.
func ReserveCustomerEmployeeIdentity(tx *gorm.DB, issuer, subject string) error {
	if issuer == "" || len(issuer) > 255 || subject == "" || len(subject) > 191 {
		return ErrCustomerIdentityConflict
	}
	identity := model.IdentityAccount{Issuer: issuer, Subject: subject, CustomerEmployee: true}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&identity).Error; err != nil {
		return err
	}
	if err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).First(&identity, "issuer = ? AND subject = ?", issuer, subject).Error; err != nil {
		return err
	}
	// The removal worker must never race a new roster entry for the same subject.
	if tx.Migrator().HasTable("site_control_identity_resources") {
		var pending int64
		if err := tx.Table("site_control_identity_resources").Where("pending = ? AND issuer = ? AND subject = ?", true, issuer, subject).Count(&pending).Error; err != nil {
			return err
		}
		if pending != 0 {
			return ErrCustomerIdentityConflict
		}
	}
	if identity.AdminUserID != 0 || identity.DeletedAt.Valid {
		return ErrCustomerIdentityConflict
	}
	if identity.CustomerEmployee {
		return nil
	}
	return tx.Model(&identity).Where("admin_user_id = 0").Update("customer_employee", true).Error
}

// Before the reservation field existed, explicitly linked customer identities
// were present only in the optional site-control roster.
func companyIdentityNotInCustomerRoster(db *gorm.DB, issuer, subject string) error {
	if !db.Migrator().HasTable("site_control_people") {
		return nil
	}
	var count int64
	if err := db.Table("site_control_people").Where("kind = ? AND issuer = ? AND subject = ?", "employee", issuer, subject).Count(&count).Error; err != nil {
		return ErrIdentityUnavailable
	}
	if count != 0 {
		return ErrIdentityDenied
	}
	return nil
}
