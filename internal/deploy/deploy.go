package deploy

import (
	"bufio"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/viruslox/vlx_frameflow/internal/network"
	"github.com/viruslox/vlx_frameflow/internal/security"
	"github.com/viruslox/vlx_frameflow/internal/sysutils"
)

// Role identifies whether this host runs VLX_FrameFlow as Server (VPS) or Client (SBC).
type Role string

const (
	RoleUnknown Role = ""
	RoleServer  Role = "server"
	RoleClient  Role = "client"
)

// Severity classifies a pre-flight or post-flight diagnostic finding.
type Severity string

const (
	SeverityOK    Severity = "OK"
	SeverityWarn  Severity = "WARN"
	SeverityError Severity = "ERROR"
)

// Finding describes a single check result produced by the deploy doctor.
type Finding struct {
	Severity Severity
	Area     string
	Message  string
	Hint     string
}

// Options controls the standalone ./deploy binary for VLX_FrameFlow.
type Options struct {
	Role       Role
	CheckOnly  bool
	AutoYes    bool
	NoStart    bool
	SourceDir  string
	BaseDir    string
	SystemdDir string
	SocketDir  string
}

// DefaultOptions returns production defaults rooted at the executable's directory.
func DefaultOptions() Options {
	srcDir := "."
	if exe, err := os.Executable(); err == nil {
		if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil {
			exe = resolved
		}
		srcDir = filepath.Dir(exe)
		// If invoked directly from build/deploy_<arch>, resolve repo root as parent
		if filepath.Base(srcDir) == "build" {
			srcDir = filepath.Dir(srcDir)
		}
	}
	return Options{
		SourceDir:  srcDir,
		BaseDir:    "/opt/VLX_FrameFlow",
		SystemdDir: "/etc/systemd/system",
		SocketDir:  "/opt/sockets",
	}
}

// DetectEnvironment inspects baseDir and systemdDir to determine whether VLX_FrameFlow
// is already installed, which role (server vs client) is installed, and the service User=.
func DetectEnvironment(baseDir, systemdDir string) (isUpdate bool, detectedRole Role, existingUser string) {
	srvBin := filepath.Join(baseDir, "bin", "VLX_FrameFlow_SRV")
	cliBin := filepath.Join(baseDir, "bin", "VLX_FrameFlow")
	srvUnit := filepath.Join(systemdDir, "frameflow-backend.service")

	if raw, err := os.ReadFile(srvUnit); err == nil {
		isUpdate = true
		existingUser = parseSystemdUnitField(string(raw), "User")
		if strings.Contains(string(raw), "FRAMEFLOW_ROLE=SERVER") || strings.Contains(string(raw), "VLX_FrameFlow_SRV") {
			detectedRole = RoleServer
		}
	}
	if _, err := os.Stat(srvBin); err == nil {
		isUpdate = true
		detectedRole = RoleServer
	} else if _, err := os.Stat(cliBin); err == nil {
		isUpdate = true
		if detectedRole == RoleUnknown {
			detectedRole = RoleClient
		}
	}
	if existingUser == "" {
		if raw, err := os.ReadFile(filepath.Join(baseDir, "etc", "frameflow.settings")); err == nil {
			isUpdate = true
			for _, line := range strings.Split(string(raw), "\n") {
				t := strings.TrimSpace(line)
				if strings.HasPrefix(t, "FRAMEFLOW_USER=") {
					u := strings.Trim(strings.TrimPrefix(t, "FRAMEFLOW_USER="), "\"'")
					if u != "" && u != "root" {
						existingUser = u
					}
					break
				}
			}
		}
	}
	return isUpdate, detectedRole, existingUser
}

func parseSystemdUnitField(content, key string) string {
	prefix := key + "="
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
		}
	}
	return ""
}

func promptRole() Role {
	fmt.Println("\nSelect VLX_FrameFlow role for this host:")
	fmt.Println("  1) Server (VPS / Relay / Bonding Headend)")
	fmt.Println("  2) Client (SBC Field Unit — Orange Pi 5 Plus / Radxa Rock 5T)")
	reader := bufio.NewReader(os.Stdin)
	for {
		fmt.Print("Choice [1/2]: ")
		line, err := reader.ReadString('\n')
		if err != nil {
			return RoleServer
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "1", "server", "srv":
			return RoleServer
		case "2", "client", "sbc":
			return RoleClient
		default:
			fmt.Println("Please enter 1 (server) or 2 (client).")
		}
	}
}

