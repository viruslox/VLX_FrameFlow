package deploy

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/viruslox/vlx_frameflow/internal/network"
	"github.com/viruslox/vlx_frameflow/internal/sysutils"
)

// GenerateServerBackendSystemdUnit renders the hardened pure-Go systemd unit
// for the VLX_FrameFlow Server API relay (VLX_FrameFlow_SRV api start).
func GenerateServerBackendSystemdUnit(suiteDir, targetUser string) string {
	if suiteDir == "" {
		suiteDir = "/opt/VLX_FrameFlow"
	}
	if targetUser == "" || targetUser == "root" {
		targetUser = "frameflow"
	}
	return fmt.Sprintf(`[Unit]
Description=VLX FrameFlow Server API Relay
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=%s
Group=%s
WorkingDirectory=%s
Environment="FRAMEFLOW_ROLE=SERVER"
Environment="VLXsuite_DIR=%s"
Environment="GIN_MODE=release"
ExecStart=%s/bin/VLX_FrameFlow_SRV api start
Restart=always
RestartSec=3

# Systemd sandboxing (hardened pure Go API relay profile)
ProtectSystem=strict
ReadWritePaths=%s/var %s/etc
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
UMask=0077
NoNewPrivileges=true
CapabilityBoundingSet=
AmbientCapabilities=
MemoryDenyWriteExecute=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
ProtectControlGroups=true
ProtectClock=true
ProtectHostname=true
RestrictNamespaces=true
RestrictRealtime=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
SystemCallArchitectures=native
SystemCallErrorNumber=EPERM
SystemCallFilter=@system-service
SystemCallFilter=~@privileged @resources

[Install]
WantedBy=multi-user.target
`, targetUser, targetUser, suiteDir, suiteDir, suiteDir, suiteDir, suiteDir)
}

// GenerateServerFrontendSystemdUnit renders the hardened pure-Go systemd unit
// for the VLX_FrameFlow Server Web Control Panel (vlx_frontend).
func GenerateServerFrontendSystemdUnit(suiteDir, targetUser string) string {
	if suiteDir == "" {
		suiteDir = "/opt/VLX_FrameFlow"
	}
	if targetUser == "" || targetUser == "root" {
		targetUser = "frameflow"
	}
	return fmt.Sprintf(`[Unit]
Description=VLX FrameFlow Web Control Panel
After=network-online.target frameflow-backend.service
Wants=network-online.target

[Service]
Type=simple
User=%s
Group=%s
WorkingDirectory=%s
Environment="VLXsuite_DIR=%s"
Environment="GIN_MODE=release"
ExecStart=%s/bin/vlx_frontend %s/etc/frontend.settings
Restart=always
RestartSec=3

# Systemd sandboxing (read-only pure Go reverse proxy)
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
UMask=0077
NoNewPrivileges=true
CapabilityBoundingSet=
AmbientCapabilities=
MemoryDenyWriteExecute=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
ProtectControlGroups=true
ProtectClock=true
ProtectHostname=true
RestrictNamespaces=true
RestrictRealtime=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
SystemCallArchitectures=native
SystemCallErrorNumber=EPERM
SystemCallFilter=@system-service
SystemCallFilter=~@privileged @resources

[Install]
WantedBy=multi-user.target
`, targetUser, targetUser, suiteDir, suiteDir, suiteDir, suiteDir)
}

// GenerateClientBackendSystemdUnit renders the systemd --user unit
// for the VLX_FrameFlow Client API on SBCs (VLX_FrameFlow api start).
func GenerateClientBackendSystemdUnit(suiteDir string) string {
	if suiteDir == "" {
		suiteDir = "/opt/VLX_FrameFlow"
	}
	return fmt.Sprintf(`[Unit]
Description=VLX FrameFlow Backend API Service

[Service]
Type=simple
WorkingDirectory=%s
Environment="VLXsuite_DIR=%s"
Environment="GIN_MODE=release"
ExecStart=%s/bin/VLX_FrameFlow api start
ExecStop=%s/bin/VLX_FrameFlow api stop
TimeoutStopSec=10
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
`, suiteDir, suiteDir, suiteDir, suiteDir)
}

