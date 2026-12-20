package security

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"time"
)

func randomSerialNumber() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, err
	}
	if serial.Sign() <= 0 {
		return big.NewInt(1), nil
	}
	return serial, nil
}

func subjectKeyID(pub crypto.PublicKey) ([]byte, error) {
	spki, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum(spki)
	return sum[:], nil
}

func parseCAAndKey(caCertPEM, caKeyPEM []byte) (*x509.Certificate, crypto.Signer, []byte, error) {
	caCertBlock, _ := pem.Decode(caCertPEM)
	if caCertBlock == nil {
		return nil, nil, nil, errors.New("failed to decode CA cert PEM")
	}
	caCert, err := x509.ParseCertificate(caCertBlock.Bytes)
	if err != nil {
		return nil, nil, nil, err
	}

	caKeyBlock, _ := pem.Decode(caKeyPEM)
	if caKeyBlock == nil {
		return nil, nil, nil, errors.New("failed to decode CA key PEM")
	}
	var signer crypto.Signer
	if ecKey, ecErr := x509.ParseECPrivateKey(caKeyBlock.Bytes); ecErr == nil {
		signer = ecKey
	} else if pkcs8Key, p8Err := x509.ParsePKCS8PrivateKey(caKeyBlock.Bytes); p8Err == nil {
		s, ok := pkcs8Key.(crypto.Signer)
		if !ok {
			return nil, nil, nil, errors.New("parsed PKCS8 CA private key does not implement crypto.Signer")
		}
		signer = s
	} else if rsaKey, rsaErr := x509.ParsePKCS1PrivateKey(caKeyBlock.Bytes); rsaErr == nil {
		signer = rsaKey
	} else {
		return nil, nil, nil, errors.New("failed to parse CA private key")
	}

	firstCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caCertBlock.Bytes})
	return caCert, signer, firstCertPEM, nil
}

// GenerateCA creates a new self-signed ECDSA P-384 Certificate Authority.
// It returns the PEM encoded CA certificate and the PEM encoded private key.
func GenerateCA() ([]byte, []byte, error) {
	return GenerateCAWithSubject("VLX_FrameFlow Local CA", "VLX_FrameFlow", "IT", 3650)
}

// GenerateCAWithSubject creates a new self-signed ECDSA P-384 Root CA with custom subject and validity.
func GenerateCAWithSubject(commonName, org, country string, validDays int) ([]byte, []byte, error) {
	if validDays <= 0 {
		validDays = 3650
	}
	priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}

	serial, err := randomSerialNumber()
	if err != nil {
		return nil, nil, err
	}
	ski, err := subjectKeyID(&priv.PublicKey)
	if err != nil {
		return nil, nil, err
	}

	now := time.Now().UTC()
	caTemplate := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			Country:      []string{country},
			Organization: []string{org},
			CommonName:   commonName,
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(0, 0, validDays),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		SubjectKeyId:          ski,
		AuthorityKeyId:        ski,
	}

	caBytes, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &priv.PublicKey, priv)
	if err != nil {
		return nil, nil, err
	}

	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caBytes})

	privBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, nil, err
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: privBytes})

	return caPEM, privPEM, nil
}

// GenerateIntermediateCA creates an ECDSA P-384 Intermediate CA signed by the given Root CA.
// Setting maxPathLen to 0 enforces RFC 5280 pathlen:0 (can issue leaf certs only, never sub-CAs).
func GenerateIntermediateCA(rootCertPEM, rootKeyPEM []byte, commonName, org, country string, maxPathLen, validDays int) ([]byte, []byte, error) {
	if validDays <= 0 {
		validDays = 1825
	}
	rootCert, rootKey, _, err := parseCAAndKey(rootCertPEM, rootKeyPEM)
	if err != nil {
		return nil, nil, err
	}
	if !rootCert.IsCA {
		return nil, nil, errors.New("signing certificate is not a CA")
	}

	priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}

	serial, err := randomSerialNumber()
	if err != nil {
		return nil, nil, err
	}
	ski, err := subjectKeyID(&priv.PublicKey)
	if err != nil {
		return nil, nil, err
	}
	aki := rootCert.SubjectKeyId
	if len(aki) == 0 {
		aki, _ = subjectKeyID(rootCert.PublicKey)
	}

	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			Country:      []string{country},
			Organization: []string{org},
			CommonName:   commonName,
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(0, 0, validDays),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            maxPathLen,
		MaxPathLenZero:        maxPathLen == 0,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		SubjectKeyId:          ski,
		AuthorityKeyId:        aki,
	}

	certBytes, err := x509.CreateCertificate(rand.Reader, tmpl, rootCert, &priv.PublicKey, rootKey)
	if err != nil {
		return nil, nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certBytes})

	privBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, nil, err
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: privBytes})

	return certPEM, privPEM, nil
}