// RunDoctor audits binaries, dependencies, permissions, peers.yaml duplicate keys,
// TLS certificates, PKI_SwissKnife, and systemd unit drift without modifying anything.
func RunDoctor(opts Options, role Role, serviceUser string, isUpdate bool) []Finding {
	var findings []Finding
	isServer := role == RoleServer

	// 1. Built binaries matching current architecture
	mainBinName := "VLX_FrameFlow"
	if isServer {
		mainBinName = "VLX_FrameFlow_SRV"
	}
	if binPath, ok := sysutils.ResolveArchBinary(opts.SourceDir, mainBinName); !ok {
		sev := SeverityError
		if opts.CheckOnly && isUpdate {
			sev = SeverityWarn
		}
		findings = append(findings, Finding{
			Severity: sev,
			Area:     "build",
			Message:  fmt.Sprintf("Binary %s (arch %s) not found in %s or %s/build", mainBinName, runtime.GOARCH, opts.SourceDir, opts.SourceDir),
			Hint:     "Run ./build.sh as a non-root user before running ./deploy as root",
		})
	} else {
		findings = append(findings, Finding{Severity: SeverityOK, Area: "build", Message: fmt.Sprintf("Main binary ready: %s", binPath)})
	}

	if fePath, ok := sysutils.ResolveArchBinary(opts.SourceDir, "vlx_frontend"); !ok {
		findings = append(findings, Finding{
			Severity: SeverityWarn,
			Area:     "build",
			Message:  fmt.Sprintf("Frontend binary vlx_frontend (arch %s) not found", runtime.GOARCH),
			Hint:     "Run ./build.sh to compile vlx_frontend",
		})
	} else {
		findings = append(findings, Finding{Severity: SeverityOK, Area: "build", Message: fmt.Sprintf("Frontend binary ready: %s", fePath)})
	}

	// 2. Environment & role-specific tools
	if _, err := exec.LookPath("systemctl"); err != nil {
		findings = append(findings, Finding{Severity: SeverityError, Area: "env", Message: "systemctl not found in PATH"})
	} else {
		findings = append(findings, Finding{Severity: SeverityOK, Area: "env", Message: "systemd available"})
	}

	if isServer {
		for _, tool := range []string{"mlvpn", "ss-server"} {
			if _, err := exec.LookPath(tool); err != nil {
				findings = append(findings, Finding{
					Severity: SeverityWarn,
					Area:     "deps",
					Message:  fmt.Sprintf("%s not found in PATH (needed if bonding is enabled)", tool),
				})
			}
		}
	} else {
		for _, tool := range []string{"ffmpeg", "v4l2-ctl", "arecord"} {
			if _, err := exec.LookPath(tool); err != nil {
				findings = append(findings, Finding{
					Severity: SeverityWarn,
					Area:     "deps",
					Message:  fmt.Sprintf("%s not found in PATH (required for SBC capture/streaming)", tool),
				})
			}
		}
	}

	if !isUpdate {
		return findings
	}

	// 3. Directory & binary ownership/permissions
	for _, sub := range []string{"etc", "var"} {
		dirPath := filepath.Join(opts.BaseDir, sub)
		if info, err := os.Stat(dirPath); err == nil {
			if info.Mode().Perm()&0007 != 0 {
				findings = append(findings, Finding{
					Severity: SeverityWarn,
					Area:     "perms",
					Message:  fmt.Sprintf("%s has world-accessible permissions %04o (expected 0750)", dirPath, info.Mode().Perm()),
					Hint:     "Will be tightened to 0750 during deploy",
				})
			}
		}
	}
	binDir := filepath.Join(opts.BaseDir, "bin")
	if info, err := os.Stat(binDir); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
			findings = append(findings, Finding{
				Severity: SeverityWarn,
				Area:     "security",
				Message:  fmt.Sprintf("%s is not owned by root (uid=%d); must be root:root 0755", binDir, st.Uid),
				Hint:     "Will be locked to root:root 0755 during deploy",
			})
		}
	}

	// 4. Settings files permissions & server bind check
	etcDir := filepath.Join(opts.BaseDir, "etc")
	for _, name := range []string{"frameflow.settings", "frontend.settings", "mediamtx.settings"} {
		p := filepath.Join(etcDir, name)
		if info, err := os.Stat(p); err == nil {
			if info.Mode().Perm()&0077 != 0 {
				findings = append(findings, Finding{
					Severity: SeverityWarn,
					Area:     "perms",
					Message:  fmt.Sprintf("%s has mode %04o (expected 0600)", p, info.Mode().Perm()),
					Hint:     "Will be tightened to 0600 during deploy",
				})
			}
		}
	}

	if isServer {
		fePath := filepath.Join(etcDir, "frontend.settings")
		if raw, err := os.ReadFile(fePath); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				t := strings.TrimSpace(line)
				if idx := strings.IndexByte(t, '='); idx > 0 && !strings.HasPrefix(t, "#") {
					k := strings.TrimSpace(t[:idx])
					v := strings.Trim(strings.TrimSpace(t[idx+1:]), "\"'")
					if k == "bind_address" && (v == "0.0.0.0" || v == "::") {
						findings = append(findings, Finding{
							Severity: SeverityWarn,
							Area:     "security",
							Message:  "SERVER frontend.settings binds to 0.0.0.0/:: (recommended: 127.0.0.1)",
							Hint:     "Set bind_address=127.0.0.1 in " + fePath,
						})
					}
				}
			}
		}

		// peers.yaml permissions + duplicate key audit
		peersPath := filepath.Join(etcDir, "peers.yaml")
		if info, err := os.Stat(peersPath); err == nil {
			if info.Mode().Perm()&0007 != 0 {
				findings = append(findings, Finding{
					Severity: SeverityWarn,
					Area:     "perms",
					Message:  fmt.Sprintf("%s is world-readable (%04o; expected 0640 frameflow:frameflow)", peersPath, info.Mode().Perm()),
					Hint:     "Will be tightened to 0640 during deploy",
				})
			}
			if reg, pErr := network.LoadPeers(peersPath); pErr != nil {
				findings = append(findings, Finding{
					Severity: SeverityError,
					Area:     "config",
					Message:  fmt.Sprintf("Invalid peers.yaml: %v", pErr),
					Hint:     "Fix YAML syntax or duplicate slots in " + peersPath,
				})
			} else {
				findings = append(findings, Finding{Severity: SeverityOK, Area: "config", Message: fmt.Sprintf("peers.yaml valid (%d peer(s))", len(reg))})
				seenKey := map[string]string{}
				for _, peer := range reg {
					if peer.Key == "" {
						continue
					}
					if prev, dup := seenKey[peer.Key]; dup {
						findings = append(findings, Finding{
							Severity: SeverityWarn,
							Area:     "security",
							Message:  fmt.Sprintf("peers.yaml: peers %q and %q share the same MLVPN key", prev, peer.Name),
							Hint:     "Assign unique MLVPN keys per peer in " + peersPath,
						})
					} else {
						seenKey[peer.Key] = peer.Name
					}
				}
			}
		}

		// /etc/mlvpn and /etc/shadowsocks-libev/mptcp.json checks
		if info, err := os.Stat("/etc/mlvpn"); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
				findings = append(findings, Finding{
					Severity: SeverityWarn,
					Area:     "perms",
					Message:  fmt.Sprintf("/etc/mlvpn is not owned by root (uid=%d; expected root:root 0750)", st.Uid),
					Hint:     "Will be corrected to root:root 0750 during deploy",
				})
			}
		}
		if info, err := os.Stat("/etc/shadowsocks-libev/mptcp.json"); err == nil {
			if info.Mode().Perm()&0007 != 0 {
				findings = append(findings, Finding{
					Severity: SeverityWarn,
					Area:     "perms",
					Message:  fmt.Sprintf("/etc/shadowsocks-libev/mptcp.json is world-readable (%04o; expected 0640)", info.Mode().Perm()),
					Hint:     "Will be tightened to 0640 during deploy",
				})
			}
		}

		// /opt/sockets check
		if opts.SocketDir != "" {
			if info, err := os.Stat(opts.SocketDir); err != nil {
				findings = append(findings, Finding{Severity: SeverityWarn, Area: "ipc", Message: fmt.Sprintf("%s missing (will be created 0770)", opts.SocketDir)})
			} else if info.Mode().Perm()&0007 != 0 {
				findings = append(findings, Finding{Severity: SeverityWarn, Area: "ipc", Message: fmt.Sprintf("%s is world-accessible (%04o; expected 0770)", opts.SocketDir, info.Mode().Perm())})
			}
		}

		// PKI_SwissKnife presence check
		effUser := serviceUser
		if effUser == "" {
			effUser = "frameflow"
		}
		if pkiDir, err := security.ResolvePKISwissKnifeDir(effUser); err == nil {
			if _, statErr := os.Stat(filepath.Join(pkiDir, "PKI_SwissKnife.sh")); statErr != nil {
				findings = append(findings, Finding{
					Severity: SeverityWarn,
					Area:     "pki",
					Message:  fmt.Sprintf("PKI_SwissKnife not yet installed at %s", pkiDir),
					Hint:     "Deploy will attempt install into ~/Projects/PKI_SwissKnife (or run VLX_FrameFlow_SRV pki install)",
				})
			} else {
				findings = append(findings, Finding{Severity: SeverityOK, Area: "pki", Message: "PKI_SwissKnife present at " + pkiDir})
			}
		}

		// Systemd unit drift check (server core + already-installed bonding units)
		checkUnitDrift(&findings, filepath.Join(opts.SystemdDir, "frameflow-backend.service"),
			GenerateServerBackendSystemdUnit(opts.BaseDir, effUser))
		if _, err := os.Stat(filepath.Join(opts.SystemdDir, "frameflow-frontend.service")); err == nil {
			checkUnitDrift(&findings, filepath.Join(opts.SystemdDir, "frameflow-frontend.service"),
				GenerateServerFrontendSystemdUnit(opts.BaseDir, effUser))
		}
		if _, err := os.Stat(filepath.Join(opts.SystemdDir, "frameflow-mptcp-proxy.service")); err == nil {
			checkUnitDrift(&findings, filepath.Join(opts.SystemdDir, "frameflow-mptcp-proxy.service"),
				network.GenerateMptcpServerService(effUser))
		}
		mlvpnBin, _ := exec.LookPath("mlvpn")
		if mlvpnBin == "" {
			mlvpnBin = "/usr/local/sbin/mlvpn"
		}
		if mlvpnPath := filepath.Join(opts.SystemdDir, "frameflow-mlvpn.service"); func() bool { _, e := os.Stat(mlvpnPath); return e == nil }() {
			if tmpDir, tdErr := os.MkdirTemp("", "vlx-doc-*"); tdErr == nil {
				tmpUnit := filepath.Join(tmpDir, "frameflow-mlvpn.service")
				if genErr := network.GenerateMlvpnService(tmpUnit, mlvpnBin, effUser, "/etc/mlvpn/mlvpn.conf", "SERVER"); genErr == nil {
					if expected, rErr := os.ReadFile(tmpUnit); rErr == nil {
						checkUnitDrift(&findings, mlvpnPath, string(expected))
					}
				}
				_ = os.RemoveAll(tmpDir)
			}
		}
		if mlvpnTmplPath := filepath.Join(opts.SystemdDir, "frameflow-mlvpn@.service"); func() bool { _, e := os.Stat(mlvpnTmplPath); return e == nil }() {
			if tmpDir, tdErr := os.MkdirTemp("", "vlx-doc-*"); tdErr == nil {
				tmpUnit := filepath.Join(tmpDir, "frameflow-mlvpn@.service")
				if genErr := network.GenerateMlvpnServerServiceTemplate(tmpUnit, mlvpnBin, effUser); genErr == nil {
					if expected, rErr := os.ReadFile(tmpUnit); rErr == nil {
						checkUnitDrift(&findings, mlvpnTmplPath, string(expected))
					}
				}
				_ = os.RemoveAll(tmpDir)
			}
		}
	} else {
		// CLIENT-specific Doctor checks: user systemd units + legacy ChatBridge GPS URL check
		effUser := serviceUser
		if effUser == "" {
			if detected, _ := sysutils.GetInstalledUser(); detected != "" && detected != "root" {
				effUser = detected
			} else {
				effUser = "frameflow"
			}
		}
		userSystemdDir := clientUserSystemdDir(effUser)
		checkUnitDrift(&findings, filepath.Join(userSystemdDir, "frameflow-backend.service"),
			GenerateClientBackendSystemdUnit(opts.BaseDir))
		if _, err := os.Stat(filepath.Join(opts.BaseDir, "bin", "vlx_frontend")); err == nil {
			checkUnitDrift(&findings, filepath.Join(userSystemdDir, "frameflow-frontend.service"),
				GenerateClientFrontendSystemdUnit(opts.BaseDir))
		}
		// Warn if frameflow.settings still points gps_target_url at the legacy ChatBridge :8000/api/gps endpoint
		ffSettings := filepath.Join(etcDir, "frameflow.settings")
		if raw, err := os.ReadFile(ffSettings); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				t := strings.TrimSpace(line)
				if strings.HasPrefix(t, "#") {
					continue
				}
				if idx := strings.IndexByte(t, '='); idx > 0 {
					k := strings.TrimSpace(t[:idx])
					v := strings.Trim(strings.TrimSpace(t[idx+1:]), "\"'")
					if strings.EqualFold(k, "gps_target_url") && strings.Contains(v, "/api/gps") {
						findings = append(findings, Finding{
							Severity: SeverityWarn,
							Area:     "config",
							Message:  fmt.Sprintf("gps_target_url (%s) points to legacy ChatBridge GPS endpoint", v),
							Hint:     "Migrate gps_target_url to VLX_PathFlow (e.g. http://<server-tun-ip>:8010/api/v1/ingest/osmand) in " + ffSettings,
						})
					}
				}
			}
		}
	}

	// 5. TLS certificate validity & expiration check (both roles)
	certsDir := filepath.Join(opts.BaseDir, "certs")
	for _, certName := range []string{"ca.crt", "server.crt", "frontend01.crt"} {
		certPath := filepath.Join(certsDir, certName)
		if raw, err := os.ReadFile(certPath); err == nil {
			block, _ := pem.Decode(raw)
			if block == nil {
				findings = append(findings, Finding{Severity: SeverityWarn, Area: "pki", Message: fmt.Sprintf("Could not decode PEM certificate %s", certPath)})
				continue
			}
			cert, parseErr := x509.ParseCertificate(block.Bytes)
			if parseErr != nil {
				findings = append(findings, Finding{Severity: SeverityWarn, Area: "pki", Message: fmt.Sprintf("Failed to parse certificate %s: %v", certPath, parseErr)})
				continue
			}
			now := time.Now()
			if now.After(cert.NotAfter) {
				findings = append(findings, Finding{
					Severity: SeverityError,
					Area:     "pki",
					Message:  fmt.Sprintf("Certificate %s EXPIRED on %s", certPath, cert.NotAfter.Format(time.RFC3339)),
					Hint:     "Re-issue certificates using VLX_FrameFlow_SRV pki",
				})
			} else if cert.NotAfter.Sub(now) < 30*24*time.Hour {
				findings = append(findings, Finding{
					Severity: SeverityWarn,
					Area:     "pki",
					Message:  fmt.Sprintf("Certificate %s expires soon (%s)", certPath, cert.NotAfter.Format("2006-01-02")),
					Hint:     "Plan certificate renewal with VLX_FrameFlow_SRV pki",
				})
			} else {
				findings = append(findings, Finding{Severity: SeverityOK, Area: "pki", Message: fmt.Sprintf("%s valid until %s", certName, cert.NotAfter.Format("2006-01-02"))})
			}
		}
	}

	return findings
}

