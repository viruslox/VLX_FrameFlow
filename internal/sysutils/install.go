package sysutils

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/viruslox/vlx_frameflow/internal/security"
	"gopkg.in/yaml.v3"
)

var installTargetDir = "/opt/VLX_FrameFlow/bin"
var installConfigDir = "/opt/VLX_FrameFlow/etc"
var profileScriptPath = "/etc/profile.d/vlx_frameflow.sh"

// copyFile atomically copies src to dst via a sibling temp file + chmod + sync + rename.
func copyFile(src, dst string, perm os.FileMode) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if dstInfo, err := os.Stat(dst); err == nil && os.SameFile(srcInfo, dstInfo) {
		return nil
	}

	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".vlx-install-*.tmp")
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

	if _, err := io.Copy(tmp, sourceFile); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func extractKeyValKey(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	idx := strings.IndexByte(trimmed, '=')
	if idx <= 0 {
		return "", false
	}
	key := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(trimmed[:idx]), "export "))
	if key == "" || strings.ContainsAny(key, " \t:") {
		return "", false
	}
	return key, true
}

func isNumberedCredKey(key string) bool {
	for _, prefix := range []string{"bkend_user", "bkend_pass"} {
		if strings.HasPrefix(key, prefix) && len(key) > len(prefix) {
			suffix := key[len(prefix):]
			allDigits := true
			for _, ch := range suffix {
				if ch < '0' || ch > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				return true
			}
		}
	}
	return false
}

// mergeKeyValueContent reconstructs a KEY=VALUE settings file following the
// exact structure, comments, and key ordering of templateStr:
// - If a key exists in targetStr, the user's line (value) is preserved verbatim.
// - If a key is missing in targetStr, the template's default line is inserted in position.
// - Keys present in targetStr that no longer exist in templateStr are pruned
//   (except extra numbered bkend_userN/bkend_passN credential pairs, which are kept).
func mergeKeyValueContent(templateStr, targetStr string) string {
	targetLines := strings.Split(strings.ReplaceAll(targetStr, "\r\n", "\n"), "\n")
	userLinesByKey := make(map[string]string)
	var extraCredKeys []string

	for _, l := range targetLines {
		if key, ok := extractKeyValKey(l); ok {
			if _, exists := userLinesByKey[key]; !exists {
				userLinesByKey[key] = l
				if isNumberedCredKey(key) && key != "bkend_user1" && key != "bkend_pass1" {
					extraCredKeys = append(extraCredKeys, key)
				}
			}
		}
	}

	tmplLines := strings.Split(strings.ReplaceAll(templateStr, "\r\n", "\n"), "\n")
	seenInTemplate := make(map[string]bool)
	outLines := make([]string, 0, len(tmplLines)+len(extraCredKeys))

	for _, l := range tmplLines {
		if key, ok := extractKeyValKey(l); ok {
			seenInTemplate[key] = true
			if userLine, exists := userLinesByKey[key]; exists {
				outLines = append(outLines, userLine)
			} else {
				outLines = append(outLines, l)
			}
		} else {
			outLines = append(outLines, l)
		}
	}

	for _, key := range extraCredKeys {
		if !seenInTemplate[key] {
			outLines = append(outLines, userLinesByKey[key])
		}
	}

	res := strings.Join(outLines, "\n")
	if !strings.HasSuffix(res, "\n") {
		res += "\n"
	}
	return res
}

