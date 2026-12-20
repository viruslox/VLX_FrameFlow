package security

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	PKISwissKnifeRepoURL = "https://github.com/viruslox/PKI_SwissKnife.git"
	DefaultSuiteDir      = "/opt/VLX_FrameFlow"
	DefaultPKIDir        = "/opt/VLX_FrameFlow/pki"
	DefaultCertsDir      = "/opt/VLX_FrameFlow/certs"

	DefaultRootCAName       = "VLX_StreamFlow_Root_CA"
	DefaultServerCertName   = "frameflow-server"
	DefaultFrontendCertName = "frontend01"
	DefaultPKICountry       = "IT"
	DefaultPKIOrg           = "VLX_StreamFlow"
)

var validPKINameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$`)

// ValidatePKIName ensures a peer/certificate name is safe for filenames and OpenSSL CNs.
func ValidatePKIName(name string) error {
	if !validPKINameRe.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("invalid PKI entity name %q (allowed: alphanumeric, '.', '_', '-', max 63 chars)", name)
	}
	return nil
}

// EnsurePKIWorkspace creates the native PKI_SwissKnife directory hierarchy with secure modes:
//   - pkiDir/          0750
//   - pkiDir/certs/    0755 (public certificates & CRLs)
//   - pkiDir/private/  0700 (private keys)
//   - pkiDir/keystores 0700 (.p12 exports)
//   - pkiDir/csr/      0755 (certificate signing requests)
//   - pkiDir/config/   0750 (OpenSSL .cnf & .srl files)
//   - pkiDir/bundles/  0700 (per-peer SBC deployment bundles)
func EnsurePKIWorkspace(pkiDir string) error {
	dirs := []struct {
		path string
		perm os.FileMode
	}{
		{pkiDir, 0750},
		{filepath.Join(pkiDir, "certs"), 0755},
		{filepath.Join(pkiDir, "private"), 0700},
		{filepath.Join(pkiDir, "keystores"), 0700},
		{filepath.Join(pkiDir, "csr"), 0755},
		{filepath.Join(pkiDir, "config"), 0750},
		{filepath.Join(pkiDir, "bundles"), 0700},
	}

	for _, d := range dirs {
		if err := os.MkdirAll(d.path, d.perm); err != nil {
			return fmt.Errorf("failed to create %s: %w", d.path, err)
		}
		if err := os.Chmod(d.path, d.perm); err != nil {
			return fmt.Errorf("failed to chmod %s to %04o: %w", d.path, d.perm, err)
		}
	}
	return nil
}

// WritePKISwissKnifeConf writes ~/.VLX_SwissTools/PKI_SwissKnife/PKI_SwissKnife.conf
// complying strictly with PKI_SwissKnife.sh's check_conf_security():
//   - Parent directory mode 0700
//   - Refuses to overwrite a symlink
//   - File mode 0600
//   - Preserves any extra user settings if the file already exists, updating PKI_DIR in place
func WritePKISwissKnifeConf(confPath, pkiDir string) error {
	if fi, err := os.Lstat(confPath); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to overwrite symlinked PKI_SwissKnife config %s", confPath)
		}
	}

	confDir := filepath.Dir(confPath)
	if err := os.MkdirAll(confDir, 0700); err != nil {
		return fmt.Errorf("failed to create config dir %s: %w", confDir, err)
	}
	if err := os.Chmod(confDir, 0700); err != nil {
		return fmt.Errorf("failed to chmod config dir %s: %w", confDir, err)
	}

	var out strings.Builder
	if existing, err := os.ReadFile(confPath); err == nil {
		updated := false
		for _, line := range strings.Split(strings.ReplaceAll(string(existing), "\r\n", "\n"), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "PKI_DIR=") || strings.HasPrefix(trimmed, "export PKI_DIR=") {
				if !updated {
					fmt.Fprintf(&out, "PKI_DIR=%q\n", pkiDir)
					updated = true
				}
				continue
			}
			if trimmed == "" && out.Len() == 0 {
				continue
			}
			out.WriteString(line)
			out.WriteByte('\n')
		}
		if !updated {
			fmt.Fprintf(&out, "PKI_DIR=%q\n", pkiDir)
		}
	} else {
		out.WriteString("# PKI_SwissKnife configuration (managed by VLX_FrameFlow)\n")
		fmt.Fprintf(&out, "PKI_DIR=%q\n", pkiDir)
		out.WriteString("KEY_TYPE=\"ec\"\n")
		out.WriteString("EC_CURVE=\"secp384r1\"\n")
		fmt.Fprintf(&out, "DEFAULT_C=%q\n", DefaultPKICountry)
		fmt.Fprintf(&out, "DEFAULT_O=%q\n", DefaultPKIOrg)
	}

	tmpFile, err := os.CreateTemp(confDir, ".pki-conf-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmpFile.Chmod(0600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.WriteString(strings.TrimRight(out.String(), "\n") + "\n"); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, confPath); err != nil {
		return err
	}
	cleanup = false
	return os.Chmod(confPath, 0600)
}

func resolveUserHome(ownerUser string) (string, error) {
	var u *user.User
	var err error
	if ownerUser != "" {
		u, err = user.Lookup(ownerUser)
	} else {
		u, err = user.Current()
	}
	if err != nil {
		return "", fmt.Errorf("failed to resolve user %q: %w", ownerUser, err)
	}
	if u.HomeDir == "" || u.HomeDir == "/nonexistent" {
		return "", fmt.Errorf("user %q has no usable home directory (%q)", u.Username, u.HomeDir)
	}
	return u.HomeDir, nil
}

// ResolvePKISwissKnifeDir returns <home>/Projects/PKI_SwissKnife for ownerUser
// (or the current user when ownerUser is empty), keeping all git clones inside ~/Projects/.
func ResolvePKISwissKnifeDir(ownerUser string) (string, error) {
	homeDir, err := resolveUserHome(ownerUser)
	if err != nil {
		return "", err
	}
	return filepath.Join(homeDir, "Projects", "PKI_SwissKnife"), nil
}

// ResolvePKISwissKnifeConfPath returns <home>/.VLX_SwissTools/PKI_SwissKnife/PKI_SwissKnife.conf
// for ownerUser (or the current user when ownerUser is empty).
func ResolvePKISwissKnifeConfPath(ownerUser string) (string, error) {
	homeDir, err := resolveUserHome(ownerUser)
	if err != nil {
		return "", err
	}
	return filepath.Join(homeDir, ".VLX_SwissTools", "PKI_SwissKnife", "PKI_SwissKnife.conf"), nil
}

// InstallPKISwissKnife clones or updates PKI_SwissKnife into toolDir (defaulting to
// ~<ownerUser>/Projects/PKI_SwissKnife), initializes the pkiDir workspace, writes
// ownerUser's PKI_SwissKnife.conf (0600), and sets ownership to ownerUser when run as root.
func InstallPKISwissKnife(toolDir, pkiDir, ownerUser string) error {
	if toolDir == "" {
		resolved, err := ResolvePKISwissKnifeDir(ownerUser)
		if err != nil {
			return fmt.Errorf("failed to resolve ~/Projects/PKI_SwissKnife path: %w", err)
		}
		toolDir = resolved
	}
	if pkiDir == "" {
		pkiDir = DefaultPKIDir
	}

	if err := EnsurePKIWorkspace(pkiDir); err != nil {
		return err
	}

	projectsDir := filepath.Dir(toolDir)
	if err := os.MkdirAll(projectsDir, 0755); err != nil {
		return fmt.Errorf("failed to create projects parent dir %s: %w", projectsDir, err)
	}

	gitDir := filepath.Join(toolDir, ".git")
	if _, err := os.Stat(gitDir); err == nil {
		cmd := exec.Command("git", "-c", "safe.directory="+toolDir, "-C", toolDir, "pull", "--ff-only")
		if out, pullErr := cmd.CombinedOutput(); pullErr != nil {
			return fmt.Errorf("git pull PKI_SwissKnife failed: %v (%s)", pullErr, strings.TrimSpace(string(out)))
		}
	} else {
		cmd := exec.Command("git", "clone", "--depth", "1", PKISwissKnifeRepoURL, toolDir)
		if out, cloneErr := cmd.CombinedOutput(); cloneErr != nil {
			return fmt.Errorf("git clone PKI_SwissKnife failed: %v (%s)", cloneErr, strings.TrimSpace(string(out)))
		}
	}

	scriptPath := filepath.Join(toolDir, "PKI_SwissKnife.sh")
	if _, err := os.Stat(scriptPath); err == nil {
		_ = os.Chmod(scriptPath, 0755)
	}

	var confRoot string
	if confPath, err := ResolvePKISwissKnifeConfPath(ownerUser); err == nil {
		if err := WritePKISwissKnifeConf(confPath, pkiDir); err != nil {
			return fmt.Errorf("failed to write PKI_SwissKnife.conf: %w", err)
		}
		confRoot = filepath.Dir(filepath.Dir(confPath)) // <home>/.VLX_SwissTools
		_ = os.Chmod(confRoot, 0700)
	}

	if os.Geteuid() == 0 && ownerUser != "" {
		if u, err := user.Lookup(ownerUser); err == nil {
			if uid, err1 := strconv.Atoi(u.Uid); err1 == nil {
				if gid, err2 := strconv.Atoi(u.Gid); err2 == nil {
					_ = os.Lchown(projectsDir, uid, gid)
				}
			}
		}
		if err := ChownRecursive(toolDir, ownerUser); err != nil {
			return err
		}
		if err := ChownRecursive(pkiDir, ownerUser); err != nil {
			return err
		}
		if confRoot != "" {
			if err := ChownRecursive(confRoot, ownerUser); err != nil {
				return err
			}
		}
	}

	return nil
}

// ChownRecursive sets uid:gid ownership of root and all descendants to username.
func ChownRecursive(root, username string) error {
	u, err := user.Lookup(username)
	if err != nil {
		return fmt.Errorf("failed to lookup user %s for chown: %w", username, err)
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return err
	}
	return filepath.Walk(root, func(p string, _ os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		return os.Lchown(p, uid, gid)
	})
}

// LaunchPKISwissKnifeMenu launches PKI_SwissKnife.sh interactively with PKI_DIR pre-populated.
func LaunchPKISwissKnifeMenu(toolDir, pkiDir string) error {
	if toolDir == "" {
		resolved, err := ResolvePKISwissKnifeDir("")
		if err != nil {
			return err
		}
		toolDir = resolved
	}
	if pkiDir == "" {
		pkiDir = DefaultPKIDir
	}
	scriptPath := filepath.Join(toolDir, "PKI_SwissKnife.sh")
	if _, err := os.Stat(scriptPath); err != nil {
		return fmt.Errorf("PKI_SwissKnife.sh not found at %s (run 'VLX_FrameFlow_SRV pki install' first)", scriptPath)
	}

	cmd := exec.Command("bash", scriptPath)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(), "PKI_DIR="+pkiDir)
	return cmd.Run()
}

// RenderOpenSSLCnf renders a PKI_SwissKnife-compatible OpenSSL config file for root, inter,
// server, or client entities so inventory/revocation/renewal in PKI_SwissKnife.sh work natively.
func RenderOpenSSLCnf(kind, commonName, country, org string, dnsNames []string, ipAddrs []net.IP, pathLen int) string {
	var b strings.Builder
	b.WriteString("[req]\n")
	b.WriteString("distinguished_name = req_distinguished_name\n")
	b.WriteString("prompt = no\n\n")
	b.WriteString("[req_distinguished_name]\n")
	fmt.Fprintf(&b, "C = %s\n", country)
	fmt.Fprintf(&b, "O = %s\n", org)
	fmt.Fprintf(&b, "CN = %s\n\n", commonName)

	hasSAN := len(dnsNames) > 0 || len(ipAddrs) > 0

	switch kind {
	case "root":
		b.WriteString("[v3_ca]\n")
		b.WriteString("subjectKeyIdentifier = hash\n")
		b.WriteString("authorityKeyIdentifier = keyid:always,issuer\n")
		b.WriteString("basicConstraints = critical, CA:true\n")
		b.WriteString("keyUsage = critical, digitalSignature, cRLSign, keyCertSign\n")
	case "inter":
		b.WriteString("[v3_inter]\n")
		b.WriteString("subjectKeyIdentifier = hash\n")
		b.WriteString("authorityKeyIdentifier = keyid:always,issuer\n")
		if pathLen >= 0 {
			fmt.Fprintf(&b, "basicConstraints = critical, CA:true, pathlen:%d\n", pathLen)
		} else {
			b.WriteString("basicConstraints = critical, CA:true\n")
		}
		b.WriteString("keyUsage = critical, digitalSignature, cRLSign, keyCertSign\n")
	case "server":
		b.WriteString("[v3_srv]\n")
		b.WriteString("subjectKeyIdentifier = hash\n")
		b.WriteString("authorityKeyIdentifier = keyid:always,issuer\n")
		b.WriteString("basicConstraints = critical, CA:FALSE\n")
		b.WriteString("keyUsage = critical, digitalSignature\n")
		b.WriteString("extendedKeyUsage = serverAuth\n")
		if hasSAN {
			b.WriteString("subjectAltName = @alt_names\n")
		}
	case "client":
		b.WriteString("[v3_client]\n")
		b.WriteString("subjectKeyIdentifier = hash\n")
		b.WriteString("authorityKeyIdentifier = keyid:always,issuer\n")
		b.WriteString("basicConstraints = critical, CA:FALSE\n")
		b.WriteString("keyUsage = critical, digitalSignature\n")
		b.WriteString("extendedKeyUsage = clientAuth\n")
		if hasSAN {
			b.WriteString("subjectAltName = @alt_names\n")
		}
	}

	if hasSAN {
		b.WriteString("\n[alt_names]\n")
		for i, dns := range dnsNames {
			fmt.Fprintf(&b, "DNS.%d = %s\n", i+1, dns)
		}
		for i, ip := range ipAddrs {
			fmt.Fprintf(&b, "IP.%d = %s\n", i+1, ip.String())
		}
	}

	return b.String()
}

// BootstrapResult describes what BootstrapServerPKI created, imported, or preserved.
type BootstrapResult struct {
	RootCAStatus   string // "created", "imported", "preserved"
	ServerStatus   string // "created", "imported", "renewed", "preserved"
	FrontendStatus string // "created", "imported", "preserved"
	RootCACertPath string
	ServerCertPath string
	FrontCertPath  string
}

func dedupStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func parseDedupIPs(raw []string) []net.IP {
	seen := make(map[string]bool, len(raw))
	out := make([]net.IP, 0, len(raw))
	for _, s := range raw {
		ip := net.ParseIP(strings.TrimSpace(s))
		if ip == nil {
			continue
		}
		norm := ip.String()
		if !seen[norm] {
			seen[norm] = true
			out = append(out, ip)
		}
	}
	return out
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// BootstrapServerPKI idempotently initializes the Server Root CA, Server Relay TLS certificate
// (with localhost, 127.0.0.1, ::1 and any extra server tunnel IPs as SANs), and Frontend mTLS
// client certificate in PKI_SwissKnife layout (pkiDir) and publishes runtime certs to certsDir.
//
// Zero-breakage guarantees:
//   - Existing Root CA in pkiDir OR legacy certsDir/ca.{crt,key} is NEVER overwritten (legacy CAs
//     are imported into pkiDir so existing Apache mTLS browser certificates keep working).
//   - Existing certsDir/server.{crt,key} is preserved unless forceRenewServer is true.
//   - Existing certsDir/frontend01.{crt,key} is preserved.
//   - certsDir stays 0755 and ca.crt stays 0644 so Apache (www-data) can read it; Root CA private
//     key is stored strictly in pkiDir/private/ (0700/0600) and never newly written to certsDir.
func BootstrapServerPKI(pkiDir, certsDir string, extraDNS, extraIPs []string, forceRenewServer bool) (*BootstrapResult, error) {
	if pkiDir == "" {
		pkiDir = DefaultPKIDir
	}
	if certsDir == "" {
		certsDir = DefaultCertsDir
	}

	if err := EnsurePKIWorkspace(pkiDir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(certsDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create certs dir %s: %w", certsDir, err)
	}
	_ = os.Chmod(certsDir, 0755)

	res := &BootstrapResult{
		RootCACertPath: filepath.Join(certsDir, "ca.crt"),
		ServerCertPath: filepath.Join(certsDir, "server.crt"),
		FrontCertPath:  filepath.Join(certsDir, "frontend01.crt"),
	}

	rootCertPKI := filepath.Join(pkiDir, "certs", DefaultRootCAName+".crt")
	rootKeyPKI := filepath.Join(pkiDir, "private", DefaultRootCAName+".key")
	rootCnfPKI := filepath.Join(pkiDir, "config", DefaultRootCAName+".cnf")
	legacyCACrt := filepath.Join(certsDir, "ca.crt")
	legacyCAKey := filepath.Join(certsDir, "ca.key")

	var rootCertPEM, rootKeyPEM []byte
	var err error

	switch {
	case fileExists(rootCertPKI) && fileExists(rootKeyPKI):
		rootCertPEM, err = os.ReadFile(rootCertPKI)
		if err != nil {
			return nil, err
		}
		rootKeyPEM, err = os.ReadFile(rootKeyPKI)
		if err != nil {
			return nil, err
		}
		res.RootCAStatus = "preserved"
	case fileExists(legacyCACrt) && fileExists(legacyCAKey):
		rootCertPEM, err = os.ReadFile(legacyCACrt)
		if err != nil {
			return nil, err
		}
		rootKeyPEM, err = os.ReadFile(legacyCAKey)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(rootCertPKI, rootCertPEM, 0644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(rootKeyPKI, rootKeyPEM, 0600); err != nil {
			return nil, err
		}
		res.RootCAStatus = "imported"
	default:
		rootCertPEM, rootKeyPEM, err = GenerateCAWithSubject(DefaultRootCAName, DefaultPKIOrg, DefaultPKICountry, 3650)
		if err != nil {
			return nil, fmt.Errorf("failed to generate Root CA: %w", err)
		}
		if err := os.WriteFile(rootCertPKI, rootCertPEM, 0644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(rootKeyPKI, rootKeyPEM, 0600); err != nil {
			return nil, err
		}
		res.RootCAStatus = "created"
	}

	if !fileExists(rootCnfPKI) {
		cnf := RenderOpenSSLCnf("root", DefaultRootCAName, DefaultPKICountry, DefaultPKIOrg, nil, nil, -1)
		_ = os.WriteFile(rootCnfPKI, []byte(cnf), 0640)
	}
	// Always publish public ca.crt (0644) to certsDir if missing
	if !fileExists(legacyCACrt) {
		if err := os.WriteFile(legacyCACrt, rootCertPEM, 0644); err != nil {
			return nil, err
		}
	} else {
		_ = os.Chmod(legacyCACrt, 0644)
	}

	// 2. Server leaf certificate (with real localhost + 127.0.0.1 + ::1 + tunnel IP SANs)
	srvCertPKI := filepath.Join(pkiDir, "certs", DefaultServerCertName+".crt")
	srvKeyPKI := filepath.Join(pkiDir, "private", DefaultServerCertName+".key")
	srvCnfPKI := filepath.Join(pkiDir, "config", DefaultServerCertName+".cnf")
	pubSrvCrt := filepath.Join(certsDir, "server.crt")
	pubSrvKey := filepath.Join(certsDir, "server.key")

	dnsList := dedupStrings(append([]string{"localhost"}, extraDNS...))
	ipList := parseDedupIPs(append([]string{"127.0.0.1", "::1"}, extraIPs...))

	switch {
	case forceRenewServer || (!fileExists(pubSrvCrt) && !fileExists(srvCertPKI)):
		leafPEM, fullchainPEM, keyPEM, err := generateLeafCertRaw(
			rootCertPEM, rootKeyPEM, DefaultServerCertName, DefaultPKIOrg, DefaultPKICountry,
			[]x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			dnsList, ipList, 397,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to generate server cert: %w", err)
		}
		if err := os.WriteFile(srvCertPKI, leafPEM, 0644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(srvKeyPKI, keyPEM, 0600); err != nil {
			return nil, err
		}
		cnf := RenderOpenSSLCnf("server", DefaultServerCertName, DefaultPKICountry, DefaultPKIOrg, dnsList, ipList, -1)
		_ = os.WriteFile(srvCnfPKI, []byte(cnf), 0640)

		if err := os.WriteFile(pubSrvCrt, fullchainPEM, 0644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(pubSrvKey, keyPEM, 0600); err != nil {
			return nil, err
		}
		if forceRenewServer {
			res.ServerStatus = "renewed"
		} else {
			res.ServerStatus = "created"
		}
	case fileExists(pubSrvCrt) && fileExists(pubSrvKey) && !fileExists(srvCertPKI):
		// Import existing server cert into PKI workspace for inventory visibility
		if b, err := os.ReadFile(pubSrvCrt); err == nil {
			_ = os.WriteFile(srvCertPKI, b, 0644)
		}
		if b, err := os.ReadFile(pubSrvKey); err == nil {
			_ = os.WriteFile(srvKeyPKI, b, 0600)
		}
		_ = os.Chmod(pubSrvKey, 0600)
		res.ServerStatus = "imported"
	default:
		if !fileExists(pubSrvCrt) && fileExists(srvCertPKI) {
			if b, err := os.ReadFile(srvCertPKI); err == nil {
				_ = os.WriteFile(pubSrvCrt, b, 0644)
			}
			if b, err := os.ReadFile(srvKeyPKI); err == nil {
				_ = os.WriteFile(pubSrvKey, b, 0600)
			}
		}
		if fileExists(pubSrvKey) {
			_ = os.Chmod(pubSrvKey, 0600)
		}
		res.ServerStatus = "preserved"
	}

	// 3. Frontend client certificate (signed directly by Root CA -> depth 1, Apache SSLVerifyDepth 1 compatible)
	cliCertPKI := filepath.Join(pkiDir, "certs", DefaultFrontendCertName+".crt")
	cliKeyPKI := filepath.Join(pkiDir, "private", DefaultFrontendCertName+".key")
	cliCnfPKI := filepath.Join(pkiDir, "config", DefaultFrontendCertName+".cnf")
	pubCliCrt := filepath.Join(certsDir, "frontend01.crt")
	pubCliKey := filepath.Join(certsDir, "frontend01.key")

	switch {
	case !fileExists(pubCliCrt) && !fileExists(cliCertPKI):
		leafPEM, fullchainPEM, keyPEM, err := generateLeafCertRaw(
			rootCertPEM, rootKeyPEM, DefaultFrontendCertName, DefaultPKIOrg, DefaultPKICountry,
			[]x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
			nil, nil, 397,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to generate frontend client cert: %w", err)
		}
		if err := os.WriteFile(cliCertPKI, leafPEM, 0644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(cliKeyPKI, keyPEM, 0600); err != nil {
			return nil, err
		}
		cnf := RenderOpenSSLCnf("client", DefaultFrontendCertName, DefaultPKICountry, DefaultPKIOrg, nil, nil, -1)
		_ = os.WriteFile(cliCnfPKI, []byte(cnf), 0640)

		if err := os.WriteFile(pubCliCrt, fullchainPEM, 0644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(pubCliKey, keyPEM, 0600); err != nil {
			return nil, err
		}
		res.FrontendStatus = "created"
	case fileExists(pubCliCrt) && fileExists(pubCliKey) && !fileExists(cliCertPKI):
		if b, err := os.ReadFile(pubCliCrt); err == nil {
			_ = os.WriteFile(cliCertPKI, b, 0644)
		}
		if b, err := os.ReadFile(pubCliKey); err == nil {
			_ = os.WriteFile(cliKeyPKI, b, 0600)
		}
		_ = os.Chmod(pubCliKey, 0600)
		res.FrontendStatus = "imported"
	default:
		if !fileExists(pubCliCrt) && fileExists(cliCertPKI) {
			if b, err := os.ReadFile(cliCertPKI); err == nil {
				_ = os.WriteFile(pubCliCrt, b, 0644)
			}
			if b, err := os.ReadFile(cliKeyPKI); err == nil {
				_ = os.WriteFile(pubCliKey, b, 0600)
			}
		}
		if fileExists(pubCliKey) {
			_ = os.Chmod(pubCliKey, 0600)
		}
		res.FrontendStatus = "preserved"
	}

	return res, nil
}

// PeerBundleResult describes the artifacts created by IssuePeerIntermediateBundle.
type PeerBundleResult struct {
	PeerName           string
	IntermediateCAName string
	BundleDir          string
	IntermediateCert   string
	PeerLeafCert       string
	PeerFullchainCert  string
}

// IssuePeerIntermediateBundle issues a dedicated pathlen:0 Intermediate CA (<peerName>-ca)
// signed by the Server Root CA, signs the SBC's HTTPS leaf server certificate (<peerName>)
// with SANs for its tunnel IP, AP gateway (192.168.168.1), and loopback, stores all records
// in PKI_SwissKnife native layout, and exports a deployable bundle in pkiDir/bundles/<peerName>/.
//
// The Root CA private key NEVER enters the bundle: only the peer's Intermediate CA key (ca.key)
// and public Root CA certificate (root_ca.crt) are exported. If the SBC is ever lost or stolen,
// revoke <peerName>-ca.crt in PKI_SwissKnife.sh without affecting other SBCs or the Server.
func IssuePeerIntermediateBundle(pkiDir, peerName, clientTunIP string, extraIPs []string, force bool) (*PeerBundleResult, error) {
	if pkiDir == "" {
		pkiDir = DefaultPKIDir
	}
	if err := ValidatePKIName(peerName); err != nil {
		return nil, err
	}
	if err := EnsurePKIWorkspace(pkiDir); err != nil {
		return nil, err
	}

	rootCertPath := filepath.Join(pkiDir, "certs", DefaultRootCAName+".crt")
	rootKeyPath := filepath.Join(pkiDir, "private", DefaultRootCAName+".key")
	rootCertPEM, err := os.ReadFile(rootCertPath)
	if err != nil {
		return nil, fmt.Errorf("Root CA cert not found at %s (run 'VLX_FrameFlow_SRV pki bootstrap' first): %w", rootCertPath, err)
	}
	rootKeyPEM, err := os.ReadFile(rootKeyPath)
	if err != nil {
		return nil, fmt.Errorf("Root CA key not found at %s (run 'VLX_FrameFlow_SRV pki bootstrap' first): %w", rootKeyPath, err)
	}

	// Ensure Root CA is actually a CA cert
	if block, _ := pem.Decode(rootCertPEM); block == nil {
		return nil, errors.New("invalid Root CA PEM")
	} else if c, err := x509.ParseCertificate(block.Bytes); err != nil || !c.IsCA {
		return nil, errors.New("Root CA certificate is not a valid CA")
	}

	interName := peerName + "-ca"
	interCertPath := filepath.Join(pkiDir, "certs", interName+".crt")
	interKeyPath := filepath.Join(pkiDir, "private", interName+".key")
	interCnfPath := filepath.Join(pkiDir, "config", interName+".cnf")

	var interCertPEM, interKeyPEM []byte
	if !force && fileExists(interCertPath) && fileExists(interKeyPath) {
		interCertPEM, err = os.ReadFile(interCertPath)
		if err != nil {
			return nil, err
		}
		interKeyPEM, err = os.ReadFile(interKeyPath)
		if err != nil {
			return nil, err
		}
	} else {
		interCertPEM, interKeyPEM, err = GenerateIntermediateCA(
			rootCertPEM, rootKeyPEM,
			fmt.Sprintf("VLX_FrameFlow Intermediate CA (%s)", peerName),
			DefaultPKIOrg, DefaultPKICountry,
			0, // pathlen:0 — can sign leaf certificates only, never sub-CAs
			1825,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to generate Intermediate CA for %s: %w", peerName, err)
		}
		if err := os.WriteFile(interCertPath, interCertPEM, 0644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(interKeyPath, interKeyPEM, 0600); err != nil {
			return nil, err
		}
		interCnf := RenderOpenSSLCnf("inter", fmt.Sprintf("VLX_FrameFlow Intermediate CA (%s)", peerName), DefaultPKICountry, DefaultPKIOrg, nil, nil, 0)
		_ = os.WriteFile(interCnfPath, []byte(interCnf), 0640)
	}

	// Sign peer SBC server leaf cert with the peer's Intermediate CA
	dnsList := dedupStrings([]string{peerName, "localhost"})
	rawIPs := []string{"127.0.0.1", "::1", "192.168.168.1"}
	if strings.TrimSpace(clientTunIP) != "" {
		rawIPs = append([]string{clientTunIP}, rawIPs...)
	}
	rawIPs = append(rawIPs, extraIPs...)
	ipList := parseDedupIPs(rawIPs)

	leafPEM, fullchainPEM, leafKeyPEM, err := generateLeafCertRaw(
		interCertPEM, interKeyPEM,
		peerName, DefaultPKIOrg, DefaultPKICountry,
		[]x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		dnsList, ipList, 397,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to generate leaf cert for %s: %w", peerName, err)
	}

	leafCertPath := filepath.Join(pkiDir, "certs", peerName+".crt")
	fullchainPath := filepath.Join(pkiDir, "certs", peerName+"-fullchain.crt")
	leafKeyPath := filepath.Join(pkiDir, "private", peerName+".key")
	leafCnfPath := filepath.Join(pkiDir, "config", peerName+".cnf")

	if err := os.WriteFile(leafCertPath, leafPEM, 0644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(fullchainPath, fullchainPEM, 0644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(leafKeyPath, leafKeyPEM, 0600); err != nil {
		return nil, err
	}
	leafCnf := RenderOpenSSLCnf("server", peerName, DefaultPKICountry, DefaultPKIOrg, dnsList, ipList, -1)
	_ = os.WriteFile(leafCnfPath, []byte(leafCnf), 0640)

	// Export ready-to-copy SBC bundle (NO Root CA private key!)
	bundleDir := filepath.Join(pkiDir, "bundles", peerName)
	if err := os.MkdirAll(bundleDir, 0700); err != nil {
		return nil, err
	}
	_ = os.Chmod(bundleDir, 0700)

	caChainPEM := append(append([]byte{}, interCertPEM...), rootCertPEM...)

	bundleFiles := []struct {
		name string
		data []byte
		perm os.FileMode
	}{
		{"root_ca.crt", rootCertPEM, 0644},
		{"ca.crt", caChainPEM, 0644},
		{"ca.key", interKeyPEM, 0600},
		{"server.crt", fullchainPEM, 0644},
		{"server.key", leafKeyPEM, 0600},
	}
	for _, bf := range bundleFiles {
		dst := filepath.Join(bundleDir, bf.name)
		if err := os.WriteFile(dst, bf.data, bf.perm); err != nil {
			return nil, fmt.Errorf("failed to write bundle file %s: %w", bf.name, err)
		}
		_ = os.Chmod(dst, bf.perm)
	}

	readme := fmt.Sprintf(`VLX_FrameFlow SBC Certificate Bundle — Peer: %s
