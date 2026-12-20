package main

import (
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/viruslox/vlx_frameflow/internal/config"
	"github.com/viruslox/vlx_frameflow/internal/network"
	"github.com/viruslox/vlx_frameflow/internal/security"
	"github.com/viruslox/vlx_frameflow/internal/ui"
)

// This frontend is installed alongside VLX_FrameFlow_SRV and sits behind an
// Apache reverse proxy that terminates browser TLS. Each remote FrameFlow
// client is addressed by its coherent name: the browser calls
// https://<server>/<client-name>/..., and this binary owns all name routing.
//
// The embedded SPA uses a relative Vite base, so serving it under
// /<client-name>/ automatically prefixes every call it makes -- config, API,
// ticket, assets, and the WebSocket URL. This binary strips the name, forwards
// API/WS to the Server relay addressed by that name (/api/v1/peer/<name>/... and
// /ws/<name>), and serves the SPA for everything else. A name is mandatory:
// there is no unnamed root frontend.

func main() {
	customPath := ""
	if len(os.Args) > 1 {
		customPath = os.Args[1]
	}
	cfg := config.LoadConfig(customPath)

	r := gin.Default()

	// Health check (unauthenticated, not client-scoped).
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// Reverse proxy to the Server relay, reused for both API and WS.
	targetURL, err := url.Parse(fmt.Sprintf("https://%s:%s", cfg.BackendAddr, cfg.BackendPort))
	if err != nil {
		log.Fatalf("Failed to parse backend URL: %v", err)
	}
	tlsCfg, err := security.BuildClientTLSConfig(cfg.CACrt, cfg.ClientCrt, cfg.ClientKey)
	if err != nil {
		log.Fatalf("Failed to build backend TLS config: %v", err)
	}
	if cfg.CACrt != "" {
		log.Printf("Strict TLS verification enabled for backend using CA: %s", cfg.CACrt)
	}
	proxy := newBackendProxy(targetURL, tlsCfg, cfg.UseRelay)
	backendAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("%s:%s", cfg.BackendUser, cfg.BackendPass)))

	d := &dispatcher{cfg: cfg, proxy: proxy, backendAuth: backendAuth}

	// Only /health is an explicit route; all client-scoped traffic flows through
	// the dispatcher via NoRoute. This sidesteps gin's inability to host a
	// top-level :client param beside static routes.
	r.NoRoute(d.handle)

	bindAddr := fmt.Sprintf("%s:%s", cfg.BindAddress, cfg.BindPort)
	log.Printf("Starting frontend server on %s", bindAddr)
	srv := &http.Server{
		Addr:              bindAddr,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("Frontend server failed to start: %v", err)
	}
}

type dispatcher struct {
	cfg         *config.FrontendConfig
	proxy       *httputil.ReverseProxy
	backendAuth string
}

// isSameOriginRequest reports whether the incoming request's Origin header
// matches the Host the browser connected to. In relay mode (behind Apache on
// loopback), X-Forwarded-Host is also checked if ProxyPreserveHost is off.
func isSameOriginRequest(r *http.Request, trustForwardedHost bool) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	originURL, err := url.Parse(origin)
	if err != nil || originURL.Host == "" {
		return false
	}
	if strings.EqualFold(originURL.Host, r.Host) {
		return true
	}
	if trustForwardedHost {
		if xfh := r.Header.Get("X-Forwarded-Host"); xfh != "" {
			firstHost := strings.TrimSpace(strings.Split(xfh, ",")[0])
			if firstHost != "" && strings.EqualFold(originURL.Host, firstHost) {
				return true
			}
		}
	}
	return false
}

// newBackendProxy creates the reverse proxy to the local Client API or Server
// relay. Because r.Host is rewritten to targetURL.Host (e.g. 127.0.0.1:9090),
// a same-origin browser request (e.g. http://192.168.0.18:8080 -> /api/* or /ws)
// would otherwise look cross-origin to the backend's CORS and WebSocket Origin
// checks. Same-origin Origin headers are verified against the incoming Host and
// stripped; cross-origin Origin headers are preserved so the backend enforces
// allowed_origins and rejects untrusted origins with 403.
func newBackendProxy(targetURL *url.URL, tlsCfg *tls.Config, useRelay bool) *httputil.ReverseProxy {
	proxy := httputil.NewSingleHostReverseProxy(targetURL)
	origDirector := proxy.Director
	proxy.Director = func(r *http.Request) {
		if isSameOriginRequest(r, useRelay) {
			r.Header.Del("Origin")
		}
		origDirector(r)
		r.Host = targetURL.Host
	}
	proxy.Transport = &http.Transport{
		TLSNextProto:    make(map[string]func(authority string, c *tls.Conn) http.RoundTripper),
		TLSClientConfig: tlsCfg,
	}
	return proxy
}