// writeFileAtomic writes data to path via a sibling temp file + atomic rename,
// tightening overly permissive modes down to defaultPerm when upgrading existing files.
func writeFileAtomic(path string, data []byte, defaultPerm os.FileMode) error {
	perm := defaultPerm
	if info, err := os.Stat(path); err == nil {
		if narrowed := info.Mode().Perm() & defaultPerm; narrowed != 0 {
			perm = narrowed
		}
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".vlx-cfg-*")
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

	if err := tmp.Chmod(perm); err != nil {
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
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// syncYAMLNodes synchronizes dest MappingNode against tmpl MappingNode in-place:
// - Reorders template keys to match tmpl
// - Inserts missing keys from tmpl at their exact template position
// - Preserves existing user scalar/sequence values untouched
// - Preserves user comments when present, otherwise adopts template comments
// - Removes obsolete keys that are no longer present in tmpl, EXCEPT inside
//   user-extensible dynamic maps (listed in preserveExtraUnder, e.g. MediaMTX "paths")
//   or when tmpl is an empty mapping.
func syncYAMLNodes(dest, tmpl *yaml.Node, preserveExtraUnder map[string]bool) {
	syncYAMLNodesRec(dest, tmpl, preserveExtraUnder, false)
}

func syncYAMLNodesRec(dest, tmpl *yaml.Node, preserveExtraUnder map[string]bool, keepExtraHere bool) {
	if dest.Kind != yaml.MappingNode || tmpl.Kind != yaml.MappingNode {
		return
	}
	if len(tmpl.Content) == 0 {
		return
	}

	destMap := make(map[string]int, len(dest.Content)/2)
	for j := 0; j+1 < len(dest.Content); j += 2 {
		destMap[dest.Content[j].Value] = j
	}

	seenInTmpl := make(map[string]bool, len(tmpl.Content)/2)
	newContent := make([]*yaml.Node, 0, len(dest.Content)+len(tmpl.Content))
	for i := 0; i+1 < len(tmpl.Content); i += 2 {
		tmplKey := tmpl.Content[i]
		tmplVal := tmpl.Content[i+1]
		seenInTmpl[tmplKey.Value] = true

		if j, found := destMap[tmplKey.Value]; found {
			dstKey := dest.Content[j]
			dstVal := dest.Content[j+1]

			if dstKey.HeadComment == "" && tmplKey.HeadComment != "" {
				dstKey.HeadComment = tmplKey.HeadComment
			}
			if dstKey.LineComment == "" && tmplKey.LineComment != "" {
				dstKey.LineComment = tmplKey.LineComment
			}
			if dstKey.FootComment == "" && tmplKey.FootComment != "" {
				dstKey.FootComment = tmplKey.FootComment
			}

			childKeepExtra := preserveExtraUnder != nil && preserveExtraUnder[tmplKey.Value]
			if tmplVal.Kind == yaml.MappingNode && dstVal.Kind == yaml.MappingNode {
				syncYAMLNodesRec(dstVal, tmplVal, preserveExtraUnder, childKeepExtra)
			} else if dstVal.LineComment == "" && tmplVal.LineComment != "" {
				dstVal.LineComment = tmplVal.LineComment
			}
			newContent = append(newContent, dstKey, dstVal)
		} else {
			newContent = append(newContent, tmplKey, tmplVal)
		}
	}

	if keepExtraHere {
		for j := 0; j+1 < len(dest.Content); j += 2 {
			k := dest.Content[j]
			if !seenInTmpl[k.Value] {
				newContent = append(newContent, k, dest.Content[j+1])
			}
		}
	}
	dest.Content = newContent
}

func mergeConfigs(templatePath, targetPath string) error {
	templateContent, err := os.ReadFile(templatePath)
	if err != nil {
		return err
	}

	targetContent, err := os.ReadFile(targetPath)
	if err != nil {
		return err
	}

	// Detect whether the template is KEY=VALUE or YAML (e.g. mediamtx_*.settings.template)
	hasKeyVal := false
	for _, l := range strings.Split(string(templateContent), "\n") {
		if _, ok := extractKeyValKey(l); ok {
			hasKeyVal = true
			break
		}
	}

	var outBytes []byte
	if hasKeyVal {
		outBytes = []byte(mergeKeyValueContent(string(templateContent), string(targetContent)))
	} else {
		var tmplNode, destNode yaml.Node
		if err := yaml.Unmarshal(templateContent, &tmplNode); err != nil {
			return err
		}
		if err := yaml.Unmarshal(targetContent, &destNode); err != nil {
			return err
		}
		if len(tmplNode.Content) > 0 && len(destNode.Content) > 0 &&
			tmplNode.Content[0].Kind == yaml.MappingNode && destNode.Content[0].Kind == yaml.MappingNode {
			if destNode.HeadComment == "" {
				destNode.HeadComment = tmplNode.HeadComment
			}
			if destNode.Content[0].HeadComment == "" {
				destNode.Content[0].HeadComment = tmplNode.Content[0].HeadComment
			}
			// Preserve user-defined dynamic entries under MediaMTX "paths" (e.g. custom WireGuard/RTMP paths)
			var dynamicMaps map[string]bool
			if strings.Contains(strings.ToLower(filepath.Base(targetPath)), "mediamtx") ||
				strings.Contains(strings.ToLower(filepath.Base(templatePath)), "mediamtx") {
				dynamicMaps = map[string]bool{"paths": true}
			}
			syncYAMLNodes(destNode.Content[0], tmplNode.Content[0], dynamicMaps)
		}
		outBytes, err = yaml.Marshal(&destNode)
		if err != nil {
			return err
		}
	}

	if err := writeFileAtomic(targetPath, outBytes, 0600); err != nil {
		return err
	}
	Info("Synchronized configuration %s with template %s", targetPath, filepath.Base(templatePath))
	return nil
}

// applyServerFrontendDefaults rewrites bind_address and use_relay for a freshly
// created SERVER frontend.settings so the relay GUI binds strictly to 127.0.0.1
// and routes through the Server relay out of the box (never called on upgrades).
func applyServerFrontendDefaults(content string) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for i, l := range lines {
		key, ok := extractKeyValKey(l)
		if !ok {
			continue
		}
		switch key {
		case "bind_address":
			lines[i] = "bind_address=127.0.0.1"
		case "use_relay":
			lines[i] = "use_relay=true"
		}
	}
	res := strings.Join(lines, "\n")
	if !strings.HasSuffix(res, "\n") {
		res += "\n"
	}
	return res
}

// ResolveArchBinary locates a built FrameFlow binary (e.g. "VLX_FrameFlow_SRV",
// "VLX_FrameFlow", or "vlx_frontend") inside sourceDir or sourceDir/build,
// preferring arch-suffixed files (_amd64 / _arm64) matching runtime.GOARCH.
func ResolveArchBinary(sourceDir, baseName string) (string, bool) {
	sfx := "_" + runtime.GOARCH
	candidates := []string{
		filepath.Join(sourceDir, "build", baseName+sfx),
		filepath.Join(sourceDir, baseName+sfx),
		filepath.Join(sourceDir, "build", baseName),
		filepath.Join(sourceDir, baseName),
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, true
		}
	}
	return "", false
}

