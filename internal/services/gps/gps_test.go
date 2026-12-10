package gps

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/viruslox/vlx_frameflow/internal/sysutils"
)

func TestMain(m *testing.M) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") == "1" {
		cmd := os.Args[3]
		switch cmd {
		case "bash":
			if os.Getenv("MOCK_DMESG") == "1" {
				fmt.Print(os.Getenv("DMESG_OUTPUT"))
				if os.Getenv("DMESG_FAIL") == "1" {
					os.Exit(1)
				}
				os.Exit(0)
			}
			if os.Getenv("MOCK_LS") == "1" {
				fmt.Print(os.Getenv("LS_OUTPUT"))
				os.Exit(0)
			}
		case "systemctl":
			args := os.Args[3:]
			if len(args) > 2 && args[2] == "is-active" {
				if os.Getenv("MOCK_IS_ACTIVE") == "1" {
					os.Exit(0) // Active
				}
				os.Exit(1) // Not active
			}
			if len(args) > 2 && args[2] == "stop" {
				os.Exit(0)
			}
			if len(args) > 2 && args[2] == "status" {
				fmt.Print("Status Output")
				os.Exit(0)
			}
		case "which":
			if os.Getenv("MOCK_WHICH_FAIL") == "1" {
				os.Exit(1)
			}
			fmt.Print("/usr/bin/gpsd")
			os.Exit(0)
		case "systemd-run":
			if os.Getenv("MOCK_SYSTEMD_RUN_FAIL") == "1" {
				os.Exit(1)
			}
			os.Exit(0)
		}
		os.Exit(1)
	}

	sysutils.RunCommand = func(timeout time.Duration, name string, args ...string) (string, error) {
		cmdArgs := []string{"-test.run=TestHelperProcess", "--", name}
		cmdArgs = append(cmdArgs, args...)
		env := []string{
			"GO_WANT_HELPER_PROCESS=1",
			"MOCK_DMESG=" + os.Getenv("MOCK_DMESG"),
			"DMESG_OUTPUT=" + os.Getenv("DMESG_OUTPUT"),
			"DMESG_FAIL=" + os.Getenv("DMESG_FAIL"),
			"MOCK_LS=" + os.Getenv("MOCK_LS"),
			"LS_OUTPUT=" + os.Getenv("LS_OUTPUT"),
			"MOCK_IS_ACTIVE=" + os.Getenv("MOCK_IS_ACTIVE"),
			"MOCK_WHICH_FAIL=" + os.Getenv("MOCK_WHICH_FAIL"),
			"MOCK_SYSTEMD_RUN_FAIL=" + os.Getenv("MOCK_SYSTEMD_RUN_FAIL"),
		}
		return sysutils.RunCommandWithEnv(timeout, env, os.Args[0], cmdArgs...)
	}

	os.Exit(m.Run())
}

func TestHelperProcess(t *testing.T) {
	// Dummy test
}

func TestGetGPSDevice(t *testing.T) {
	tempDir := t.TempDir()
	originalDevDir := DevDir
	DevDir = tempDir
	defer func() { DevDir = originalDevDir }()

	// Create dummy device files
	usb0 := tempDir + "/ttyUSB0"
	acm0 := tempDir + "/ttyACM0"
	usb2 := tempDir + "/ttyUSB2"

	os.WriteFile(usb0, []byte(""), 0644)
	os.WriteFile(acm0, []byte(""), 0644)
	os.WriteFile(usb2, []byte(""), 0644)

	now := time.Now()
	// ACM0 is the newest
	os.Chtimes(usb0, now.Add(-10*time.Minute), now.Add(-10*time.Minute))
	os.Chtimes(usb2, now.Add(-5*time.Minute), now.Add(-5*time.Minute))
	os.Chtimes(acm0, now, now)

	originalRunCommand := sysutils.RunCommand
	defer func() { sysutils.RunCommand = originalRunCommand }()

	sysutils.RunCommand = func(timeout time.Duration, name string, args ...string) (string, error) {
		if name == "udevadm" {
			// Mock udevadm behavior
			if len(args) > 5 {
				dev := args[5]
				if dev == usb0 {
					return "ID_MODEL=some generic serial", nil
				}
				if dev == usb2 {
					return "ID_MODEL=Sierra Wireless LTE Modem", nil
				}
				if dev == acm0 {
					return "ID_MODEL=u-blox GNSS receiver", nil
				}
			}
		}
		return "", nil
	}

	dev, err := GetGPSDevice()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should pick acm0 because it is the newest non-modem device.
	// USB2 is newer than USB0, but it is an LTE modem, so it should be skipped.
	if dev != "ttyACM0" {
		t.Errorf("expected %q, got %q", "ttyACM0", dev)
	}

	// Test no devices
	DevDir = t.TempDir()
	dev, err = GetGPSDevice()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dev != "" {
		t.Errorf("expected empty string when no devices exist, got %q", dev)
	}
}

