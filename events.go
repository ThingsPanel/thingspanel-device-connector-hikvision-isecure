package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type event struct {
	ID         string          `json:"eventId"`
	Type       int             `json:"eventType"`
	Source     string          `json:"srcIndex"`
	SourceType string          `json:"srcType"`
	Status     json.RawMessage `json:"status"`
	Happened   string          `json:"happenTime"`
}
type eventEnvelope struct {
	Method string `json:"method"`
	Params struct {
		Events []event `json:"events"`
	} `json:"params"`
}
type delivery struct {
	DeviceID string         `json:"device_id"`
	Scope    string         `json:"scope"`
	Camera   string         `json:"camera"`
	Payload  map[string]any `json:"payload"`
}
type storedEvent struct {
	Received time.Time  `json:"received"`
	Pending  []delivery `json:"pending"`
}
type eventStore struct {
	mu      sync.Mutex
	path    string
	entries map[string]storedEvent
}

func openEventStore(dir string) (*eventStore, error) {
	if dir == "" {
		return nil, errors.New("ISCE_STATE_DIR is required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, errors.New("cannot create event state directory")
	}
	s := &eventStore{path: filepath.Join(dir, "events.json"), entries: map[string]storedEvent{}}
	b, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil || len(b) > 64<<20 {
		return nil, errors.New("event state unreadable or too large")
	}
	if json.Unmarshal(b, &s.entries) != nil || s.entries == nil {
		return nil, errors.New("invalid event state; refusing to discard deduplication or pending deliveries")
	}
	return s, nil
}
func copyEntries(in map[string]storedEvent) map[string]storedEvent {
	out := map[string]storedEvent{}
	for k, v := range in {
		v.Pending = append([]delivery(nil), v.Pending...)
		out[k] = v
	}
	return out
}
func (s *eventStore) saveLocked(next map[string]storedEvent) error {
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".events-*")
	if err != nil {
		return errors.New("event state unavailable")
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(name, s.path)
	}
	if err != nil {
		return errors.New("cannot commit event state")
	}
	d, err := os.Open(filepath.Dir(s.path))
	if err != nil {
		return errors.New("cannot sync event directory")
	}
	err = d.Sync()
	_ = d.Close()
	if err != nil {
		return errors.New("cannot sync event directory")
	}
	s.entries = next
	return nil
}
func (s *eventStore) accept(batch map[string]storedEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := copyEntries(s.entries)
	now := time.Now()
	for k, v := range next {
		if len(v.Pending) == 0 && now.Sub(v.Received) > 24*time.Hour {
			delete(next, k)
		}
	}
	for k, v := range batch {
		if _, ok := next[k]; !ok {
			next[k] = v
		}
	}
	if len(next) > 10000 {
		return errors.New("event backlog/dedup capacity reached")
	}
	return s.saveLocked(next)
}
func (s *eventStore) flush(send func(delivery) bool) error {
	// Never hold the durable-state lock while waiting for MQTT: callbacks must be
	// able to commit and acknowledge new events even when the broker is slow.
	s.mu.Lock()
	snapshot := copyEntries(s.entries)
	s.mu.Unlock()
	acknowledged := map[string]map[string]bool{}
	attempted := 0
	keys := make([]string, 0, len(snapshot))
	for key := range snapshot {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := snapshot[keys[i]].Received, snapshot[keys[j]].Received
		if a.Equal(b) {
			return keys[i] < keys[j]
		}
		return a.Before(b)
	})
	blocked := map[string]bool{}
	for _, key := range keys {
		entry := snapshot[key]
		for _, d := range entry.Pending {
			target := d.DeviceID + "\x00" + d.Scope + "\x00" + d.Camera
			if blocked[target] {
				continue
			}
			if attempted >= 64 {
				break
			}
			attempted++
			if send(d) {
				if acknowledged[key] == nil {
					acknowledged[key] = map[string]bool{}
				}
				acknowledged[key][target] = true
			} else {
				blocked[target] = true
			}
		}
		if attempted >= 64 {
			break
		}
	}
	if len(acknowledged) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := copyEntries(s.entries)
	for key, ids := range acknowledged {
		entry, ok := next[key]
		if !ok {
			continue
		}
		remaining := []delivery{}
		for _, d := range entry.Pending {
			if !ids[d.DeviceID+"\x00"+d.Scope+"\x00"+d.Camera] {
				remaining = append(remaining, d)
			}
		}
		entry.Pending = remaining
		next[key] = entry
	}
	return s.saveLocked(next)
}

func eventTypes(cfg map[string]any) ([]int, error) {
	raw := value(cfg, "event_types")
	if raw == "" {
		return nil, nil
	}
	out := []int{}
	seen := map[int]bool{}
	for _, s := range strings.Split(raw, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n <= 0 || n > 2147483647 {
			return nil, errors.New("event_types must contain official positive decimal event codes")
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) > 256 {
		return nil, errors.New("at most 256 event types allowed")
	}
	return out, nil
}
func receiver(cfg map[string]any) (string, string, []int, error) {
	types, err := eventTypes(cfg)
	if err != nil || len(types) == 0 {
		return "", "", types, err
	}
	key := value(cfg, "event_receiver_key")
	if len(key) < 32 || len(key) > 64 {
		return "", "", nil, errors.New("event_receiver_key must be 32..64 random hex characters")
	}
	if _, err = hex.DecodeString(key); err != nil {
		return "", "", nil, errors.New("invalid event_receiver_key")
	}
	u, err := url.Parse(value(cfg, "event_receiver_origin"))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", "", nil, errors.New("event_receiver_origin must be an HTTPS origin")
	}
	return key, strings.TrimRight(u.String(), "/") + "/isecure/events/" + key, types, nil
}

