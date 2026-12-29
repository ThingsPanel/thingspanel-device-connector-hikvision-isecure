package main

import (
	"context"
	"encoding/json"
	"errors"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"log/slog"
	"os"
	"strings"
	"time"
)

func getenv(name string) string           { return strings.TrimSpace(os.Getenv(name)) }
func sameConfig(a, b map[string]any) bool { return marshal(a) == marshal(b) }
func parseMap(v any) map[string]any {
	var out map[string]any
	var raw []byte
	if s, ok := v.(string); ok {
		raw = []byte(s)
	} else {
		raw, _ = json.Marshal(v)
	}
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		return map[string]any{}
	}
	return out
}
func configuration(v any) (map[string]any, error) {
	var raw []byte
	if s, ok := v.(string); ok {
		raw = []byte(s)
	} else {
		raw, _ = json.Marshal(v)
	}
	var cfg map[string]any
	if json.Unmarshal(raw, &cfg) != nil || cfg == nil {
		return nil, errors.New("invalid binding configuration JSON")
	}
	return cfg, nil
}

type desiredBinding struct {
	cfg   map[string]any
	token string
}

func desiredSnapshot(raw json.RawMessage) ([]map[string]any, map[string]desiredBinding, error) {
	// A null/missing payload is not an authoritative empty snapshot. Only [] means remove all.
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, errors.New("platform binding snapshot missing")
	}
	var accesses []map[string]any
	if json.Unmarshal(raw, &accesses) != nil {
		return nil, nil, errors.New("invalid platform access-list shape")
	}
	desired := map[string]desiredBinding{}
	for _, access := range accesses {
		cfg, err := configuration(access["voucher"])
		if err != nil {
			return nil, nil, err
		}
		items, ok := access["devices"].([]any)
		if !ok && access["devices"] != nil {
			return nil, nil, errors.New("invalid devices list")
		}
		for _, item := range items {
			device, ok := item.(map[string]any)
			if !ok {
				return nil, nil, errors.New("invalid device binding")
			}
			id := value(device, "id")
			if id == "" {
				return nil, nil, errors.New("binding missing platform device ID")
			}
			if _, duplicate := desired[id]; duplicate {
				return nil, nil, errors.New("duplicate platform device ID in binding snapshot")
			}
			protocol, err := configuration(device["protocol_config"])
			if err != nil {
				return nil, nil, err
			}
			merged := clone(cfg)
			for k, v := range protocol {
				if k != "camera_index_code" && k != "region_index_code" && k != "encoder_index_code" && k != "device_number" {
					return nil, nil, errors.New("device protocol config contains an unsupported field")
				}
				merged[k] = v
			}
			if number := value(device, "device_number"); number != "" {
				merged["device_number"] = number
			}
			if value(merged, "camera_index_code") == "" {
				return nil, nil, errors.New("binding missing camera_index_code")
			}
			credentials, err := configuration(device["voucher"])
			if err != nil {
				return nil, nil, err
			}
			token := value(credentials, "username")
			if token == "" {
				return nil, nil, errors.New("binding missing device MQTT credential")
			}
			desired[id] = desiredBinding{cfg: merged, token: token}
		}
	}
	return accesses, desired, nil
}
func reconcileOnce(ctx context.Context, platform *sdk.PlatformClient, h *handler) error {
	raw, err := platform.ServiceAccessList(ctx)
	if err != nil {
		return err
	}
	accesses, want, err := desiredSnapshot(raw)
	if err != nil {
		return err
	}
	h.mu.Lock()
	for id := range h.bound {
		if _, exists := want[id]; !exists {
			h.disconnectLocked(id)
			delete(h.bound, id)
			delete(h.tokens, id)
		}
	}
	for id, b := range want {
		if h.tokens[id] != b.token || !sameConfig(h.bound[id], b.cfg) {
			h.disconnectLocked(id)
		}
		h.bound[id] = b.cfg
		h.tokens[id] = b.token
	}
	h.bindingsReady = true
	h.mu.Unlock()
	if err := h.syncAccesses(ctx, accesses); err != nil {
		slog.Warn("event subscription incomplete", "error", err)
	}
	return nil
}
func (h *handler) revokeRuntime() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id := range h.clients {
		h.disconnectLocked(id)
	}
	h.bound = map[string]map[string]any{}
	h.tokens = map[string]string{}
	h.accesses = map[string]map[string]any{}
	h.bindingsReady = false
}
func startReconciliation(ctx context.Context, platform *sdk.PlatformClient, h *handler) {
	if h.info.BackendURL == "" {
		slog.Warn("binding reconciliation unavailable: backend not configured")
		return
	}
	interval := 60 * time.Second
	if d, err := time.ParseDuration(getenv("SERVICE_SYNC_INTERVAL")); err == nil && d >= 5*time.Second {
		interval = d
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if err := reconcileOnce(ctx, platform, h); err != nil {
			if sdk.IsAuthFailure(err) {
				h.revokeRuntime()
				slog.Error("managed runtime identity rejected; bindings revoked")
				return
			}
			slog.Warn("binding snapshot unavailable; retrying at next synchronization")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-h.reconcile:
		}
	}
}