func TestStartGPSD(t *testing.T) {
	tempDir := t.TempDir()
	originalDevDir := DevDir
	DevDir = tempDir
	defer func() { DevDir = originalDevDir }()

	tests := []struct {
		name          string
		mockActive    string
		mockWhichFail string
		mockRunFail   string
		setupDev      func()
		expectErr     bool
	}{
		{"Already running", "1", "0", "0", func() { os.WriteFile(tempDir+"/ttyACM0", []byte(""), 0644) }, false},
		{"Success", "0", "0", "0", func() { os.WriteFile(tempDir+"/ttyACM0", []byte(""), 0644) }, false},
		{"No device", "0", "0", "0", func() { os.Remove(tempDir + "/ttyACM0") }, true},
		{"Which fails", "0", "1", "0", func() { os.WriteFile(tempDir+"/ttyACM0", []byte(""), 0644) }, true},
		{"Systemd Run fails", "0", "0", "1", func() { os.WriteFile(tempDir+"/ttyACM0", []byte(""), 0644) }, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			os.Setenv("MOCK_IS_ACTIVE", tt.mockActive)
			os.Setenv("MOCK_WHICH_FAIL", tt.mockWhichFail)
			os.Setenv("MOCK_SYSTEMD_RUN_FAIL", tt.mockRunFail)

			tt.setupDev()

			originalRunCommand := sysutils.RunCommand
			defer func() { sysutils.RunCommand = originalRunCommand }()

			sysutils.RunCommand = func(timeout time.Duration, name string, args ...string) (string, error) {
				if name == "udevadm" {
					return "", nil
				}
				return originalRunCommand(timeout, name, args...)
			}

			err := StartGPSD("1198")
			if (err != nil) != tt.expectErr {
				t.Errorf("expected error: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

func TestStopGPSD(t *testing.T) {
	err := StopGPSD()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStatusGPSD(t *testing.T) {
	status := StatusGPSD()
	if len(status) == 0 {
		t.Errorf("expected status output, got empty")
	}
}

func TestBuildOsmAndURL(t *testing.T) {
	lat, lon, alt, speed, track, epx := 45.4642, 9.1900, 120.5, 12.3, 84.2, 5.2
	cfg := SenderConfig{
		TargetURL: "http://10.1.10.1:8010/api/v1/ingest/osmand",
		DeviceID:  "backpack-01",
	}
	report := TPVReport{
		Class:  "TPV",
		Mode:   3,
		Time:   "2026-12-10T12:00:00Z",
		Lat:    &lat,
		Lon:    &lon,
		AltMSL: &alt,
		Speed:  &speed,
		Track:  &track,
		Epx:    &epx,
	}

	built, err := BuildOsmAndURL(cfg, report, time.Unix(1700000000, 0).UTC())
	if err != nil {
		t.Fatalf("BuildOsmAndURL failed: %v", err)
	}
	u, err := url.Parse(built)
	if err != nil {
		t.Fatalf("parse built URL: %v", err)
	}
	q := u.Query()
	if q.Get("id") != "backpack-01" || q.Get("lat") != "45.464200" || q.Get("lon") != "9.190000" {
		t.Errorf("unexpected core coords/id: %s", u.RawQuery)
	}
	if q.Get("altitude") != "120.50" || q.Get("speed") != "12.300" || q.Get("speed_unit") != "ms" {
		t.Errorf("unexpected alt/speed: %s", u.RawQuery)
	}
	if q.Get("bearing") != "84.20" || q.Get("accuracy") != "5.20" || q.Get("timestamp") != "2026-12-10T12:00:00Z" {
		t.Errorf("unexpected bearing/accuracy/timestamp: %s", u.RawQuery)
	}

	// Fallback to Alt when AltMSL is absent, and prefer Eph / max(Epx, Epy)
	epy := 8.4
	eph := 3.1
	report.AltMSL = nil
	report.Alt = &alt
	report.Epy = &epy
	if built2, err := BuildOsmAndURL(cfg, report, time.Now().UTC()); err != nil {
		t.Fatalf("Alt/Epy fallback failed: %v", err)
	} else if u2, _ := url.Parse(built2); u2.Query().Get("altitude") != "120.50" || u2.Query().Get("accuracy") != "8.40" {
		t.Errorf("expected Alt 120.50 & accuracy max(epx,epy)=8.40, got alt=%q acc=%q", u2.Query().Get("altitude"), u2.Query().Get("accuracy"))
	}

	report.Eph = &eph
	report.Time = ""
	fallbackNow := time.Date(2026, 12, 10, 13, 0, 0, 0, time.UTC)
	if built3, err := BuildOsmAndURL(cfg, report, fallbackNow); err != nil {
		t.Fatalf("Eph override failed: %v", err)
	} else if u3, _ := url.Parse(built3); u3.Query().Get("accuracy") != "3.10" || u3.Query().Get("timestamp") != "2026-12-10T13:00:00Z" {
		t.Errorf("expected Eph 3.10 & fallback timestamp, got acc=%q ts=%q", u3.Query().Get("accuracy"), u3.Query().Get("timestamp"))
	}

	// Reject out-of-range WGS84 coordinates
	badLat := 95.0
	badReport := report
	badReport.Lat = &badLat
	if _, err := BuildOsmAndURL(cfg, badReport, fallbackNow); err == nil {
		t.Errorf("expected error for lat > 90")
	}

	badLon := -181.0
	badReport = report
	badReport.Lon = &badLon
	if _, err := BuildOsmAndURL(cfg, badReport, fallbackNow); err == nil {
		t.Errorf("expected error for lon < -180")
	}

	// Reject invalid URLs (missing host or non-http scheme)
	badCfg := cfg
	badCfg.TargetURL = "http://"
	if _, err := BuildOsmAndURL(badCfg, report, fallbackNow); err == nil {
		t.Errorf("expected error for URL without host")
	}
	badCfg.TargetURL = "ftp://10.1.10.1:8010/api/v1/ingest/osmand"
	if _, err := BuildOsmAndURL(badCfg, report, fallbackNow); err == nil {
		t.Errorf("expected error for non-http scheme")
	}

	report.Lat = nil
	if _, err := BuildOsmAndURL(cfg, report, time.Now().UTC()); err == nil {
		t.Errorf("expected error when lat is nil")
	}
}

func TestDefaultSenderConfigAndSlug(t *testing.T) {
	t.Setenv("GPS_DEVICE_ID", "unit-02")
	t.Setenv("GPS_TOKEN", "  tok_secret_xyz  ")
	t.Setenv("GPS_INTERVAL_SEC", "10")

	cfg := DefaultSenderConfig("1198", " http://10.1.10.1:8010/api/v1/ingest/osmand ")
	if cfg.DeviceID != "unit-02" {
		t.Errorf("expected DeviceID unit-02, got %q", cfg.DeviceID)
	}
	if cfg.Token != "tok_secret_xyz" {
		t.Errorf("expected trimmed token, got %q", cfg.Token)
	}
	if cfg.Interval != 10*time.Second {
		t.Errorf("expected 10s interval, got %s", cfg.Interval)
	}
	if cfg.TargetURL != "http://10.1.10.1:8010/api/v1/ingest/osmand" {
		t.Errorf("expected trimmed TargetURL, got %q", cfg.TargetURL)
	}

	t.Setenv("GPS_INTERVAL_SEC", "-3")
	cfgDefault := DefaultSenderConfig("1198", "http://10.1.10.1:8010/api/v1/ingest/osmand")
	if cfgDefault.Interval != 5*time.Second {
		t.Errorf("expected fallback 5s interval for invalid GPS_INTERVAL_SEC, got %s", cfgDefault.Interval)
	}

	if got := sanitizeDeviceSlug("  OrangePi_5+Plus! "); got != "orangepi-5-plus" {
		t.Errorf("unexpected sanitized slug: %q", got)
	}
}

func TestRunSender(t *testing.T) {
	// Start Mock VLX_PathFlow OsmAnd Ingest Server
	var receivedQuery url.Values
	var receivedToken string
	var receivedMethod string
	reqDone := make(chan struct{})

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedMethod = r.Method
		receivedQuery = r.URL.Query()
		receivedToken = r.Header.Get("X-PathFlow-Token")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-reqDone:
		default:
			close(reqDone)
		}
	}))
	defer apiServer.Close()

	// Start Mock GPSD TCP Server
	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatalf("failed to listen on tcp: %v", err)
	}
	defer listener.Close()

	_, port, _ := net.SplitHostPort(listener.Addr().String())

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		// Read the ?WATCH command
		buf := make([]byte, 1024)
		_, _ = conn.Read(buf)

		// First send a mode=1 (no fix) TPV that MUST be skipped, then a valid 3D fix
		noFixTPV := `{"class":"TPV","mode":1}
`
		validTPV := `{"class":"TPV","mode":3,"time":"2026-12-10T12:00:00Z","lat":37.7749,"lon":-122.4194,"altMSL":10.5,"epx":1.2,"speed":5.5,"track":182.4}
`
		_, _ = conn.Write([]byte(noFixTPV))
		_, _ = conn.Write([]byte(validTPV))
	}()

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error)
	go func() {
		err := RunSenderWithConfig(ctx, SenderConfig{
			GPSPort:   port,
			TargetURL: apiServer.URL + "/api/v1/ingest/osmand",
			DeviceID:  "backpack-01",
			Token:     "tok_test_123",
			Interval:  5 * time.Second,
		})
		done <- err
	}()

	select {
	case <-reqDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Timeout waiting for OsmAnd HTTP POST request")
	}

	cancel()
	<-done

	if receivedMethod != http.MethodPost {
		t.Errorf("expected POST method, got %q", receivedMethod)
	}
	if receivedToken != "tok_test_123" {
		t.Errorf("expected X-PathFlow-Token tok_test_123, got %q", receivedToken)
	}
	if receivedQuery.Get("id") != "backpack-01" || receivedQuery.Get("lat") != "37.774900" || receivedQuery.Get("lon") != "-122.419400" {
		t.Errorf("unexpected OsmAnd query params: %v", receivedQuery)
	}
	if receivedQuery.Get("speed") != "5.500" || receivedQuery.Get("speed_unit") != "ms" || receivedQuery.Get("bearing") != "182.40" {
		t.Errorf("unexpected OsmAnd speed/bearing params: %v", receivedQuery)
	}
	if receivedQuery.Get("altitude") != "10.50" || receivedQuery.Get("accuracy") != "1.20" {
		t.Errorf("unexpected OsmAnd altitude/accuracy params: %v", receivedQuery)
	}
}

