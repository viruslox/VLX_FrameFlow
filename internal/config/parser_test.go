package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSettingsFile(t *testing.T) {
	tmpDir := t.TempDir()
	settingsFile := filepath.Join(tmpDir, "frameflow.settings")

	content := `# Comment line
FRAMEFLOW_USER="frameflow"
export MLVPN_SERVER_IP='10.1.10.1'
CAM_MAX_RESOLUTION=1920x1080
EMPTY_VAL=""
`
	require.NoError(t, os.WriteFile(settingsFile, []byte(content), 0600))

	settings, err := ParseSettingsFile(settingsFile)
	require.NoError(t, err)

	assert.Equal(t, "frameflow", settings["FRAMEFLOW_USER"])
	assert.Equal(t, "10.1.10.1", settings["MLVPN_SERVER_IP"])
	assert.Equal(t, "1920x1080", settings["CAM_MAX_RESOLUTION"])
	assert.Equal(t, "", settings["EMPTY_VAL"])

	assert.Equal(t, "frameflow", GetSetting(settingsFile, "FRAMEFLOW_USER"))
	assert.Equal(t, "10.1.10.1", GetSetting(settingsFile, "MLVPN_SERVER_IP"))
	assert.Equal(t, "", GetSetting(settingsFile, "NON_EXISTENT"))
}

func TestLoadSettingsMap(t *testing.T) {
	tmpDir := t.TempDir()
	etcDir := filepath.Join(tmpDir, "etc")
	require.NoError(t, os.MkdirAll(etcDir, 0755))

	settingsFile := filepath.Join(etcDir, "frameflow.settings")
	require.NoError(t, os.WriteFile(settingsFile, []byte(`SRT_URL="srt://10.1.10.1:8890"`+"\n"), 0600))

	t.Setenv("VLXsuite_DIR", tmpDir)
	settings := LoadSettingsMap("")
	assert.Equal(t, "srt://10.1.10.1:8890", settings["SRT_URL"])
}

func TestLoadBackendConfigNormalizesBareAllowedOrigins(t *testing.T) {
	tmpDir := t.TempDir()
	settingsFile := filepath.Join(tmpDir, "frameflow.settings")
	require.NoError(t, os.WriteFile(settingsFile, []byte("allowed_origins=\"127.0.0.1,https://makima.example\"\nbkend_user1=\"admin\"\nbkend_pass1=\"secret\"\n"), 0600))

	cfg := LoadBackendConfig(settingsFile)
	assert.Equal(t, []string{"http://127.0.0.1", "https://127.0.0.1", "https://makima.example"}, cfg.AllowedOrigins)
}
