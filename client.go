package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5" // Required by the vendor's Content-MD5 protocol; authentication uses HMAC-SHA256.
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const cameraPath = "/artemis/api/resource/v1/cameras"
const orgPath = "/artemis/api/resource/v1/org/orgList"
const previewPath = "/artemis/api/video/v2/cameras/previewURLs"
const subscribePath = "/artemis/api/eventService/v1/eventSubscriptionByEventTypes"
const subscriptionViewPath = "/artemis/api/eventService/v1/eventSubscriptionView"

// APIError deliberately excludes vendor msg, URLs and response bodies which may contain secrets.
type APIError struct {
	Path, Code string
	HTTP       int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("iSecure request %s failed (http=%d, code=%s)", e.Path, e.HTTP, e.Code)
}

type serviceClient struct {
	base, key, secret          string
	versionMajor, versionMinor int
	http                       *http.Client
}

func newServiceClient(cfg map[string]any) (*serviceClient, error) {
	u, err := url.Parse(value(cfg, "base_url"))
	if err != nil || u.Host == "" || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("base_url must be an HTTPS origin without credentials, path or query")
	}
	profile := value(cfg, "online_profile")
	if profile != "" && profile != "disabled" && profile != "community-nms-v1" {
		return nil, errors.New("online_profile must be disabled or community-nms-v1")
	}
	key, secret := value(cfg, "app_key"), value(cfg, "app_secret")
	if key == "" || secret == "" || strings.ContainsAny(key+secret, "\r\n") {
		return nil, errors.New("app_key and app_secret are required and must not contain newlines")
	}
	version := strings.TrimPrefix(strings.ToUpper(value(cfg, "isecure_version")), "V")
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+){0,2}$`).MatchString(version) {
		return nil, errors.New("isecure_version is required; confirm deployed iSecure Center and authorized API versions")
	}
	parts := strings.Split(version, ".")
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if path := strings.TrimSpace(os.Getenv("ISCE_CA_FILE")); path != "" {
		pem, err := os.ReadFile(path)
		if err != nil {
			return nil, errors.New("cannot read ISCE_CA_FILE")
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("ISCE_CA_FILE has no CA certificates")
		}
		tr.TLSClientConfig.RootCAs = pool
	}
	return &serviceClient{base: strings.TrimRight(u.String(), "/"), versionMajor: major, versionMinor: minor, key: key, secret: secret, http: &http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func signature(method, path string, header http.Header, names []string, secret string) string {
	var b strings.Builder
	b.WriteString(strings.ToUpper(method) + "\n")
	for _, name := range []string{"Accept", "Content-MD5", "Content-Type", "Date"} {
		if vals, ok := header[http.CanonicalHeaderKey(name)]; ok {
			b.WriteString(strings.Join(vals, ",") + "\n")
		}
	}
	keys := append([]string(nil), names...)
	sort.Strings(keys)
	for _, name := range keys {
		b.WriteString(name + ":" + strings.TrimSpace(header.Get(name)) + "\n")
	}
	b.WriteString(path)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(b.String()))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
func (c *serviceClient) post(ctx context.Context, path string, in, out any) error {
	if !strings.HasPrefix(path, "/artemis/api/") || strings.ContainsAny(path, "?#") {
		return errors.New("unsupported API path")
	}
	body, err := json.Marshal(in)
	if err != nil {
		return errors.New("invalid request JSON")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return errors.New("cannot create iSecure request")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	digest := md5.Sum(body)
	req.Header.Set("Content-MD5", base64.StdEncoding.EncodeToString(digest[:]))
	nonce := make([]byte, 16)
	if _, err = rand.Read(nonce); err != nil {
		return errors.New("cannot generate request nonce")
	}
	req.Header.Set("X-Ca-Key", c.key)
	req.Header.Set("X-Ca-Timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	nonce[6] = (nonce[6] & 0x0f) | 0x40
	nonce[8] = (nonce[8] & 0x3f) | 0x80
	nhex := hex.EncodeToString(nonce)
	req.Header.Set("X-Ca-Nonce", nhex[:8]+"-"+nhex[8:12]+"-"+nhex[12:16]+"-"+nhex[16:20]+"-"+nhex[20:])
	names := []string{"x-ca-key", "x-ca-nonce", "x-ca-timestamp"}
	req.Header.Set("X-Ca-Signature-Headers", strings.Join(names, ","))
	req.Header.Set("X-Ca-Signature", signature(req.Method, path, req.Header, names, c.secret))
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("iSecure transport failure (check reachability, timeout and trusted TLS certificate)")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &APIError{Path: path, HTTP: resp.StatusCode, Code: "http_error"}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil || len(raw) > 4<<20 {
		return errors.New("iSecure response unreadable or exceeds 4 MiB")
	}
	var env struct {
		Code json.RawMessage `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return errors.New("invalid iSecure envelope")
	}
	code := strings.Trim(string(env.Code), "\"")
	if code != "0" {
		if len(code) > 32 || !regexp.MustCompile(`^(0x)?[0-9a-fA-F]+$`).MatchString(code) {
			code = "invalid_code"
		}
		return &APIError{Path: path, HTTP: resp.StatusCode, Code: code}
	}
	if out != nil {
		if len(env.Data) == 0 || string(env.Data) == "null" {
			return errors.New("iSecure response is missing data")
		}
		if json.Unmarshal(env.Data, out) != nil {
			return errors.New("invalid iSecure data shape")
		}
	}
	return nil
}

