package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/viruslox/vlx_frameflow/internal/network"
	"github.com/viruslox/vlx_frameflow/internal/security"
	"github.com/viruslox/vlx_frameflow/internal/sysutils"
)

var (
	pkiRenewServer bool
	pkiExtraDNS    []string
	pkiExtraIPs    []string
	pkiPeerIP      string
	pkiForce       bool
)

func resolveSuiteDirs() (suiteDir, pkiDir, certsDir, toolDir string) {
	suiteDir = os.Getenv("VLXsuite_DIR")
	if suiteDir == "" {
		suiteDir = security.DefaultSuiteDir
	}
	pkiDir = filepath.Join(suiteDir, "pki")
	certsDir = filepath.Join(suiteDir, "certs")
	ownerUser := ""
	if os.Geteuid() == 0 {
		ownerUser = resolveFrameFlowUser()
	}
	if resolved, err := security.ResolvePKISwissKnifeDir(ownerUser); err == nil {
		toolDir = resolved
	} else {
		home, _ := os.UserHomeDir()
		toolDir = filepath.Join(home, "Projects", "PKI_SwissKnife")
	}
	return
}

func resolveFrameFlowUser() string {
	if u := strings.Trim(strings.TrimSpace(os.Getenv("FRAMEFLOW_USER")), "\"'"); u != "" {
		return u
	}
	if u, err := sysutils.GetInstalledUser(); err == nil {
		u = strings.Trim(strings.TrimSpace(u), "\"'")
		if u != "" && u != "root" {
			return u
		}
	}
	return "frameflow"
}

var pkiCmd = &cobra.Command{
	Use:   "pki",
	Short: "Manage Server Root CA, per-peer Intermediate CAs, and PKI_SwissKnife",
	Long: `Hierarchical PKI management anchored on the VLX_FrameFlow Server:
  - Root CA stays exclusively on the Server (/opt/VLX_FrameFlow/pki)
  - Server and frontend leaf certs are issued with SANs and published to /opt/VLX_FrameFlow/certs
  - Each SBC peer gets a dedicated pathlen:0 Intermediate CA bundle (never the Root CA key)
  - Full compatibility with PKI_SwissKnife.sh (inventory, verification, CRL revocation, .p12 export)`,
}

var pkiInstallCmd = &cobra.Command{
	Use:   "install",
	Short: "Install/update PKI_SwissKnife and configure its workspace for the frameflow user",
	Run: func(cmd *cobra.Command, args []string) {
		_, pkiDir, _, toolDir := resolveSuiteDirs()
		ownerUser := resolveFrameFlowUser()
		if os.Geteuid() != 0 {
			ownerUser = ""
		}

		sysutils.Info("Installing/updating PKI_SwissKnife in %s (workspace: %s)...", toolDir, pkiDir)
		if err := security.InstallPKISwissKnife(toolDir, pkiDir, ownerUser); err != nil {
			sysutils.Error("Failed to install PKI_SwissKnife: %v", err)
			os.Exit(1)
		}
		sysutils.Success("PKI_SwissKnife is installed and configured at %s", toolDir)
		fmt.Printf("  Workspace: %s\n", pkiDir)
		fmt.Printf("  Run interactive menu: VLX_FrameFlow_SRV pki menu\n")
	},
}

var pkiBootstrapCmd = &cobra.Command{
	Use:   "bootstrap",
	Short: "Idempotently initialize the Server Root CA, server.crt (with SANs), and frontend01.crt",
	Run: func(cmd *cobra.Command, args []string) {
		_, pkiDir, certsDir, _ := resolveSuiteDirs()

		extraIPs := append([]string{"10.1.10.1"}, pkiExtraIPs...)
		if peersPath := network.ServerPeersPath(); peersPath != "" {
			if peers, err := network.LoadPeers(peersPath); err == nil {
				for _, p := range peers {
					if p.ServerTunIP != "" {
						extraIPs = append(extraIPs, p.ServerTunIP)
					}
				}
			}
		}

		res, err := security.BootstrapServerPKI(pkiDir, certsDir, pkiExtraDNS, extraIPs, pkiRenewServer)
		if err != nil {
			sysutils.Error("PKI bootstrap failed: %v", err)
			os.Exit(1)
		}
		if os.Geteuid() == 0 {
			ownerUser := resolveFrameFlowUser()
			_ = security.ChownRecursive(pkiDir, ownerUser)
			_ = security.ChownRecursive(certsDir, ownerUser)
		}

		sysutils.Success("Server PKI bootstrap complete:")
		fmt.Printf("  Root CA    : %-10s (%s)\n", res.RootCAStatus, res.RootCACertPath)
		fmt.Printf("  Server TLS : %-10s (%s)\n", res.ServerStatus, res.ServerCertPath)
		fmt.Printf("  Frontend   : %-10s (%s)\n", res.FrontendStatus, res.FrontCertPath)
		fmt.Printf("  Workspace  : %s\n", pkiDir)
	},
}