// GenerateClientFrontendSystemdUnit renders the systemd --user unit
// for the VLX_FrameFlow Client Web Control Panel on SBCs (vlx_frontend).
func GenerateClientFrontendSystemdUnit(suiteDir string) string {
	if suiteDir == "" {
		suiteDir = "/opt/VLX_FrameFlow"
	}
	return fmt.Sprintf(`[Unit]
Description=VLX FrameFlow GUI

[Service]
Type=exec
WorkingDirectory=%s
Environment="VLXsuite_DIR=%s"
Environment="GIN_MODE=release"
ExecStart=%s/bin/vlx_frontend %s/etc/frontend.settings
Restart=always
RestartSec=3

[Install]
WantedBy=default.target
`, suiteDir, suiteDir, suiteDir, suiteDir)
}

// SyncClientSystemdUnitsInDir synchronizes VLX_FrameFlow Client user systemd units
// (frameflow-backend.service and frameflow-frontend.service) inside userSystemdDir
// (typically ~/.config/systemd/user).
func SyncClientSystemdUnitsInDir(suiteDir, userSystemdDir string) ([]SyncedUnitResult, error) {
	if suiteDir == "" {
		suiteDir = "/opt/VLX_FrameFlow"
	}
	var results []SyncedUnitResult
	record := func(name, path, content string) error {
		st, ch, err := SyncSystemdUnitFile(path, content)
		if err != nil {
			return fmt.Errorf("sync %s: %w", name, err)
		}
		results = append(results, SyncedUnitResult{Name: name, Path: path, Status: st, Changed: ch})
		return nil
	}
	if _, err := os.Stat(filepath.Join(suiteDir, "bin", "VLX_FrameFlow")); err == nil {
		if err := record(
			"frameflow-backend.service",
			filepath.Join(userSystemdDir, "frameflow-backend.service"),
			GenerateClientBackendSystemdUnit(suiteDir),
		); err != nil {
			return results, err
		}
	}
	if _, err := os.Stat(filepath.Join(suiteDir, "bin", "vlx_frontend")); err == nil {
		if err := record(
			"frameflow-frontend.service",
			filepath.Join(userSystemdDir, "frameflow-frontend.service"),
			GenerateClientFrontendSystemdUnit(suiteDir),
		); err != nil {
			return results, err
		}
	}
	return results, nil
}

// syncClientSystemdUnitsLive installs/updates ~/.config/systemd/user units for the
// target user on CLIENT hosts, fixes ownership, and reloads the user systemd daemon.
func syncClientSystemdUnitsLive(suiteDir, targetUser string) {
	if suiteDir == "" {
		suiteDir = "/opt/VLX_FrameFlow"
	}
	targetUser = strings.Trim(strings.TrimSpace(targetUser), "\"'")
	if targetUser == "" || targetUser == "root" {
		if detected, _ := sysutils.GetInstalledUser(); detected != "" {
			targetUser = strings.Trim(strings.TrimSpace(detected), "\"'")
		}
	}
	if targetUser == "" || targetUser == "root" {
		targetUser = "frameflow"
	}
	userSystemdDir := clientUserSystemdDir(targetUser)
	results, err := SyncClientSystemdUnitsInDir(suiteDir, userSystemdDir)
	if err != nil {
		sysutils.Warning("Client user systemd unit sync finished with error: %v", err)
	}
	anyChanged := false
	for _, r := range results {
		sysutils.Info("User systemd unit %s (%s): %s", r.Name, r.Path, r.Status)
		if r.Changed {
			anyChanged = true
		}
	}
	// Ensure ~/.config/systemd/user and unit files belong to targetUser
	_, _ = sysutils.RunCommand(10*time.Second, "chown", "-R", fmt.Sprintf("%s:%s", targetUser, targetUser), filepath.Dir(filepath.Dir(userSystemdDir)))
	if anyChanged {
		if err := runUserSystemctl(targetUser, "daemon-reload"); err != nil {
			sysutils.Warning("systemctl --user daemon-reload failed for %s: %v", targetUser, err)
		}
	}
}

// SyncSystemdUnitFile compares content against unitPath and atomically writes
// the unit file (0644) only if missing or changed.
func SyncSystemdUnitFile(unitPath, content string) (status string, changed bool, err error) {
	existing, err := os.ReadFile(unitPath)
	if err == nil {
		if string(existing) == content {
			return "unchanged", false, nil
		}
		if writeErr := writeUnitAtomic(unitPath, []byte(content)); writeErr != nil {
			return "", false, writeErr
		}
		return "updated", true, nil
	}
	if !os.IsNotExist(err) {
		return "", false, err
	}
	if err := os.MkdirAll(filepath.Dir(unitPath), 0755); err != nil {
		return "", false, err
	}
	if writeErr := writeUnitAtomic(unitPath, []byte(content)); writeErr != nil {
		return "", false, writeErr
	}
	return "created", true, nil
}