func TestRunSenderReconnectsAfterGPSDEOF(t *testing.T) {
	receivedLats := make(chan string, 4)
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedLats <- r.URL.Query().Get("lat")
		w.WriteHeader(http.StatusOK)
	}))
	defer apiServer.Close()

	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())

	// Accept two sequential connections: first sends a fix then closes (simulating gpsd restart),
	// second sends a new fix that MUST arrive after reconnect.
	go func() {
		fixes := []string{
			`{"class":"TPV","mode":3,"lat":45.1000,"lon":9.1000}` + "\n",
			`{"class":"TPV","mode":3,"lat":45.2000,"lon":9.2000}` + "\n",
		}
		for _, payload := range fixes {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 512)
			_, _ = conn.Read(buf)
			_, _ = conn.Write([]byte(payload))
			_ = conn.Close()
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunSenderWithConfig(ctx, SenderConfig{
			GPSPort:   port,
			TargetURL: apiServer.URL + "/api/v1/ingest/osmand",
			DeviceID:  "backpack-01",
			Interval:  50 * time.Millisecond,
		})
	}()

	var got []string
	deadline := time.After(4 * time.Second)
	for len(got) < 2 {
		select {
		case lat := <-receivedLats:
			got = append(got, lat)
		case <-deadline:
			cancel()
			t.Fatalf("timed out waiting for 2 fixes across gpsd EOF reconnect, got %v", got)
		}
	}
	cancel()
	<-done

	if got[0] != "45.100000" || got[1] != "45.200000" {
		t.Errorf("expected fixes [45.100000 45.200000] across reconnect, got %v", got)
	}
}

