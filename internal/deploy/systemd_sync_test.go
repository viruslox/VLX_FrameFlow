package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncServerSystemdUnitsInDir_CreatesUpdatesAndIdempotent(t *testing.T) {
	tmp := t.TempDir()
	suiteDir := filepath.Join(tmp, "VLX_FrameFlow")
	systemdDir := filepath.Join(tmp, "systemd")

	if err := os.MkdirAll(filepath.Join(suiteDir, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(systemdDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(suiteDir, "bin", "VLX_FrameFlow_SRV"), []byte("bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(suiteDir, "bin", "vlx_frontend"), []byte("bin"), 0755); err != nil {
		t.Fatal(err)
	}

	// Simulate an outdated pre-hardening MPTCP unit and MLVPN template unit on disk
	legacyMptcp := "[Unit]\nDescription=Old\n[Service]\nExecStart=mptcpize run ss-server -c /etc/shadowsocks-libev/mptcp.json\n"
	legacyMlvpn := "[Unit]\nDescription=Old\n[Service]\nExecStart=/usr/bin/sudo /usr/local/sbin/mlvpn -u frameflow -c /etc/mlvpn/mlvpn%i.conf\n"
	if err := os.WriteFile(filepath.Join(systemdDir, "frameflow-mptcp-proxy.service"), []byte(legacyMptcp), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(systemdDir, "frameflow-mlvpn@.service"), []byte(legacyMlvpn), 0644); err != nil {
		t.Fatal(err)
	}

	// First sync: creates backend + frontend, updates outdated mptcp + mlvpn@
	res1, err := SyncServerSystemdUnitsInDir(suiteDir, systemdDir, "frameflow", "/usr/local/sbin/mlvpn")
	if err != nil {
		t.Fatalf("SyncServerSystemdUnitsInDir failed: %v", err)
	}
	byName := make(map[string]SyncedUnitResult, len(res1))
	for _, r := range res1 {
		byName[r.Name] = r
	}
	if byName["frameflow-backend.service"].Status != "created" {
		t.Errorf("expected backend created, got %+v", byName["frameflow-backend.service"])
	}
	if byName["frameflow-frontend.service"].Status != "created" {
		t.Errorf("expected frontend created, got %+v", byName["frameflow-frontend.service"])
	}
	if byName["frameflow-mptcp-proxy.service"].Status != "updated" {
		t.Errorf("expected mptcp updated, got %+v", byName["frameflow-mptcp-proxy.service"])
	}
	if byName["frameflow-mlvpn@.service"].Status != "updated" {
		t.Errorf("expected mlvpn@ updated, got %+v", byName["frameflow-mlvpn@.service"])
	}
	if _, exists := byName["frameflow-mlvpn.service"]; exists {
		t.Errorf("non-existent legacy single mlvpn unit should not be created unexpectedly")
	}

	// Verify hardened content written to disk
	mptcpRaw, _ := os.ReadFile(filepath.Join(systemdDir, "frameflow-mptcp-proxy.service"))
	if !strings.Contains(string(mptcpRaw), "User=frameflow") || !strings.Contains(string(mptcpRaw), "SystemCallErrorNumber=EPERM") {
		t.Errorf("expected hardened MPTCP unit, got:\n%s", string(mptcpRaw))
	}
	mlvpnRaw, _ := os.ReadFile(filepath.Join(systemdDir, "frameflow-mlvpn@.service"))
	if strings.Contains(string(mlvpnRaw), "/usr/bin/sudo") || !strings.Contains(string(mlvpnRaw), "NoNewPrivileges=true") ||
		!strings.Contains(string(mlvpnRaw), "ProtectHome=read-only") || !strings.Contains(string(mlvpnRaw), "CAP_DAC_READ_SEARCH") {
		t.Errorf("expected sudo-less hardened MLVPN template, got:\n%s", string(mlvpnRaw))
	}
	backendRaw, _ := os.ReadFile(filepath.Join(systemdDir, "frameflow-backend.service"))
	for _, want := range []string{
		`Environment="GIN_MODE=release"`,
		"ReadWritePaths=" + filepath.Join(suiteDir, "var") + " " + filepath.Join(suiteDir, "etc"),
		"MemoryDenyWriteExecute=true",
		"SystemCallErrorNumber=EPERM",
	} {
		if !strings.Contains(string(backendRaw), want) {
			t.Errorf("expected hardened backend unit with %q, got:\n%s", want, string(backendRaw))
		}
	}
	frontendRaw, _ := os.ReadFile(filepath.Join(systemdDir, "frameflow-frontend.service"))
	if !strings.Contains(string(frontendRaw), `Environment="GIN_MODE=release"`) {
		t.Errorf("expected frontend unit with GIN_MODE=release, got:\n%s", string(frontendRaw))
	}
	if strings.Contains(string(frontendRaw), "ReadWritePaths=") {
		t.Errorf("frontend unit should remain read-only without ReadWritePaths, got:\n%s", string(frontendRaw))
	}

	// Second sync must be strictly idempotent (all unchanged)
	res2, err := SyncServerSystemdUnitsInDir(suiteDir, systemdDir, "frameflow", "/usr/local/sbin/mlvpn")
	if err != nil {
		t.Fatalf("second sync failed: %v", err)
	}
	for _, r := range res2 {
		if r.Status != "unchanged" || r.Changed {
			t.Errorf("expected %s unchanged on second sync, got %+v", r.Name, r)
		}
	}
}

func TestSyncClientSystemdUnitsInDir(t *testing.T) {
	suiteDir := t.TempDir()
	userSysDir := filepath.Join(t.TempDir(), "user")
	if err := os.MkdirAll(filepath.Join(suiteDir, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(suiteDir, "bin", "VLX_FrameFlow"), []byte("bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(suiteDir, "bin", "vlx_frontend"), []byte("fe"), 0755); err != nil {
		t.Fatal(err)
	}

	res, err := SyncClientSystemdUnitsInDir(suiteDir, userSysDir)
	if err != nil {
		t.Fatalf("SyncClientSystemdUnitsInDir failed: %v", err)
	}
	if len(res) != 2 {
		t.Fatalf("expected 2 synced client units, got %d", len(res))
	}
	for _, r := range res {
		if r.Status != "created" || !r.Changed {
			t.Errorf("expected created/changed for %s, got %+v", r.Name, r)
		}
	}
}