============================================================
Generated from Server Root CA (%s) via Intermediate CA (%s, pathlen:0).
The Server Root CA private key is NOT included in this bundle.

Contents:
  root_ca.crt  Public Server Root CA certificate (trust anchor)
  ca.crt       Peer Intermediate CA + Root CA chain (for SBC mTLS + local signing)
  ca.key       Peer Intermediate CA private key ONLY (0600)
  server.crt   SBC HTTPS fullchain (leaf + Intermediate CA, SANs: %s / %s)
  server.key   SBC HTTPS private key (0600)

Deploy on the SBC (Orange Pi 5 Plus / Radxa Rock 5T):
  1. Copy this folder's files to /opt/VLX_FrameFlow/certs/ on the SBC:
       scp -p %s/{root_ca.crt,ca.crt,ca.key,server.crt,server.key} frameflow@<SBC_IP>:/opt/VLX_FrameFlow/certs/
  2. Enforce ownership & permissions on the SBC:
       chmod 0644 /opt/VLX_FrameFlow/certs/*.crt
       chmod 0600 /opt/VLX_FrameFlow/certs/*.key
  3. Restart the FrameFlow Client API on the SBC (as the frameflow user):
       VLX_FrameFlow api stop && VLX_FrameFlow api start
       # (or restart your systemd --user service unit if configured)
  4. On the Server, enable strict TLS verification in /opt/VLX_FrameFlow/etc/frameflow.settings:
       ca_crt="/opt/VLX_FrameFlow/certs/ca.crt"
`, peerName, DefaultRootCAName, interName, strings.Join(dnsList, ", "), joinIPs(ipList), bundleDir)

	_ = os.WriteFile(filepath.Join(bundleDir, "README_DEPLOY.txt"), []byte(readme), 0644)

	return &PeerBundleResult{
		PeerName:           peerName,
		IntermediateCAName: interName,
		BundleDir:          bundleDir,
		IntermediateCert:   interCertPath,
		PeerLeafCert:       leafCertPath,
		PeerFullchainCert:  fullchainPath,
	}, nil
}

func joinIPs(ips []net.IP) string {
	s := make([]string, len(ips))
	for i, ip := range ips {
		s[i] = ip.String()
	}
	return strings.Join(s, ", ")
}
