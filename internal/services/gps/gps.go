package gps

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/viruslox/vlx_frameflow/internal/sysutils"
)

var DevDir = "/dev/"

func GetGPSDevice() (string, error) {
	matches, err := filepath.Glob(filepath.Join(DevDir, "ttyACM*"))
	if err != nil {
		matches = []string{}
	}
	usbMatches, err := filepath.Glob(filepath.Join(DevDir, "ttyUSB*"))
	if err == nil {
		matches = append(matches, usbMatches...)
	}

	var bestDev string
	var bestTime time.Time

	for _, devPath := range matches {
		info, err := os.Stat(devPath)
		if err != nil {
			continue // Skip if we can't stat it (e.g. not really there)
		}

		// Use udevadm to check if it's a modem/LTE device
		out, err := sysutils.RunCommand(5*time.Second, "udevadm", "info", "-q", "property", "-n", devPath)
		if err == nil {
			lowerOut := strings.ToLower(out)
			if strings.Contains(lowerOut, "modem") ||
				strings.Contains(lowerOut, "lte") ||
				strings.Contains(lowerOut, "airprime") ||
				strings.Contains(lowerOut, "wwan") {
				continue // Skip this device, it's a modem/LTE
			}
		}

		if bestDev == "" || info.ModTime().After(bestTime) {
			bestDev = filepath.Base(devPath)
			bestTime = info.ModTime()
		}
	}

	if bestDev == "" {
		return "", nil // No valid device found
	}

	return bestDev, nil
}

func StartGPSD(gpsPort string) error {
	gpsdUnit := "frameflow-gpsd"
	senderUnit := "frameflow-gps-sender"

	sysutils.RunCommand(5*time.Second, "systemctl", "--user", "reset-failed", gpsdUnit)
	sysutils.RunCommand(5*time.Second, "systemctl", "--user", "reset-failed", senderUnit)

	_, gpsdErr := sysutils.RunCommand(5*time.Second, "systemctl", "--user", "is-active", "--quiet", gpsdUnit)
	_, senderErr := sysutils.RunCommand(5*time.Second, "systemctl", "--user", "is-active", "--quiet", senderUnit)
	if gpsdErr == nil && senderErr == nil {
		sysutils.Info("GPS Tracker services are already running.")
		return nil
	}

	if gpsdErr != nil {
		device, err := GetGPSDevice()
		if err != nil || device == "" {
			return fmt.Errorf("No GPS device found (ttyACM/ttyUSB). Aborting.")
		}
		devicePath := "/dev/" + device
		sysutils.Info("Found GPS device: %s", devicePath)

		gpsdBinOut, err := sysutils.RunCommand(5*time.Second, "which", "gpsd")
		if err != nil {
			return fmt.Errorf("gpsd binary not found: %w", err)
		}
		gpsdBin := strings.TrimSpace(gpsdBinOut)

		// Start GPSD Service
		sysutils.Info("Starting GPSD on port %s...", gpsPort)
		_, err = sysutils.RunCommand(10*time.Second, "systemd-run", "--user",
			"--unit="+gpsdUnit,
			"--description=VLX FrameFlow GPS Daemon",
			"--collect",
			"--property=Restart=on-failure",
			"--property=RestartSec=5",
			"--service-type=exec",
			gpsdBin, "-N", "-n", "-S", gpsPort, devicePath)

		if err != nil {
			return fmt.Errorf("Failed to start GPSD: %w", err)
		}
	}

	if senderErr != nil {
		vlxClientPath, _ := os.Executable()
		_, err := sysutils.RunCommand(10*time.Second, "systemd-run", "--user",
			"--unit="+senderUnit,
			"--description=VLX FrameFlow GPS Sender",
			"--collect",
			"--property=Restart=on-failure",
			"--property=RestartSec=5",
			"--service-type=exec",
			vlxClientPath, "gps", "sender")
		if err != nil {
			return fmt.Errorf("Failed to start GPS Sender: %w", err)
		}
	}

	return nil
}

func StopGPSD() error {
	sysutils.Info("Stopping services...")
	sysutils.RunCommand(10*time.Second, "systemctl", "--user", "stop", "frameflow-gps-sender")
	sysutils.RunCommand(10*time.Second, "systemctl", "--user", "stop", "frameflow-gpsd")
	return nil
}

func StatusGPSD() string {
	outLoad, _ := sysutils.RunCommand(5*time.Second, "systemctl", "--user", "show", "-p", "LoadState", "--value", "frameflow-gpsd.service")
	if strings.Contains(strings.TrimSpace(outLoad), "not-found") {
		return "gps: stopped"
	}

	out, err := sysutils.RunCommand(5*time.Second, "systemctl", "--user", "is-active", "frameflow-gpsd.service")
	activeState := strings.TrimSpace(out)
	if err != nil && activeState == "" {
		return "gps: inactive"
	}
	if activeState == "active" {
		senderOut, senderErr := sysutils.RunCommand(5*time.Second, "systemctl", "--user", "is-active", "frameflow-gps-sender.service")
		senderState := strings.TrimSpace(senderOut)
		if senderErr != nil {
			switch senderState {
			case "failed":
				return "gps: failed (sender failed)"
			case "activating", "deactivating":
				return "gps: " + senderState
			default:
				return "gps: inactive (sender stopped)"
			}
		}
	}
	return "gps: " + activeState
}

