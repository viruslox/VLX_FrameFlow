package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

// The tests in here were depending on MockExecutor, which we've removed.
// We'll replace the tests with some basic routing tests for now.
// Because it's hard to mock all the imported functions from network, mediamtx, gps etc.,
// and the original tests were mocking at the "execute command" level.

func TestHandleWSTicket(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tm := NewTicketManager()
	api := NewAPI(tm)

	router := gin.New()
	router.GET("/api/ws/ticket", api.handleWSTicket)

	req, _ := http.NewRequest(http.MethodGet, "/api/ws/ticket", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]string
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	assert.NoError(t, err)

	ticket, ok := resp["ticket"]
	assert.True(t, ok)
	assert.NotEmpty(t, ticket)

	assert.True(t, tm.ValidateTicket(ticket))
}

func TestHandleFrameFlowBonding(t *testing.T) {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	router.POST("/api/frameflow/bonding/status", HandleBondingStatus)

	req, _ := http.NewRequest(http.MethodPost, "/api/frameflow/bonding/status", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
}

func TestAPI_FrameFlowBonding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tm := NewTicketManager()
	api := NewAPI(tm)
	router := gin.New()
	api.RegisterRoutes(router, false) // test exercises local Client routes

	req, _ := http.NewRequest(http.MethodPost, "/api/frameflow/bonding/status", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
}

func TestAPI_ClientBasicAuthEnforcement(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tm := NewTicketManager()
	api := NewAPI(tm)
	api.SetAccounts(map[string]string{"admin": "s3cr3t"})

	router := gin.New()
	api.RegisterRoutes(router, false)

	// Missing credentials -> 401
	req, _ := http.NewRequest(http.MethodGet, "/api/ws/ticket", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)

	// Wrong credentials -> 401
	reqBad, _ := http.NewRequest(http.MethodGet, "/api/ws/ticket", nil)
	reqBad.SetBasicAuth("admin", "wrong")
	wBad := httptest.NewRecorder()
	router.ServeHTTP(wBad, reqBad)
	assert.Equal(t, http.StatusUnauthorized, wBad.Code)

	// Valid credentials -> 200
	reqOK, _ := http.NewRequest(http.MethodGet, "/api/ws/ticket", nil)
	reqOK.SetBasicAuth("admin", "s3cr3t")
	wOK := httptest.NewRecorder()
	router.ServeHTTP(wOK, reqOK)
	assert.Equal(t, http.StatusOK, wOK.Code)
}

func TestAPI_RelayDefaultAuthInjection(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var seenAuth string
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	hostPort := upstream.Listener.Addr().String()
	idx := len(hostPort) - 1
	for idx >= 0 && hostPort[idx] != ':' {
		idx--
	}

	api := NewAPI(NewTicketManager())
	api.SetRelayTarget(hostPort[:idx], hostPort[idx+1:])
	api.SetRelayDefaultAuth("relayuser", "relaypass")

	router := gin.New()
	api.RegisterRoutes(router, true)

	// Request without Authorization gets relay default credentials injected
	req, _ := http.NewRequest(http.MethodGet, "/api/v1/relay/frameflow/bonding/status", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, api.relayDefaultAuth, seenAuth)

	// Request with explicit Authorization forwards caller credentials untouched
	reqExplicit, _ := http.NewRequest(http.MethodGet, "/api/v1/relay/frameflow/bonding/status", nil)
	reqExplicit.Header.Set("Authorization", "Basic Y2FsbGVyOnBhc3M=")
	wExplicit := httptest.NewRecorder()
	router.ServeHTTP(wExplicit, reqExplicit)
	assert.Equal(t, http.StatusOK, wExplicit.Code)
	assert.Equal(t, "Basic Y2FsbGVyOnBhc3M=", seenAuth)
}

func TestCameramanChunkedJSONAndRelayBodyForwarding(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 1. Direct chunked request (ContentLength == -1) must still decode JSON body
	//    instead of failing with "device parameter is required".
	clientRouter := gin.New()
	clientRouter.POST("/api/cameraman/start", HandleStreamStart)
	clientRouter.POST("/api/cameraman/stop", HandleStreamStop)
	clientRouter.POST("/api/cameraman/status", HandleStreamStatus)

	chunkedReq := httptest.NewRequest(http.MethodPost, "/api/cameraman/start", io.NopCloser(strings.NewReader(`{"device":"INVALID_FMT","slot":"08"}`)))
	chunkedReq.ContentLength = -1
	chunkedReq.Header.Set("Content-Type", "application/json")
	wChunked := httptest.NewRecorder()
	clientRouter.ServeHTTP(wChunked, chunkedReq)
	assert.Equal(t, http.StatusBadRequest, wChunked.Code)
	assert.Contains(t, wChunked.Body.String(), "invalid device parameter format", "chunked JSON payload must be decoded rather than skipped")

	// Empty chunked body on status must not error with "Invalid request body"
	emptyChunked := httptest.NewRequest(http.MethodPost, "/api/cameraman/status", io.NopCloser(strings.NewReader("")))
	emptyChunked.ContentLength = -1
	wEmpty := httptest.NewRecorder()
	clientRouter.ServeHTTP(wEmpty, emptyChunked)
	assert.NotEqual(t, http.StatusBadRequest, wEmpty.Code)

	// 2. End-to-end relay POST with JSON body must preserve ContentLength and decode on upstream.
	var seenLen int64
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenLen = r.ContentLength
		clientRouter.ServeHTTP(w, r)
	}))
	defer upstream.Close()

	hostPort := upstream.Listener.Addr().String()
	idx := strings.LastIndex(hostPort, ":")
	api := NewAPI(NewTicketManager())
	api.SetRelayTarget(hostPort[:idx], hostPort[idx+1:])

	relayRouter := gin.New()
	api.RegisterRoutes(relayRouter, true)

	payload := `{"device":"INVALID_FMT","slot":"08"}`
	relayReq := httptest.NewRequest(http.MethodPost, "/api/v1/relay/cameraman/start", strings.NewReader(payload))
	relayReq.Header.Set("Content-Type", "application/json")
	wRelay := httptest.NewRecorder()
	relayRouter.ServeHTTP(wRelay, relayReq)
	assert.Equal(t, int64(len(payload)), seenLen)
	assert.Equal(t, http.StatusBadRequest, wRelay.Code)
	assert.Contains(t, wRelay.Body.String(), "invalid device parameter format")
}
