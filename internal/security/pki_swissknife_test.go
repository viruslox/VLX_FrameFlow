package security

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseAllPEMCerts(t *testing.T, pemBytes []byte) []*x509.Certificate {
	t.Helper()
	var certs []*x509.Certificate
	rest := pemBytes
	for len(rest) > 0 {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		if blk.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(blk.Bytes)
		require.NoError(t, err)
		certs = append(certs, c)
	}
	return certs
}

func TestBootstrapServerPKI_IdempotencyAndPermissions(t *testing.T) {
	tmp := t.TempDir()
	pkiDir := filepath.Join(tmp, "pki")
	certsDir := filepath.Join(tmp, "certs")

	res1, err := BootstrapServerPKI(pkiDir, certsDir, []string{"makima.local"}, []string{"10.1.10.1"}, false)
	require.NoError(t, err)
	assert.Equal(t, "created", res1.RootCAStatus)
	assert.Equal(t, "created", res1.ServerStatus)
	assert.Equal(t, "created", res1.FrontendStatus)

	// Root CA private key must stay inside pki/private (0600), NEVER published to 0755 certs/
	_, err = os.Stat(filepath.Join(certsDir, "ca.key"))
	assert.True(t, os.IsNotExist(err), "Root CA private key must not be published into certs/")

	rootKeyInfo, err := os.Stat(filepath.Join(pkiDir, "private", DefaultRootCAName+".key"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), rootKeyInfo.Mode().Perm())

	privDirInfo, err := os.Stat(filepath.Join(pkiDir, "private"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0700), privDirInfo.Mode().Perm())

	caPubInfo, err := os.Stat(filepath.Join(certsDir, "ca.crt"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0644), caPubInfo.Mode().Perm())

	srvKeyInfo, err := os.Stat(filepath.Join(certsDir, "server.key"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), srvKeyInfo.Mode().Perm())

	// Verify server.crt SANs and chain against Root CA
	rootPEM, err := os.ReadFile(filepath.Join(certsDir, "ca.crt"))
	require.NoError(t, err)
	srvPEM, err := os.ReadFile(filepath.Join(certsDir, "server.crt"))
	require.NoError(t, err)
	frontPEM, err := os.ReadFile(filepath.Join(certsDir, "frontend01.crt"))
	require.NoError(t, err)

	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(rootPEM))

	srvCerts := parseAllPEMCerts(t, srvPEM)
	require.Len(t, srvCerts, 1)
	for _, host := range []string{"localhost", "makima.local", "127.0.0.1", "::1", "10.1.10.1"} {
		_, err := srvCerts[0].Verify(x509.VerifyOptions{
			Roots:     roots,
			DNSName:   host,
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		})
		assert.NoError(t, err, "server.crt must verify for SAN %s", host)
	}

	frontCerts := parseAllPEMCerts(t, frontPEM)
	require.Len(t, frontCerts, 1)
	_, err = frontCerts[0].Verify(x509.VerifyOptions{
		Roots:     roots,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	assert.NoError(t, err, "frontend01.crt must verify for ClientAuth")

	// Second call must be strictly idempotent and preserve existing keys/certs
	origRoot, _ := os.ReadFile(filepath.Join(pkiDir, "private", DefaultRootCAName+".key"))
	origSrv, _ := os.ReadFile(filepath.Join(certsDir, "server.crt"))

	res2, err := BootstrapServerPKI(pkiDir, certsDir, nil, []string{"10.1.20.1"}, false)
	require.NoError(t, err)
	assert.Equal(t, "preserved", res2.RootCAStatus)
	assert.Equal(t, "preserved", res2.ServerStatus)
	assert.Equal(t, "preserved", res2.FrontendStatus)

	afterRoot, _ := os.ReadFile(filepath.Join(pkiDir, "private", DefaultRootCAName+".key"))
	afterSrv, _ := os.ReadFile(filepath.Join(certsDir, "server.crt"))
	assert.Equal(t, origRoot, afterRoot)
	assert.Equal(t, origSrv, afterSrv)
}

func TestBootstrapServerPKI_ImportsLegacyCAWithoutOverwrite(t *testing.T) {
	tmp := t.TempDir()
	pkiDir := filepath.Join(tmp, "pki")
	certsDir := filepath.Join(tmp, "certs")
	require.NoError(t, os.MkdirAll(certsDir, 0755))

	// Pre-populate legacy CA & server cert as on an existing production VPS
	legacyCACrt, legacyCAKey, err := GenerateCA()
	require.NoError(t, err)
	legacySrvCrt, legacySrvKey, err := GenerateServerCert(legacyCACrt, legacyCAKey)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(certsDir, "ca.crt"), legacyCACrt, 0644))
	require.NoError(t, os.WriteFile(filepath.Join(certsDir, "ca.key"), legacyCAKey, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(certsDir, "server.crt"), legacySrvCrt, 0644))
	require.NoError(t, os.WriteFile(filepath.Join(certsDir, "server.key"), legacySrvKey, 0600))

	res, err := BootstrapServerPKI(pkiDir, certsDir, nil, []string{"10.1.10.1"}, false)
	require.NoError(t, err)
	assert.Equal(t, "imported", res.RootCAStatus)
	assert.Equal(t, "imported", res.ServerStatus)
	assert.Equal(t, "created", res.FrontendStatus)

	// Legacy CA cert in certs/ and pki/ must match the exact original bytes
	gotCA, err := os.ReadFile(filepath.Join(pkiDir, "certs", DefaultRootCAName+".crt"))
	require.NoError(t, err)
	assert.Equal(t, legacyCACrt, gotCA)
}

