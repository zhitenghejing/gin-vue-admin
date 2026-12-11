package system

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeycloakDirectoryCreateDistinguishesUsernameConflict(t *testing.T) {
	const providerBody = "private conflict details"
	const username = "company-user"
	cases := []struct {
		name            string
		conflictMatches []directoryUser
	}{
		{name: "another request took the username", conflictMatches: []directoryUser{{Username: username}}},
		{name: "the conflict does not resolve to this username"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var calls []string
			r := customerKeycloakRuntime(t, func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				calls = append(calls, req.Method)
				assert.Equal(t, customerDirectoryPath, req.URL.Path)
				switch req.Method {
				case http.MethodGet:
					assert.Equal(t, username, req.URL.Query().Get("username"))
					assert.Equal(t, "true", req.URL.Query().Get("exact"))
					assert.Equal(t, "1", req.URL.Query().Get("max"))
					matches := []directoryUser{}
					if len(calls) > 1 {
						matches = append(matches, tc.conflictMatches...)
					}
					_ = json.NewEncoder(w).Encode(matches)
				case http.MethodPost:
					var submitted directoryUser
					assert.NoError(t, json.NewDecoder(req.Body).Decode(&submitted))
					assert.Equal(t, username, submitted.Username)
					http.Error(w, providerBody, http.StatusConflict)
				default:
					t.Errorf("unexpected Keycloak request %s %s", req.Method, req.URL.Path)
					http.NotFound(w, req)
				}
			})

			_, err := r.directory.Create(context.Background(), directoryUser{Username: username})
			if len(tc.conflictMatches) != 0 {
				require.ErrorIs(t, err, ErrIdentityUsernameTaken)
			} else {
				require.EqualError(t, err, "身份账号或邮箱已被使用")
			}
			require.NotContains(t, err.Error(), providerBody)
			mu.Lock()
			defer mu.Unlock()
			require.Equal(t, []string{http.MethodGet, http.MethodPost, http.MethodGet}, calls)
		})
	}
}
