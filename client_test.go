package main

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func testConfig() map[string]any {
	return map[string]any{"base_url": "https://isc.example.invalid", "isecure_version": "V1.5.100", "app_key": "fixture-app", "app_secret": "fixture-only-secret", "camera_index_code": "camera-A", "event_types": "131329", "event_receiver_key": "0123456789abcdef0123456789abcdef", "event_receiver_origin": "https://callback.example.invalid"}
}
func upstream(t *testing.T, fn http.HandlerFunc) (*httptest.Server, map[string]any) {
	t.Helper()
	s := httptest.NewTLSServer(fn)
	t.Cleanup(s.Close)
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ISCE_CA_FILE", ca)
	cfg := testConfig()
	cfg["base_url"] = s.URL
	return s, cfg
}
func envelope(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"code": "0", "data": data})
}
func TestOfficialAuthenticationVector(t *testing.T) {
	h := http.Header{}
	h.Set("Accept", "*/*")
	h.Set("Content-Type", "text/plain;charset=UTF-8")
	h.Set("header-A", "A")
	h.Set("header-B", "b")
	h.Set("X-Ca-Key", "29666671")
	h.Set("X-Ca-Timestamp", "1479968678000")
	got := signature("POST", "/artemis/api/example?a-body=a&qa=a&qb=B&x-body=x", h, []string{"header-a", "header-b", "x-ca-key", "x-ca-timestamp"}, "empsl21ds3")
	if got != "JRpUpk1ETjzr5gsbo4qoEA9EiQPejvNz12B837xV5HI=" {
		t.Fatalf("official test vector mismatch: %s", got)
	}
}
func TestDiscoverySignsExactJSONAndUsesStableTenantScopedIDs(t *testing.T) {
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sum := md5.Sum(b)
		if r.Method != "POST" || r.URL.Path != cameraPath || r.Header.Get("Content-MD5") != base64.StdEncoding.EncodeToString(sum[:]) || r.Header.Get("X-Ca-Key") != "fixture-app" || r.Header.Get("X-Ca-Signature") == "" {
			t.Error("invalid outgoing authenticated request")
		}
		if string(b) != `{"pageNo":2,"pageSize":1}` {
			t.Errorf("unexpected pagination %s", b)
		}
		envelope(w, map[string]any{"total": 2, "pageNo": 2, "list": []any{map[string]any{"cameraIndexCode": "Camera_A", "cameraName": "门口", "regionIndexCode": "region-A", "status": "1"}}})
	})
	h := newHandler(sdk.ConnectorInfo{})
	req := sdk.DeviceListRequest{Voucher: marshal(cfg), Page: 2, PageSize: 1}
	a, err := h.ListDevices(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if a.Total != 2 || len(a.List) != 1 || strings.Contains(a.List[0].ProtocolConfig, "app_secret") || !strings.Contains(a.List[0].AdditionalInfo, "unknown") {
		t.Fatalf("invalid discovery %#v", a)
	}
	if deviceNumber(cfg, "Camera_A") == deviceNumber(cfg, "camera-a") {
		t.Fatal("case-sensitive vendor IDs collided")
	}
	other := clone(cfg)
	other["app_key"] = "other-tenant"
	if deviceNumber(cfg, "Camera_A") == deviceNumber(other, "Camera_A") {
		t.Fatal("cross-tenant collision")
	}
	if deviceNumber(cfg, strings.Repeat("A", 64)) == deviceNumber(cfg, strings.Repeat("A", 63)+"B") {
		t.Fatal("long IDs collided")
	}
}
func TestDiscoveryEmptyAndVendorLastPage(t *testing.T) {
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		envelope(w, map[string]any{"total": 1, "pageNo": 1, "list": []any{map[string]any{"cameraIndexCode": "A"}}})
	})
	h := newHandler(sdk.ConnectorInfo{})
	out, err := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(cfg), Page: 100000, PageSize: 1000})
	if err != nil || out.Total != 1 || len(out.List) != 0 {
		t.Fatalf("last-page replay not suppressed: %#v %v", out, err)
	}
}
func TestClientRejectsUntrustedTLSAndUnsafeOrigins(t *testing.T) {
	for _, u := range []string{"http://isc.invalid", "https://user:secret@isc.invalid", "https://isc.invalid/artemis", "https://isc.invalid?key=secret"} {
		cfg := testConfig()
		cfg["base_url"] = u
		if _, err := newServiceClient(cfg); err == nil {
			t.Errorf("accepted %s", u)
		}
	}
	s, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) { envelope(w, map[string]any{}) })
	_ = s
	t.Setenv("ISCE_CA_FILE", "")
	c, err := newServiceClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	err = c.post(context.Background(), cameraPath, map[string]any{}, nil)
	if err == nil || strings.Contains(err.Error(), s.URL) {
		t.Fatalf("TLS failure should be safe: %v", err)
	}
}
func TestAPIErrorAndMalformedDataAreNotSuccess(t *testing.T) {
	for _, body := range []string{`{"code":"403","msg":"fixture-only-secret"}`, `{"code":9}`, `{"data":{}}`, `{"code":"0","data":null}`, `{"code":"0","data":{"total":2}}`, `{"code":"0","data":{"total":-1,"list":[]}}`, `not json`} {
		t.Run(body, func(t *testing.T) {
			_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
			c, _ := newServiceClient(cfg)
			_, err := c.cameras(context.Background(), 1, 10)
			if err == nil || strings.Contains(err.Error(), "fixture-only-secret") {
				t.Fatalf("unsafe or missing error: %v", err)
			}
		})
	}
}
func TestPreviewIsOnDemandDoesNotCacheAndChecksVersion(t *testing.T) {
	var calls atomic.Int32
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != previewPath {
			t.Error("unexpected path")
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["cameraIndexCode"] != "camera-A" || body["streamType"] != float64(1) || body["protocol"] != "hls" {
			t.Errorf("wrong preview params %v", body)
		}
		calls.Add(1)
		envelope(w, map[string]any{"url": "https://stream.example.invalid/live?temporary=fixture"})
	})
	h := newHandler(sdk.ConnectorInfo{})
	_ = h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "d", DeviceConfig: cfg, AccessToken: "fixture-token"})
	for i := 0; i < 2; i++ {
		r, err := h.OnCommand(context.Background(), sdk.CommandRequest{DeviceID: "d", Command: map[string]any{"method": "preview", "params": map[string]any{"protocol": "hls", "stream_type": 1}}})
		if err != nil || !r.OK || !strings.Contains(r.Message, "300") {
			t.Fatalf("preview failed %#v %v", r, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("preview cached or not called")
	}
	cfg["isecure_version"] = "V1.3"
	c, err := newServiceClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.preview(context.Background(), "A", "rtsp", 0); err == nil {
		t.Fatal("old version accepted")
	}
	if calls.Load() != 2 {
		t.Fatal("old version issued API call")
	}
}
func TestRedirectNeverForwardsArtemisCredentials(t *testing.T) {
	var leaked atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer target.Close()
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) })
	c, _ := newServiceClient(cfg)
	err := c.post(context.Background(), cameraPath, map[string]any{}, nil)
	var api *APIError
	if !errors.As(err, &api) || api.HTTP != 307 || leaked.Load() {
		t.Fatalf("redirect handling failed: %v", err)
	}
}
func TestOrganizationRequestPreservesHierarchy(t *testing.T) {
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != orgPath {
			t.Fatal("wrong org path")
		}
		envelope(w, map[string]any{"total": 1, "list": []any{map[string]any{"orgIndexCode": "o1", "orgName": "组织", "parentOrgIndexCode": "root", "orgPath": "默认/组织"}}})
	})
	c, _ := newServiceClient(cfg)
	o, err := c.organizations(context.Background(), 1, 10)
	if err != nil || o.List[0].Parent != "root" {
		t.Fatalf("org hierarchy failed %#v %v", o, err)
	}
}

