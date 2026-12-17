package system

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

var ErrRemovalPermission = errors.New("Keycloak 服务账号无权清理该对象")

func removalError(status int, err error) error {
	switch status {
	case http.StatusNoContent, http.StatusNotFound:
		return nil
	case http.StatusForbidden, http.StatusUnauthorized:
		return ErrRemovalPermission
	}
	if err != nil {
		return err
	}
	return ErrIdentityUnavailable
}

// RemoveCustomerEmployee never resolves by username. Both the local reservation
// and the provider's protected business ID must still belong to this opening.
func (r *identityRuntime) RemoveCustomerEmployee(ctx context.Context, issuer, subject, businessID string) error {
	d, ok := r.directory.(*keycloakDirectory)
	if !ok || issuer != r.cfg.Issuer || subject == "" || subject == "." || subject == ".." || strings.ContainsAny(subject, "/\\") || uuid.Validate(businessID) != nil {
		return ErrCustomerIdentityConflict
	}
	if err := requireReservedCustomerIdentity(r.db.WithContext(ctx), issuer, subject); err != nil {
		return err
	}
	path := "/users/" + url.PathEscape(subject)
	var user directoryUser
	status, _, err := d.request(ctx, http.MethodGet, path, nil, &user)
	if err != nil {
		return removalError(status, err)
	}
	if user.ID != subject || !customerOwnsDirectoryUser(user, businessID) {
		return ErrCustomerIdentityConflict
	}
	status, _, err = d.request(ctx, http.MethodDelete, path, nil, nil)
	return removalError(status, err)
}

// RemoveSiteClient prefers the registration token issued solely for this client.
// Older registrations must prove possession of the original client secret before
// an admin deletion by the provider's immutable client UUID.
func (r *identityRuntime) RemoveSiteClient(ctx context.Context, issuer, id, encrypted, registration string) error {
	d, ok := r.directory.(*keycloakDirectory)
	if !ok || issuer != r.cfg.Issuer || id == "" || id == r.cfg.ClientID || id == r.cfg.ServiceClientID {
		return ErrSiteClientConflict
	}
	secret, err := r.OpenSiteClientSecret(id, encrypted)
	if err != nil {
		return ErrSiteClientConflict
	}
	if registration != "" {
		var token siteClientSecret
		if r.unseal(registration, &token) != nil || token.ClientID != "registration:"+id || token.Value == "" {
			return ErrSiteClientConflict
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, issuer+"/clients-registrations/default/"+url.PathEscape(id), nil)
		if err != nil {
			return ErrIdentityUnavailable
		}
		req.Header.Set("Authorization", "Bearer "+token.Value)
		resp, err := d.client.Do(req)
		if err != nil {
			return ErrIdentityUnavailable
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
			return removalError(resp.StatusCode, nil)
		}
	}
	var found []struct{ ID, ClientID string }
	status, _, err := d.request(ctx, http.MethodGet, "/clients?clientId="+url.QueryEscape(id)+"&max=2", nil, &found)
	if err != nil {
		if status == http.StatusForbidden || status == http.StatusUnauthorized {
			return ErrRemovalPermission
		}
		return err
	}
	if len(found) == 0 {
		return nil
	}
	if len(found) != 1 || found[0].ClientID != id || uuid.Validate(found[0].ID) != nil {
		return ErrSiteClientConflict
	}
	if err := d.verifySiteClient(ctx, id, secret); err != nil {
		return err
	}
	status, _, err = d.request(ctx, http.MethodDelete, "/clients/"+url.PathEscape(found[0].ID), nil, nil)
	return removalError(status, err)
}