func checkUnitDrift(findings *[]Finding, unitPath, expected string) {
	raw, err := os.ReadFile(unitPath)
	name := filepath.Base(unitPath)
	if err != nil {
		*findings = append(*findings, Finding{Severity: SeverityWarn, Area: "systemd", Message: fmt.Sprintf("%s missing (will be created)", name)})
		return
	}
	if string(raw) != expected {
		*findings = append(*findings, Finding{Severity: SeverityWarn, Area: "systemd", Message: fmt.Sprintf("%s differs from hardened template (will be updated)", name)})
	} else {
		*findings = append(*findings, Finding{Severity: SeverityOK, Area: "systemd", Message: fmt.Sprintf("%s up to date", name)})
	}
}

func printFindings(findings []Finding) (errorsCount, warnsCount int) {
	fmt.Println("\n--- Environment & Inconsistency Check (Doctor) ---")
	for _, f := range findings {
		switch f.Severity {
		case SeverityError:
			errorsCount++
		case SeverityWarn:
			warnsCount++
		}
		fmt.Printf("  [%-5s] [%-8s] %s\n", f.Severity, f.Area, f.Message)
		if f.Hint != "" && f.Severity != SeverityOK {
			fmt.Printf("                     -> %s\n", f.Hint)
		}
	}
	fmt.Printf("Summary: %d error(s), %d warning(s)\n", errorsCount, warnsCount)
	return errorsCount, warnsCount
}

