package plugins

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"runtime"
	"sync"
)

// the same files, in the same order, as in Go's crypto/x509
var caBundlePaths = []string{
	"/etc/ssl/certs/ca-certificates.crt",                // Debian, Ubuntu, Gentoo etc.
	"/etc/pki/tls/certs/ca-bundle.crt",                  // Fedora, RHEL 6
	"/etc/ssl/ca-bundle.pem",                            // openSUSE
	"/etc/pki/tls/cacert.pem",                           // OpenELEC
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem", // CentOS, RHEL 7
	"/etc/ssl/cert.pem",                                 // Alpine Linux
}

// caBundleClient trusts only the CAs from the system's bundle file. It's nil if there is none.
var caBundleClient = sync.OnceValue(func() *http.Client {
	// the other systems don't use these files, and the user may have set their own ones
	if runtime.GOOS != "linux" || os.Getenv("SSL_CERT_FILE") != "" || os.Getenv("SSL_CERT_DIR") != "" {
		return nil
	}
	return newCABundleClient(caBundlePaths)
})

func newCABundleClient(paths []string) *http.Client {
	for _, path := range paths {
		bundle, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(bundle) {
			continue
		}
		transport, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			return nil
		}
		transport = transport.Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: pool}
		return &http.Client{Transport: transport}
	}
	return nil
}

// doGet sends the GET request trusting only the CAs from the system's bundle file, if possible. By default
// Go loads also all the files from the certificates directory, which are usually the same certificates again,
// and on a slow CPU parsing them takes more time than the rest of the request.
func doGet(req *http.Request) (*http.Response, error) {
	return doGetWith(caBundleClient(), http.DefaultClient, req)
}

func doGetWith(bundleClient, defaultClient *http.Client, req *http.Request) (*http.Response, error) {
	if bundleClient == nil {
		return defaultClient.Do(req)
	}
	resp, err := bundleClient.Do(req)
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		// the CA may be only in the directory
		return defaultClient.Do(req)
	}
	return resp, err
}