func (d *dispatcher) handle(c *gin.Context) {
	if !d.cfg.UseRelay {
		rest := c.Request.URL.Path

		switch {
		case rest == "/config":
			if !d.requireBrowserAuth(c) {
				return
			}
			c.JSON(http.StatusOK, gin.H{"use_relay": false})

		case rest == "/ws":
			c.Request.Header.Set("Authorization", d.backendAuth)
			c.Request.URL.Path = "/ws"
			d.proxy.ServeHTTP(c.Writer, c.Request)

		case strings.HasPrefix(rest, "/api/"):
			if !d.requireBrowserAuth(c) {
				return
			}
			c.Request.Header.Set("Authorization", d.backendAuth)
			d.proxy.ServeHTTP(c.Writer, c.Request)

		default:
			if !d.requireBrowserAuth(c) {
				return
			}
			ui.ServeSPA(c, rest)
		}
		return
	}

	name, rest := splitClient(c.Request.URL.Path)

	// In relay mode, opening the root "/" renders a peer selector landing page
	// (or redirects directly when exactly one peer is configured).
	if name == "" {
		if !d.requireBrowserAuth(c) {
			return
		}
		peers := getKnownPeers()
		if len(peers) == 1 {
			c.Redirect(http.StatusFound, "/"+peers[0].Name+"/")
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(renderPeerSelectorHTML(peers)))
		return
	}

	// WebSocket upgrades carry single-use SBC tickets rather than browser Basic Auth.
	// Every other route (including peer existence checks and /config) requires browser auth
	// first so unauthenticated callers cannot enumerate configured peer names.
	if rest != "/ws" {
		if !d.requireBrowserAuth(c) {
			return
		}
	}

	// The name must be a configured client. Validating here lets us reject
	// unknown clients cleanly instead of serving a control panel that would
	// then 404 on every API call.
	if !isKnownClient(name) {
		c.String(http.StatusNotFound, "Unknown client")
		return
	}

	// Trailing-slash redirect: the relative-base SPA only resolves its
	// sub-paths correctly when served from /<name>/ (with the slash).
	if rest == "" {
		target := "/" + name + "/"
		if q := c.Request.URL.RawQuery; q != "" {
			target += "?" + q
		}
		c.Redirect(http.StatusMovedPermanently, target)
		return
	}

	switch {
	case rest == "/config":
		// Client-scoped access is inherently relay mode (the client is remote),
		// so advertise relay regardless of local config.
		c.JSON(http.StatusOK, gin.H{"use_relay": true})

	case rest == "/ws":
		// WebSocket: unauthenticated at the frontend (the ticket is validated on
		// the SBC); forwarded to the Server relay addressed by name.
		c.Request.Header.Set("Authorization", d.backendAuth)
		c.Request.URL.Path = "/ws/" + name
		d.proxy.ServeHTTP(c.Writer, c.Request)

	case strings.HasPrefix(rest, "/api/"):
		c.Request.Header.Set("Authorization", d.backendAuth)
		c.Request.URL.Path = rewriteAPIByName(rest, name)
		d.proxy.ServeHTTP(c.Writer, c.Request)

	default:
		ui.ServeSPA(c, rest)
	}
}

// requireBrowserAuth enforces the frontend BasicAuth for browser-facing routes.
// Fails closed if auth credentials are empty in configuration.
func (d *dispatcher) requireBrowserAuth(c *gin.Context) bool {
	if d.cfg.AuthUser == "" || d.cfg.AuthPass == "" {
		c.Header("WWW-Authenticate", `Basic realm="VLX FrameFlow"`)
		c.AbortWithStatus(http.StatusUnauthorized)
		return false
	}
	u, p, ok := c.Request.BasicAuth()
	userOK := subtle.ConstantTimeCompare([]byte(u), []byte(d.cfg.AuthUser)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(p), []byte(d.cfg.AuthPass)) == 1
	if !ok || !userOK || !passOK {
		c.Header("WWW-Authenticate", `Basic realm="VLX FrameFlow"`)
		c.AbortWithStatus(http.StatusUnauthorized)
		return false
	}
	return true
}

