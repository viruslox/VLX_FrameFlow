package api

import (
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/viruslox/vlx_frameflow/internal/cameraman"
	"github.com/viruslox/vlx_frameflow/internal/config"
	"github.com/viruslox/vlx_frameflow/internal/network"
	"github.com/viruslox/vlx_frameflow/internal/services/gps"
	"github.com/viruslox/vlx_frameflow/internal/services/mediamtx"
	"github.com/viruslox/vlx_frameflow/internal/sysutils"
)

type API struct {
	ticketManager    *TicketManager
	relayClient      *http.Client
	accounts         map[string]string
	relayClientHost  string
	relayClientPort  string
	relayDefaultAuth string
}

const defaultRelayTimeout = 30 * time.Second

func NewAPI(tm *TicketManager) *API {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	return &API{
		ticketManager: tm,
		relayClient:   &http.Client{Transport: tr, Timeout: defaultRelayTimeout},
	}
}

// SetAccounts configures HTTP Basic Auth credentials enforced on Client API /api/*
// routes (loaded from bkend_userX/bkend_passX in frameflow.settings).
func (a *API) SetAccounts(accounts map[string]string) {
	if len(accounts) == 0 {
		a.accounts = nil
		return
	}
	cp := make(map[string]string, len(accounts))
	for u, p := range accounts {
		cp[u] = p
	}
	a.accounts = cp
}

// SetRelayTarget caches the default remote SBC host and port so the Server relay
// does not re-open and parse frameflow.settings from disk on every HTTP request.
func (a *API) SetRelayTarget(host, port string) {
	a.relayClientHost = host
	a.relayClientPort = port
}

// SetRelayDefaultAuth configures an optional Basic Auth credential injected by the
// Server relay when a local caller (e.g. ChatBridge webhook on 127.0.0.1) omits an
// Authorization header. Callers that already provide Authorization are forwarded untouched.
func (a *API) SetRelayDefaultAuth(user, pass string) {
	if user == "" {
		a.relayDefaultAuth = ""
		return
	}
	a.relayDefaultAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

func (a *API) requireBasicAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if len(a.accounts) == 0 {
			c.Next()
			return
		}
		u, p, ok := c.Request.BasicAuth()
		if ok {
			for expectedUser, expectedPass := range a.accounts {
				uOK := subtle.ConstantTimeCompare([]byte(u), []byte(expectedUser)) == 1
				pOK := subtle.ConstantTimeCompare([]byte(p), []byte(expectedPass)) == 1
				if uOK && pOK {
					c.Next()
					return
				}
			}
		}
		c.Header("WWW-Authenticate", `Basic realm="VLX FrameFlow API"`)
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
	}
}

// SetRelayTLSConfig replaces the outbound TLS configuration used by the Server
// relay when connecting to remote SBC client APIs (e.g. enforcing Root CA
// verification via security.BuildClientTLSConfig).
func (a *API) SetRelayTLSConfig(tlsCfg *tls.Config) {
	if tlsCfg == nil {
		return
	}
	a.relayClient = &http.Client{
		Timeout: defaultRelayTimeout,
		Transport: &http.Transport{
			TLSClientConfig: tlsCfg,
		},
	}
}

