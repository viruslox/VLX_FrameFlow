package main

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/viruslox/vlx_frameflow/internal/config"
	"github.com/viruslox/vlx_frameflow/internal/network"
)

func TestRenderPeerSelectorHTML(t *testing.T) {
	peers := []network.MlvpnPeer{
		{Name: "unit-01", Slot: 0, ClientTunIP: "10.1.10.2"},
		{Name: "unit-02", Slot: 1, ClientTunIP: "10.1.11.2"},
	}
	htmlOut := renderPeerSelectorHTML(peers)
	if !strings.Contains(htmlOut, `href="/unit-01/"`) || !strings.Contains(htmlOut, `href="/unit-02/"`) {
		t.Fatalf("expected links to both configured peers, got:\n%s", htmlOut)
	}
	if !strings.Contains(htmlOut, "Slot 0 · 10.1.10.2") || !strings.Contains(htmlOut, "Slot 1 · 10.1.11.2") {
		t.Fatalf("expected slot and tunnel IP metadata in peer selector HTML, got:\n%s", htmlOut)
	}
}

func TestDispatcher_AuthBeforePeerLookupAndEmptyCredentialsFailClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 1. Unauthenticated requests to any peer name or /config must get 401 (never 404/200)
	d := &dispatcher{
		cfg: &config.FrontendConfig{
			UseRelay: true,
			AuthUser: "admin",
			AuthPass: "secret",
		},
	}
	r := gin.New()
	r.NoRoute(d.handle)

	for _, path := range []string{"/nonexistent-peer/", "/nonexistent-peer/config", "/unit-01"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("unauthenticated GET %s returned %d, want 401 (must not leak peer existence)", path, rr.Code)
		}
	}

	// 2. Empty configured credentials must fail closed even if BasicAuth sends empty user/pass
	dEmpty := &dispatcher{
		cfg: &config.FrontendConfig{
			UseRelay: false,
			AuthUser: "",
			AuthPass: "",
		},
	}
	rEmpty := gin.New()
	rEmpty.NoRoute(dEmpty.handle)
	req := httptest.NewRequest(http.MethodGet, "/config", nil)
	req.SetBasicAuth("", "")
	rr := httptest.NewRecorder()
	rEmpty.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("empty configured credentials allowed request with status %d, want 401", rr.Code)
	}
}

func TestBackendProxy_StripsSameOriginAndPreservesCrossOrigin(t *testing.T) {
	var seenOrigin string
	var seenHost string
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenOrigin = r.Header.Get("Origin")
		seenHost = r.Host
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	targetURL, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	tlsCfg := &tls.Config{InsecureSkipVerify: true}

	// Direct LAN mode (use_relay=false): same-origin LAN Origin must be stripped
	directProxy := newBackendProxy(targetURL, tlsCfg, false)

	reqSame := httptest.NewRequest(http.MethodPost, "http://192.168.0.18:8080/api/cameraman/status", nil)
	reqSame.Host = "192.168.0.18:8080"
	reqSame.Header.Set("Origin", "http://192.168.0.18:8080")
	rrSame := httptest.NewRecorder()
	directProxy.ServeHTTP(rrSame, reqSame)
	if rrSame.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rrSame.Code)
	}
	if seenOrigin != "" {
		t.Errorf("expected same-origin LAN Origin to be stripped, backend saw %q", seenOrigin)
	}
	if seenHost != targetURL.Host {
		t.Errorf("expected rewritten Host %q, got %q", targetURL.Host, seenHost)
	}

	// Cross-origin request in direct mode: Origin must be preserved so backend rejects it
	reqCross := httptest.NewRequest(http.MethodPost, "http://192.168.0.18:8080/api/cameraman/status", nil)
	reqCross.Host = "192.168.0.18:8080"
	reqCross.Header.Set("Origin", "https://evil.example")
	reqCross.Header.Set("X-Forwarded-Host", "evil.example") // must be ignored in direct mode
	rrCross := httptest.NewRecorder()
	directProxy.ServeHTTP(rrCross, reqCross)
	if seenOrigin != "https://evil.example" {
		t.Errorf("expected cross-origin Origin to be preserved, backend saw %q", seenOrigin)
	}

	// Relay mode (use_relay=true, behind Apache): X-Forwarded-Host match strips Origin
	relayProxy := newBackendProxy(targetURL, tlsCfg, true)
	reqRelay := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/v1/peer/unit/cameraman/status", nil)
	reqRelay.Host = "127.0.0.1:8080"
	reqRelay.Header.Set("X-Forwarded-Host", "makima.viruslox.it")
	reqRelay.Header.Set("Origin", "https://makima.viruslox.it")
	rrRelay := httptest.NewRecorder()
	relayProxy.ServeHTTP(rrRelay, reqRelay)
	if seenOrigin != "" {
		t.Errorf("expected relay same-origin Origin (via X-Forwarded-Host) to be stripped, backend saw %q", seenOrigin)
	}
}