func writeUnitAtomic(unitPath string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(unitPath), ".vlx-unit-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0644); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, unitPath); err != nil {
		return err
	}
	cleanup = false
	return os.Chmod(unitPath, 0644)
}

// SyncedUnitResult reports what SyncServerSystemdUnitsInDir did for one unit.
type SyncedUnitResult struct {
	Name    string
	Path    string
	Status  string // "created", "updated", "unchanged"
	Changed bool
}

// SyncServerSystemdUnitsInDir synchronizes FrameFlow Server systemd units in systemdDir:
//   - Always creates/updates frameflow-backend.service (if VLX_FrameFlow_SRV is installed)
//     and frameflow-frontend.service (if vlx_frontend is installed).
//   - Automatically updates ALREADY-INSTALLED bonding units (frameflow-mptcp-proxy.service,
//     frameflow-mlvpn.service, frameflow-mlvpn@.service) so security/hardening updates roll out
//     on every 'VLX_FrameFlow_SRV install' without forcing a bonding reconfigure.
func SyncServerSystemdUnitsInDir(suiteDir, systemdDir, targetUser, mlvpnBin string) ([]SyncedUnitResult, error) {
	if suiteDir == "" {
		suiteDir = "/opt/VLX_FrameFlow"
	}
	if systemdDir == "" {
		systemdDir = "/etc/systemd/system"
	}
	if targetUser == "" || targetUser == "root" {
		targetUser = "frameflow"
	}
	if mlvpnBin == "" {
		mlvpnBin = "/usr/local/sbin/mlvpn"
	}

	var results []SyncedUnitResult
	record := func(name, path, content string) error {
		st, ch, err := SyncSystemdUnitFile(path, content)
		if err != nil {
			return fmt.Errorf("sync %s: %w", name, err)
		}
		results = append(results, SyncedUnitResult{Name: name, Path: path, Status: st, Changed: ch})
		return nil
	}

	if _, err := os.Stat(filepath.Join(suiteDir, "bin", "VLX_FrameFlow_SRV")); err == nil {
		if err := record(
			"frameflow-backend.service",
			filepath.Join(systemdDir, "frameflow-backend.service"),
			GenerateServerBackendSystemdUnit(suiteDir, targetUser),
		); err != nil {
			return results, err
		}
	}

	if _, err := os.Stat(filepath.Join(suiteDir, "bin", "vlx_frontend")); err == nil {
		if err := record(
			"frameflow-frontend.service",
			filepath.Join(systemdDir, "frameflow-frontend.service"),
			GenerateServerFrontendSystemdUnit(suiteDir, targetUser),
		); err != nil {
			return results, err
		}
	}

	mptcpPath := filepath.Join(systemdDir, "frameflow-mptcp-proxy.service")
	if _, err := os.Stat(mptcpPath); err == nil {
		if err := record(
			"frameflow-mptcp-proxy.service",
			mptcpPath,
			network.GenerateMptcpServerService(targetUser),
		); err != nil {
			return results, err
		}
	}

	mlvpnSinglePath := filepath.Join(systemdDir, "frameflow-mlvpn.service")
	if _, err := os.Stat(mlvpnSinglePath); err == nil {
		if tmpDir, tdErr := os.MkdirTemp("", "vlx-unit-*"); tdErr == nil {
			tmpUnit := filepath.Join(tmpDir, "frameflow-mlvpn.service")
			if genErr := network.GenerateMlvpnService(tmpUnit, mlvpnBin, targetUser, "/etc/mlvpn/mlvpn.conf", "SERVER"); genErr == nil {
				if raw, readErr := os.ReadFile(tmpUnit); readErr == nil {
					if err := record("frameflow-mlvpn.service", mlvpnSinglePath, string(raw)); err != nil {
						_ = os.RemoveAll(tmpDir)
						return results, err
					}
				}
			}
			_ = os.RemoveAll(tmpDir)
		}
	}

	mlvpnTmplPath := filepath.Join(systemdDir, "frameflow-mlvpn@.service")
	if _, err := os.Stat(mlvpnTmplPath); err == nil {
		if tmpDir, tdErr := os.MkdirTemp("", "vlx-unit-*"); tdErr == nil {
			tmpUnit := filepath.Join(tmpDir, "frameflow-mlvpn@.service")
			if genErr := network.GenerateMlvpnServerServiceTemplate(tmpUnit, mlvpnBin, targetUser); genErr == nil {
				if raw, readErr := os.ReadFile(tmpUnit); readErr == nil {
					if err := record("frameflow-mlvpn@.service", mlvpnTmplPath, string(raw)); err != nil {
						_ = os.RemoveAll(tmpDir)
						return results, err
					}
				}
			}
			_ = os.RemoveAll(tmpDir)
		}
	}

	return results, nil
}