func TestSubscriptionReadbackMustConfirmExactDestinationAndEventTypes(t *testing.T) {
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == subscribePath {
			envelope(w, nil)
			return
		}
		envelope(w, map[string]any{"detail": []any{map[string]any{"eventTypes": []int{131329}, "eventDest": "https://wrong.example.invalid/events"}}})
	})
	c, _ := newServiceClient(cfg)
	if err := c.subscribe(context.Background(), []int{131329}, "https://callback.example.invalid/events"); err == nil {
		t.Fatal("wrong callback readback accepted")
	}
}

func TestCommunityOnlineExplicitStatesMissingAndUnknown(t *testing.T) {
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/artemis/api/nms/v1/online/camera/get" {
			t.Fatal("wrong online path")
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["pageNo"] != float64(1) || len(body["indexCodes"].([]any)) != 4 {
			t.Error("wrong online request")
		}
		envelope(w, map[string]any{"list": []any{map[string]any{"indexCode": "A", "online": "1"}, map[string]any{"indexCode": "B", "online": 0}, map[string]any{"indexCode": "C", "online": 2}, map[string]any{"indexCode": "outside", "online": 1}}})
	})
	c, _ := newServiceClient(cfg)
	states, err := c.communityOnline(context.Background(), []string{"A", "B", "C", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if states["A"] != "online" || states["B"] != "offline" || states["C"] != "unknown" || states["missing"] != "unknown" {
		t.Fatalf("bad online map %v", states)
	}
}
func TestCommunityOnlineFailureDoesNotGuessOffline(t *testing.T) {
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) })
	c, _ := newServiceClient(cfg)
	states, err := c.communityOnline(context.Background(), []string{"A"})
	if err == nil || states["A"] != "unknown" {
		t.Fatal("unauthorized response became offline")
	}
}

func TestDiscoveryUsesNativePlatformAllocatedBindingNumber(t *testing.T) {
	_, cfg := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		envelope(w, map[string]any{"total": 1, "list": []any{map[string]any{"cameraIndexCode": "camera-A", "cameraName": "A"}}})
	})
	h := newHandler(sdk.ConnectorInfo{})
	bound := clone(cfg)
	bound["device_number"] = "svc-native-allocated-id"
	_ = h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "native-device", DeviceConfig: bound, AccessToken: "fixture"})
	out, err := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(cfg), Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !out.List[0].IsBind || out.List[0].DeviceNumber != "svc-native-allocated-id" {
		t.Fatal("native binding number was not reflected in discovery")
	}
}
