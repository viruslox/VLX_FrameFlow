package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestRelayClient_HasTimeoutAndStripsHopByHopHeaders(t *testing.T) {
	tm := NewTicketManager()
	a := NewAPI(tm)

	if a.relayClient.Timeout <= 0 {
		t.Fatalf("expected relayClient.Timeout > 0, got %v", a.relayClient.Timeout)
	}

	var gotConnectionHeader string
	var gotCustomHopHeader string
	var gotEndToEndHeader string

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotConnectionHeader = r.Header.Get("X-Upstream-Saw-Conn")
		gotCustomHopHeader = r.Header.Get("X-Secret-Hop")
		gotEndToEndHeader = r.Header.Get("X-Keep-Me")
		w.Header().Set("Connection", "X-Resp-Hop")
		w.Header().Set("X-Resp-Hop", "drop-me")
		w.Header().Set("X-Resp-Keep", "kept")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	// Point relayClient at the test TLS server
	a.relayClient = upstream.Client()
	a.relayClient.Timeout = 5 * time.Second

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/test", func(c *gin.Context) {
		// Split host/port from upstream.Listener.Addr()
		addr := upstream.Listener.Addr().String()
		var host, port string
		for i := len(addr) - 1; i >= 0; i-- {
			if addr[i] == ':' {
				host = addr[:i]
				port = addr[i+1:]
				break
			}
		}
		a.relayTo(c, host, port, "/status")
	})

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Connection", "X-Secret-Hop")
	req.Header.Set("X-Secret-Hop", "should-not-forward")
	req.Header.Set("X-Keep-Me", "preserved")

	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (%s)", rr.Code, rr.Body.String())
	}
	if gotCustomHopHeader != "" {
		t.Errorf("expected hop-by-hop request header X-Secret-Hop to be stripped, got %q", gotCustomHopHeader)
	}
	if gotEndToEndHeader != "preserved" {
		t.Errorf("expected end-to-end header X-Keep-Me='preserved', got %q (conn=%q)", gotEndToEndHeader, gotConnectionHeader)
	}
	if rr.Header().Get("X-Resp-Hop") != "" {
		t.Errorf("expected hop-by-hop response header X-Resp-Hop to be stripped, got %q", rr.Header().Get("X-Resp-Hop"))
	}
	if rr.Header().Get("X-Resp-Keep") != "kept" {
		t.Errorf("expected end-to-end response header X-Resp-Keep='kept', got %q", rr.Header().Get("X-Resp-Keep"))
	}
}
