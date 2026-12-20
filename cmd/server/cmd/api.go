package cmd

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/spf13/cobra"
	"github.com/viruslox/vlx_frameflow/internal/api"
	"github.com/viruslox/vlx_frameflow/internal/config"
	"github.com/viruslox/vlx_frameflow/internal/security"
	"github.com/viruslox/vlx_frameflow/internal/sysutils"
)

var apiCmd = &cobra.Command{
	Use:   "api",
	Short: "API relay commands for Server",
}

var apiStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start the local API relay server",
	Run: func(cmd *cobra.Command, args []string) {
		if os.Geteuid() == 0 {
			fmt.Println("Error: api command must not be run as root. Please run as the dedicated user or via the vlx_frameflow alias without sudo.")
			os.Exit(1)
		}

		// This is the SERVER binary; mark the role so role-aware config loading
		// (e.g. skipping the Client-only bkend_* requirement in LoadBackendConfig)
		// behaves correctly even when invoked directly as a subcommand rather
		// than through the interactive menu.
		os.Setenv("FRAMEFLOW_ROLE", "SERVER")

		sysutils.Info("Starting local API relay server...")

		backendCfg := config.LoadBackendConfig("")

		r := gin.Default()

		relayTLS, tlsErr := security.BuildClientTLSConfig(backendCfg.CACrt, "", "")
		if tlsErr != nil {
			sysutils.Warning("Failed to load relay CA (%s): %v — falling back to unverified TLS for outbound relay", backendCfg.CACrt, tlsErr)
			relayTLS = nil
		} else if backendCfg.CACrt != "" {
			sysutils.Info("Strict TLS verification enabled for outbound SBC relay using CA: %s", backendCfg.CACrt)
		}

		tm := api.NewTicketManager()
		apiHandlers := api.NewAPI(tm)
		apiHandlers.SetRelayTarget(backendCfg.RelayClientHost, backendCfg.RelayClientPort)
		if backendCfg.RelayAuthUser != "" {
			apiHandlers.SetRelayDefaultAuth(backendCfg.RelayAuthUser, backendCfg.RelayAuthPass)
		} else if len(backendCfg.Accounts) > 0 {
			for u, p := range backendCfg.Accounts {
				apiHandlers.SetRelayDefaultAuth(u, p)
				break
			}
		}
		if relayTLS != nil {
			apiHandlers.SetRelayTLSConfig(relayTLS)
		}
		apiHandlers.RegisterRoutes(r, true) // SERVER: relay-only routes

		// WebSocket telemetry proxy (SERVER only). The SBC serves the real
		// telemetry hub at wss://<client>:<port>/ws; the Server transparently
		// tunnels the frontend's /ws upgrade there. httputil.ReverseProxy
		// natively handles the WebSocket Upgrade over the existing TLS hop, so
		// no manual frame pumping is needed. The ticket is validated on the SBC
		// (the Server is a pure tunnel), so no auth logic lives here.
		{
			clientHost := backendCfg.RelayClientHost
			if clientHost == "" {
				clientHost = "10.1.10.2"
			}
			clientPort := backendCfg.RelayClientPort
			if clientPort == "" {
				clientPort = "9090"
			}

			// Legacy single-client WS (slot 0 / RelayClientHost).
			legacyWS := api.NewClientWSProxyWithTLS(clientHost, clientPort, relayTLS)
			r.GET("/ws", func(c *gin.Context) {
				legacyWS.ServeHTTP(c.Writer, c.Request)
			})

			// Multi-client WS: resolve the peer (by name or slot) to its client
			// host per connection, reusing a cached reverse proxy per target host
			// so http.Transport connections are never leaked on every upgrade.
			var wsProxyMu sync.Mutex
			wsProxies := make(map[string]*httputil.ReverseProxy)
			getWSProxy := func(host string) *httputil.ReverseProxy {
				wsProxyMu.Lock()
				defer wsProxyMu.Unlock()
				if p, ok := wsProxies[host]; ok {
					return p
				}
				p := api.NewClientWSProxyWithTLS(host, clientPort, relayTLS)
				wsProxies[host] = p
				return p
			}
			r.GET("/ws/:id", func(c *gin.Context) {
				host, err := api.ResolvePeerClientHostByID(c.Param("id"), clientHost)
				if err != nil {
					c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
					return
				}
				// Strip the peer selector: the SBC hub serves /ws, not /ws/<id>.
				// The ticket query string is preserved.
				c.Request.URL.Path = "/ws"
				getWSProxy(host).ServeHTTP(c.Writer, c.Request)
			})
		}

		bindAddr := backendCfg.BindAddress
		port := backendCfg.BindPort
		if port == "" {
			port = "9090"
		}
		if bindAddr == "" {
			// Preserve prior default: bind loopback only when no address is set.
			bindAddr = "127.0.0.1"
		}
		addr := net.JoinHostPort(bindAddr, port)

		// Resolve cert/key/CA: prefer explicit config, else the standard install
		// location. When a cert+key are present, serve HTTPS (server-auth TLS,
		// client cert optional); otherwise fall back to plain HTTP so existing
		// local-only deployments keep working unchanged.
		certPath := backendCfg.ServerCrt
		keyPath := backendCfg.ServerKey
		var caPath string
		secDir := "/opt/VLX_FrameFlow/certs/"
		if _, err := os.Stat(secDir); os.IsNotExist(err) {
			secDir = "."
		}
		if certPath == "" {
			certPath = filepath.Join(secDir, "server.crt")
		}
		if keyPath == "" {
			keyPath = filepath.Join(secDir, "server.key")
		}
		caPath = backendCfg.CACrt
		if caPath == "" {
			caPath = filepath.Join(secDir, "ca.crt")
		}
		if _, err := os.Stat(caPath); os.IsNotExist(err) {
			caPath = "" // optional; StartServer tolerates an empty CA path
		}

		_, certErr := os.Stat(certPath)
		_, keyErr := os.Stat(keyPath)
		if certErr == nil && keyErr == nil {
			sysutils.Info("Starting HTTPS relay server on %s", addr)
			if err := api.StartServer(addr, certPath, keyPath, caPath, r); err != nil {
				sysutils.Error("Failed to start HTTPS API server: %v", err)
			}
		} else {
			sysutils.Warning("Server cert/key not found (%s / %s); falling back to plain HTTP. The frontend requires HTTPS -- generate certs to enable it.", certPath, keyPath)
			sysutils.Info("Starting local HTTP relay server on %s", addr)
			if err := api.StartLocalServer(addr, r); err != nil {
				sysutils.Error("Failed to start API server: %v", err)
			}
		}
	},
}

var apiStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Check local API relay server status",
	Run: func(cmd *cobra.Command, args []string) {
		if os.Geteuid() == 0 {
			fmt.Println("Error: api command must not be run as root. Please run as the dedicated user or via the vlx_frameflow alias without sudo.")
			os.Exit(1)
		}

		sysutils.Info("Checking local API relay server status...")
		out, _ := sysutils.RunCommand(10*time.Second, "pgrep", "-f", "[V]LX_FrameFlow_SRV.*api start")
		if out != "" {
			fmt.Println("API relay server is running")
		} else {
			fmt.Println("API relay server is not running")
		}
	},
}

var apiStopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop the local API relay server",
	Run: func(cmd *cobra.Command, args []string) {
		if os.Geteuid() == 0 {
			fmt.Println("Error: api command must not be run as root. Please run as the dedicated user or via the vlx_frameflow alias without sudo.")
			os.Exit(1)
		}

		sysutils.Info("Stopping local API relay server...")
		sysutils.RunCommand(10*time.Second, "pkill", "-f", "[V]LX_FrameFlow_SRV.*api start")
		sysutils.Success("API relay server stopped.")
	},
}

func init() {
	rootCmd.AddCommand(apiCmd)
	apiCmd.AddCommand(apiStartCmd, apiStatusCmd, apiStopCmd)
}
