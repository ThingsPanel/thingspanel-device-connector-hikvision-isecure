package main

import (
	"context"
	"encoding/json"
	"errors"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func eventFixture(status int) string {
	return marshal(map[string]any{"method": "OnEventNotify", "params": map[string]any{"events": []any{map[string]any{"eventId": "event-A", "eventType": 131329, "srcIndex": "camera-A", "srcType": "camera", "status": status, "happenTime": "2026-12-28T12:00:00+08:00", "data": map[string]any{"private": "discarded"}}}}})
}
func eventHandler(t *testing.T) (*handler, map[string]any) {
	t.Helper()
	cfg := testConfig()
	h := newHandler(sdk.ConnectorInfo{})
	var err error
	h.store, err = openEventStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h.accesses[value(cfg, "event_receiver_key")] = cfg
	_ = h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "d", DeviceConfig: cfg, AccessToken: "fixture-token"})
	h.bindingsReady = true
	return h, cfg
}
func push(h *handler, cfg map[string]any, body string) int {
	r := httptest.NewRequest("POST", "/isecure/events/"+value(cfg, "event_receiver_key"), strings.NewReader(body))
	w := httptest.NewRecorder()
	h.receiveEvents(w, r)
	return w.Code
}
func TestEventDedupPreservesStartStopAndIsTenantScoped(t *testing.T) {
	h, cfg := eventHandler(t)
	sent := 0
	h.send = func(id string, p map[string]any) error {
		sent++
		if id != "d" || p["private"] != nil {
			t.Fatal("misrouted or raw data leaked")
		}
		return nil
	}
	for _, s := range []int{1, 1, 2, 2} {
		if code := push(h, cfg, eventFixture(s)); code != 200 {
			t.Fatalf("callback %d", code)
		}
	}
	if err := h.flushEvents(); err != nil {
		t.Fatal(err)
	}
	if sent != 2 {
		t.Fatalf("expected start and stop, got %d", sent)
	}
	other := clone(cfg)
	other["app_key"] = "tenant-B"
	other["event_receiver_key"] = "abcdef0123456789abcdef0123456789"
	h.accesses[value(other, "event_receiver_key")] = other
	if code := push(h, other, eventFixture(1)); code != 200 {
		t.Fatal(code)
	}
	_ = h.flushEvents()
	if sent != 2 {
		t.Fatal("cross-tenant delivery")
	}
}
func TestEventQueueSurvivesRestartAndWaitsForBindingReconciliation(t *testing.T) {
	h, cfg := eventHandler(t)
	h.send = func(string, map[string]any) error { return errors.New("broker unavailable") }
	if push(h, cfg, eventFixture(1)) != 200 {
		t.Fatal("durable accept failed")
	}
	_ = h.flushEvents()
	s, err := openEventStore(filepath.Dir(h.store.path))
	if err != nil {
		t.Fatal(err)
	}
	restarted := newHandler(sdk.ConnectorInfo{})
	restarted.store = s
	_ = restarted.flushEvents()
	if len(s.entries) != 1 {
		t.Fatal("state lost before reconciliation")
	}
	for _, v := range s.entries {
		if len(v.Pending) != 1 {
			t.Fatal("pending dropped before startup reconciliation")
		}
	}
	sent := 0
	restarted.send = func(string, map[string]any) error { sent++; return nil }
	_ = restarted.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "d", DeviceConfig: cfg, AccessToken: "rotated-token"})
	restarted.bindingsReady = true
	_ = restarted.flushEvents()
	if sent != 1 {
		t.Fatal("restart did not deliver backlog")
	}
	restarted.accesses = h.accesses
	if push(restarted, cfg, eventFixture(1)) != 200 {
		t.Fatal("replay failed")
	}
	_ = restarted.flushEvents()
	if sent != 1 {
		t.Fatal("replay delivered twice")
	}
	b, _ := os.ReadFile(s.path)
	if strings.Contains(string(b), "fixture-only-secret") || strings.Contains(string(b), "discarded") {
		t.Fatal("state contains credentials or raw event data")
	}
}
func TestUnbindAndChangePreventQueuedCrossDeviceDelivery(t *testing.T) {
	h, cfg := eventHandler(t)
	if push(h, cfg, eventFixture(1)) != 200 {
		t.Fatal("accept")
	}
	_ = h.OnDeviceDelete(context.Background(), sdk.DeviceDeleteRequest{DeviceID: "d"})
	sent := 0
	h.send = func(string, map[string]any) error { sent++; return nil }
	_ = h.flushEvents()
	if sent != 0 {
		t.Fatal("sent after unbind")
	}
	other := clone(cfg)
	other["camera_index_code"] = "camera-B"
	_ = h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "d", DeviceConfig: other, AccessToken: "new"})
	_ = h.flushEvents()
	if sent != 0 {
		t.Fatal("old alarm attached to new camera")
	}
}
func TestCallbackRejectsBadMetadataUnknownReceiverAndOversize(t *testing.T) {
	h, cfg := eventHandler(t)
	for _, body := range []string{`{}`, `{"method":"OnEventNotify","params":{"events":[]}}`, strings.ReplaceAll(eventFixture(1), "2026-12-28T12:00:00+08:00", "bad"), strings.ReplaceAll(eventFixture(1), `"status":1`, `"status":99`)} {
		if push(h, cfg, body) != 400 {
			t.Fatal("invalid payload accepted")
		}
	}
	other := clone(cfg)
	other["event_receiver_key"] = "unknown"
	if push(h, other, eventFixture(1)) != 404 {
		t.Fatal("unknown receiver")
	}
	if push(h, cfg, strings.Repeat("a", (1<<20)+1)) != 413 {
		t.Fatal("body limit missing")
	}
	// An event outside the explicit allowlist is acknowledged without a delivery.
	if push(h, cfg, strings.ReplaceAll(eventFixture(1), "131329", "131330")) != 200 || len(h.store.entries) != 0 {
		t.Fatal("event allowlist ignored")
	}
}
func TestCorruptStateFailsClosedAndCapacityReturnsRetryableFailure(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "events.json"), []byte("invalid"), 0600)
	if _, err := openEventStore(dir); err == nil {
		t.Fatal("corrupt state silently reset")
	}
	h, cfg := eventHandler(t)
	for i := 0; i < 10000; i++ {
		h.store.entries[hash(string(rune(i)))] = storedEvent{Received: time.Now()}
	}
	if push(h, cfg, eventFixture(1)) != 503 {
		t.Fatal("capacity did not reject before acknowledgement")
	}
}
func TestSubscriptionIsExplicitRetriesAndDoesNotGloballyUnsubscribe(t *testing.T) {
	calls := 0
	fail := true
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == subscriptionViewPath {
			envelope(w, map[string]any{"detail": []any{map[string]any{"eventTypes": []int{131329}, "eventDest": "https://callback.example.invalid/isecure/events/0123456789abcdef0123456789abcdef"}}})
			return
		}
		if r.URL.Path != subscribePath {
			t.Fatalf("unexpected mutation %s", r.URL.Path)
		}
		calls++
		if fail {
			w.WriteHeader(503)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["eventDest"] != "https://callback.example.invalid/isecure/events/0123456789abcdef0123456789abcdef" || body["subType"] != float64(0) {
			t.Error("invalid subscription")
		}
		envelope(w, nil)
	})
	h := newHandler(sdk.ConnectorInfo{})
	accesses := []map[string]any{{"voucher": cfg}}
	if h.syncAccesses(context.Background(), accesses) == nil {
		t.Fatal("subscription error hidden")
	}
	fail = false
	if err := h.syncAccesses(context.Background(), accesses); err != nil {
		t.Fatal(err)
	}
	if err := h.syncAccesses(context.Background(), accesses); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal("unchanged subscription repeated")
	}
	if err := h.syncAccesses(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(h.accesses) != 0 {
		t.Fatal("deleted access still registered or global unsubscription sent")
	}
}