func askConfirm(prompt string, autoYes bool) bool {
	if autoYes {
		fmt.Printf("%s [auto-yes]\n", prompt)
		return true
	}
	reader := bufio.NewReader(os.Stdin)
	fmt.Printf("%s [y/N]: ", prompt)
	line, err := reader.ReadString('\n')
	if err != nil {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes" || ans == "s" || ans == "si"
}

func clientUserSystemdDir(targetUser string) string {
	homeDir := filepath.Join("/home", targetUser)
	if u, err := user.Lookup(targetUser); err == nil && u.HomeDir != "" {
		homeDir = u.HomeDir
	}
	return filepath.Join(homeDir, ".config", "systemd", "user")
}

func shellQuoteArg(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func runUserSystemctl(targetUser string, args ...string) error {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shellQuoteArg(a)
	}
	cmdStr := "XDG_RUNTIME_DIR=/run/user/$(id -u) DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/$(id -u)/bus systemctl --user " + strings.Join(quoted, " ")
	return exec.Command("su", "-", targetUser, "-c", cmdStr).Run()
}

func runUserJournalctl(targetUser, unit string) string {
	cmdStr := "XDG_RUNTIME_DIR=/run/user/$(id -u) DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/$(id -u)/bus journalctl --user -u " + shellQuoteArg(unit) + " -n 20 --no-pager"
	out, _ := exec.Command("su", "-", targetUser, "-c", cmdStr).CombinedOutput()
	return string(out)
}

func isServiceActive(unit string) bool {
	return exec.Command("systemctl", "is-active", "--quiet", unit).Run() == nil
}

func isUserServiceActive(targetUser, unit string) bool {
	return runUserSystemctl(targetUser, "is-active", "--quiet", unit) == nil
}

func clientStopOrder() []string {
	return []string{
		"frameflow-frontend.service",
		"frameflow-backend.service",
		"frameflow-gps-sender.service",
		"frameflow-gpsd.service",
		"frameflow-mptcp-proxy.service",
		"frameflow-mlvpn.service",
		"frameflow-mediamtx.service",
	}
}

func stopUserServices(targetUser string, units []string) []string {
	var stopped []string
	for _, u := range units {
		if isUserServiceActive(targetUser, u) {
			fmt.Printf("Stopping user service %s (%s)...\n", u, targetUser)
			if err := runUserSystemctl(targetUser, "stop", u); err != nil {
				fmt.Printf("  Warning: failed to stop %s: %v\n", u, err)
			} else {
				stopped = append(stopped, u)
			}
		}
	}
	return stopped
}

func startAndVerifyUserServices(targetUser string, units []string) error {
	var failed []string
	for _, u := range units {
		fmt.Printf("Starting user service %s (%s)...\n", u, targetUser)
		if err := runUserSystemctl(targetUser, "start", u); err != nil {
			fmt.Printf("  [ERROR] Failed to start %s: %v\n", u, err)
			failed = append(failed, u)
		}
	}
	if len(units) > 0 {
		time.Sleep(2 * time.Second)
	}
	for _, u := range units {
		if !isUserServiceActive(targetUser, u) {
			fmt.Printf("  [ERROR] %s is NOT active after start! Last journal lines:\n", u)
			fmt.Println(runUserJournalctl(targetUser, u))
			failed = append(failed, u)
		} else {
			fmt.Printf("  [OK] %s is active.\n", u)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("one or more client user services failed to start cleanly")
	}
	return nil
}

// discoverServerStopOrder lists ALL FrameFlow Server services in safe reverse stop order
// (including every active multi-peer frameflow-mlvpn@*.service instance).
func discoverServerStopOrder() []string {
	units := []string{
		"frameflow-frontend.service",
		"frameflow-backend.service",
		"frameflow-server.service",
		"frameflow-mptcp-proxy.service",
		"frameflow-mlvpn.service",
	}

	seen := map[string]bool{}
	for _, u := range units {
		seen[u] = true
	}

	// Discover instantiated MLVPN units both from peers.yaml and from live systemd state
	for _, inst := range network.ServerMlvpnUnits() {
		if !seen[inst] {
			seen[inst] = true
			units = append(units, inst)
		}
	}
	if out, err := exec.Command("systemctl", "list-units", "--type=service", "--state=active", "--no-legend", "--plain", "frameflow-mlvpn@*").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) > 0 && strings.HasPrefix(fields[0], "frameflow-mlvpn@") && !seen[fields[0]] {
				seen[fields[0]] = true
				units = append(units, fields[0])
			}
		}
	}

	units = append(units, "frameflow-mediamtx.service")
	return units
}