// TPVReport models a gpsd Time-Position-Velocity JSON report.
type TPVReport struct {
	Class  string   `json:"class"`
	Mode   int      `json:"mode"` // 0=unknown, 1=no fix, 2=2D, 3=3D
	Time   string   `json:"time"` // ISO-8601 UTC timestamp from gpsd
	Lat    *float64 `json:"lat"`
	Lon    *float64 `json:"lon"`
	AltMSL *float64 `json:"altMSL"`
	Alt    *float64 `json:"alt"`
	Eph    *float64 `json:"eph"`   // 2D horizontal error in meters
	Epx    *float64 `json:"epx"`   // longitude error in meters
	Epy    *float64 `json:"epy"`   // latitude error in meters
	Speed  *float64 `json:"speed"` // m/s from gpsd
	Track  *float64 `json:"track"` // course over ground in degrees
}

// SenderConfig configures the OsmAnd/Traccar HTTP telemetry transmitter targeting VLX_PathFlow.
type SenderConfig struct {
	GPSPort   string
	TargetURL string
	DeviceID  string
	Token     string
	Interval  time.Duration
}

// DefaultSenderConfig builds a SenderConfig from environment variables with sensible defaults.
func DefaultSenderConfig(gpsPort, targetURL string) SenderConfig {
	interval := 5 * time.Second
	if raw := strings.TrimSpace(os.Getenv("GPS_INTERVAL_SEC")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
			interval = time.Duration(secs) * time.Second
		}
	}

	deviceID := strings.TrimSpace(os.Getenv("GPS_DEVICE_ID"))
	if deviceID == "" {
		if host, err := os.Hostname(); err == nil {
			if short, _, found := strings.Cut(host, "."); found && short != "" {
				host = short
			}
			deviceID = sanitizeDeviceSlug(host)
		}
	}
	if deviceID == "" {
		deviceID = "frameflow-client"
	}

	target := strings.TrimSpace(targetURL)
	if target == "" {
		target = strings.TrimSpace(os.Getenv("gps_target_url"))
	}
	if target == "" {
		target = strings.TrimSpace(os.Getenv("GPS_TARGET_URL"))
	}

	return SenderConfig{
		GPSPort:   gpsPort,
		TargetURL: target,
		DeviceID:  deviceID,
		Token:     strings.TrimSpace(os.Getenv("GPS_TOKEN")),
		Interval:  interval,
	}
}

func sanitizeDeviceSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastHyphen := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastHyphen = false
		} else if !lastHyphen && b.Len() > 0 {
			b.WriteByte('-')
			lastHyphen = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func isValidFinite(v *float64) bool {
	return v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0)
}

func resolveHorizontalAccuracy(report TPVReport) (float64, bool) {
	if isValidFinite(report.Eph) && *report.Eph >= 0 {
		return *report.Eph, true
	}
	hasX := isValidFinite(report.Epx) && *report.Epx >= 0
	hasY := isValidFinite(report.Epy) && *report.Epy >= 0
	switch {
	case hasX && hasY:
		return math.Max(*report.Epx, *report.Epy), true
	case hasX:
		return *report.Epx, true
	case hasY:
		return *report.Epy, true
	default:
		return 0, false
	}
}