func TestIssuePeerIntermediateBundle_ChainPathlenAndLiveTLS(t *testing.T) {
	tmp := t.TempDir()
	pkiDir := filepath.Join(tmp, "pki")
	certsDir := filepath.Join(tmp, "certs")

	_, err := BootstrapServerPKI(pkiDir, certsDir, nil, []string{"10.1.10.1"}, false)
	require.NoError(t, err)

	bundle, err := IssuePeerIntermediateBundle(pkiDir, "backpack-01", "10.1.10.2", nil, false)
	require.NoError(t, err)
	assert.Equal(t, "backpack-01-ca", bundle.IntermediateCAName)

	// Bundle directory must be 0700 and private keys 0600
	bInfo, err := os.Stat(bundle.BundleDir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0700), bInfo.Mode().Perm())

	caKeyInfo, err := os.Stat(filepath.Join(bundle.BundleDir, "ca.key"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), caKeyInfo.Mode().Perm())

	// Root CA private key must NEVER equal the bundle's ca.key
	rootKeyPEM, err := os.ReadFile(filepath.Join(pkiDir, "private", DefaultRootCAName+".key"))
	require.NoError(t, err)
	bundleCAKeyPEM, err := os.ReadFile(filepath.Join(bundle.BundleDir, "ca.key"))
	require.NoError(t, err)
	assert.NotEqual(t, rootKeyPEM, bundleCAKeyPEM, "Root CA private key must never leak into SBC bundle")

	// Verify Intermediate CA has IsCA=true and pathlen:0
	interPEM, err := os.ReadFile(bundle.IntermediateCert)
	require.NoError(t, err)
	interCerts := parseAllPEMCerts(t, interPEM)
	require.Len(t, interCerts, 1)
	assert.True(t, interCerts[0].IsCA)
	assert.True(t, interCerts[0].BasicConstraintsValid)
	assert.Equal(t, 0, interCerts[0].MaxPathLen)
	assert.True(t, interCerts[0].MaxPathLenZero)

	// Verify fullchain has 2 certs (leaf + intermediate) and verifies against Root CA ONLY
	rootPEM, err := os.ReadFile(filepath.Join(certsDir, "ca.crt"))
	require.NoError(t, err)
	fullchainPEM, err := os.ReadFile(filepath.Join(bundle.BundleDir, "server.crt"))
	require.NoError(t, err)

	chainCerts := parseAllPEMCerts(t, fullchainPEM)
	require.Len(t, chainCerts, 2, "SBC server.crt must contain leaf + intermediate fullchain")

	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(rootPEM))
	intermediates := x509.NewCertPool()
	intermediates.AddCert(chainCerts[1])

	for _, target := range []string{"10.1.10.2", "192.168.168.1", "127.0.0.1", "backpack-01", "localhost"} {
		_, err := chainCerts[0].Verify(x509.VerifyOptions{
			Roots:         roots,
			Intermediates: intermediates,
			DNSName:       target,
			KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		})
		assert.NoError(t, err, "peer fullchain must verify against Root CA for %s", target)
	}

	// Verify live TLS handshake: Server Relay (trusting ONLY Root CA) -> SBC (serving leaf+intermediate)
	srvTLSCert, err := tls.LoadX509KeyPair(
		filepath.Join(bundle.BundleDir, "server.crt"),
		filepath.Join(bundle.BundleDir, "server.key"),
	)
	require.NoError(t, err)

	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{srvTLSCert}}
	ts.StartTLS()
	defer ts.Close()

	// Strict client trusting ONLY Root CA must succeed
	strictTLS, err := BuildClientTLSConfig(filepath.Join(certsDir, "ca.crt"), "", "")
	require.NoError(t, err)
	assert.False(t, strictTLS.InsecureSkipVerify)

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: strictTLS}}
	resp, err := client.Get(ts.URL)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Strict client trusting a DIFFERENT unrelated CA must fail verification
	otherCA, _, err := GenerateCA()
	require.NoError(t, err)
	otherCAPath := filepath.Join(tmp, "other_ca.crt")
	require.NoError(t, os.WriteFile(otherCAPath, otherCA, 0644))

	wrongTLS, err := BuildClientTLSConfig(otherCAPath, "", "")
	require.NoError(t, err)
	wrongClient := &http.Client{Transport: &http.Transport{TLSClientConfig: wrongTLS}}
	_, err = wrongClient.Get(ts.URL)
	assert.Error(t, err, "strict TLS client must reject peer signed by an untrusted CA")

	// Also verify that if the SBC rotates its own server.crt locally using bundle's ca.crt/ca.key,
	// GenerateServerCert emits a valid leaf+intermediate fullchain trusted by Server Root CA!
	bundleCACrt, err := os.ReadFile(filepath.Join(bundle.BundleDir, "ca.crt"))
	require.NoError(t, err)
	rotatedCrt, _, err := GenerateServerCert(bundleCACrt, bundleCAKeyPEM)
	require.NoError(t, err)
	rotatedCerts := parseAllPEMCerts(t, rotatedCrt)
	require.Len(t, rotatedCerts, 2, "SBC local cert rotation with intermediate ca.crt must emit fullchain")
	rotInter := x509.NewCertPool()
	rotInter.AddCert(rotatedCerts[1])
	_, err = rotatedCerts[0].Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: rotInter,
		DNSName:       "127.0.0.1",
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	assert.NoError(t, err)

	// Optional OpenSSL CLI cross-check (ensures 100% compatibility with PKI_SwissKnife.sh)
	if _, lookErr := exec.LookPath("openssl"); lookErr == nil {
		out, vErr := exec.Command(
			"openssl", "verify",
			"-CAfile", filepath.Join(pkiDir, "certs", DefaultRootCAName+".crt"),
			"-untrusted", bundle.IntermediateCert,
			bundle.PeerLeafCert,
		).CombinedOutput()
		assert.NoError(t, vErr, "openssl verify failed: %s", string(out))
		assert.Contains(t, string(out), ": OK")
	}
}