// InstallFromDir installs/updates VLX_FrameFlow binaries, PKI, configs, service user,
// permissions, and MediaMTX from sourceDir into baseDir (default /opt/VLX_FrameFlow)
// for either the SERVER or CLIENT role. When presetUser is non-empty, it is reused
// without prompting. Returns the resolved user.
func InstallFromDir(sourceDir, baseDir string, isServer bool, presetUser string, autoYes bool) (string, error) {
	if baseDir == "" {
		baseDir = "/opt/VLX_FrameFlow"
	}
	targetBinDir := filepath.Join(baseDir, "bin")
	targetConfigDir := filepath.Join(baseDir, "etc")
	targetVarDir := filepath.Join(baseDir, "var")
	targetCertsDir := filepath.Join(baseDir, "certs")
	targetPKIDir := filepath.Join(baseDir, "pki")

	mainBinName := "VLX_FrameFlow"
	if isServer {
		mainBinName = "VLX_FrameFlow_SRV"
	}
	mainSrc, ok := ResolveArchBinary(sourceDir, mainBinName)
	if !ok {
		return "", fmt.Errorf("required binary %s (for %s) not found in %s or %s/build — run ./build.sh first",
			mainBinName, runtime.GOARCH, sourceDir, sourceDir)
	}

	// Create directories
	if err := os.MkdirAll(targetBinDir, 0755); err != nil {
		return "", fmt.Errorf("failed to create bin dir: %w", err)
	}
	if err := os.MkdirAll(targetConfigDir, 0750); err != nil {
		return "", fmt.Errorf("failed to create etc dir: %w", err)
	}
	_ = os.Chmod(targetConfigDir, 0750)

	if err := os.MkdirAll(targetVarDir, 0750); err != nil {
		return "", fmt.Errorf("failed to create var dir: %w", err)
	}
	_ = os.Chmod(targetVarDir, 0750)

	// certs/ stays 0755 so Apache (www-data) can read the public ca.crt for mTLS;
	// private keys (*.key) inside certs/ are strictly 0600.
	if err := os.MkdirAll(targetCertsDir, 0755); err != nil {
		return "", fmt.Errorf("failed to create certs dir: %w", err)
	}

	if isServer {
		// Server owns the hierarchical Root CA in PKI_SwissKnife layout (pki/) and
		// publishes public ca.crt + SAN-enabled server.crt + frontend01.crt to certs/.
		// Strictly idempotent: existing Root CA / certs on upgrades are imported & preserved.
		res, err := security.BootstrapServerPKI(targetPKIDir, targetCertsDir, nil, []string{"10.1.10.1"}, false)
		if err != nil {
			Info("Warning: Failed to bootstrap Server PKI: %v", err)
		} else {
			Info("Server PKI ready (RootCA=%s, Server=%s, Frontend=%s) in %s", res.RootCAStatus, res.ServerStatus, res.FrontendStatus, targetPKIDir)
		}
	} else {
		// SBC client fallback: preserve any server-provisioned Intermediate CA bundle in certs/;
		// only bootstrap a self-signed local CA when certs/ca.crt is absent.
		caCertPath := filepath.Join(targetCertsDir, "ca.crt")
		caKeyPath := filepath.Join(targetCertsDir, "ca.key")
		if err := security.EnsureLocalCA(caCertPath, caKeyPath); err != nil {
			Info("Warning: Failed to ensure local CA: %v", err)
		} else {
			caCertPEM, errCert := os.ReadFile(caCertPath)
			caKeyPEM, errKey := os.ReadFile(caKeyPath)
			if errCert == nil && errKey == nil {
				serverCertPath := filepath.Join(targetCertsDir, "server.crt")
				serverKeyPath := filepath.Join(targetCertsDir, "server.key")
				if _, err := os.Stat(serverCertPath); os.IsNotExist(err) {
					srvCert, srvKey, err := security.GenerateServerCert(caCertPEM, caKeyPEM)
					if err == nil {
						_ = os.WriteFile(serverCertPath, srvCert, 0644)
						_ = os.WriteFile(serverKeyPath, srvKey, 0600)
					}
				}

				clientCertPath := filepath.Join(targetCertsDir, "frontend01.crt")
				clientKeyPath := filepath.Join(targetCertsDir, "frontend01.key")
				if _, err := os.Stat(clientCertPath); os.IsNotExist(err) {
					cliCert, cliKey, err := security.GenerateClientCert(caCertPEM, caKeyPEM, "frontend01")
					if err == nil {
						_ = os.WriteFile(clientCertPath, cliCert, 0644)
						_ = os.WriteFile(clientKeyPath, cliKey, 0600)
					}
				}
			}
			Info("Tip: To join the Server hierarchical PKI, generate a peer Intermediate CA bundle on the server via 'VLX_FrameFlow_SRV pki issue-peer <name>' and copy it to %s.", targetCertsDir)
		}
	}

	// Install main binary atomically
	targetPath := filepath.Join(targetBinDir, mainBinName)
	if err := copyFile(mainSrc, targetPath, 0755); err != nil {
		return "", fmt.Errorf("failed to copy main binary: %w", err)
	}
	Info("Binary successfully installed to %s (from %s)", targetPath, mainSrc)

	// Install frontend binary if built
	if feSrc, feOK := ResolveArchBinary(sourceDir, "vlx_frontend"); feOK {
		feTgt := filepath.Join(targetBinDir, "vlx_frontend")
		if err := copyFile(feSrc, feTgt, 0755); err != nil {
			return "", fmt.Errorf("failed to copy frontend binary: %w", err)
		}
		Info("Frontend binary installed to %s (from %s)", feTgt, feSrc)
	}

	// Copy/merge configs from config/ directory
	configSearchPaths := []string{
		filepath.Join(sourceDir, "config"),
		filepath.Join(filepath.Dir(sourceDir), "config"),
		"config",
	}

	for _, searchPath := range configSearchPaths {
		if _, err := os.Stat(searchPath); err == nil {
			var userTemplate, userTarget string
			if isServer {
				userTemplate = filepath.Join(searchPath, "frameflow_srv.settings.template")
				userTarget = filepath.Join(targetConfigDir, "frameflow.settings")
			} else {
				userTemplate = filepath.Join(searchPath, "frameflow.settings.template")
				userTarget = filepath.Join(targetConfigDir, "frameflow.settings")
			}

			if _, err := os.Stat(userTemplate); err == nil {
				if _, err := os.Stat(userTarget); os.IsNotExist(err) {
					if err := copyFile(userTemplate, userTarget, 0600); err != nil {
						return "", fmt.Errorf("failed to install %s: %w", userTarget, err)
					}
					Info("Copied settings template to etc")
				} else {
					if err := mergeConfigs(userTemplate, userTarget); err != nil {
						return "", fmt.Errorf("failed to merge %s: %w", userTarget, err)
					}
				}
				_ = os.Chmod(userTarget, 0600)
			}

			frontendTemplate := filepath.Join(searchPath, "frontend.settings.template")
			frontendTarget := filepath.Join(targetConfigDir, "frontend.settings")
			if _, err := os.Stat(frontendTemplate); err == nil {
				if _, err := os.Stat(frontendTarget); os.IsNotExist(err) {
					if isServer {
						raw, readErr := os.ReadFile(frontendTemplate)
						if readErr != nil {
							return "", fmt.Errorf("failed to read %s: %w", frontendTemplate, readErr)
						}
						if err := writeFileAtomic(frontendTarget, []byte(applyServerFrontendDefaults(string(raw))), 0600); err != nil {
							return "", fmt.Errorf("failed to write %s: %w", frontendTarget, err)
						}
						Info("Copied frontend.settings.template to etc with SERVER defaults (bind_address=127.0.0.1, use_relay=true)")
					} else {
						if err := copyFile(frontendTemplate, frontendTarget, 0600); err != nil {
							return "", fmt.Errorf("failed to install %s: %w", frontendTarget, err)
						}
						Info("Copied frontend.settings.template to etc")
					}
				} else {
					if err := mergeConfigs(frontendTemplate, frontendTarget); err != nil {
						return "", fmt.Errorf("failed to merge %s: %w", frontendTarget, err)
					}
				}
				_ = os.Chmod(frontendTarget, 0600)
			}

			var mtxConfig string
			if isServer {
				mtxConfig = filepath.Join(searchPath, "mediamtx_server.settings.template")
			} else {
				mtxConfig = filepath.Join(searchPath, "mediamtx_client.settings.template")
			}
			mtxTarget := filepath.Join(targetConfigDir, "mediamtx.settings")
			if _, err := os.Stat(mtxConfig); err == nil {
				if _, err := os.Stat(mtxTarget); os.IsNotExist(err) {
					if err := copyFile(mtxConfig, mtxTarget, 0600); err != nil {
						return "", fmt.Errorf("failed to install %s: %w", mtxTarget, err)
					}
					Info("Copied %s to etc/mediamtx.settings", filepath.Base(mtxConfig))
				} else {
					if err := mergeConfigs(mtxConfig, mtxTarget); err != nil {
						return "", fmt.Errorf("failed to merge %s: %w", mtxTarget, err)
					}
				}
				_ = os.Chmod(mtxTarget, 0600)
			}

			if isServer {
				peersTemplate := filepath.Join(searchPath, "peers.yaml.template")
				peersTarget := filepath.Join(targetConfigDir, "peers.yaml")
				if _, err := os.Stat(peersTemplate); err == nil {
					if _, err := os.Stat(peersTarget); os.IsNotExist(err) {
						if err := copyFile(peersTemplate, peersTarget, 0640); err != nil {
							return "", fmt.Errorf("failed to install %s: %w", peersTarget, err)
						}
						Info("Copied peers.yaml.template to etc")
					}
					_ = os.Chmod(peersTarget, 0640)
				}
			}

			break
		}
	}

	// Append or create profile path injection
	if profileScriptPath == "/etc/profile.d/vlx_frameflow.sh" || filepath.Base(profileScriptPath) == "vlx_frameflow.sh" {
		profileContent := fmt.Sprintf("export PATH=$PATH:%s\n", targetBinDir)
		if err := os.WriteFile(profileScriptPath, []byte(profileContent), 0644); err == nil {
			Info("Injected PATH into %s", profileScriptPath)
		} else {
			Info("Warning: Failed to inject PATH: %v", err)
		}
	}

	// Resolve or prompt service user
	selectedUser := strings.TrimSpace(presetUser)
	if selectedUser == "" {
		if autoYes {
			selectedUser = "frameflow"
		} else {
			eligibleUsersOutput, err := RunCommand(10*time.Second, "awk", "-F:", "{if ($3 >= 1000 && ($7 == \"/bin/bash\" || $7 == \"/bin/zsh\")) print $1}", "/etc/passwd")
			var eligibleUsers []string
			if err == nil {
				for _, u := range strings.Split(eligibleUsersOutput, "\n") {
					u = strings.TrimSpace(u)
					if u != "" {
						eligibleUsers = append(eligibleUsers, u)
					}
				}
			}

			fmt.Println("\nAvailable non-privileged users:")
			for _, u := range eligibleUsers {
				fmt.Printf("- %s\n", u)
			}
			fmt.Print("\nCreate dedicated user (default frameflow) or use an existing user: ")

			reader := bufio.NewReader(os.Stdin)
			selectedUser, _ = reader.ReadString('\n')
			selectedUser = strings.TrimSpace(selectedUser)
			if selectedUser == "" {
				selectedUser = "frameflow"
			}
		}
	} else {
		Info("Preserving existing service user: %s", selectedUser)
	}

	if err := SetupServiceUser(selectedUser, isServer); err != nil {
		if _, lookupErr := user.Lookup(selectedUser); lookupErr != nil {
			return "", fmt.Errorf("service user %q could not be created or looked up: %w", selectedUser, err)
		}
		Info("Warning: SetupServiceUser completed with errors: %v", err)
	}

	// Only set FRAMEFLOW_USER in frameflow.settings if it is currently empty or still at default "frameflow"
	settingsPath := filepath.Join(targetConfigDir, "frameflow.settings")
	if _, err := os.Stat(settingsPath); err == nil {
		if settingsContent, err := os.ReadFile(settingsPath); err == nil {
			var newLines []string
			for _, line := range strings.Split(string(settingsContent), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "FRAMEFLOW_USER=") {
					val := strings.Trim(strings.TrimPrefix(trimmed, "FRAMEFLOW_USER="), "\"'")
					if val == "" || val == "frameflow" {
						newLines = append(newLines, fmt.Sprintf("FRAMEFLOW_USER=\"%s\"", selectedUser))
					} else {
						newLines = append(newLines, line)
					}
				} else {
					newLines = append(newLines, line)
				}
			}
			_ = writeFileAtomic(settingsPath, []byte(strings.Join(newLines, "\n")), 0600)
		}
	}

	if isServer {
		if err := os.MkdirAll("/opt/sockets", 0770); err == nil {
			_ = os.Chmod("/opt/sockets", 0770)
			_, _ = RunCommand(10*time.Second, "chown", fmt.Sprintf("%s:%s", selectedUser, selectedUser), "/opt/sockets")
		}

		Info("Installing/configuring PKI_SwissKnife in ~%s/Projects/PKI_SwissKnife...", selectedUser)
		if err := security.InstallPKISwissKnife("", targetPKIDir, selectedUser); err != nil {
			Info("Warning: PKI_SwissKnife setup skipped or incomplete (offline/git unavailable?): %v — run 'VLX_FrameFlow_SRV pki install' later.", err)
		} else {
			toolPath, _ := security.ResolvePKISwissKnifeDir(selectedUser)
			Info("PKI_SwissKnife configured at %s (workspace: %s)", toolPath, targetPKIDir)
		}
	}

	if _, err := RunCommand(10*time.Second, "chown", "-Rf", fmt.Sprintf("%s:%s", selectedUser, selectedUser), baseDir); err != nil {
		Info("Warning: Failed to set ownership for %s: %v", baseDir, err)
	}
	// Security: keep bin/ and installed binaries root-owned (0755) so the unprivileged
	// service user (which has NOPASSWD sudo for VLX_FrameFlow on SBC) cannot overwrite them.
	if _, binErr := RunCommand(10*time.Second, "chown", "-R", "root:root", targetBinDir); binErr != nil {
		Info("Warning: Failed to lock root ownership on %s: %v", targetBinDir, binErr)
	}
	_ = os.Chmod(targetBinDir, 0755)

	Info("Calling mediamtx installer...")
	if isServer {
		if _, err := RunCommand(10*time.Minute, targetPath, "mediamtx", "install"); err != nil {
			Info("Warning: Failed to run mediamtx setup via CLI: %v", err)
		}
	} else {
		if _, err := RunCommand(10*time.Minute, "sudo", "-u", selectedUser, targetPath, "mediamtx", "install"); err != nil {
			Info("Warning: Failed to run mediamtx setup via CLI: %v", err)
		}
	}

	if _, err := RunCommand(10*time.Second, "chown", "-Rf", fmt.Sprintf("%s:%s", selectedUser, selectedUser), "/opt/mediamtx/"); err != nil {
		Info("Warning: Failed to set ownership for /opt/mediamtx/: %v", err)
	}

	return selectedUser, nil
}