// RegisterRoutes wires the HTTP routes. The Client (isServer=false) exposes the
// full set of local handlers that act on this machine's hardware/services. The
// Server (isServer=true) exposes ONLY the transparent relay: it must never run
// any local handler, since those commands belong to the remote SBC. This keeps
// the Client and Server responsibilities strictly separated -- a Server that
// registered local routes would wrongly execute SBC commands on the VM.
func (a *API) RegisterRoutes(r *gin.Engine, isServer bool) {
	api := r.Group("/api")

	if isServer {
		// SERVER: relay only. No local handlers, no local WebSocket ticket.
		// Companion apps and the frontend reach the SBC via /api/v1/relay/*.
		api.Any("/v1/relay/*path", a.handleRelay)
		// Multi-client: address a specific peer by name or slot. Sibling of the
		// legacy catch-all above (a distinct static segment, so no gin route
		// conflict).
		api.Any("/v1/peer/:id/*path", a.handleRelayPeer)
		return
	}

	// CLIENT: full local API acting on this device, protected by Basic Auth
	// whenever bkend_userX/bkend_passX accounts are configured.
	if len(a.accounts) > 0 {
		api.Use(a.requireBasicAuth())
	}

	// WebSocket Auth Ticket
	api.GET("/ws/ticket", a.handleWSTicket)

	// Group: /api/frameflow
	frameflow := api.Group("/frameflow")
	{
		// Client
		frameflow.POST("/client/start", HandleClientStart)
		frameflow.POST("/client/stop", HandleClientStop)
		frameflow.POST("/client/status", HandleClientStatus)
		frameflow.GET("/client/status", HandleClientStatus)
		frameflow.POST("/client/reset", HandleClientReset)

		// AP
		frameflow.POST("/ap/start", HandleAPStart)
		frameflow.POST("/ap/stop", HandleAPStop)
		frameflow.POST("/ap/status", HandleAPStatus)
		frameflow.GET("/ap/status", HandleAPStatus)

		// Bonding
		frameflow.POST("/bonding/start", HandleBondingStart)
		frameflow.POST("/bonding/stop", HandleBondingStop)
		frameflow.POST("/bonding/status", HandleBondingStatus)
		frameflow.GET("/bonding/status", HandleBondingStatus)
		frameflow.POST("/bonding/reset", HandleClientReset)
	}

	// Group: /api/cameraman
	cameramanGroup := api.Group("/cameraman")
	{
		cameramanGroup.POST("/start", HandleStreamStart)
		cameramanGroup.POST("/stop", HandleStreamStop)
		cameramanGroup.POST("/status", HandleStreamStatus)
		cameramanGroup.GET("/status", HandleStreamStatus)
		cameramanGroup.POST("/list-dev", HandleStreamListDev)
	}

	// Group: /api/mediamtx
	mediamtxGroup := api.Group("/mediamtx")
	{
		mediamtxGroup.POST("/start", HandleMediaMTXStart)
		mediamtxGroup.POST("/stop", HandleMediaMTXStop)
		mediamtxGroup.POST("/status", HandleMediaMTXStatus)
		mediamtxGroup.GET("/status", HandleMediaMTXStatus)
	}

	// Group: /api/gps
	gpsGroup := api.Group("/gps")
	{
		gpsGroup.POST("/start", HandleGPSStart)
		gpsGroup.POST("/stop", HandleGPSStop)
		gpsGroup.POST("/status", HandleGPSStatus)
		gpsGroup.GET("/status", HandleGPSStatus)
	}
}

func (a *API) handleWSTicket(c *gin.Context) {
	ticket, err := a.ticketManager.GenerateTicket()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate ticket"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ticket": ticket})
}

type CameramanRequest struct {
	Device string `json:"device"` // e.g. V1 or V1A2 (hardware selector; start only)
	Slot   string `json:"slot"`   // two-digit NN path slot; addresses start/stop/status
}

func (a *API) resolveRelayTarget() (string, string) {
	clientHost := a.relayClientHost
	clientPort := a.relayClientPort
	if clientHost == "" && clientPort == "" {
		backendCfg := config.LoadBackendConfig("")
		clientHost = backendCfg.RelayClientHost
		clientPort = backendCfg.RelayClientPort
	}
	if clientHost == "" {
		clientHost = "10.1.10.2"
	}
	if clientPort == "" {
		clientPort = "9090"
	}
	return clientHost, clientPort
}

func (a *API) handleRelay(c *gin.Context) {
	clientHost, clientPort := a.resolveRelayTarget()
	a.relayTo(c, clientHost, clientPort, c.Param("path"))
}

// handleRelayPeer relays to a specific client selected by name or slot,
// resolving it to its in-tunnel client host via the peer registry. The client
// API port is shared across peers (RelayClientPort).
func (a *API) handleRelayPeer(c *gin.Context) {
	fallbackHost, clientPort := a.resolveRelayTarget()
	clientHost, err := ResolvePeerClientHostByID(c.Param("id"), fallbackHost)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	a.relayTo(c, clientHost, clientPort, c.Param("path"))
}

// hopByHopHeaders lists RFC 7230 Section 6.1 hop-by-hop headers that a reverse
// proxy/relay must not forward blindly between client and upstream.
var hopByHopHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailers":            true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}

