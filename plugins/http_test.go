package plugins

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTLSServer(t *testing.T) *httptest.Server {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	// don't log the expected TLS handshake errors
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func writeCABundle(t *testing.T, server *httptest.Server) string {
	path := filepath.Join(t.TempDir(), "bundle.crt")
	bundle := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	require.NoError(t, os.WriteFile(path, bundle, 0o600))
	return path
}

func get(t *testing.T, bundleClient, defaultClient *http.Client, url string) error {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)
	resp, err := doGetWith(bundleClient, defaultClient, req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "ok", string(body))
	return nil
}

// trusts no CAs
func distrustingClient() *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool()}}}
}

func TestNewCABundleClient(t *testing.T) {
	server := newTLSServer(t)
	missing := filepath.Join(t.TempDir(), "missing.crt")
	invalid := filepath.Join(t.TempDir(), "invalid.crt")
	require.NoError(t, os.WriteFile(invalid, []byte("not a certificate"), 0o600))

	assert.Nil(t, newCABundleClient(nil))
	assert.Nil(t, newCABundleClient([]string{missing, invalid}))

	// the first usable file is used
	client := newCABundleClient([]string{missing, invalid, writeCABundle(t, server)})
	require.NotNil(t, client)
	assert.NoError(t, get(t, client, distrustingClient(), server.URL))
}

func TestDoGetFallsBackToDefaultClient(t *testing.T) {
	server := newTLSServer(t)

	// no bundle
	assert.NoError(t, get(t, nil, server.Client(), server.URL))
	// the CA is not in the bundle
	assert.NoError(t, get(t, distrustingClient(), server.Client(), server.URL))

	// not trusted at all
	err := get(t, distrustingClient(), distrustingClient(), server.URL)
	var certErr *tls.CertificateVerificationError
	assert.ErrorAs(t, err, &certErr)
}