type camera struct {
	ID      string          `json:"cameraIndexCode"`
	Name    string          `json:"cameraName"`
	Region  string          `json:"regionIndexCode"`
	Status  json.RawMessage `json:"status"`
	Encoder string          `json:"encodeDevIndexCode"`
}
type organization struct {
	ID     string `json:"orgIndexCode"`
	Name   string `json:"orgName"`
	Parent string `json:"parentOrgIndexCode"`
	Path   string `json:"orgPath"`
}
type pageData[T any] struct {
	Total *int `json:"total"`
	Page  int  `json:"pageNo"`
	List  []T  `json:"list"`
}

func getPage[T any](ctx context.Context, c *serviceClient, path string, page, size int) (pageData[T], error) {
	var out pageData[T]
	if page < 1 || page > 100000 || size < 1 || size > 1000 {
		return out, errors.New("page must be 1..100000 and page_size 1..1000")
	}
	err := c.post(ctx, path, map[string]any{"pageNo": page, "pageSize": size}, &out)
	if err == nil && (out.Total == nil || *out.Total < 0 || out.List == nil || len(out.List) > size) {
		err = errors.New("invalid iSecure pagination response")
	}
	return out, err
}
func (c *serviceClient) cameras(ctx context.Context, page, size int) (pageData[camera], error) {
	return getPage[camera](ctx, c, cameraPath, page, size)
}
func (c *serviceClient) organizations(ctx context.Context, page, size int) (pageData[organization], error) {
	return getPage[organization](ctx, c, orgPath, page, size)
}
func (c *serviceClient) preview(ctx context.Context, id, protocol string, stream int) (string, error) {
	if c.versionMajor < 1 || (c.versionMajor == 1 && c.versionMinor < 4) {
		return "", errors.New("preview v2 requires iSecure Center V1.4+ and explicit API authorization")
	}
	if id == "" || stream < 0 || stream > 2 {
		return "", errors.New("camera ID required and stream_type must be 0, 1 or 2")
	}
	switch protocol {
	case "rtsp", "rtmp", "hls", "ws":
	default:
		return "", errors.New("protocol must be rtsp, rtmp, hls or ws")
	}
	var data struct {
		URL string `json:"url"`
	}
	err := c.post(ctx, previewPath, map[string]any{"cameraIndexCode": id, "protocol": protocol, "streamType": stream, "transmode": 1}, &data)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(data.URL)
	if err != nil || u.Host == "" {
		return "", errors.New("invalid upstream preview URL")
	}
	allowed := map[string]bool{"rtsp": true, "rtmp": true, "http": true, "https": true, "ws": true, "wss": true}
	if !allowed[u.Scheme] {
		return "", errors.New("unsupported upstream preview URL scheme")
	}
	return data.URL, nil
}
func (c *serviceClient) subscribe(ctx context.Context, types []int, dest string) error {
	if err := c.post(ctx, subscribePath, map[string]any{"eventTypes": types, "eventDest": dest, "subType": 0}, nil); err != nil {
		return err
	}
	var view struct {
		Detail []struct {
			Types []int  `json:"eventTypes"`
			Dest  string `json:"eventDest"`
		} `json:"detail"`
	}
	if err := c.post(ctx, subscriptionViewPath, map[string]any{}, &view); err != nil {
		return err
	}
	confirmed := map[int]bool{}
	for _, d := range view.Detail {
		if strings.TrimSpace(d.Dest) == dest {
			for _, typ := range d.Types {
				confirmed[typ] = true
			}
		}
	}
	for _, typ := range types {
		if !confirmed[typ] {
			return errors.New("iSecure subscription readback did not confirm destination and all requested event types")
		}
	}
	return nil
}

// communityOnline is opt-in. Its wire contract is corroborated by public third-party
// implementations, not a claim of vendor certification or compatibility with every ISC release.
func (c *serviceClient) communityOnline(ctx context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		out[id] = "unknown"
	}
	if len(ids) == 0 || len(ids) > 1000 {
		return out, errors.New("online query needs 1..1000 camera index codes")
	}
	var data struct {
		List []struct {
			ID     string          `json:"indexCode"`
			Online json.RawMessage `json:"online"`
		} `json:"list"`
	}
	if err := c.post(ctx, "/artemis/api/nms/v1/online/camera/get", map[string]any{"indexCodes": ids, "pageNo": 1, "pageSize": len(ids)}, &data); err != nil {
		return out, err
	}
	if data.List == nil {
		return out, errors.New("online response missing list")
	}
	seen := map[string]bool{}
	for _, v := range data.List {
		if _, requested := out[v.ID]; !requested {
			continue
		}
		if seen[v.ID] {
			return nil, errors.New("duplicate online resource result")
		}
		seen[v.ID] = true
		switch strings.Trim(string(v.Online), "\"") {
		case "1":
			out[v.ID] = "online"
		case "0":
			out[v.ID] = "offline"
		default:
			out[v.ID] = "unknown"
		}
	}
	return out, nil
}