func isHopByHopHeader(name string, connTokens map[string]bool) bool {
	canonical := http.CanonicalHeaderKey(name)
	return hopByHopHeaders[canonical] || connTokens[canonical]
}

func parseConnectionHeaderTokens(h http.Header) map[string]bool {
	tokens := map[string]bool{}
	for _, val := range h.Values("Connection") {
		for _, part := range strings.Split(val, ",") {
			if t := strings.TrimSpace(part); t != "" {
				tokens[http.CanonicalHeaderKey(t)] = true
			}
		}
	}
	return tokens
}

// relayTo transparently forwards the current request to
// https://clientHost:clientPort/api<path>, copying method, headers, query,
// request body, and the full response.
func (a *API) relayTo(c *gin.Context, clientHost, clientPort, path string) {
	// Construct the target HTTPS URL
	targetURL := "https://" + clientHost + ":" + clientPort + "/api" + path
	if c.Request.URL.RawQuery != "" {
		targetURL += "?" + c.Request.URL.RawQuery
	}

	// Construct a context-bound http.Request so client disconnects cancel upstream I/O
	req, err := http.NewRequestWithContext(c.Request.Context(), c.Request.Method, targetURL, c.Request.Body)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create request"})
		return
	}
	if c.Request.ContentLength > 0 {
		req.ContentLength = c.Request.ContentLength
	}

	// Copy end-to-end request headers (skipping RFC 7230 hop-by-hop headers)
	reqConnTokens := parseConnectionHeaderTokens(c.Request.Header)
	for name, values := range c.Request.Header {
		if isHopByHopHeader(name, reqConnTokens) {
			continue
		}
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	if req.Header.Get("Authorization") == "" && a.relayDefaultAuth != "" {
		req.Header.Set("Authorization", a.relayDefaultAuth)
	}

	// Forward the request
	resp, err := a.relayClient.Do(req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "failed to relay request: " + err.Error()})
		return
	}
	defer resp.Body.Close()

	// Copy end-to-end response headers (skipping RFC 7230 hop-by-hop headers)
	respConnTokens := parseConnectionHeaderTokens(resp.Header)
	for name, values := range resp.Header {
		if isHopByHopHeader(name, respConnTokens) {
			continue
		}
		for _, value := range values {
			c.Writer.Header().Add(name, value)
		}
	}
	c.Writer.WriteHeader(resp.StatusCode)

	// Copy response body
	io.Copy(c.Writer, resp.Body)
}

// --- Client Reset ---
func HandleClientReset(c *gin.Context) {
	if err := network.ClientReset(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "client reset initiated"})
}

// --- GPS Handlers ---
func HandleGPSStart(c *gin.Context) {
	// Read GPSPORT from frameflow.settings first, falling back to env and 1198.
	settings := config.LoadSettingsMap("")
	gpsPort := strings.TrimSpace(settings["GPSPORT"])
	if gpsPort == "" {
		gpsPort = strings.TrimSpace(os.Getenv("GPSPORT"))
	}
	if gpsPort == "" {
		gpsPort = "1198"
	}

	if err := gps.StartGPSD(gpsPort); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "gps started"})
}

func HandleGPSStop(c *gin.Context) {
	if err := gps.StopGPSD(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "gps stopped"})
}

func HandleGPSStatus(c *gin.Context) {
	status := gps.StatusGPSD()
	c.JSON(http.StatusOK, gin.H{"status": status})
}

// --- MediaMTX Handlers ---
func HandleMediaMTXStart(c *gin.Context) {
	if err := mediamtx.Start(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "mediamtx started"})
}

func HandleMediaMTXStop(c *gin.Context) {
	if err := mediamtx.Stop(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "mediamtx stopped"})
}

func HandleMediaMTXStatus(c *gin.Context) {
	status := mediamtx.Status()
	c.JSON(http.StatusOK, gin.H{"status": status})
}

// --- Client Handlers ---
func HandleClientStart(c *gin.Context) {
	if err := network.ClientStart(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "client started"})
}

func HandleClientStop(c *gin.Context) {
	if err := network.ClientStop(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "client stopped"})
}

func HandleClientStatus(c *gin.Context) {
	status, err := network.ClientStatus()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": status})
}

