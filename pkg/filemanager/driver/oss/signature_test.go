package oss

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
)

const (
	ossTestKeyID     = "ext-synthetic-ak"
	ossTestSecret    = "ext-synthetic-secret"
	ossTestBucket    = "ext-test-bucket"
	ossTestRegion    = "cn-hangzhou"
	ossTestObject    = "隔离/é space+%.jpg"
	ossV4Algorithm   = "OSS4-HMAC-SHA256"
	ossV4Terminator  = "aliyun_v4_request"
	ossV4TimeLayout  = "20060102T150405Z"
	ossV4MaxSeconds  = 604800
	ossTestChunkSize = 100 << 10
)

type signatureTestSettings struct{ setting.Provider }

func (signatureTestSettings) ThumbSize(context.Context) (int, int) { return 256, 144 }
func (signatureTestSettings) SiteURL(context.Context) *url.URL {
	return &url.URL{Scheme: "https", Host: "callback.example.test"}
}

func signatureTestDriver(t *testing.T, endpoint string, isPrivate bool, settings *types.PolicySetting) *Driver {
	t.Helper()
	h, err := New(context.Background(), &ent.StoragePolicy{
		Server: endpoint, Type: types.PolicyTypeOss, BucketName: ossTestBucket,
		AccessKey: ossTestKeyID, SecretKey: ossTestSecret, IsPrivate: isPrivate, Settings: settings,
	}, signatureTestSettings{}, nil, logging.NewConsoleLogger(logging.LevelError), nil)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestValidateSignatureSettings(t *testing.T) {
	if err := ValidateSignatureSettings(nil); err != nil {
		t.Fatalf("nil legacy settings: %v", err)
	}
	for _, tc := range []struct {
		name, mode, region string
		valid              bool
	}{
		{name: "legacy leaves regional settings alone", region: "ignored_legacy_value", valid: true},
		{name: "canonical v4", mode: "v4", region: "cn-hangzhou", valid: true},
		{name: "trim region boundary whitespace", mode: "v4", region: " \tcn-hangzhou\r\n", valid: true},
		{name: "one character", mode: "v4", region: "7", valid: true},
		{name: "maximum region length", mode: "v4", region: strings.Repeat("a", 63), valid: true},
		{name: "missing region", mode: "v4"},
		{name: "region too long", mode: "v4", region: strings.Repeat("a", 64)},
		{name: "uppercase region", mode: "v4", region: "cn-Hangzhou"},
		{name: "leading hyphen", mode: "v4", region: "-cn-hangzhou"},
		{name: "trailing hyphen", mode: "v4", region: "cn-hangzhou-"},
		{name: "internal whitespace", mode: "v4", region: "cn- hangzhou"},
		{name: "unicode", mode: "v4", region: "cn-杭州"},
		{name: "path segment", mode: "v4", region: "cn-hangzhou/oss"},
		{name: "unsupported mode", mode: "v2", region: "cn-hangzhou"},
		{name: "only exact v4", mode: "V4", region: "cn-hangzhou"},
		{name: "no whitespace in signature mode", mode: " v4", region: "cn-hangzhou"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSignatureSettings(&types.PolicySetting{OSSSignatureVersion: tc.mode, Region: tc.region})
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %v, want %v (err: %v)", err == nil, tc.valid, err)
			}
		})
	}
}

func TestOSSLegacySourceSignatureWire(t *testing.T) {
	h := signatureTestDriver(t, "https://legacy.example.test", true, &types.PolicySetting{Region: "ignored_legacy_value"})
	expire := time.Now().Add(10 * time.Minute)
	value, err := h.Source(context.Background(), fs.NewEntity(&ent.Entity{Source: ossTestObject}), &driver.GetSourceArgs{Expire: &expire})
	if err != nil {
		t.Fatal(err)
	}
	u := parseOSSFixtureURL(t, value)
	q := u.Query()
	if u.Host != ossTestBucket+".legacy.example.test" || u.Path != "/"+ossTestObject || len(q) != 3 || q.Get("OSSAccessKeyId") != ossTestKeyID {
		t.Fatalf("unexpected legacy URL host, path, or auth fields: %s %s %v", u.Host, u.Path, q)
	}
	seconds, err := strconv.ParseInt(q.Get("Expires"), 10, 64)
	if err != nil || seconds < expire.Unix()-2 || seconds > expire.Unix() {
		t.Fatalf("legacy Expires is not an absolute Unix timestamp close to requested expiry: %d, %v", seconds, err)
	}
	canonical := "GET\n\n\n" + q.Get("Expires") + "\n/" + ossTestBucket + "/" + ossTestObject
	mac := hmac.New(sha1.New, []byte(ossTestSecret))
	_, _ = mac.Write([]byte(canonical))
	if q.Get("Signature") != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatal("legacy V1 signature changed")
	}
}

