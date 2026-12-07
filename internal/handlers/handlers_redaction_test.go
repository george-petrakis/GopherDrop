package handlers

import (
	"bytes"
	"encoding/json"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

const (
	testPassword = "pw-redaction-check"
	testText     = "text-redaction-check"
	testFileName = "name-redaction-check.txt"
	testFileBody = "body-redaction-check"
)

// newQuietRouter returns a router without gin's access logger, so tests that
// capture the standard logger only see what the handlers themselves log.
func newQuietRouter(t *testing.T) func(method, target string, body []byte, contentType string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := testutil.DB(t)
	cfg := testutil.Config(t)

	r := gin.New()
	r.POST("/send", CreateSend(cfg, db))
	r.POST("/send/text", CreateTextSend(cfg, db))
	r.POST("/send/file", CreateFileSend(cfg, db))
	r.GET("/send/:id", GetSend(cfg, db))
	r.GET("/send/:id/check", CheckPasswordProtection(db))

	do := func(method, target string, body []byte, contentType string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	return do
}

func createText(t *testing.T, do func(string, string, []byte, string, map[string]string) *httptest.ResponseRecorder, form url.Values) map[string]string {
	t.Helper()
	w := do("POST", "/send/text", []byte(form.Encode()), "application/x-www-form-urlencoded", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("create expected 200 got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parse create response: %v", err)
	}
	return resp
}

func TestCreateResponseHasHashAndExpiresAt(t *testing.T) {
	do := newQuietRouter(t)

	before := time.Now().UTC().Add(-time.Second)
	resp := createText(t, do, url.Values{"data": {testText}})

	if len(resp["hash"]) != 16 {
		t.Fatalf("expected a 16 character hash, got %q", resp["hash"])
	}
	exp, err := time.Parse(time.RFC3339, resp["expires_at"])
	if err != nil {
		t.Fatalf("expires_at is not RFC 3339: %q", resp["expires_at"])
	}
	if exp.Before(before.Add(23*time.Hour)) || exp.After(before.Add(25*time.Hour)) {
		t.Fatalf("expected an expiry about 24h away, got %v", exp)
	}
	if !strings.HasSuffix(resp["expires_at"], "Z") {
		t.Fatalf("expires_at should be UTC, got %q", resp["expires_at"])
	}

	resp = createText(t, do, url.Values{"data": {testText}, "expires": {"2h"}})
	exp, _ = time.Parse(time.RFC3339, resp["expires_at"])
	if exp.After(time.Now().UTC().Add(3 * time.Hour)) {
		t.Fatalf("expires=2h not honoured, got %v", exp)
	}
}

func TestCreateRejectsNonPositiveExpiry(t *testing.T) {
	do := newQuietRouter(t)
	for _, exp := range []string{"0s", "-1h", "abc"} {
		w := do("POST", "/send/text", []byte(url.Values{"data": {"x"}, "expires": {exp}}.Encode()), "application/x-www-form-urlencoded", nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expires=%q: expected 400 got %d", exp, w.Code)
		}
	}
}

func TestCreateRejectsEmptyFile(t *testing.T) {
	do := newQuietRouter(t)

	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	part, _ := mw.CreateFormFile("file", "empty.txt")
	_, _ = part.Write(nil)
	mw.Close()

	w := do("POST", "/send/file", body.Bytes(), mw.FormDataContentType(), nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 got %d", w.Code)
	}
}

func TestCreateEnforcesSizeOnFormData(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testutil.DB(t)
	cfg := testutil.Config(t)
	cfg.MaxFileSize = 10
	r := gin.New()
	r.POST("/send/text", CreateTextSend(cfg, db))

	form := url.Values{"data": {strings.Repeat("a", 11)}}
	req := httptest.NewRequest("POST", "/send/text", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 got %d", w.Code)
	}
}

func TestXSendPasswordHeader(t *testing.T) {
	do := newQuietRouter(t)
	resp := createText(t, do, url.Values{"data": {testText}, "password": {testPassword}})
	hash := resp["hash"]

	tests := []struct {
		name    string
		target  string
		headers map[string]string
		want    int
	}{
		{"no password", "/send/" + hash, nil, http.StatusForbidden},
		{"header", "/send/" + hash, map[string]string{"X-Send-Password": testPassword}, http.StatusOK},
		{"query still works", "/send/" + hash + "?password=" + testPassword, nil, http.StatusOK},
		{"wrong header", "/send/" + hash, map[string]string{"X-Send-Password": "wrong"}, http.StatusForbidden},
		{"header beats query (wrong header)", "/send/" + hash + "?password=" + testPassword, map[string]string{"X-Send-Password": "wrong"}, http.StatusForbidden},
		{"header beats query (wrong query)", "/send/" + hash + "?password=wrong", map[string]string{"X-Send-Password": testPassword}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := do("GET", tt.target, nil, "", tt.headers)
			if w.Code != tt.want {
				t.Fatalf("expected %d got %d", tt.want, w.Code)
			}
			if tt.want == http.StatusOK && w.Body.String() != testText {
				t.Fatalf("unexpected body %q", w.Body.String())
			}
		})
	}
}

func TestFileDownloadViaHeaderPassword(t *testing.T) {
	do := newQuietRouter(t)

	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	_ = mw.WriteField("password", testPassword)
	part, _ := mw.CreateFormFile("file", `we"ird.txt`)
	_, _ = part.Write([]byte(testFileBody))
	mw.Close()

	w := do("POST", "/send/file", body.Bytes(), mw.FormDataContentType(), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("create expected 200 got %d", w.Code)
	}
	var resp map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &resp)

	w = do("GET", "/send/"+resp["hash"], nil, "", map[string]string{"X-Send-Password": testPassword})
	if w.Code != http.StatusOK {
		t.Fatalf("get expected 200 got %d", w.Code)
	}
	if w.Body.String() != testFileBody {
		t.Fatalf("unexpected body %q", w.Body.String())
	}
	if cd := w.Header().Get("Content-Disposition"); cd != `attachment; filename="we_ird.txt"` {
		t.Fatalf("unexpected Content-Disposition %q", cd)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("unexpected Content-Type %q", ct)
	}
}