// EnsureLocalCA checks if a CA already exists at caCertPath (and optionally caKeyPath).
// To avoid clobbering a server-provisioned Intermediate CA or read-only root CA bundle,
// it never overwrites an existing caCertPath.
func EnsureLocalCA(caCertPath, caKeyPath string) error {
	if _, errCert := os.Stat(caCertPath); errCert == nil {
		return nil
	}

	caCert, caKey, err := GenerateCA()
	if err != nil {
		return err
	}

	if err := os.WriteFile(caCertPath, caCert, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(caKeyPath, caKey, 0600); err != nil {
		return err
	}

	return nil
}

// GenerateServerCert generates a server certificate (with localhost, 127.0.0.1, ::1 SANs)
// and private key signed by the given CA. When signed by an Intermediate CA, the returned
// certificate PEM includes the fullchain (leaf + intermediate) per RFC 8446.
func GenerateServerCert(caCertPEM, caKeyPEM []byte) ([]byte, []byte, error) {
	return GenerateServerCertWithSANs(
		caCertPEM,
		caKeyPEM,
		"VLX_FrameFlow Server",
		[]string{"localhost"},
		[]net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	)
}

// GenerateServerCertWithSANs generates a server certificate with explicit DNS and IP SANs.
// When signed by an Intermediate CA, the returned certificate PEM includes leaf + intermediate.
func GenerateServerCertWithSANs(caCertPEM, caKeyPEM []byte, commonName string, dnsNames []string, ipAddrs []net.IP) ([]byte, []byte, error) {
	_, fullchainPEM, keyPEM, err := generateLeafCertRaw(
		caCertPEM, caKeyPEM, commonName, "VLX_FrameFlow", "IT",
		[]x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		dnsNames, ipAddrs, 397,
	)
	return fullchainPEM, keyPEM, err
}

// GenerateClientCert generates a client certificate and private key signed by the given CA.
// When signed by an Intermediate CA, the returned certificate PEM includes leaf + intermediate.
func GenerateClientCert(caCertPEM, caKeyPEM []byte, clientName string) ([]byte, []byte, error) {
	_, fullchainPEM, keyPEM, err := generateLeafCertRaw(
		caCertPEM, caKeyPEM, clientName, "VLX_FrameFlow", "IT",
		[]x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		nil, nil, 397,
	)
	return fullchainPEM, keyPEM, err
}

func generateLeafCertRaw(
	caCertPEM, caKeyPEM []byte,
	commonName, org, country string,
	extKeyUsage []x509.ExtKeyUsage,
	dnsNames []string,
	ipAddrs []net.IP,
	validDays int,
) (leafPEM, fullchainPEM, keyPEM []byte, err error) {
	if validDays <= 0 {
		validDays = 397
	}
	caCert, caKey, signerCertPEM, err := parseCAAndKey(caCertPEM, caKeyPEM)
	if err != nil {
		return nil, nil, nil, err
	}

	priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}

	serialNumber, err := randomSerialNumber()
	if err != nil {
		return nil, nil, nil, err
	}
	ski, err := subjectKeyID(&priv.PublicKey)
	if err != nil {
		return nil, nil, nil, err
	}
	aki := caCert.SubjectKeyId
	if len(aki) == 0 {
		aki, _ = subjectKeyID(caCert.PublicKey)
	}

	now := time.Now().UTC()
	template := &x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			Country:      []string{country},
			Organization: []string{org},
			CommonName:   commonName,
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(0, 0, validDays),
		BasicConstraintsValid: true,
		IsCA:                  false,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           extKeyUsage,
		DNSNames:              dnsNames,
		IPAddresses:           ipAddrs,
		SubjectKeyId:          ski,
		AuthorityKeyId:        aki,
	}

	certBytes, err := x509.CreateCertificate(rand.Reader, template, caCert, &priv.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, err
	}

	leafPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certBytes})

	// If the signing CA is an Intermediate CA (issuer != subject), include it in
	// fullchainPEM so verifiers holding only the Root CA can validate the full chain.
	isIntermediate := !bytes.Equal(caCert.RawSubject, caCert.RawIssuer)
	if isIntermediate {
		fullchainPEM = append(append([]byte{}, leafPEM...), signerCertPEM...)
	} else {
		fullchainPEM = leafPEM
	}

	privBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, nil, nil, err
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: privBytes})

	return leafPEM, fullchainPEM, keyPEM, nil
}

// BuildClientTLSConfig constructs a *tls.Config for HTTPS clients (frontend -> relay,
// server relay -> SBC client).
//
//   - If caCertPath is non-empty, the CA bundle is loaded into RootCAs and strict
//     certificate/SAN verification is enforced (InsecureSkipVerify: false).
//   - If caCertPath is empty, InsecureSkipVerify: true is preserved for zero-breakage
//     compatibility with legacy deployments running older SAN-less certificates.
//   - If clientCertPath and clientKeyPath are both non-empty, they are loaded for mTLS.
func BuildClientTLSConfig(caCertPath, clientCertPath, clientKeyPath string) (*tls.Config, error) {
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}

	if clientCertPath != "" && clientKeyPath != "" {
		cert, err := tls.LoadX509KeyPair(clientCertPath, clientKeyPath)
		if err != nil {
			return nil, fmt.Errorf("failed to load client certificate (%s / %s): %w", clientCertPath, clientKeyPath, err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}

	if caCertPath != "" {
		caPEM, err := os.ReadFile(caCertPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA certificate %s: %w", caCertPath, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, fmt.Errorf("no valid PEM certificates found in %s", caCertPath)
		}
		cfg.RootCAs = pool
		cfg.InsecureSkipVerify = false
	} else {
		cfg.InsecureSkipVerify = true
	}

	return cfg, nil
}
