package routes

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

const (
	logTestHash     = "AbCdEfGhIjKlMnOp"
	logTestPassword = "pw-access-log-check"
)

func TestRedactPath(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"/send", "/send"},
		{"/send/text", "/send/text"},
		{"/send/file", "/send/file"},
		{"/stats", "/stats"},
		{"/limits", "/limits"},
		{"/mcp", "/mcp"},
		{"/send/" + logTestHash, "/send/:id"},
		{"/send/" + logTestHash + "/check", "/send/:id/check"},
		{"/send/" + logTestHash + "/other", "/send/:id"},
		{"/send/" + logTestHash + "/check/extra", "/send/:id"},
		{"/send/a/b/check", "/send/:id"},
		{"/send//check", "/send/:id"},
		{"/view/" + logTestHash, "/<other>"},
		{"/", "/<other>"},
		{"", "/<other>"},
		{"/send/", "/<other>"},
		{"/anything/else", "/<other>"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := redactPath(tt.in); got != tt.want {
				t.Fatalf("redactPath(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// routerWithAccessLog builds the router with gin's writer captured. The writer
// must be set before SetupRouter because the logger binds it at construction.
func routerWithAccessLog(t *testing.T) (*gin.Engine, *bytes.Buffer) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ratelimit.Create.Reset()

	var buf bytes.Buffer
	oldWriter := gin.DefaultWriter
	gin.DefaultWriter = &buf
	t.Cleanup(func() { gin.DefaultWriter = oldWriter })

	cfg := testutil.Config(t)
	db := testutil.DB(t)
	return SetupRouter(cfg, db), &buf
}

func TestAccessLogIsRedacted(t *testing.T) {
	router, buf := routerWithAccessLog(t)

	for _, target := range []string{
		"/send/" + logTestHash + "?password=" + logTestPassword,
		"/send/" + logTestHash + "/check",
		"/send/" + logTestHash + "/check?x=" + logTestPassword,
		"/view/" + logTestHash,
	} {
		req := httptest.NewRequest("GET", target, nil)
		req.Header.Set("X-Send-Password", logTestPassword)
		router.ServeHTTP(httptest.NewRecorder(), req)
	}

	out := buf.String()
	if !strings.Contains(out, "/send/:id") || !strings.Contains(out, "/send/:id/check") || !strings.Contains(out, "/<other>") {
		t.Fatalf("expected redacted paths in the access log, got:\n%s", out)
	}
	for _, leak := range []string{logTestHash, logTestPassword, "?"} {
		if strings.Contains(out, leak) {
			t.Fatalf("access log leaks %q:\n%s", leak, out)
		}
	}
	if lines := strings.Count(out, "[GIN]"); lines != 4 {
		t.Fatalf("expected 4 access log lines, got %d:\n%s", lines, out)
	}
}

func TestCORSAllowsSendPasswordHeader(t *testing.T) {
	router := setupTestRouter()

	req := httptest.NewRequest("OPTIONS", "/send/"+logTestHash, nil)
	req.Header.Set("Origin", "https://app.example.org")
	req.Header.Set("Access-Control-Request-Method", "GET")
	req.Header.Set("Access-Control-Request-Headers", "X-Send-Password")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204 got %d", w.Code)
	}
	if got := strings.ToLower(w.Header().Get("Access-Control-Allow-Headers")); !strings.Contains(got, "x-send-password") {
		t.Fatalf("expected X-Send-Password to be allowed, got %q", got)
	}
}

func TestCORSAllowsEncodedSendPasswordHeader(t *testing.T) {
	router := setupTestRouter()

	req := httptest.NewRequest("OPTIONS", "/send/"+logTestHash, nil)
	req.Header.Set("Origin", "https://app.example.org")
	req.Header.Set("Access-Control-Request-Method", "GET")
	req.Header.Set("Access-Control-Request-Headers", "X-Send-Password-Encoded")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204 got %d", w.Code)
	}
	if got := strings.ToLower(w.Header().Get("Access-Control-Allow-Headers")); !strings.Contains(got, "x-send-password-encoded") {
		t.Fatalf("expected X-Send-Password-Encoded to be allowed, got %q", got)
	}
}

func TestPanicRecoveryDoesNotLogRequestDetails(t *testing.T) {
	router, accessLog := routerWithAccessLog(t)
	router.GET("/boom", func(c *gin.Context) { panic("boom") })

	var buf bytes.Buffer
	oldOut, oldFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	t.Cleanup(func() {
		log.SetOutput(oldOut)
		log.SetFlags(oldFlags)
	})

	req := httptest.NewRequest("GET", "/boom?password="+logTestPassword, nil)
	req.Header.Set("X-Send-Password", logTestPassword)
	req.Header.Set("Authorization", "Bearer "+logTestPassword)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 got %d", w.Code)
	}
	out := buf.String()
	if !strings.Contains(out, "panic: boom") {
		t.Fatalf("expected the panic to be logged, got:\n%s", out)
	}
	for _, leak := range []string{logTestPassword, "password=", "X-Send-Password", "Authorization"} {
		if strings.Contains(out, leak) || strings.Contains(accessLog.String(), leak) {
			t.Fatalf("panic or access log leaks %q", leak)
		}
	}
}

func TestSharedCreateLimiterAcrossRoutes(t *testing.T) {
	router, _ := routerWithAccessLog(t)

	post := func(path, body string) int {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	for i := 0; i < ratelimit.CreateBurst; i++ {
		if code := post("/send/text", "data=x"); code != http.StatusOK {
			t.Fatalf("create %d expected 200 got %d", i+1, code)
		}
	}
	if code := post("/send", "type=text&data=x"); code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 once the shared bucket is empty, got %d", code)
	}
	if ratelimit.Create.Allow() {
		t.Fatal("the shared bucket should be empty")
	}
}

func TestExpiresAtInCreateResponse(t *testing.T) {
	router, _ := routerWithAccessLog(t)

	req := httptest.NewRequest("POST", "/send/text", strings.NewReader("data=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"expires_at"`) {
		t.Fatalf("unexpected create response %d %s", w.Code, w.Body.String())
	}
}
