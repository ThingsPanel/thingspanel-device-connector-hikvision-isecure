// Offline contract fixture, never a vendor certification or production API server.
package main

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

func env(k, d string) string {
	if s := os.Getenv(k); s != "" {
		return s
	}
	return d
}
func main() {
	var subscriptionMu sync.Mutex
	subscription := map[string]any{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "payload", 400)
			return
		}
		digest := md5.Sum(b)
		keys := strings.Split(r.Header.Get("X-Ca-Signature-Headers"), ",")
		sort.Strings(keys)
		canonical := r.Method + "\n" + r.Header.Get("Accept") + "\n" + base64.StdEncoding.EncodeToString(digest[:]) + "\n" + r.Header.Get("Content-Type") + "\n"
		for _, k := range keys {
			canonical += k + ":" + r.Header.Get(k) + "\n"
		}
		canonical += r.URL.Path
		mac := hmac.New(sha256.New, []byte(env("MOCK_APP_SECRET", "fixture-only-secret")))
		_, _ = mac.Write([]byte(canonical))
		want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		if r.Method != "POST" || r.Header.Get("X-Ca-Key") != env("MOCK_APP_KEY", "fixture-app") || !hmac.Equal([]byte(want), []byte(r.Header.Get("X-Ca-Signature"))) || r.Header.Get("Content-MD5") != base64.StdEncoding.EncodeToString(digest[:]) {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"code":"403"}`))
			return
		}
		var params map[string]any
		if json.Unmarshal(b, &params) != nil {
			http.Error(w, "json", 400)
			return
		}
		var data any
		switch r.URL.Path {
		case "/artemis/api/resource/v1/cameras":
			data = map[string]any{"total": 1, "pageNo": 1, "list": []any{map[string]any{"cameraIndexCode": "camera-A", "cameraName": "Fixture Camera A", "regionIndexCode": "region-A", "encodeDevIndexCode": "encoder-A", "status": nil}}}
		case "/artemis/api/resource/v1/org/orgList":
			data = map[string]any{"total": 1, "pageNo": 1, "list": []any{map[string]any{"orgIndexCode": "org-A", "orgName": "Fixture Organization", "parentOrgIndexCode": "root", "orgPath": "Root/Fixture"}}}
		case "/artemis/api/video/v2/cameras/previewURLs":
			if params["cameraIndexCode"] != "camera-A" {
				_, _ = w.Write([]byte(`{"code":"404"}`))
				return
			}
			data = map[string]any{"url": "rtsp://stream.example.invalid/fixture?ticket=offline-only"}
		case "/artemis/api/eventService/v1/eventSubscriptionByEventTypes":
			subscriptionMu.Lock()
			subscription = map[string]any{"eventTypes": params["eventTypes"], "eventDest": params["eventDest"]}
			subscriptionMu.Unlock()
			data = nil
		case "/artemis/api/eventService/v1/eventSubscriptionView":
			subscriptionMu.Lock()
			data = map[string]any{"detail": []any{subscription}}
			subscriptionMu.Unlock()
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "0", "msg": "success", "data": data})
	})
	server := &http.Server{Addr: env("MOCK_LISTEN_ADDR", ":9443"), Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServeTLS(os.Getenv("MOCK_TLS_CERT_FILE"), os.Getenv("MOCK_TLS_KEY_FILE")))
}
