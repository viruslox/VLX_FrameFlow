package deploy

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDetectEnvironment_ServerAndClient(t *testing.T) {
	t.Run("Fresh host", func(t *testing.T) {
		isUpd, role, user := DetectEnvironment(t.TempDir(), t.TempDir())
		if isUpd || role != RoleUnknown || user != "" {
			t.Fatalf("expected fresh/unknown, got isUpdate=%v role=%q user=%q", isUpd, role, user)
		}
	})

	t.Run("Existing server host", func(t *testing.T) {
		baseDir := t.TempDir()
		systemdDir := t.TempDir()
		_ = os.MkdirAll(filepath.Join(baseDir, "bin"), 0755)
		_ = os.WriteFile(filepath.Join(baseDir, "bin", "VLX_FrameFlow_SRV"), []byte("bin"), 0755)
		_ = os.WriteFile(filepath.Join(systemdDir, "frameflow-backend.service"),
			[]byte("[Service]\nUser=ffops\nEnvironment=\"FRAMEFLOW_ROLE=SERVER\"\n"), 0644)

		isUpd, role, user := DetectEnvironment(baseDir, systemdDir)
		if !isUpd || role != RoleServer || user != "ffops" {
			t.Fatalf("expected update/server/ffops, got isUpdate=%v role=%q user=%q", isUpd, role, user)
		}
	})

	t.Run("Existing client SBC host", func(t *testing.T) {
		baseDir := t.TempDir()
		systemdDir := t.TempDir()
		_ = os.MkdirAll(filepath.Join(baseDir, "bin"), 0755)
		_ = os.MkdirAll(filepath.Join(baseDir, "etc"), 0750)
		_ = os.WriteFile(filepath.Join(baseDir, "bin", "VLX_FrameFlow"), []byte("bin"), 0755)
		_ = os.WriteFile(filepath.Join(baseDir, "etc", "frameflow.settings"), []byte("FRAMEFLOW_USER=\"sbcuser\"\n"), 0600)

		isUpd, role, user := DetectEnvironment(baseDir, systemdDir)
		if !isUpd || role != RoleClient || user != "sbcuser" {
			t.Fatalf("expected update/client/sbcuser, got isUpdate=%v role=%q user=%q", isUpd, role, user)
		}
	})
}

func TestRunDoctor_FrameFlowServer_DetectsPeersDupKeysBindsAndDrift(t *testing.T) {
	srcDir := t.TempDir()
	baseDir := t.TempDir()
	systemdDir := t.TempDir()
	sockDir := t.TempDir()
	_ = os.Chmod(sockDir, 0777)

	// Provide matching arch binary
	_ = os.MkdirAll(filepath.Join(srcDir, "build"), 0755)
	_ = os.WriteFile(filepath.Join(srcDir, "build", "VLX_FrameFlow_SRV_"+runtime.GOARCH), []byte("bin"), 0755)
	_ = os.WriteFile(filepath.Join(srcDir, "build", "vlx_frontend_"+runtime.GOARCH), []byte("bin"), 0755)

	etcDir := filepath.Join(baseDir, "etc")
	varDir := filepath.Join(baseDir, "var")
	_ = os.MkdirAll(etcDir, 0755)
	_ = os.MkdirAll(varDir, 0755)
	_ = os.Chmod(etcDir, 0755)

	_ = os.WriteFile(filepath.Join(etcDir, "frameflow.settings"), []byte("FRAMEFLOW_USER=frameflow\n"), 0644)
	_ = os.WriteFile(filepath.Join(etcDir, "frontend.settings"), []byte("bind_address=0.0.0.0\n"), 0644)
	peersYAML := `peers:
  - name: cam1
    slot: 1
    key: shared-duplicate-key
  - name: cam2
    slot: 2
    key: shared-duplicate-key
`
	_ = os.WriteFile(filepath.Join(etcDir, "peers.yaml"), []byte(peersYAML), 0644)
	_ = os.WriteFile(filepath.Join(systemdDir, "frameflow-backend.service"), []byte("[Service]\nUser=frameflow\n"), 0644)
	_ = os.WriteFile(filepath.Join(systemdDir, "frameflow-mptcp-proxy.service"), []byte("[Service]\nUser=root\n"), 0644)

	findings := RunDoctor(Options{
		Role:       RoleServer,
		SourceDir:  srcDir,
		BaseDir:    baseDir,
		SystemdDir: systemdDir,
		SocketDir:  sockDir,
	}, RoleServer, "frameflow", true)

	var lines []string
	for _, f := range findings {
		lines = append(lines, string(f.Severity)+":"+f.Message)
	}
	joined := strings.Join(lines, "\n")

	for _, want := range []string{
		"Main binary ready",
		"world-accessible",
		"expected 0600",
		"SERVER frontend.settings binds to 0.0.0.0",
		"world-readable",
		"share the same MLVPN key",
		"frameflow-backend.service differs from hardened template",
		"frameflow-mptcp-proxy.service differs from hardened template",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected doctor findings to contain %q, got:\n%s", want, joined)
		}
	}
}
