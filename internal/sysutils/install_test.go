package sysutils

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMergeKeyValueContent_OrderPreserveAndPrune(t *testing.T) {
	template := `# Header comment
KEY_ONE="default1"
# Middle comment
KEY_TWO="default2"
KEY_THREE="default3"
bkend_user1="admin"
bkend_pass1="admin"
`
	target := `KEY_ONE="custom_user_1"
OBSOLETE_KEY="should_be_removed"
KEY_THREE="custom_user_3"
bkend_user1="myadmin"
bkend_pass1="mypass"
bkend_user2="second_tier"
bkend_pass2="second_pass"
`

	merged := mergeKeyValueContent(template, target)

	if !strings.Contains(merged, `KEY_ONE="custom_user_1"`) {
		t.Errorf("expected KEY_ONE user value to be preserved, got:\n%s", merged)
	}
	if !strings.Contains(merged, `KEY_TWO="default2"`) {
		t.Errorf("expected missing KEY_TWO to be inserted from template, got:\n%s", merged)
	}
	if !strings.Contains(merged, `KEY_THREE="custom_user_3"`) {
		t.Errorf("expected KEY_THREE user value to be preserved, got:\n%s", merged)
	}
	if strings.Contains(merged, "OBSOLETE_KEY") {
		t.Errorf("expected OBSOLETE_KEY to be pruned, got:\n%s", merged)
	}
	if !strings.Contains(merged, `bkend_user2="second_tier"`) {
		t.Errorf("expected extra numbered bkend_user2 to be preserved, got:\n%s", merged)
	}

	idx1 := strings.Index(merged, "KEY_ONE=")
	idx2 := strings.Index(merged, "KEY_TWO=")
	idx3 := strings.Index(merged, "KEY_THREE=")
	if !(idx1 < idx2 && idx2 < idx3) {
		t.Errorf("expected KEY_TWO to be inserted in exact template position between KEY_ONE and KEY_THREE:\n%s", merged)
	}
}

func TestMergeConfigs_YAMLAndKeyValFiles(t *testing.T) {
	tmp := t.TempDir()

	// Test YAML merge (mediamtx.settings)
	yamlTmpl := filepath.Join(tmp, "mediamtx.template")
	yamlTgt := filepath.Join(tmp, "mediamtx.settings")
	if err := os.WriteFile(yamlTmpl, []byte("logLevel: info\napi: yes\nsrtAddress: :8890\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yamlTgt, []byte("logLevel: debug\nobsoleteFlag: yes\nsrtAddress: :9999\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := mergeConfigs(yamlTmpl, yamlTgt); err != nil {
		t.Fatalf("mergeConfigs YAML failed: %v", err)
	}
	outBytes, err := os.ReadFile(yamlTgt)
	if err != nil {
		t.Fatal(err)
	}
	out := string(outBytes)
	if !strings.Contains(out, "logLevel: debug") || !strings.Contains(out, "srtAddress: :9999") {
		t.Errorf("expected user YAML values preserved, got:\n%s", out)
	}
	if !strings.Contains(out, "api: yes") {
		t.Errorf("expected missing YAML key inserted, got:\n%s", out)
	}
	if strings.Contains(out, "obsoleteFlag") {
		t.Errorf("expected obsolete YAML key removed, got:\n%s", out)
	}

	// Verify MediaMTX merge preserves user-defined custom paths (e.g. WireGuard homecam) while still pruning obsolete top-level keys
	mtxTmpl := filepath.Join(tmp, "mediamtx_server.settings.template")
	mtxTgt := filepath.Join(tmp, "mediamtx.settings")
	if err := os.WriteFile(mtxTmpl, []byte("logLevel: info\npaths:\n  ~^wificam:\n  ~^cameraman:\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mtxTgt, []byte("logLevel: debug\nlegacyKey: true\npaths:\n  ~^cameraman:\n  ~^homecam:\n    source: publisher\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := mergeConfigs(mtxTmpl, mtxTgt); err != nil {
		t.Fatalf("mergeConfigs MediaMTX failed: %v", err)
	}
	mtxOutBytes, err := os.ReadFile(mtxTgt)
	if err != nil {
		t.Fatal(err)
	}
	mtxOut := string(mtxOutBytes)
	if !strings.Contains(mtxOut, "~^homecam:") || !strings.Contains(mtxOut, "source: publisher") {
		t.Errorf("expected custom MediaMTX path ~^homecam to be preserved, got:\n%s", mtxOut)
	}
	if !strings.Contains(mtxOut, "~^wificam:") {
		t.Errorf("expected missing template path ~^wificam to be inserted, got:\n%s", mtxOut)
	}
	if strings.Contains(mtxOut, "legacyKey") {
		t.Errorf("expected obsolete top-level key legacyKey to be pruned, got:\n%s", mtxOut)
	}
}

func TestApplyServerFrontendDefaults(t *testing.T) {
	in := "# Frontend\nbind_address=0.0.0.0\nbind_port=8080\nuse_relay=false\nclient_crt=/opt/VLX_FrameFlow/certs/frontend01.crt\n"
	out := applyServerFrontendDefaults(in)
	if !strings.Contains(out, "bind_address=127.0.0.1\n") {
		t.Errorf("expected bind_address=127.0.0.1, got:\n%s", out)
	}
	if !strings.Contains(out, "use_relay=true\n") {
		t.Errorf("expected use_relay=true, got:\n%s", out)
	}
	if !strings.Contains(out, "bind_port=8080\n") || !strings.Contains(out, "client_crt=/opt/VLX_FrameFlow/certs/frontend01.crt\n") {
		t.Errorf("expected unrelated keys preserved, got:\n%s", out)
	}
}