func TestOSSV4SourceEndpointsAndExpiry(t *testing.T) {
	ctx := context.Background()
	h := signatureTestDriver(t, "https://cdn.example.test", true, &types.PolicySetting{
		OSSSignatureVersion: "v4", Region: "  " + ossTestRegion + "  ", UseCname: true,
		ServerSideEndpoint: "https://internal.example.test",
	})
	e := fs.NewEntity(&ent.Entity{Source: ossTestObject})
	far := time.Now().Add(30 * 24 * time.Hour)
	for _, endpoint := range []struct {
		name   string
		ctx    context.Context
		host   string
		expire *time.Time
	}{
		{"public CNAME", ctx, "cdn.example.test", nil},
		{"explicit internal", context.WithValue(ctx, driver.ForceUsePublicEndpointCtx{}, false), ossTestBucket + ".internal.example.test", &far},
		{"public CNAME after internal", ctx, "cdn.example.test", &far},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			value, err := h.Source(endpoint.ctx, e, &driver.GetSourceArgs{
				Expire: endpoint.expire, DisplayName: "界面 +.jpg", IsDownload: true, Speed: 1024,
			})
			if err != nil {
				t.Fatal(err)
			}
			u := parseOSSFixtureURL(t, value)
			if u.Host != endpoint.host || u.Scheme != "https" || u.Path != "/"+ossTestObject {
				t.Fatalf("unexpected endpoint or object: %s %s", u.Host, u.Path)
			}
			q := u.Query()
			if q.Get("x-oss-traffic-limit") != "819200" || !strings.Contains(q.Get("response-content-disposition"), "filename*=UTF-8''%E7%95%8C%E9%9D%A2%20+.jpg") {
				t.Fatalf("download options missing from signed URL: %v", q)
			}
			if err := verifyFixtureV4Query(http.MethodGet, u, nil, ossV4MaxSeconds-1, ossV4MaxSeconds); err != nil {
				t.Fatal(err)
			}
		})
	}
	expired := time.Now().Add(-time.Minute)
	if u, err := h.Source(ctx, e, &driver.GetSourceArgs{Expire: &expired}); err == nil || u != "" {
		t.Fatal("expired private V4 download produced a URL")
	}
}

func TestOSSV4PublicURLKeepsImageProcessing(t *testing.T) {
	h := signatureTestDriver(t, "https://public.example.test", false, &types.PolicySetting{OSSSignatureVersion: "v4", Region: ossTestRegion, UseCname: true})
	ctx := context.Background()
	e := fs.NewEntity(&ent.Entity{Source: ossTestObject})
	urlValue, err := h.Thumb(ctx, nil, ".jpg", e)
	if err != nil {
		t.Fatal(err)
	}
	thumb := parseOSSFixtureURL(t, urlValue)
	if q := thumb.Query(); len(q) != 1 || q.Get("x-oss-process") != "image/resize,m_lfit,h_144,w_256" {
		t.Fatalf("public V4 thumbnail must keep only x-oss-process: %v", q)
	}
	if thumb.Host != "public.example.test" || thumb.Path != "/"+ossTestObject {
		t.Fatalf("public V4 changed the object address: %s %s", thumb.Host, thumb.Path)
	}
	urlValue, err = h.Source(ctx, e, &driver.GetSourceArgs{IsDownload: true, DisplayName: "synthetic.jpg", Speed: 10})
	if err != nil {
		t.Fatal(err)
	}
	if u := parseOSSFixtureURL(t, urlValue); u.RawQuery != "" {
		t.Fatal("public V4 source must not leak signing fields or signed response options")
	}
}