// Apply subscriptions only for explicit event configuration. Do not globally unsubscribe on
// device unbind: the vendor's cancellation API is scoped by event type, not callback address.
func (h *handler) syncAccesses(ctx context.Context, accesses []map[string]any) error {
	next := map[string]map[string]any{}
	identities := map[string]bool{}
	errs := []error{}
	for _, a := range accesses {
		cfg := parseMap(a["voucher"])
		key, dest, types, err := receiver(cfg)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if key == "" {
			continue
		}
		identity := hash(value(cfg, "base_url") + "\x00" + value(cfg, "app_key"))
		if identities[identity] {
			h.mu.Lock()
			h.accesses = map[string]map[string]any{}
			h.mu.Unlock()
			return errors.New("reuse of iSecure AppKey across event access points is unsupported; allocate a dedicated AppKey")
		}
		identities[identity] = true
		if _, exists := next[key]; exists {
			h.mu.Lock()
			h.accesses = map[string]map[string]any{}
			h.mu.Unlock()
			return errors.New("event_receiver_key must be unique per access point")
		}
		next[key] = cfg
		h.mu.RLock()
		old := h.subscribed[key]
		h.mu.RUnlock()
		fingerprint := hash(marshal(cfg))
		if old == fingerprint {
			continue
		}
		c, err := newServiceClient(cfg)
		if err == nil {
			err = c.subscribe(ctx, types, dest)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		h.mu.Lock()
		h.subscribed[key] = fingerprint
		h.mu.Unlock()
	}
	h.mu.Lock()
	h.accesses = next
	for key := range h.subscribed {
		if _, ok := next[key]; !ok {
			delete(h.subscribed, key)
		}
	}
	h.mu.Unlock()
	return errors.Join(errs...)
}
func (h *handler) receiveEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/isecure/events/")
	h.mu.RLock()
	cfg, ok := h.accesses[key]
	cfg = clone(cfg)
	h.mu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	if h.store == nil {
		http.Error(w, "event state unavailable", 503)
		return
	}
	var env eventEnvelope
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "payload too large", 413)
		return
	}
	if json.Unmarshal(raw, &env) != nil || env.Method != "OnEventNotify" || len(env.Params.Events) == 0 || len(env.Params.Events) > 256 {
		http.Error(w, "invalid event envelope", 400)
		return
	}
	types, err := eventTypes(cfg)
	if err != nil {
		http.Error(w, "invalid receiver configuration", 503)
		return
	}
	allow := map[int]bool{}
	for _, t := range types {
		allow[t] = true
	}
	configs, _ := h.snapshot()
	batch := map[string]storedEvent{}
	for _, e := range env.Params.Events {
		state := strings.Trim(string(e.Status), "\"")
		n, err := strconv.Atoi(state)
		if err != nil || n < 0 || n > 5 || e.ID == "" || len(e.ID) > 64 || e.Source == "" || len(e.Source) > 64 {
			http.Error(w, "invalid event metadata", 400)
			return
		}
		if _, err = time.Parse(time.RFC3339Nano, e.Happened); err != nil {
			http.Error(w, "invalid happenTime", 400)
			return
		}
		if !allow[e.Type] || e.SourceType != "camera" {
			continue
		}
		deliveries := []delivery{}
		for id, bound := range configs {
			if scope(bound) == scope(cfg) && value(bound, "camera_index_code") == e.Source {
				deliveries = append(deliveries, delivery{DeviceID: id, Scope: scope(cfg), Camera: e.Source, Payload: map[string]any{"alarm_event_id": e.ID, "alarm_event_type": e.Type, "alarm_status": n, "alarm_happen_time": e.Happened, "observed_at": time.Now().UTC().Format(time.RFC3339Nano)}})
			}
		}
		if len(deliveries) == 0 {
			continue
		}
		fingerprint := hash(scope(cfg) + "\x00" + e.ID + "\x00" + e.Source + "\x00" + fmt.Sprint(e.Type) + "\x00" + state + "\x00" + e.Happened)
		batch[fingerprint] = storedEvent{Received: time.Now().UTC(), Pending: deliveries}
	}
	if len(batch) > 0 {
		if err := h.store.accept(batch); err != nil {
			http.Error(w, "event state unavailable or capacity exceeded", 503)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}
func (h *handler) flushEvents() error {
	h.mu.RLock()
	ready := h.bindingsReady
	h.mu.RUnlock()
	if !ready {
		return nil
	}
	if h.store == nil {
		return nil
	}
	return h.store.flush(func(d delivery) bool {
		cfg, err := h.config(d.DeviceID)
		if err != nil || scope(cfg) != d.Scope || value(cfg, "camera_index_code") != d.Camera {
			return true
		}
		return h.publish(d.DeviceID, cfg, d.Payload) == nil
	})
}
func (h *handler) runEvents(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			_ = h.flushEvents()
		}
	}
}