func TestWritePKISwissKnifeConf_Security(t *testing.T) {
	tmp := t.TempDir()
	confPath := filepath.Join(tmp, ".VLX_SwissTools", "PKI_SwissKnife", "PKI_SwissKnife.conf")
	pkiDir := filepath.Join(tmp, "pki")

	require.NoError(t, WritePKISwissKnifeConf(confPath, pkiDir))

	info, err := os.Stat(confPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())

	dirInfo, err := os.Stat(filepath.Dir(confPath))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0700), dirInfo.Mode().Perm())

	content, err := os.ReadFile(confPath)
	require.NoError(t, err)
	assert.Contains(t, string(content), `PKI_DIR="`+pkiDir+`"`)

	// Refuse symlink target
	linkPath := filepath.Join(tmp, "symlink.conf")
	require.NoError(t, os.Symlink(confPath, linkPath))
	err = WritePKISwissKnifeConf(linkPath, pkiDir)
	assert.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "symlink"))
}

func TestResolvePKISwissKnifeDir_InsideProjects(t *testing.T) {
	dir, err := ResolvePKISwissKnifeDir("")
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(dir, filepath.Join("Projects", "PKI_SwissKnife")),
		"PKI_SwissKnife clone path must reside inside ~/Projects/PKI_SwissKnife, got %s", dir)
}