// BuildOsmAndURL constructs a standard OsmAnd/Traccar HTTP telemetry URL from a gpsd TPVReport.
// Speed is transmitted explicitly with speed_unit=ms (matching gpsd's native m/s output).
func BuildOsmAndURL(cfg SenderConfig, report TPVReport, now time.Time) (string, error) {
	if report.Lat == nil || report.Lon == nil {
		return "", fmt.Errorf("missing lat/lon in TPV report")
	}
	if !isValidFinite(report.Lat) || !isValidFinite(report.Lon) {
		return "", fmt.Errorf("non-finite lat/lon in TPV report")
	}
	if *report.Lat < -90 || *report.Lat > 90 || *report.Lon < -180 || *report.Lon > 180 {
		return "", fmt.Errorf("lat/lon out of WGS84 range: lat=%v lon=%v", *report.Lat, *report.Lon)
	}

	u, err := url.Parse(strings.TrimSpace(cfg.TargetURL))
	if err != nil {
		return "", fmt.Errorf("invalid gps_target_url %q: %w", cfg.TargetURL, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("gps_target_url must be a valid http or https URL: %q", cfg.TargetURL)
	}

	q := u.Query()
	deviceID := strings.TrimSpace(cfg.DeviceID)
	if deviceID == "" {
		deviceID = "frameflow-client"
	}
	q.Set("id", deviceID)
	q.Set("lat", strconv.FormatFloat(*report.Lat, 'f', 6, 64))
	q.Set("lon", strconv.FormatFloat(*report.Lon, 'f', 6, 64))

	if isValidFinite(report.AltMSL) {
		q.Set("altitude", strconv.FormatFloat(*report.AltMSL, 'f', 2, 64))
	} else if isValidFinite(report.Alt) {
		q.Set("altitude", strconv.FormatFloat(*report.Alt, 'f', 2, 64))
	}

	if isValidFinite(report.Speed) && *report.Speed >= 0 {
		q.Set("speed", strconv.FormatFloat(*report.Speed, 'f', 3, 64))
		q.Set("speed_unit", "ms")
	}

	if isValidFinite(report.Track) && *report.Track >= 0 && *report.Track <= 360 {
		q.Set("bearing", strconv.FormatFloat(*report.Track, 'f', 2, 64))
	}

	if acc, ok := resolveHorizontalAccuracy(report); ok {
		q.Set("accuracy", strconv.FormatFloat(acc, 'f', 2, 64))
	}

	ts := strings.TrimSpace(report.Time)
	if ts == "" {
		ts = now.UTC().Format(time.RFC3339)
	}
	q.Set("timestamp", ts)

	u.RawQuery = q.Encode()
	return u.String(), nil
}

// RunSender connects to local gpsd and pushes standard OsmAnd HTTP telemetry to targetURL.
func RunSender(ctx context.Context, gpsPort, targetURL string) error {
	return RunSenderWithConfig(ctx, DefaultSenderConfig(gpsPort, targetURL))
}

// RunSenderWithConfig connects to local gpsd and pushes standard OsmAnd HTTP telemetry to VLX_PathFlow.
// It automatically reconnects if gpsd restarts or closes the TCP stream, exiting only when ctx is cancelled.
func RunSenderWithConfig(ctx context.Context, cfg SenderConfig) error {
	if cfg.GPSPort == "" {
		cfg.GPSPort = "1198"
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 5 * time.Second
	}
	sysutils.Info("Starting native Go GPS OsmAnd Sender (id=%s, interval=%s)...", cfg.DeviceID, cfg.Interval)

	address := "localhost:" + cfg.GPSPort
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	client := &http.Client{Timeout: 10 * time.Second}
	inflight := make(chan struct{}, 1)
	var wg sync.WaitGroup
	defer wg.Wait()

	var lastSend time.Time

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		conn, err := dialer.DialContext(ctx, "tcp", address)
		if err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(1 * time.Second):
				continue
			}
		}

		if err := streamFromGPSD(ctx, conn, cfg, client, inflight, &wg, &lastSend); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			sysutils.Warning("gpsd stream interrupted (%v); reconnecting...", err)
		} else if ctx.Err() != nil {
			return ctx.Err()
		} else {
			sysutils.Warning("gpsd closed TCP connection (EOF); reconnecting...")
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1 * time.Second):
		}
	}
}

func streamFromGPSD(
	ctx context.Context,
	conn net.Conn,
	cfg SenderConfig,
	client *http.Client,
	inflight chan struct{},
	wg *sync.WaitGroup,
	lastSend *time.Time,
) error {
	defer conn.Close()

	// Unblock scanner cleanly when ctx is cancelled without leaking a goroutine on EOF/error
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	// Tell gpsd to start sending JSON reports
	if _, err := conn.Write([]byte("?WATCH={\"enable\":true,\"json\":true}\n")); err != nil {
		return fmt.Errorf("failed to write watch command to gpsd: %w", err)
	}

	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		// Drain socket at max speed, rate-limit HTTP pushes by cfg.Interval
		if !lastSend.IsZero() && time.Since(*lastSend) < cfg.Interval {
			continue
		}

		line := scanner.Bytes()
		if !bytes.Contains(line, []byte(`"class":"TPV"`)) {
			continue
		}

		var report TPVReport
		if err := json.Unmarshal(line, &report); err != nil {
			sysutils.Warning("Failed to unmarshal TPV report: %v", err)
			continue
		}
		if report.Class != "TPV" || report.Mode == 1 || report.Lat == nil || report.Lon == nil {
			continue
		}

		reqURL, err := BuildOsmAndURL(cfg, report, time.Now().UTC())
		if err != nil {
			sysutils.Warning("Failed to build OsmAnd URL: %v", err)
			continue
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, nil)
		if err != nil {
			sysutils.Warning("Failed to create HTTP request: %v", err)
			continue
		}
		if cfg.Token != "" {
			req.Header.Set("X-PathFlow-Token", cfg.Token)
		}

		// Drop new push if a previous HTTP call is still in flight (prevents goroutine pile-up on link outage)
		select {
		case inflight <- struct{}{}:
		default:
			continue
		}

		*lastSend = time.Now()
		wg.Add(1)
		go func(r *http.Request) {
			defer wg.Done()
			defer func() { <-inflight }()

			resp, err := client.Do(r)
			if err != nil {
				if ctx.Err() == nil {
					sysutils.Warning("Failed to send GPS data: %v", err)
				}
				return
			}
			defer func() {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}()

			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				sysutils.Warning("GPS ingest returned non-2xx status code: %d", resp.StatusCode)
			}
		}(req)
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}
	return scanner.Err()
}