var pkiIssuePeerCmd = &cobra.Command{
	Use:   "issue-peer <peer-name>",
	Short: "Issue a pathlen:0 Intermediate CA and SBC deploy bundle for a FrameFlow client peer",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		peerName := strings.TrimSpace(args[0])
		_, pkiDir, _, _ := resolveSuiteDirs()

		clientIP := strings.TrimSpace(pkiPeerIP)
		if clientIP == "" {
			if peersPath := network.ServerPeersPath(); peersPath != "" {
				if peers, err := network.LoadPeers(peersPath); err == nil {
					if p, ok := network.FindPeerByName(peers, peerName); ok {
						clientIP = p.ClientTunIP
					}
				}
			}
		}
		if clientIP == "" {
			sysutils.Error("Peer %q not found in %s and --ip was not specified. Add it to peers.yaml or pass --ip <client-tunnel-ip> (e.g. 10.1.10.2).", peerName, network.ServerPeersPath())
			os.Exit(1)
		}

		res, err := security.IssuePeerIntermediateBundle(pkiDir, peerName, clientIP, pkiExtraIPs, pkiForce)
		if err != nil {
			sysutils.Error("Failed to issue peer Intermediate CA bundle: %v", err)
			os.Exit(1)
		}
		if os.Geteuid() == 0 {
			_ = security.ChownRecursive(pkiDir, resolveFrameFlowUser())
		}

		sysutils.Success("Issued Intermediate CA (%s, pathlen:0) and SBC bundle for peer %q:", res.IntermediateCAName, res.PeerName)
		fmt.Printf("  Bundle dir  : %s\n", res.BundleDir)
		fmt.Printf("  Inter CA    : %s\n", res.IntermediateCert)
		fmt.Printf("  Fullchain   : %s\n", res.PeerFullchainCert)
		fmt.Printf("  Deploy info : %s\n", filepath.Join(res.BundleDir, "README_DEPLOY.txt"))
	},
}

var pkiMenuCmd = &cobra.Command{
	Use:   "menu",
	Short: "Launch the interactive PKI_SwissKnife.sh console (as frameflow user)",
	Run: func(cmd *cobra.Command, args []string) {
		_, pkiDir, _, toolDir := resolveSuiteDirs()
		scriptPath := filepath.Join(toolDir, "PKI_SwissKnife.sh")
		if _, err := os.Stat(scriptPath); err != nil {
			sysutils.Error("PKI_SwissKnife.sh not found at %s. Run 'VLX_FrameFlow_SRV pki install' first.", scriptPath)
			os.Exit(1)
		}

		if os.Geteuid() == 0 {
			ownerUser := resolveFrameFlowUser()
			sysutils.Info("Dropping privileges to %s to launch PKI_SwissKnife.sh...", ownerUser)
			shellCmd := fmt.Sprintf("PKI_DIR='%s' bash '%s'",
				strings.ReplaceAll(pkiDir, "'", `'\''`),
				strings.ReplaceAll(scriptPath, "'", `'\''`))
			c := exec.Command("su", "-s", "/bin/bash", ownerUser, "-c", shellCmd)
			c.Stdin = os.Stdin
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			if err := c.Run(); err != nil {
				sysutils.Error("PKI_SwissKnife exited with error: %v", err)
				os.Exit(1)
			}
			return
		}

		if err := security.LaunchPKISwissKnifeMenu(toolDir, pkiDir); err != nil {
			sysutils.Error("PKI_SwissKnife exited with error: %v", err)
			os.Exit(1)
		}
	},
}

func init() {
	pkiBootstrapCmd.Flags().BoolVar(&pkiRenewServer, "renew-server", false, "Regenerate server.crt/server.key with updated SANs even if already present")
	pkiBootstrapCmd.Flags().StringSliceVar(&pkiExtraDNS, "dns", nil, "Additional DNS SANs for server.crt")
	pkiBootstrapCmd.Flags().StringSliceVar(&pkiExtraIPs, "ip", nil, "Additional IP SANs for server.crt")

	pkiIssuePeerCmd.Flags().StringVar(&pkiPeerIP, "ip", "", "Peer client MLVPN tunnel IP (auto-resolved from etc/peers.yaml if omitted)")
	pkiIssuePeerCmd.Flags().StringSliceVar(&pkiExtraIPs, "extra-ip", nil, "Additional IP SANs for the peer SBC server certificate")
	pkiIssuePeerCmd.Flags().BoolVar(&pkiForce, "force", false, "Reissue the peer Intermediate CA key/certificate even if one already exists")

	pkiCmd.AddCommand(pkiInstallCmd, pkiBootstrapCmd, pkiIssuePeerCmd, pkiMenuCmd)
	rootCmd.AddCommand(pkiCmd)
}