func stopServices(units []string) []string {
	var stopped []string
	for _, u := range units {
		if isServiceActive(u) {
			fmt.Printf("Stopping %s...\n", u)
			if err := exec.Command("systemctl", "stop", u).Run(); err != nil {
				fmt.Printf("  Warning: failed to stop %s: %v\n", u, err)
			} else {
				stopped = append(stopped, u)
			}
		}
	}
	return stopped
}

func startAndVerifyServices(units []string) error {
	var failed []string
	for _, u := range units {
		fmt.Printf("Starting %s...\n", u)
		if err := exec.Command("systemctl", "start", u).Run(); err != nil {
			fmt.Printf("  [ERROR] Failed to start %s: %v\n", u, err)
			failed = append(failed, u)
		}
	}
	if len(units) > 0 {
		time.Sleep(2 * time.Second)
	}
	for _, u := range units {
		if !isServiceActive(u) {
			fmt.Printf("  [ERROR] %s is NOT active after start! Last journal lines:\n", u)
			out, _ := exec.Command("journalctl", "-u", u, "-n", "20", "--no-pager").CombinedOutput()
			fmt.Println(string(out))
			failed = append(failed, u)
		} else {
			fmt.Printf("  [OK] %s is active.\n", u)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("one or more services failed to start cleanly")
	}
	return nil
}

// Run executes the full unified 5-stage deploy workflow for VLX_FrameFlow (Server or Client).
func Run(opts Options) error {
	fmt.Println("====================================================")
	fmt.Println("  VLX_FrameFlow — Unified Deploy & Doctor")
	fmt.Println("====================================================")

	if os.Geteuid() != 0 {
		return fmt.Errorf("deploy must be run as root (switch to root with 'su -' and run /path/to/VLX_FrameFlow/deploy)")
	}

	isUpdate, detectedRole, existingUser := DetectEnvironment(opts.BaseDir, opts.SystemdDir)

	role := opts.Role
	if role == RoleUnknown {
		role = detectedRole
	} else if detectedRole != RoleUnknown && role != detectedRole {
		fmt.Printf("[WARN] Explicit --role %s overrides detected existing installation role (%s)!\n",
			strings.ToUpper(string(role)), strings.ToUpper(string(detectedRole)))
	}
	if role == RoleUnknown {
		if opts.CheckOnly || opts.AutoYes {
			return fmt.Errorf("could not auto-detect role (fresh host); specify --role server or --role client")
		}
		role = promptRole()
	}

	modeLabel := "INSTALL"
	if isUpdate {
		modeLabel = "UPDATE"
	}
	fmt.Printf("Detected mode: %s | Role: %s | Arch: %s | Target: %s\n",
		modeLabel, strings.ToUpper(string(role)), runtime.GOARCH, opts.BaseDir)
	if existingUser != "" {
		fmt.Printf("Detected service user: %s\n", existingUser)
	}

	preFindings := RunDoctor(opts, role, existingUser, isUpdate)
	errCount, _ := printFindings(preFindings)

	if opts.CheckOnly {
		if errCount > 0 {
			return fmt.Errorf("doctor found %d error(s)", errCount)
		}
		return nil
	}
	if errCount > 0 {
		return fmt.Errorf("cannot proceed: resolve the %d [ERROR] item(s) above first", errCount)
	}

	isServer := role == RoleServer
	var stopOrder []string
	clientUser := existingUser
	if clientUser == "" {
		if detected, _ := sysutils.GetInstalledUser(); detected != "" && detected != "root" {
			clientUser = detected
		} else {
			clientUser = "frameflow"
		}
	}
	if isServer {
		stopOrder = discoverServerStopOrder()
	} else {
		stopOrder = clientStopOrder()
	}

	activeBefore := []string{}
	for _, u := range stopOrder {
		if isServer {
			if isServiceActive(u) {
				activeBefore = append(activeBefore, u)
			}
		} else if isUpdate {
			if isUserServiceActive(clientUser, u) {
				activeBefore = append(activeBefore, u)
			}
		}
	}

	fmt.Println("\n--- Deployment Plan ---")
	fmt.Printf("  Action:          %s (%s) into %s\n", modeLabel, strings.ToUpper(string(role)), opts.BaseDir)
	if len(activeBefore) > 0 {
		fmt.Printf("  Stop before:     %s\n", strings.Join(activeBefore, ", "))
	}
	if isServer {
		fmt.Println("  Update/Install:  arch-matched binaries, PKI, merged *.settings (0600), peers.yaml (0640), hardened systemd units")
	} else {
		fmt.Println("  Update/Install:  arch-matched binaries, merged *.settings (0600), user systemd units (~/.config/systemd/user/)")
	}
	if !opts.NoStart {
		fmt.Println("  After deploy:    reload systemd, restart all previously active services & verify health")
	}

	if !askConfirm(fmt.Sprintf("\nProceed with VLX_FrameFlow %s (%s)?", modeLabel, strings.ToUpper(string(role))), opts.AutoYes) {
		fmt.Println("Aborted by user.")
		return nil
	}

	// Stage 3: Stop ALL FrameFlow services before updating binaries/configs/units
	wasActive := map[string]bool{}
	if isUpdate {
		fmt.Println("\n--- Stopping All Active FrameFlow Services ---")
		if isServer {
			for _, u := range stopServices(stopOrder) {
				wasActive[u] = true
			}
		} else {
			for _, u := range stopUserServices(clientUser, stopOrder) {
				wasActive[u] = true
			}
		}
	}

	// Stage 4: Atomic install/update
	fmt.Println("\n--- Installing / Updating Files ---")
	selectedUser, err := sysutils.InstallFromDir(opts.SourceDir, opts.BaseDir, isServer, existingUser, opts.AutoYes)
	if err != nil {
		return err
	}

	if isServer {
		syncServerSystemdUnitsLive(opts.BaseDir, opts.SystemdDir, selectedUser)
	} else {
		syncClientSystemdUnitsLive(opts.BaseDir, selectedUser)
	}

	// Stage 5: Post-flight Doctor + Start Services
	fmt.Println("\n--- Post-Deploy Verification ---")
	postFindings := RunDoctor(opts, role, selectedUser, true)
	printFindings(postFindings)

	if opts.NoStart {
		fmt.Println("\nSkipping service start (--no-start).")
		return nil
	}

	if isServer {
		// Start in reverse of stopOrder (mediamtx -> mlvpn* -> mptcp -> server -> backend -> frontend)
		var toStart []string
		if isUpdate && len(wasActive) > 0 {
			for i := len(stopOrder) - 1; i >= 0; i-- {
				u := stopOrder[i]
				if wasActive[u] {
					toStart = append(toStart, u)
				}
			}
		} else {
			toStart = []string{"frameflow-backend.service"}
			if _, err := os.Stat(filepath.Join(opts.SystemdDir, "frameflow-frontend.service")); err == nil {
				toStart = append(toStart, "frameflow-frontend.service")
			}
		}
		if len(toStart) > 0 {
			fmt.Println("\n--- Starting Services ---")
			if err := startAndVerifyServices(toStart); err != nil {
				return err
			}
		}
	} else {
		var toStart []string
		if isUpdate && len(wasActive) > 0 {
			for i := len(stopOrder) - 1; i >= 0; i-- {
				if wasActive[stopOrder[i]] {
					toStart = append(toStart, stopOrder[i])
				}
			}
		} else {
			toStart = []string{"frameflow-backend.service"}
			if _, err := os.Stat(filepath.Join(clientUserSystemdDir(selectedUser), "frameflow-frontend.service")); err == nil {
				toStart = append(toStart, "frameflow-frontend.service")
			}
		}
		if len(toStart) > 0 {
			fmt.Println("\n--- Starting Client User Services ---")
			if err := startAndVerifyUserServices(selectedUser, toStart); err != nil {
				return err
			}
		}
	}

	fmt.Printf("\nVLX_FrameFlow %s (%s) completed successfully!\n", modeLabel, strings.ToUpper(string(role)))
	return nil
}