// splitClient splits the leading path segment (the client name) from the rest.
// The rest keeps its leading slash; an exact "/<name>" yields rest == "".
func splitClient(p string) (name, rest string) {
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return "", ""
	}
	if i := strings.IndexByte(p, '/'); i >= 0 {
		return p[:i], p[i:]
	}
	return p, ""
}

// rewriteAPIByName maps the SPA's relay-mode calls onto the Server relay's
// name-addressed peer route: /api/v1/relay/... -> /api/v1/peer/<name>/...
// Anything already peer-addressed or otherwise shaped is forwarded unchanged.
func rewriteAPIByName(rest, name string) string {
	const relayPrefix = "/api/v1/relay"
	if rest == relayPrefix || strings.HasPrefix(rest, relayPrefix+"/") {
		return "/api/v1/peer/" + name + strings.TrimPrefix(rest, relayPrefix)
	}
	return rest
}

var (
	peersCache   []network.MlvpnPeer
	peersModTime time.Time
	peersMutex   sync.RWMutex
)

// getKnownPeers returns the cached slice of configured peers, reloading from
// disk only when the file's modification time changes.
func getKnownPeers() []network.MlvpnPeer {
	path := network.ServerPeersPath()
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}

	modTime := info.ModTime()

	peersMutex.RLock()
	cacheValid := modTime.Equal(peersModTime) && peersCache != nil
	var currentPeers []network.MlvpnPeer
	if cacheValid {
		currentPeers = peersCache
	}
	peersMutex.RUnlock()

	if !cacheValid {
		peersMutex.Lock()
		// Re-check in case another goroutine updated it while we waited
		if !modTime.Equal(peersModTime) || peersCache == nil {
			loadedPeers, err := network.LoadPeers(path)
			if err == nil {
				peersCache = loadedPeers
				peersModTime = modTime
			}
		}
		currentPeers = peersCache
		peersMutex.Unlock()
	}

	return currentPeers
}

// isKnownClient reports whether name matches a configured peer.
func isKnownClient(name string) bool {
	_, ok := network.FindPeerByName(getKnownPeers(), name)
	return ok
}

func renderPeerSelectorHTML(peers []network.MlvpnPeer) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>VLX FrameFlow — Select Client</title><style>`)
	b.WriteString(`body{background:#12121c;color:#e2e8f0;font-family:system-ui,-apple-system,sans-serif;margin:0;padding:2rem;display:flex;flex-direction:column;align-items:center}`)
	b.WriteString(`h1{color:#fff;margin-bottom:0.5rem}.sub{color:#94a3b8;margin-bottom:2rem}`)
	b.WriteString(`.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:1rem;width:100%;max-width:720px}`)
	b.WriteString(`a.peer{background:#1e1e2e;border:1px solid rgba(255,255,255,0.12);border-radius:8px;padding:1.25rem;text-decoration:none;color:#fff;display:flex;flex-direction:column;gap:0.35rem;transition:border-color 0.2s,background 0.2s}`)
	b.WriteString(`a.peer:hover{border-color:#6366f1;background:#26263a}.pname{font-size:1.15rem;font-weight:600}.pmeta{font-size:0.85rem;color:#94a3b8;font-family:ui-monospace,monospace}`)
	b.WriteString(`</style></head><body><h1>VLX FrameFlow Relay</h1><p class="sub">Select a connected field unit (SBC):</p>`)
	if len(peers) == 0 {
		b.WriteString(`<p class="sub">No peers configured in peers.yaml.</p>`)
	} else {
		b.WriteString(`<div class="grid">`)
		for _, p := range peers {
			escName := html.EscapeString(p.Name)
			b.WriteString(fmt.Sprintf(`<a class="peer" href="/%s/"><span class="pname">%s</span><span class="pmeta">Slot %d · %s</span></a>`,
				url.PathEscape(p.Name), escName, p.Slot, html.EscapeString(p.ClientTunIP)))
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</body></html>`)
	return b.String()
}