// syncServerSystemdUnitsLive runs SyncServerSystemdUnitsInDir against systemdDir,
// reloads systemd if anything changed, and ensures /etc/shadowsocks-libev & /etc/mlvpn permissions.
func syncServerSystemdUnitsLive(suiteDir, systemdDir, targetUser string) {
	if suiteDir == "" {
		suiteDir = "/opt/VLX_FrameFlow"
	}
	if systemdDir == "" {
		systemdDir = "/etc/systemd/system"
	}
	targetUser = strings.Trim(strings.TrimSpace(targetUser), "\"'")
	if targetUser == "" || targetUser == "root" {
		if detected, _ := sysutils.GetInstalledUser(); detected != "" {
			targetUser = strings.Trim(strings.TrimSpace(detected), "\"'")
		}
	}
	if targetUser == "" || targetUser == "root" {
		targetUser = "frameflow"
	}
	mlvpnBin, _ := exec.LookPath("mlvpn")
	if mlvpnBin == "" {
		mlvpnBin = "/usr/local/sbin/mlvpn"
	}

	results, err := SyncServerSystemdUnitsInDir(suiteDir, systemdDir, targetUser, mlvpnBin)
	if err != nil {
		sysutils.Warning("Systemd unit synchronization finished with error: %v", err)
	}

	anyChanged := false
	for _, r := range results {
		sysutils.Info("Systemd unit %s (%s): %s", r.Name, r.Path, r.Status)
		if r.Changed {
			anyChanged = true
		}
	}

	// Ensure /etc/shadowsocks-libev/mptcp.json stays readable by targetUser if MPTCP is present
	if _, err := os.Stat("/etc/shadowsocks-libev/mptcp.json"); err == nil {
		_ = os.Chmod("/etc/shadowsocks-libev", 0750)
		_ = os.Chmod("/etc/shadowsocks-libev/mptcp.json", 0640)
		_, _ = sysutils.RunCommand(10*time.Second, "chown", fmt.Sprintf("root:%s", targetUser), "/etc/shadowsocks-libev", "/etc/shadowsocks-libev/mptcp.json")
	}

	// Ensure /etc/mlvpn and mlvpn_updown.sh are owned by root:root (required by mlvpn privsep
	// under hardened systemd units without sudo) if MLVPN is present on the server.
	if _, err := os.Stat("/etc/mlvpn"); err == nil {
		_ = os.Chmod("/etc/mlvpn", 0750)
		chownTargets := []string{"root:root", "/etc/mlvpn"}
		if _, err := os.Stat("/etc/mlvpn/mlvpn_updown.sh"); err == nil {
			_ = os.Chmod("/etc/mlvpn/mlvpn_updown.sh", 0700)
			chownTargets = append(chownTargets, "/etc/mlvpn/mlvpn_updown.sh")
		}
		if matches, err := filepath.Glob("/etc/mlvpn/mlvpn*.conf"); err == nil {
			for _, m := range matches {
				_ = os.Chmod(m, 0600)
				chownTargets = append(chownTargets, m)
			}
		}
		_, _ = sysutils.RunCommand(10*time.Second, "chown", chownTargets...)
	}

	if anyChanged {
		_ = exec.Command("systemctl", "daemon-reload").Run()
		for _, r := range results {
			if r.Status == "created" && (r.Name == "frameflow-backend.service" || r.Name == "frameflow-frontend.service") {
				_ = exec.Command("systemctl", "enable", r.Name).Run()
			}
		}
	}
}
