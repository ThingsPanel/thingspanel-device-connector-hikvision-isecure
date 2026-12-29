package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

type handler struct {
	commandSlots  chan struct{}
	publishMu     sync.Mutex
	bindingsReady bool
	info          sdk.ConnectorInfo
	mu            sync.RWMutex
	bound         map[string]map[string]any
	tokens        map[string]string
	clients       map[string]mqtt.Client
	accesses      map[string]map[string]any
	subscribed    map[string]string
	reconcile     chan struct{}
	store         *eventStore
	send          func(string, map[string]any) error // Optional test sink; production uses device MQTT credentials.
}

func newHandler(info sdk.ConnectorInfo) *handler {
	return &handler{commandSlots: make(chan struct{}, 2), info: info, bound: map[string]map[string]any{}, tokens: map[string]string{}, clients: map[string]mqtt.Client{}, accesses: map[string]map[string]any{}, subscribed: map[string]string{}, reconcile: make(chan struct{}, 1)}
}
func value(m map[string]any, k string) string { s, _ := m[k].(string); return strings.TrimSpace(s) }
func marshal(v any) string                    { b, _ := json.Marshal(v); return string(b) }
func clone(m map[string]any) map[string]any {
	b, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}
func hash(s string) string { d := sha256.Sum256([]byte(s)); return hex.EncodeToString(d[:]) }
func scope(cfg map[string]any) string {
	return hash(value(cfg, "base_url") + "\x00" + value(cfg, "app_key"))
}
func deviceNumber(cfg map[string]any, id string) string {
	return "isc-" + hash(scope(cfg) + "\x00" + id)[:28]
}
func (h *handler) FormConfig(context.Context) (sdk.FormConfig, error) {
	props := map[string]any{}
	fields := []struct{ k, t, d string }{
		{"base_url", "iSecure Center HTTPS 地址", "仅填写 https://主机:端口；需信任服务器证书"},
		{"isecure_version", "现场产品版本", "确认实际 iSecure Center 版本和接口授权；预览 v2 要求 V1.4+"},
		{"app_key", "Artemis AppKey", "每个租户接入点使用独立合作方凭据，限制 API 与资源范围"},
		{"app_secret", "Artemis AppSecret", "保存在租户接入点，不写入镜像或设备配置"},
		{"event_types", "订阅事件类型", "可选：现场官方事件码，英文逗号分隔；为空时不订阅"},
		{"event_receiver_key", "事件接收路径密钥", "启用事件时必填：32 到 64 位随机十六进制串，每个接入点唯一"},
		{"event_receiver_origin", "事件接收 HTTPS 地址", "上游可达的连接器反向代理地址，不能带路径；应配置来源 IP 白名单"},
	}
	props["online_profile"] = map[string]any{"type": "string", "title": "在线查询模式", "enum": []string{"disabled", "community-nms-v1"}, "default": "disabled", "description": "community-nms-v1 为公开资料交叉核对的实验接口，未做厂商现场认证；未知值保持 unknown"}
	order := []string{"online_profile"}
	for _, f := range fields {
		p := map[string]any{"type": "string", "title": f.t, "description": f.d}
		if f.k == "app_secret" || f.k == "event_receiver_key" {
			p["inputType"] = "password"
		}
		props[f.k] = p
		order = append(order, f.k)
	}
	return sdk.FormConfig{Schema: map[string]any{"type": "object", "title": "海康 iSecure Center OpenAPI", "properties": props, "required": []string{"base_url", "isecure_version", "app_key", "app_secret"}, "x-order": order}}, nil
}
func (h *handler) FormConfigFor(ctx context.Context, r sdk.FormConfigRequest) (sdk.FormConfig, error) {
	if r.FormType == "CFG" {
		return sdk.FormConfig{Schema: map[string]any{"type": "object", "title": "iSecure 摄像头配置", "properties": map[string]any{"camera_index_code": map[string]any{"type": "string", "title": "监控点唯一标识"}}, "required": []string{"camera_index_code"}}}, nil
	}
	return h.FormConfig(ctx)
}
func (h *handler) RawFormDataFor(_ context.Context, r sdk.FormConfigRequest) (any, bool, error) {
	if r.FormType == "VCRT" {
		return map[string]any{}, true, nil
	}
	return nil, false, nil
}
func (h *handler) ListDevices(ctx context.Context, r sdk.DeviceListRequest) (sdk.DeviceListResponse, error) {
	var cfg map[string]any
	if json.Unmarshal([]byte(r.Voucher), &cfg) != nil {
		return sdk.DeviceListResponse{}, errors.New("invalid access-point voucher JSON")
	}
	c, err := newServiceClient(cfg)
	if err != nil {
		return sdk.DeviceListResponse{}, err
	}
	page, size := r.Page, r.PageSize
	if page == 0 {
		page = 1
	}
	if size == 0 {
		size = 10
	}
	data, err := c.cameras(ctx, page, size)
	if err != nil {
		return sdk.DeviceListResponse{}, err
	}
	// Vendor returns its last page for out-of-range page numbers. Do not repeat those devices.
	list := []sdk.DiscoveredDevice{}
	if (page-1)*size >= *data.Total {
		return sdk.DeviceListResponse{Total: *data.Total, List: list}, nil
	}
	seen := map[string]bool{}
	bindings, _ := h.snapshot()
	for _, d := range data.List {
		if d.ID == "" {
			return sdk.DeviceListResponse{}, errors.New("camera resource missing cameraIndexCode")
		}
		if seen[d.ID] {
			return sdk.DeviceListResponse{}, errors.New("duplicate cameraIndexCode in upstream page")
		}
		seen[d.ID] = true
		number := deviceNumber(cfg, d.ID)
		isBound := false
		for _, binding := range bindings {
			if scope(binding) == scope(cfg) && value(binding, "camera_index_code") == d.ID && value(binding, "device_number") != "" {
				number = value(binding, "device_number")
				isBound = true
				break
			}
		}
		list = append(list, sdk.DiscoveredDevice{DeviceName: d.Name, DeviceNumber: number, IsBind: isBound, Description: "iSecure Center 摄像头通道", ProtocolConfig: marshal(map[string]any{"camera_index_code": d.ID, "region_index_code": d.Region, "encoder_index_code": d.Encoder}), AdditionalInfo: marshal(map[string]any{"camera_online_state": "unknown", "online_reason": "authoritative online API not verified; resource status is an unused extension"})})
	}
	return sdk.DeviceListResponse{Total: *data.Total, List: list}, nil
}
func (h *handler) OnDeviceAdd(_ context.Context, r sdk.DeviceAddRequest) error {
	if r.DeviceID == "" || value(r.DeviceConfig, "camera_index_code") == "" {
		return errors.New("device_id and camera_index_code are required")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.tokens[r.DeviceID] != r.AccessToken || !sameConfig(h.bound[r.DeviceID], r.DeviceConfig) {
		h.disconnectLocked(r.DeviceID)
	}
	h.bound[r.DeviceID] = clone(r.DeviceConfig)
	h.tokens[r.DeviceID] = r.AccessToken
	return nil
}
func (h *handler) OnConfigUpdate(_ context.Context, r sdk.ConfigUpdateRequest) error {
	if value(r.DeviceConfig, "camera_index_code") == "" {
		return errors.New("camera_index_code is required")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.bound[r.DeviceID]; !ok {
		return errors.New("device is not bound")
	}
	h.disconnectLocked(r.DeviceID)
	h.bound[r.DeviceID] = clone(r.DeviceConfig)
	return nil
}
func (h *handler) disconnectLocked(id string) {
	if c := h.clients[id]; c != nil {
		c.Disconnect(0)
	}
	delete(h.clients, id)
}
func (h *handler) OnDeviceDelete(_ context.Context, r sdk.DeviceDeleteRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.disconnectLocked(r.DeviceID)
	delete(h.bound, r.DeviceID)
	delete(h.tokens, r.DeviceID)
	return nil
}
func (h *handler) OnEvent(context.Context, sdk.EventNotification) error {
	select {
	case h.reconcile <- struct{}{}:
	default:
	}
	return nil
}
func (h *handler) snapshot() (map[string]map[string]any, map[string]string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	cfg := map[string]map[string]any{}
	tok := map[string]string{}
	for id, c := range h.bound {
		cfg[id] = clone(c)
		tok[id] = h.tokens[id]
	}
	return cfg, tok
}
func (h *handler) config(id string) (map[string]any, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	cfg, ok := h.bound[id]
	if !ok {
		return nil, errors.New("device is not bound")
	}
	return clone(cfg), nil
}
func integer(v any, def int) (int, error) {
	if v == nil {
		return def, nil
	}
	n, err := strconv.Atoi(fmt.Sprint(v))
	if err != nil {
		return 0, errors.New("parameter must be an integer")
	}
	return n, nil
}
func (h *handler) OnCommand(ctx context.Context, r sdk.CommandRequest) (sdk.CommandResponse, error) {
	cfg, err := h.config(r.DeviceID)
	if err != nil {
		return sdk.CommandResponse{}, err
	}
	method := value(r.Command, "method")
	params := parseMap(r.Command["params"])
	c, err := newServiceClient(cfg)
	if err != nil {
		return sdk.CommandResponse{}, err
	}
	var data any
	switch method {
	case "preview", "query":
		if method == "query" {
			if q, ok := r.Command["params"].(string); !ok || q != "stream_url" {
				return sdk.CommandResponse{}, errors.New("only query stream_url is supported")
			}
		}
		protocol := value(params, "protocol")
		if protocol == "" {
			protocol = "rtsp"
		}
		stream, err := integer(params["stream_type"], 0)
		if err != nil {
			return sdk.CommandResponse{}, err
		}
		u, err := c.preview(ctx, value(cfg, "camera_index_code"), protocol, stream)
		if err != nil {
			return sdk.CommandResponse{}, err
		}
		data = map[string]any{"url": u, "protocol": protocol, "requested_at": time.Now().UTC().Format(time.RFC3339), "validity_seconds": 300, "cache": false}
	case "organizations":
		page, err := integer(params["page"], 1)
		if err != nil {
			return sdk.CommandResponse{}, err
		}
		size, err := integer(params["page_size"], 100)
		if err != nil {
			return sdk.CommandResponse{}, err
		}
		data, err = c.organizations(ctx, page, size)
		if err != nil {
			return sdk.CommandResponse{}, err
		}
	case "online_status":
		state := "unknown"
		source := "disabled"
		if value(cfg, "online_profile") == "community-nms-v1" {
			states, e := c.communityOnline(ctx, []string{value(cfg, "camera_index_code")})
			if e != nil {
				return sdk.CommandResponse{}, e
			}
			state = states[value(cfg, "camera_index_code")]
			source = "experimental-community-nms-v1"
		}
		data = map[string]any{"camera_online_state": state, "source": source, "vendor_certified": false}
	default:
		return sdk.CommandResponse{}, errors.New("supported methods: preview, query stream_url, organizations, online_status")
	}
	// Do not return an expiring URL if this binding changed during the upstream request.
	h.mu.RLock()
	unchanged := sameConfig(h.bound[r.DeviceID], cfg)
	h.mu.RUnlock()
	if !unchanged {
		return sdk.CommandResponse{}, errors.New("binding changed during request")
	}
	return sdk.CommandResponse{OK: true, Message: marshal(data)}, nil
}
func (h *handler) publish(id string, cfg map[string]any, payload map[string]any) error {
	h.publishMu.Lock()
	defer h.publishMu.Unlock()
	h.mu.RLock()
	if !sameConfig(h.bound[id], cfg) {
		h.mu.RUnlock()
		return errors.New("binding changed")
	}
	token, c, sink := h.tokens[id], h.clients[id], h.send
	h.mu.RUnlock()
	if sink != nil {
		return sink(id, payload)
	}
	if token == "" || h.info.MQTTBroker == "" {
		return errors.New("device MQTT credential or broker missing")
	}
	if c == nil || !c.IsConnected() {
		if c != nil {
			c.Disconnect(0)
		}
		opts := mqtt.NewClientOptions().AddBroker(h.info.MQTTBroker).SetClientID("isc-" + hash(h.info.InstanceID + id)[:24]).SetUsername(token).SetConnectTimeout(5 * time.Second).SetWriteTimeout(5 * time.Second).SetAutoReconnect(false)
		opts.SetOrderMatters(false)
		opts.SetOnConnectHandler(func(client mqtt.Client) { h.subscribeCommands(client, id, cfg) })
		c = mqtt.NewClient(opts)
		t := c.Connect()
		if !t.WaitTimeout(6*time.Second) || t.Error() != nil {
			c.Disconnect(0)
			return errors.New("MQTT connection failed")
		}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	h.mu.Lock()
	if h.tokens[id] != token || !sameConfig(h.bound[id], cfg) {
		h.mu.Unlock()
		c.Disconnect(0)
		return errors.New("binding changed")
	}
	h.clients[id] = c
	t := c.Publish("devices/telemetry", 1, false, b)
	h.mu.Unlock()
	if !t.WaitTimeout(6*time.Second) || t.Error() != nil {
		return errors.New("MQTT publish not acknowledged")
	}
	// Only an explicit, recognized upstream state changes platform device status.
	if state, ok := payload["camera_online_state"].(string); ok && (state == "online" || state == "offline") {
		h.mu.RLock()
		valid := h.tokens[id] == token && sameConfig(h.bound[id], cfg)
		if !valid {
			h.mu.RUnlock()
			return errors.New("binding changed")
		}
		status := "0"
		if state == "online" {
			status = "1"
		}
		st := c.Publish("devices/status/"+id, 1, false, status)
		h.mu.RUnlock()
		if !st.WaitTimeout(6*time.Second) || st.Error() != nil {
			return errors.New("MQTT status not acknowledged")
		}
	}
	return nil
}

func (h *handler) publishTelemetry(ctx context.Context) {
	configs, _ := h.snapshot()
	groups := map[string][]string{}
	for id, cfg := range configs {
		groups[scope(cfg)] = append(groups[scope(cfg)], id)
	}
	for _, ids := range groups {
		sort.Strings(ids)
		cfg := configs[ids[0]]
		c, err := newServiceClient(cfg)
		if err != nil {
			continue
		}
		// A single first-page probe reports upstream reachability, never camera online status.
		_, err = c.cameras(ctx, 1, 1)
		reachable := err == nil
		states := map[string]string{}
		source := "disabled"
		if value(cfg, "online_profile") == "community-nms-v1" {
			source = "experimental-community-nms-v1"
			for offset := 0; offset < len(ids); offset += 1000 {
				end := offset + 1000
				if end > len(ids) {
					end = len(ids)
				}
				cameraIDs := []string{}
				for _, id := range ids[offset:end] {
					cameraIDs = append(cameraIDs, value(configs[id], "camera_index_code"))
				}
				result, e := c.communityOnline(ctx, cameraIDs)
				if e == nil {
					for k, v := range result {
						states[k] = v
					}
				}
			}
		}
		for _, id := range ids {
			state := states[value(configs[id], "camera_index_code")]
			if state == "" {
				state = "unknown"
			}
			_ = h.publish(id, configs[id], map[string]any{"upstream_reachable": reachable, "camera_online_state": state, "camera_online_source": source, "observed_at": time.Now().UTC().Format(time.RFC3339Nano)})
		}

	}
}
func (h *handler) runTelemetry(ctx context.Context) {
	interval := 30 * time.Second
	if d, e := time.ParseDuration(getenv("ISCE_POLL_INTERVAL")); e == nil && d >= 5*time.Second {
		interval = d
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for id := range h.clients {
			h.disconnectLocked(id)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			h.publishTelemetry(ctx)
		}
	}
}
func (h *handler) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/isecure/events/") {
			h.receiveEvents(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		next.ServeHTTP(w, r)
	})
}
