package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"vocat/internal/device"
	"vocat/internal/modem"
	"vocat/internal/sipgateway"
	"vocat/internal/store"
	"vocat/internal/vowifi"
)

func unusedUDPAddr(t *testing.T) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := conn.LocalAddr().String()
	_ = conn.Close()
	return addr
}

func TestDeleteUnpluggedModuleDevicePrunesStoreAndSIPGateway(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "device-delete-test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.UpsertDevice(ctx, store.Device{
		ID:         "ct-host",
		Name:       "China Telecom Host IMS",
		IMSEnabled: true,
		IMSMode:    store.IMSModeHost,
		Telephony:  &store.TelephonyPolicy{ICCID: "8901000000000000002", CellularMode: store.IMSModeHost, DefaultRoute: store.IMSModeHost, WiFiRadioPolicy: "coexist"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertDevice(ctx, store.Device{
		ID:            "dito-wifi",
		Name:          "EC20 DITO VoWiFi",
		VoWiFiEnabled: true,
		IMSMode:       store.IMSModeModule,
		Telephony:     &store.TelephonyPolicy{ICCID: "8901000000000000003", CellularMode: store.IMSModeModule, AutoConnectWiFi: true, DefaultRoute: store.IMSModeModule, WiFiRadioPolicy: "coexist"},
	}); err != nil {
		t.Fatal(err)
	}

	s := &Server{
		store:               db,
		vowifi:              &fakeVoWiFiController{state: vowifi.State{Enabled: false, Phase: vowifi.PhaseIdle}},
		devices:             fakeDeviceController{}, // Physical dito-wifi modem is absent/unplugged.
		maxRequestBodyBytes: 4096,
		logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	s.sipGateway = sipgateway.New(ctx, db, sipgateway.WithCarrierBackend(sipCarrierBackend{s}))
	t.Cleanup(s.CloseSIPGateway)

	cfg := sipgateway.DefaultConfig()
	cfg.Enabled = true
	cfg.Listen = unusedUDPAddr(t)
	cfg.CallsEnabled = true
	cfg.CarrierEnabled = true
	cfg.SMSEnabled = true
	cfg.Accounts = []sipgateway.Account{{
		Username:      "1001",
		Password:      "very-secure-sip-password-1001",
		AllowCalls:    true,
		AllowMessages: true,
		OutgoingLines: []string{"ct-host", "dito-wifi"},
		SMSSendLines:  []string{"ct-host", "dito-wifi"},
	}}
	cfg.CarrierLines = []sipgateway.CarrierLine{
		{DeviceID: "ct-host", Default: true, AllowOutgoing: true, AllowIncoming: true, IncomingExtensions: []string{"1001"}, AllowSMSSend: true, AllowSMSReceive: true, SMSRecipients: []string{"1001"}},
		{DeviceID: "dito-wifi", Prefix: "82", AllowOutgoing: true, AllowIncoming: true, IncomingExtensions: []string{"1001"}, AllowSMSSend: true, AllowSMSReceive: true, SMSRecipients: []string{"1001"}},
	}
	if _, err := s.sipGateway.Apply(ctx, cfg); err != nil {
		t.Fatalf("sipGateway.Apply() error = %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/devices/dito-wifi", nil)
	rec := httptest.NewRecorder()
	if handled := s.routeDeviceAPI(rec, req); !handled {
		t.Fatal("DELETE /api/devices/dito-wifi was not handled")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if deleted, _ := resp.Data["deleted"].(bool); !deleted {
		t.Fatalf("expected deleted=true, got %+v", resp.Data)
	}
	if _, exists := resp.Data["sip_cleanup_warning"]; exists {
		t.Fatalf("unexpected sip_cleanup_warning: %+v", resp.Data)
	}

	if _, err := s.store.Device(ctx, "dito-wifi"); err != store.ErrNotFound {
		t.Fatalf("expected dito-wifi deleted from store, got err=%v", err)
	}
	if _, err := s.store.Device(ctx, "ct-host"); err != nil {
		t.Fatalf("ct-host should remain in store, got err=%v", err)
	}

	sipView := s.sipGateway.Snapshot()
	if len(sipView.Config.CarrierLines) != 1 || sipView.Config.CarrierLines[0].DeviceID != "ct-host" {
		t.Fatalf("expected only ct-host in SIP carrier lines, got %+v", sipView.Config.CarrierLines)
	}
	if len(sipView.Config.Accounts) != 1 || len(sipView.Config.Accounts[0].OutgoingLines) != 1 || sipView.Config.Accounts[0].OutgoingLines[0] != "ct-host" {
		t.Fatalf("expected account outgoing_lines pruned to ct-host, got %+v", sipView.Config.Accounts)
	}
}

func TestDeletePresentModuleDeviceRejectsActiveCall(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "device-delete-test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.UpsertDevice(ctx, store.Device{
		ID:        "module-a",
		Name:      "Present Module",
		IMSMode:   store.IMSModeModule,
		Telephony: &store.TelephonyPolicy{ICCID: "8901000000000000001", CellularMode: store.IMSModeModule, DefaultRoute: store.IMSModeModule, WiFiRadioPolicy: "coexist"},
	}); err != nil {
		t.Fatal(err)
	}

	s := &Server{
		store:  db,
		vowifi: &fakeVoWiFiController{state: vowifi.State{Enabled: false, Phase: vowifi.PhaseIdle}},
		devices: fakeDeviceController{
			entry: device.Device{ID: "module-a", Discovered: true, Snapshot: &device.Snapshot{ICCID: "8901"}},
			atHandler: func(cmd string) (modem.Response, error) {
				if cmd == "AT+CLCC" {
					return modem.Response{
						Lines: []string{`+CLCC: 1,0,0,0,0,"+15550000001",145`},
						Final: "OK",
					}, nil
				}
				return modem.Response{Final: "OK"}, nil
			},
		},
		maxRequestBodyBytes: 4096,
		logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/devices/module-a", nil)
	rec := httptest.NewRecorder()
	if handled := s.routeDeviceAPI(rec, req); !handled {
		t.Fatal("DELETE /api/devices/module-a was not handled")
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body = %s", rec.Code, rec.Body.String())
	}
	if _, err := s.store.Device(ctx, "module-a"); err != nil {
		t.Fatalf("module-a should remain when call is active, got err=%v", err)
	}
}