func TestStartAndStatusGPSDChecksSenderUnit(t *testing.T) {
	originalRunCommand := sysutils.RunCommand
	defer func() { sysutils.RunCommand = originalRunCommand }()

	// Case 1: gpsd is active, sender is inactive -> StartGPSD must start ONLY frameflow-gps-sender
	var startedUnits []string
	sysutils.RunCommand = func(timeout time.Duration, name string, args ...string) (string, error) {
		if name == "systemctl" && len(args) >= 3 && args[1] == "is-active" {
			unit := args[len(args)-1]
			if unit == "frameflow-gpsd" || unit == "frameflow-gpsd.service" {
				return "active", nil
			}
			return "failed", fmt.Errorf("inactive")
		}
		if name == "systemctl" && len(args) >= 2 && args[1] == "show" {
			return "loaded", nil
		}
		if name == "systemd-run" {
			for _, a := range args {
				if len(a) > 7 && a[:7] == "--unit=" {
					startedUnits = append(startedUnits, a[7:])
				}
			}
			return "", nil
		}
		return "", nil
	}

	if err := StartGPSD("1198"); err != nil {
		t.Fatalf("StartGPSD failed when restarting stopped sender: %v", err)
	}
	if len(startedUnits) != 1 || startedUnits[0] != "frameflow-gps-sender" {
		t.Errorf("expected only frameflow-gps-sender to be started, got %v", startedUnits)
	}

	// Case 2: StatusGPSD must surface failed sender instead of falsely reporting "gps: active"
	if status := StatusGPSD(); status != "gps: failed (sender failed)" {
		t.Errorf("expected 'gps: failed (sender failed)', got %q", status)
	}
}