func TestOneTimeSendIsBurnedOverHTTP(t *testing.T) {
	do := newQuietRouter(t)
	resp := createText(t, do, url.Values{"data": {testText}, "onetime": {"true"}})

	if w := do("GET", "/send/"+resp["hash"], nil, "", nil); w.Code != http.StatusOK {
		t.Fatalf("first read expected 200 got %d", w.Code)
	}
	if w := do("GET", "/send/"+resp["hash"], nil, "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("second read expected 404 got %d", w.Code)
	}
}

// captureLog redirects the standard logger into a buffer for the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	oldOut, oldFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	t.Cleanup(func() {
		log.SetOutput(oldOut)
		log.SetFlags(oldFlags)
	})
	return &buf
}

func assertNoSecrets(t *testing.T, logged string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if s != "" && strings.Contains(logged, s) {
			t.Fatalf("log output leaks %q:\n%s", s, logged)
		}
	}
}

func TestHandlersDoNotLogSecrets(t *testing.T) {
	do := newQuietRouter(t)
	buf := captureLog(t)

	resp := createText(t, do, url.Values{"data": {testText}, "password": {testPassword}, "onetime": {"false"}})
	hash := resp["hash"]

	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	_ = mw.WriteField("password", testPassword)
	part, _ := mw.CreateFormFile("file", testFileName)
	_, _ = part.Write([]byte(testFileBody))
	mw.Close()
	w := do("POST", "/send/file", body.Bytes(), mw.FormDataContentType(), nil)
	var fileResp map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &fileResp)

	do("GET", "/send/"+hash+"?password="+testPassword, nil, "", nil)
	do("GET", "/send/"+hash, nil, "", map[string]string{"X-Send-Password": testPassword})
	do("GET", "/send/"+hash, nil, "", map[string]string{"X-Send-Password": "wrong"})
	do("GET", "/send/"+fileResp["hash"], nil, "", map[string]string{"X-Send-Password": testPassword})
	do("GET", "/send/"+hash+"/check", nil, "", nil)
	do("GET", "/send/unknownhash", nil, "", nil)

	assertNoSecrets(t, buf.String(), hash, fileResp["hash"], testPassword, testText, testFileName, testFileBody)
}

func TestHandlerErrorLogsDoNotLeakSecrets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testutil.DB(t)
	cfg := testutil.Config(t)
	r := gin.New()
	r.POST("/send/file", CreateFileSend(cfg, db))
	r.POST("/send/text", CreateTextSend(cfg, db))
	buf := captureLog(t)

	db.Close()

	form := url.Values{"data": {testText}, "password": {testPassword}}
	req := httptest.NewRequest("POST", "/send/text", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 got %d", w.Code)
	}

	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	part, _ := mw.CreateFormFile("file", testFileName)
	_, _ = part.Write([]byte(testFileBody))
	mw.Close()
	req = httptest.NewRequest("POST", "/send/file", body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 got %d", w.Code)
	}

	if !strings.Contains(buf.String(), "create send:") {
		t.Fatalf("expected the create error to be logged, got %q", buf.String())
	}
	assertNoSecrets(t, buf.String(), testPassword, testText, testFileName, testFileBody, cfg.StoragePath)
}
