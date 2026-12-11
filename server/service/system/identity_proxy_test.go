package system

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIdentityProxyRetainsTLSAndRejectsNonLoopback(t *testing.T) {
	for _, address := range []string{"", "http://127.0.0.1:18090"} {
		client, err := IdentityHTTPClient(address)
		require.NoError(t, err)
		transport := client.Transport.(*http.Transport)
		require.False(t, transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify)
		require.ErrorIs(t, client.CheckRedirect(nil, nil), http.ErrUseLastResponse)
	}
	for _, address := range []string{"http://192.168.0.1:8080", "https://127.0.0.1:8080", "http://localhost:8080", "http://u:p@127.0.0.1:8080", "http://127.0.0.1:80", "http://127.0.0.1:8080/path", "http://127.0.0.1:8080?x=1"} {
		_, err := IdentityHTTPClient(address)
		require.Error(t, err, address)
	}
}