// --- AP Handlers ---
func HandleAPStart(c *gin.Context) {
	if err := network.AccesspointStart(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ap started"})
}

func HandleAPStop(c *gin.Context) {
	if err := network.AccesspointStop(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ap stopped"})
}

func HandleAPStatus(c *gin.Context) {
	status := network.SystemAccesspointStatus()
	c.JSON(http.StatusOK, gin.H{"status": status})
}

// --- Bonding Handlers ---
func HandleBondingStart(c *gin.Context) {
	role := os.Getenv("FRAMEFLOW_ROLE")
	if role == "SERVER" {
		if _, err := sysutils.RunCommand(10*time.Second, "systemctl", "start", "frameflow-mptcp-proxy.service"); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start mptcp proxy: " + err.Error()})
			return
		}
		for _, unit := range network.ServerMlvpnUnits() {
			if _, err := sysutils.RunCommand(10*time.Second, "systemctl", "start", unit); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start " + unit + ": " + err.Error()})
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "bonding started"})
		return
	}

	if err := network.ClientStart(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "bonding started"})
}

func HandleBondingStop(c *gin.Context) {
	role := os.Getenv("FRAMEFLOW_ROLE")
	if role == "SERVER" {
		for _, unit := range network.ServerMlvpnUnits() {
			sysutils.RunCommand(10*time.Second, "systemctl", "stop", unit)
		}
		sysutils.RunCommand(10*time.Second, "systemctl", "stop", "frameflow-mptcp-proxy.service")
	} else {
		sysutils.RunCommand(10*time.Second, "systemctl", "--user", "stop", "frameflow-mlvpn.service")
		sysutils.RunCommand(10*time.Second, "systemctl", "--user", "stop", "frameflow-mptcp-proxy.service")
	}
	c.JSON(http.StatusOK, gin.H{"status": "bonding stopped"})
}

func HandleBondingStatus(c *gin.Context) {
	status := network.GetBondingStatus()
	c.JSON(http.StatusOK, gin.H{"status": status})
}

// bindOptionalCameramanJSON decodes an optional JSON payload into req.
// Unlike checking ContentLength > 0, checking ContentLength != 0 also supports
// chunked requests (ContentLength == -1, e.g. from reverse proxies / relays)
// while treating an empty body (io.EOF) as omitted.
func bindOptionalCameramanJSON(c *gin.Context, req *CameramanRequest) error {
	if c.Request.Body == nil || c.Request.ContentLength == 0 {
		return nil
	}
	if err := c.ShouldBindJSON(req); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// --- Stream (Cameraman) Handlers ---
func HandleStreamStart(c *gin.Context) {
	var req CameramanRequest
	if err := bindOptionalCameramanJSON(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	if req.Device == "" {
		req.Device = c.Query("device")
	}

	if req.Device == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "device parameter is required"})
		return
	}

	// Validate syntax utilizing the updated ParseCameraID logic directly
	if _, err := cameraman.ParseCameraID(req.Device); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid device parameter format: " + err.Error()})
		return
	}

	if req.Slot == "" {
		req.Slot = c.Query("slot")
	}

	if err := cameraman.StartStream(req.Device, req.Slot); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "Stream " + req.Device + " started successfully."})
}

func HandleStreamStop(c *gin.Context) {
	var req CameramanRequest
	if err := bindOptionalCameramanJSON(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	if req.Slot == "" {
		req.Slot = c.Query("slot")
	}
	// Back-compat: some callers may still pass the handle in the device field.
	if req.Slot == "" && req.Device != "" {
		req.Slot = req.Device
	}

	if req.Slot == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "slot parameter is required"})
		return
	}

	if err := cameraman.StopStream(req.Slot); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "Slot " + req.Slot + " stopped successfully."})
}

func HandleStreamStatus(c *gin.Context) {
	var req CameramanRequest
	if err := bindOptionalCameramanJSON(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	if req.Slot == "" {
		req.Slot = c.Query("slot")
	}
	if req.Slot == "" && req.Device != "" {
		req.Slot = req.Device
	}

	if req.Slot == "" {
		status, err := cameraman.StatusAllStreams()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": status})
		return
	}

	status, err := cameraman.StatusStream(req.Slot)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": status})
}

func HandleStreamListDev(c *gin.Context) {
	out, err := cameraman.ListDevices()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"output": out})
}
