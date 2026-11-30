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
