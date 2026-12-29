package main

import (
	"context"
	"encoding/json"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReconciliationStartupRotationUpdateUnbindAndMalformedSnapshot(t *testing.T) {
	cfg := testConfig()
	cfg["event_types"] = ""
	device := map[string]any{"id": "platform-device", "protocol_config": marshal(map[string]any{"camera_index_code": "A"}), "voucher": marshal(map[string]any{"username": "token-v1"})}
	data := any([]map[string]any{{"voucher": marshal(cfg), "devices": []any{device}}})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer managed-fixture" {
			t.Error("managed contract mismatch")
		}
		envelope(w, data)
	}))
	defer api.Close()
	info := sdk.ConnectorInfo{BackendURL: api.URL, ServiceIdentifier: "hikvision-isecure", RuntimeToken: "managed-fixture"}
	h := newHandler(info)
	p := sdk.NewPlatformClient(info, nil)
	if err := reconcileOnce(context.Background(), p, h); err != nil {
		t.Fatal(err)
	}
	if !h.bindingsReady || h.tokens["platform-device"] != "token-v1" {
		t.Fatal("startup bindings missing")
	}
	device["voucher"] = marshal(map[string]any{"username": "token-v2"})
	device["protocol_config"] = marshal(map[string]any{"camera_index_code": "B"})
	if err := reconcileOnce(context.Background(), p, h); err != nil {
		t.Fatal(err)
	}
	if h.tokens["platform-device"] != "token-v2" || value(h.bound["platform-device"], "camera_index_code") != "B" {
		t.Fatal("config/credential rotation failed")
	}
	data = nil
	if err := reconcileOnce(context.Background(), p, h); err == nil || len(h.bound) != 1 {
		t.Fatal("null snapshot erased valid binding")
	}
	data = []map[string]any{{"voucher": "bad-json", "devices": []any{device}}}
	if err := reconcileOnce(context.Background(), p, h); err == nil || len(h.bound) != 1 {
		t.Fatal("malformed snapshot erased valid binding")
	}
	data = []any{}
	if err := reconcileOnce(context.Background(), p, h); err != nil {
		t.Fatal(err)
	}
	if len(h.bound) != 0 || len(h.tokens) != 0 {
		t.Fatal("unbind not applied")
	}
}
func TestDeviceConfigurationCannotOverrideTenantCredential(t *testing.T) {
	raw := json.RawMessage(marshal([]any{map[string]any{"voucher": testConfig(), "devices": []any{map[string]any{"id": "d", "protocol_config": map[string]any{"camera_index_code": "A", "app_secret": "override"}, "voucher": map[string]any{"username": "fixture"}}}}}))
	if _, _, err := desiredSnapshot(raw); err == nil {
		t.Fatal("device config may override upstream secret")
	}
}
func TestTelemetryDoesNotTreatReachabilityAsCameraOnline(t *testing.T) {
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		envelope(w, map[string]any{"total": 1, "list": []any{map[string]any{"cameraIndexCode": "A", "status": "1"}}})
	})
	h := newHandler(sdk.ConnectorInfo{})
	_ = h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "d", DeviceConfig: cfg, AccessToken: "fixture"})
	sent := 0
	h.send = func(_ string, p map[string]any) error {
		sent++
		if p["camera_online_state"] != "unknown" || p["upstream_reachable"] != true {
			t.Error("reachability misreported as camera status")
		}
		if strings.Contains(marshal(p), "fixture-only-secret") {
			t.Error("credential in telemetry")
		}
		return nil
	}
	h.publishTelemetry(context.Background())
	if sent != 1 {
		t.Fatal("probe telemetry missing")
	}
}
func TestSDKRoutesAndNoStore(t *testing.T) {
	h := newHandler(sdk.ConnectorInfo{})
	s := h.wrap(sdk.NewServer(sdk.ConnectorInfo{}, h))
	for _, path := range []string{"/health", "/api/v1/form/config", "/api/v1/form/config?form_type=SVCR", "/api/v1/form/config?form_type=CFG", "/api/v1/form/config?form_type=VCRT"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("route %s failed %d", path, w.Code)
		}
	}
}