func parseOSSFixtureURL(t *testing.T, value string) *url.URL {
	t.Helper()
	u, err := url.Parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func ossFixtureMAC(key []byte, value string) []byte {
	digest := hmac.New(sha256.New, key)
	_, _ = digest.Write([]byte(value))
	return digest.Sum(nil)
}

// Compute the fixture signature independently from the SDK, using the
// request's URL parameters (except its signature) and actual HTTP headers.
// This detects drift between the browser's request shape and what we sign.
func ossFixtureV4Signature(method, query, date, day string, headers http.Header) string {
	resource := "/" + ossTestBucket + "/" + strings.NewReplacer("+", "%20", "%2F", "/").Replace(url.QueryEscape(ossTestObject))
	canonicalHeaders := make([]string, 0, len(headers))
	for name, values := range headers {
		name = strings.ToLower(name)
		if name == "content-type" || name == "content-md5" || strings.HasPrefix(name, "x-oss-") {
			canonicalHeaders = append(canonicalHeaders, name+":"+strings.Trim(values[0], " "))
		}
	}
	sort.Strings(canonicalHeaders)
	canonicalHeaderBlock := ""
	if len(canonicalHeaders) != 0 {
		canonicalHeaderBlock = strings.Join(canonicalHeaders, "\n") + "\n"
	}
	payload := headers.Get("x-oss-content-sha256")
	if payload == "" {
		payload = "UNSIGNED-PAYLOAD"
	}
	canonicalRequest := strings.Join([]string{method, resource, query, canonicalHeaderBlock, "", payload}, "\n")
	hashed := sha256.Sum256([]byte(canonicalRequest))
	scope := day + "/" + ossTestRegion + "/oss/" + ossV4Terminator
	toSign := strings.Join([]string{ossV4Algorithm, date, scope, hex.EncodeToString(hashed[:])}, "\n")
	key := []byte("aliyun_v4" + ossTestSecret)
	for _, step := range []string{day, ossTestRegion, "oss", ossV4Terminator} {
		key = ossFixtureMAC(key, step)
	}
	return hex.EncodeToString(ossFixtureMAC(key, toSign))
}

func verifyFixtureV4Query(method string, u *url.URL, headers http.Header, min, max int) error {
	q := u.Query()
	date := q.Get("x-oss-date")
	when, dateErr := time.Parse(ossV4TimeLayout, date)
	if dateErr != nil || q.Get("x-oss-signature-version") != ossV4Algorithm {
		return fmt.Errorf("missing or invalid V4 date/algorithm")
	}
	day := when.Format("20060102")
	scope := ossTestKeyID + "/" + day + "/" + ossTestRegion + "/oss/" + ossV4Terminator
	if q.Get("x-oss-credential") != scope || q.Has("OSSAccessKeyId") || q.Has("x-oss-additional-headers") {
		return fmt.Errorf("V4 credential scope or required request headers are not as expected")
	}
	expires, err := strconv.Atoi(q.Get("x-oss-expires"))
	if err != nil || expires < min || expires > max {
		return fmt.Errorf("V4 URL expiry = %d, want [%d, %d]", expires, min, max)
	}
	var canonicalParts []string
	for _, part := range strings.Split(u.RawQuery, "&") {
		if !strings.HasPrefix(part, "x-oss-signature=") {
			canonicalParts = append(canonicalParts, part)
		}
	}
	sort.Strings(canonicalParts)
	if got := q.Get("x-oss-signature"); len(q["x-oss-signature"]) != 1 || !hmac.Equal([]byte(got), []byte(ossFixtureV4Signature(method, strings.Join(canonicalParts, "&"), date, day, headers))) {
		return fmt.Errorf("V4 signature does not match the actual request")
	}
	return nil
}

func TestOSSV4MultipartBrowserContract(t *testing.T) {
	const uploadID = "isolated-upload-ID"
	var requests, initiates, parts, completions atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fail := func(msg string) {
			t.Error(msg)
			http.Error(w, msg, http.StatusForbidden)
		}
		if r.URL.Path != "/"+ossTestBucket+"/"+ossTestObject {
			fail("multipart request did not address the fixture bucket/key")
			return
		}
		q := r.URL.Query()
		switch {
		case r.Method == http.MethodPost && q.Has("uploads"):
			initiates.Add(1)
			date := r.Header.Get("Date")
			when, err := http.ParseTime(date)
			if ossDate := r.Header.Get("x-oss-date"); ossDate != "" {
				date = ossDate
				when, err = time.Parse(ossV4TimeLayout, ossDate)
			}
			day := when.Format("20060102")
			scope := ossTestKeyID + "/" + day + "/" + ossTestRegion + "/oss/" + ossV4Terminator
			expected := ossV4Algorithm + " Credential=" + scope + ",Signature=" + ossFixtureV4Signature(r.Method, r.URL.RawQuery, date, day, r.Header)
			if err != nil || r.Header.Get("Authorization") != expected || r.Header.Get("x-oss-forbid-overwrite") != "true" {
				fail("multipart initiation must carry a valid V4 authorization with overwrite protection")
				return
			}
			w.Header().Set("Content-Type", "application/xml")
			_, _ = fmt.Fprint(w, `<InitiateMultipartUploadResult><UploadId>`+uploadID+`</UploadId></InitiateMultipartUploadResult>`)
		case (r.Method == http.MethodPut || r.Method == http.MethodPost) && q.Get("uploadId") == uploadID:
			if err := verifyFixtureV4Query(r.Method, r.URL, r.Header, 1, 120); err != nil {
				fail(err.Error())
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, ossTestChunkSize+8))
			if err != nil || r.Header.Get("Content-Type") != "application/octet-stream" || r.Header.Get("Expires") != "" {
				fail("multipart fixture must use the existing uploader's headers only")
				return
			}
			if r.Method == http.MethodPut {
				n := parts.Add(1)
				want := strings.Repeat("a", ossTestChunkSize)
				if n == 2 {
					want = "tail"
				}
				if n > 2 || q.Get("partNumber") != strconv.Itoa(int(n)) || string(body) != want {
					fail("unexpected multipart part number or payload")
					return
				}
				w.Header().Set("ETag", fmt.Sprintf(`"synthetic-part-%d"`, n))
				return
			}
			completions.Add(1)
			decoded, decodeErr := base64.StdEncoding.DecodeString(q.Get("callback"))
			var callback CallbackPolicy
			if decodeErr != nil || json.Unmarshal(decoded, &callback) != nil ||
				callback.CallbackURL != "https://callback.example.test/api/v4/callback/oss/fixture-session/fixture-secret" ||
				callback.CallbackBodyType != "application/json" || !callback.CallbackSNI || !strings.Contains(callback.CallbackBody, "${object}") ||
				len(body) != 0 || parts.Load() != 2 || r.Header.Get("x-oss-forbid-overwrite") != "true" || r.Header.Get("x-oss-complete-all") != "yes" {
				fail("completion did not preserve callback and browser-specific completion contract")
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			fail("unexpected localhost OSS request")
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	h := signatureTestDriver(t, server.URL, true, &types.PolicySetting{OSSSignatureVersion: "v4", Region: ossTestRegion, ChunkSize: ossTestChunkSize})
	uri, err := fs.NewUriFromString("cloudreve://my/fixture.jpg")
	if err != nil {
		t.Fatal(err)
	}
	props := &fs.UploadProps{
		Uri: uri, Size: ossTestChunkSize + 4, SavePath: ossTestObject, UploadSessionID: "fixture-session",
		MimeType: "image/jpeg", ExpireAt: time.Now().Add(-time.Minute),
	}
	session := &fs.UploadSession{Props: props, CallbackSecret: "fixture-secret"}
	file := &fs.UploadRequest{Props: props}
	if credentials, err := h.Token(ctx, session, file); err == nil || credentials != nil || requests.Load() != 0 || session.UploadID != "" {
		t.Fatal("expired V4 session reached multipart initiation or minted credentials")
	}
	props.ExpireAt = time.Now().Add(2 * time.Minute)
	credentials, err := h.Token(ctx, session, file)
	if err != nil {
		t.Fatal(err)
	}
	if initiates.Load() != 1 || credentials.SessionID != props.UploadSessionID || credentials.UploadID != uploadID || session.UploadID != uploadID || credentials.ChunkSize != ossTestChunkSize || len(credentials.UploadURLs) != 2 {
		t.Fatal("V4 multipart initiation returned the wrong session, part count, or chunk size")
	}
	// Mirror the OSS uploader: PUT binary parts; POST an empty body plus
	// exactly the Content-Type and two x-oss headers expected by its signer.
	client := server.Client()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	local := parseOSSFixtureURL(t, server.URL)
	send := func(method, address, payload string) {
		t.Helper()
		u := parseOSSFixtureURL(t, address)
		if u.Host != local.Host || u.Scheme != local.Scheme || u.User != nil {
			t.Fatalf("refusing request outside exact test listener: %s", u.Host)
		}
		req, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		if method == http.MethodPost {
			req.Header.Set("x-oss-forbid-overwrite", "true")
			req.Header.Set("x-oss-complete-all", "yes")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("browser-shaped %s rejected with HTTP %d", method, resp.StatusCode)
		}
		if method == http.MethodPut && resp.Header.Get("ETag") == "" {
			t.Fatal("multipart part did not return an ETag")
		}
	}
	send(http.MethodPut, credentials.UploadURLs[0], strings.Repeat("a", ossTestChunkSize))
	send(http.MethodPut, credentials.UploadURLs[1], "tail")
	send(http.MethodPost, credentials.CompleteURL, "")
	if requests.Load() != 4 || parts.Load() != 2 || completions.Load() != 1 {
		t.Fatal("test did not reach the intended initiate, parts and completion exactly once")
	}
}