func TestSlowMQTTDoesNotBlockDurableCallback(t *testing.T) {
	h, cfg := eventHandler(t)
	if push(h, cfg, eventFixture(1)) != 200 {
		t.Fatal("initial accept")
	}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h.send = func(string, map[string]any) error { close(entered); <-release; return nil }
	go func() { _ = h.flushEvents(); close(done) }()
	<-entered
	// Use another camera-bound receiver to avoid waiting for the per-device publish lock.
	// The durable-state accept itself must not wait for any MQTT call.
	accepted := make(chan error, 1)
	go func() { accepted <- h.store.accept(map[string]storedEvent{"new-event": {Received: time.Now()}}) }()
	select {
	case err := <-accepted:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(time.Second):
		t.Error("MQTT blocked durable event acceptance")
	}
	close(release)
	<-done
	if _, ok := h.store.entries["new-event"]; !ok {
		t.Fatal("concurrent accept overwritten by flush commit")
	}
}

func TestEventFlushPreservesArrivalOrderAndBlocksFailedPredecessor(t *testing.T) {
	s, err := openEventStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first := storedEvent{Received: time.Now().Add(-time.Second), Pending: []delivery{{DeviceID: "d", Scope: "s", Camera: "c", Payload: map[string]any{"status": 1}}}}
	second := storedEvent{Received: time.Now(), Pending: []delivery{{DeviceID: "d", Scope: "s", Camera: "c", Payload: map[string]any{"status": 2}}}}
	if err = s.accept(map[string]storedEvent{"z-start": first, "a-stop": second}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	_ = s.flush(func(d delivery) bool {
		calls++
		if d.Payload["status"] != 1 {
			t.Error("stop overtook failed start")
		}
		return false
	})
	if calls != 1 {
		t.Fatalf("expected just predecessor attempt, got %d", calls)
	}
	order := []any{}
	_ = s.flush(func(d delivery) bool { order = append(order, d.Payload["status"]); return true })
	if len(order) != 2 || order[0] != 1 || order[1] != 2 {
		t.Fatalf("arrival order lost: %v", order)
	}
}
