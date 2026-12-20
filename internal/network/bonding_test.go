package network

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateMlvpnConfig_Client(t *testing.T) {
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "mlvpn.conf")
	err := GenerateMlvpnConfig(cfgFile, "/etc/mlvpn/mlvpn_updown.sh", "secret123", "CLIENT", "203.0.113.10")
	if err != nil {
		t.Fatalf("GenerateMlvpnConfig failed: %v", err)
	}
	data, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, `mode = "client"`) || !strings.Contains(content, `remotehost = "203.0.113.10"`) {
		t.Errorf("unexpected client mlvpn config:\n%s", content)
	}
}

func TestGenerateMlvpnConfig_Server(t *testing.T) {
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "mlvpn.conf")
	err := GenerateMlvpnConfig(cfgFile, "/etc/mlvpn/mlvpn_updown.sh", "secret123", "SERVER", "")
	if err != nil {
		t.Fatalf("GenerateMlvpnConfig failed: %v", err)
	}
	data, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, `mode = "server"`) || !strings.Contains(content, `bindport = 5080`) {
		t.Errorf("unexpected server mlvpn config:\n%s", content)
	}
}

func TestGenerateMlvpnService_Client(t *testing.T) {
	tmpDir := t.TempDir()
	svcFile := filepath.Join(tmpDir, "frameflow-mlvpn.service")
	err := GenerateMlvpnService(svcFile, "/usr/local/sbin/mlvpn", "frameflow", "/etc/mlvpn/mlvpn.conf", "CLIENT")
	if err != nil {
		t.Fatalf("GenerateMlvpnService failed: %v", err)
	}
	data, err := os.ReadFile(svcFile)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "ExecStartPost=/usr/bin/sudo /usr/sbin/ip rule add ipproto udp dport 8890 table 100") {
		t.Errorf("expected ExecStartPost policy routing rule in client service:\n%s", content)
	}
	if !strings.Contains(content, "ExecStopPost=-/usr/bin/sudo /usr/sbin/ip rule del ipproto udp dport 8890 table 100") {
		t.Errorf("expected ExecStopPost cleanup rule in client service:\n%s", content)
	}
	if !strings.Contains(content, "ExecStopPost=-/usr/bin/sudo /usr/sbin/ip route flush table 100") {
		t.Errorf("expected ExecStopPost route flush in client service:\n%s", content)
	}
}

func TestGenerateMlvpnService_Server(t *testing.T) {
	tmpDir := t.TempDir()
	svcFile := filepath.Join(tmpDir, "frameflow-mlvpn.service")
	err := GenerateMlvpnService(svcFile, "/usr/local/sbin/mlvpn", "frameflow", "/etc/mlvpn/mlvpn.conf", "SERVER")
	if err != nil {
		t.Fatalf("GenerateMlvpnService failed: %v", err)
	}
	data, err := os.ReadFile(svcFile)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	content := string(data)
	if strings.Contains(content, "table 100") {
		t.Errorf("server service should not contain client table 100 routing rules:\n%s", content)
	}
	if strings.Contains(content, "/usr/bin/sudo") {
		t.Errorf("server MLVPN unit must not invoke /usr/bin/sudo:\n%s", content)
	}
	for _, want := range []string{
		"ExecStart=/usr/local/sbin/mlvpn -u frameflow -c /etc/mlvpn/mlvpn.conf",
		"NoNewPrivileges=true",
		"ProtectSystem=strict",
		"ProtectHome=read-only",
		"PrivateTmp=true",
		"CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW CAP_SETUID CAP_SETGID CAP_SYS_CHROOT CAP_DAC_READ_SEARCH",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("server MLVPN unit missing %q:\n%s", want, content)
		}
	}
}

func TestGenerateMlvpnServerTemplateAndMptcpHardening(t *testing.T) {
	tmpDir := t.TempDir()
	tmplFile := filepath.Join(tmpDir, "frameflow-mlvpn@.service")
	if err := GenerateMlvpnServerServiceTemplate(tmplFile, "/usr/local/sbin/mlvpn", "frameflow"); err != nil {
		t.Fatalf("GenerateMlvpnServerServiceTemplate failed: %v", err)
	}
	raw, err := os.ReadFile(tmplFile)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if strings.Contains(s, "/usr/bin/sudo") {
		t.Errorf("templated server MLVPN unit must not invoke /usr/bin/sudo:\n%s", s)
	}
	for _, want := range []string{
		"NoNewPrivileges=true",
		"ProtectSystem=strict",
		"ProtectHome=read-only",
		"CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW CAP_SETUID CAP_SETGID CAP_SYS_CHROOT CAP_DAC_READ_SEARCH",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("templated server MLVPN unit missing %q:\n%s", want, s)
		}
	}

	mptcpUnit := GenerateMptcpServerService("frameflow")
	for _, want := range []string{
		"User=frameflow",
		"Group=frameflow",
		"NoNewPrivileges=true",
		"PrivateDevices=true",
		"ProtectSystem=strict",
		"CapabilityBoundingSet=",
		"SystemCallErrorNumber=EPERM",
	} {
		if !strings.Contains(mptcpUnit, want) {
			t.Errorf("server MPTCP unit missing %q:\n%s", want, mptcpUnit)
		}
	}

	// Verify ServerMlvpnUnits resolves multi-peer instances when peers.yaml is present
	suiteDir := t.TempDir()
	etcDir := filepath.Join(suiteDir, "etc")
	if err := os.MkdirAll(etcDir, 0750); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VLXsuite_DIR", suiteDir)
	if units := ServerMlvpnUnits(); len(units) != 1 || units[0] != "frameflow-mlvpn.service" {
		t.Errorf("expected fallback single unit without peers.yaml, got %v", units)
	}
	peersYAML := "peers:\n  - slot: 0\n    name: backpack-01\n    key: k0\n  - slot: 2\n    name: backpack-02\n    key: k2\n"
	if err := os.WriteFile(filepath.Join(etcDir, "peers.yaml"), []byte(peersYAML), 0640); err != nil {
		t.Fatal(err)
	}
	units := ServerMlvpnUnits()
	if len(units) != 2 || units[0] != "frameflow-mlvpn@0.service" || units[1] != "frameflow-mlvpn@2.service" {
		t.Errorf("expected multi-peer templated units, got %v", units)
	}

	dups := FindDuplicatePeerKeys([]MlvpnPeer{
		{Slot: 0, Name: "backpack-01", Key: "shared-secret"},
		{Slot: 1, Name: "backpack-02", Key: "shared-secret"},
		{Slot: 2, Name: "backpack-03", Key: "unique-secret"},
	})
	if len(dups) != 1 || len(dups["shared-secret"]) != 2 {
		t.Errorf("expected 1 duplicate key group with 2 peers, got %v", dups)
	}
}

func TestCheckMptcpKernel(t *testing.T) {
}

func TestSetupMptcpProxy(t *testing.T) {
	t.Skip("Skipping destructive setup test")
}

func TestSetupMlvpnBonding(t *testing.T) {
	t.Skip("Skipping destructive setup test")
}

func TestGetBondingStatus(t *testing.T) {
	// Simple test for get bonding status when commands fail
	status := GetBondingStatus()
	if status == "" {
		t.Errorf("GetBondingStatus() returned empty string")
	}
}
