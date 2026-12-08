package sipgateway

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"vocat/internal/store"
)

func multiLineGatewayConfig(t *testing.T) Config {
	t.Helper()
	c := managerConfig(t)
	c.CallsEnabled = true
	c.CarrierEnabled = true
	c.SMSEnabled = true
	c.CarrierLines = []CarrierLine{
		{
			DeviceID:             "ct-host",
			Label:                "China Telecom",
			Prefix:               "81",
			Default:              true,
			AllowOutgoing:        true,
			AllowIncoming:        true,
			IncomingExtensions:   []string{"1001", "1002"},
			CountryCode:          "86",
			NationalNumberLength: 11,
			AllowSMSSend:         true,
			AllowSMSReceive:      true,
			SMSRecipients:        []string{"1001", "1002"},
		},
		{
			DeviceID:             "dito-wifi",
			Label:                "DITO VoWiFi",
			Prefix:               "82",
			Default:              false,
			AllowOutgoing:        true,
			AllowIncoming:        true,
			IncomingExtensions:   []string{"1001", "1002"},
			CountryCode:          "63",
			NationalNumberLength: 10,
			AllowSMSSend:         true,
			AllowSMSReceive:      true,
			SMSRecipients:        []string{"1001", "1002"},
		},
	}
	for i := range c.Accounts {
		c.Accounts[i].AllowCalls = true
		c.Accounts[i].AllowMessages = true
		c.Accounts[i].OutgoingLines = []string{"ct-host", "dito-wifi"}
		c.Accounts[i].SMSSendLines = []string{"ct-host", "dito-wifi"}
	}
	c.Peer = &PeerConfig{
		Enabled:            true,
		Endpoint:           "127.0.0.1:15060",
		InboundAuth:        PeerInboundAuth{Username: "pbx-in", Password: peerInboundPassword},
		OutboundAuth:       PeerOutboundAuth{Username: "gateway-out", Realm: "asterisk", Password: peerOutboundPassword},
		AllowCallsFromPeer: true,
		AllowSMSFromPeer:   true,
		AllowCallsToPeer:   true,
		AllowSMSToPeer:     true,
		OutgoingLines:      []string{"ct-host", "dito-wifi"},
		SMSSendLines:       []string{"ct-host", "dito-wifi"},
		IncomingRoutes: []PeerIncomingRoute{
			{DeviceID: "ct-host", CallTarget: "600", SMSTarget: "600"},
			{DeviceID: "dito-wifi", CallTarget: "600", SMSTarget: "600"},
		},
	}
	return c
}

func newTestCarrierManager(t *testing.T) (*Manager, *store.Store) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "sip-remove-test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	m := New(ctx, db, WithCarrierBackend(newSyntheticCarrier()))
	t.Cleanup(m.Close)
	return m, db
}

func readStoredSettings(t *testing.T, db *store.Store) ([]byte, stored) {
	t.Helper()
	setting, err := db.AppSetting(context.Background(), SettingKey)
	if err != nil {
		t.Fatalf("AppSetting(%s) error = %v", SettingKey, err)
	}
	var decoded stored
	if err := json.Unmarshal(setting.Value, &decoded); err != nil {
		t.Fatalf("unmarshal stored settings: %v", err)
	}
	return setting.Value, decoded
}

func TestRemoveDevicePrunesCarrierAccountsAndPeerWhilePreservingCredentials(t *testing.T) {
	ctx := context.Background()
	m, db := newTestCarrierManager(t)

	if _, err := m.Apply(ctx, multiLineGatewayConfig(t)); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	_, before := readStoredSettings(t, db)

	if err := m.RemoveDevice(ctx, "dito-wifi"); err != nil {
		t.Fatalf("RemoveDevice(dito-wifi) error = %v", err)
	}

	view := m.Snapshot()
	if !view.Status.Running || !view.Config.CarrierEnabled || !view.Config.SMSEnabled {
		t.Fatalf("unexpected gateway state after removing secondary line: %+v", view)
	}
	if len(view.Config.CarrierLines) != 1 || view.Config.CarrierLines[0].DeviceID != "ct-host" {
		t.Fatalf("CarrierLines = %+v, want only ct-host", view.Config.CarrierLines)
	}
	for _, acc := range view.Config.Accounts {
		if !reflect.DeepEqual(acc.OutgoingLines, []string{"ct-host"}) || !reflect.DeepEqual(acc.SMSSendLines, []string{"ct-host"}) {
			t.Fatalf("account %s lines not pruned: outgoing=%v sms=%v", acc.Username, acc.OutgoingLines, acc.SMSSendLines)
		}
	}
	if view.Config.Peer == nil ||
		!reflect.DeepEqual(view.Config.Peer.OutgoingLines, []string{"ct-host"}) ||
		!reflect.DeepEqual(view.Config.Peer.SMSSendLines, []string{"ct-host"}) ||
		!reflect.DeepEqual(view.Config.Peer.IncomingRoutes, []PeerIncomingRoute{{DeviceID: "ct-host", CallTarget: "600", SMSTarget: "600"}}) {
		t.Fatalf("peer config not pruned cleanly: %+v", view.Config.Peer)
	}

	_, after := readStoredSettings(t, db)
	if !reflect.DeepEqual(after.Secrets, before.Secrets) {
		t.Fatalf("account secrets changed after RemoveDevice")
	}
	if !reflect.DeepEqual(after.PeerSecrets, before.PeerSecrets) {
		t.Fatalf("peer secrets changed after RemoveDevice")
	}
}

func TestRemoveDeviceUnknownIsNoOp(t *testing.T) {
	ctx := context.Background()
	m, db := newTestCarrierManager(t)

	if _, err := m.Apply(ctx, multiLineGatewayConfig(t)); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	beforeRuntime := m.runtime
	beforeRaw, _ := readStoredSettings(t, db)

	if err := m.RemoveDevice(ctx, "nonexistent"); err != nil {
		t.Fatalf("RemoveDevice(nonexistent) error = %v", err)
	}
	if m.runtime != beforeRuntime {
		t.Fatal("RemoveDevice on unknown device restarted runtime")
	}
	afterRaw, _ := readStoredSettings(t, db)
	if string(afterRaw) != string(beforeRaw) {
		t.Fatal("RemoveDevice on unknown device rewrote stored settings")
	}
}

func TestRemoveDeviceLastLineDisablesCarrierAndSMS(t *testing.T) {
	ctx := context.Background()
	m, _ := newTestCarrierManager(t)

	if _, err := m.Apply(ctx, multiLineGatewayConfig(t)); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if err := m.RemoveDevice(ctx, "dito-wifi"); err != nil {
		t.Fatalf("RemoveDevice(dito-wifi) error = %v", err)
	}
	if err := m.RemoveDevice(ctx, "ct-host"); err != nil {
		t.Fatalf("RemoveDevice(ct-host) error = %v", err)
	}

	view := m.Snapshot()
	if !view.Status.Running {
		t.Fatalf("gateway listener stopped after removing last carrier line: %+v", view.Status)
	}
	if len(view.Config.CarrierLines) != 0 || view.Config.CarrierEnabled || view.Config.SMSEnabled {
		t.Fatalf("last line removal did not disable carrier/SMS cleanly: %+v", view.Config)
	}
}
