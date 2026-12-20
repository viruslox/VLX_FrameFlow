package main

import (
	"net/http"
	"net/http/httptest"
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
