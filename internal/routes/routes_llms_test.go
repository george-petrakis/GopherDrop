package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/llmstxt"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

func getLLMs(t *testing.T, h http.Handler, mod func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/llms.txt", nil)
	if mod != nil {
		mod(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestLLMsTxtServedPublicly(t *testing.T) {
	cfg := testutil.Config(t)
	cfg.MCPEnabled = true
	cfg.MCPAuthToken = "tttttttttttttttttttttttttttttttttttttttt"
	router := SetupRouter(cfg, testutil.DB(t))

	w := getLLMs(t, router, func(r *http.Request) {
		r.Host = "drop.example.com"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set(llmstxt.PrefixHeader, "/api")
	})
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "text/plain; charset=utf-8", w.Header().Get("Content-Type"))
	assert.Equal(t, llmstxt.CacheControl, w.Header().Get("Cache-Control"))
	assert.NotEmpty(t, w.Header().Get("ETag"))
	assert.Contains(t, w.Header().Get("Vary"), "Host")

	body := w.Body.String()
	assert.True(t, strings.HasPrefix(body, "# GopherDrop\n"))
	assert.Contains(t, body, "POST https://drop.example.com/api/send/text")
	assert.Contains(t, body, "https://drop.example.com/view/<hash>")
	assert.Contains(t, body, "1 request per second with bursts of 6")
	assert.Contains(t, body, "24h")
	assert.NotContains(t, body, cfg.SecretKey)
	assert.NotContains(t, body, cfg.MCPAuthToken)
}

func TestLLMsTxtPublicURLWins(t *testing.T) {
	cfg := testutil.Config(t)
	cfg.PublicURL = "https://otm.example.org"
	router := SetupRouter(cfg, testutil.DB(t))

	w := getLLMs(t, router, func(r *http.Request) {
		r.Host = "attacker.example"
		r.Header.Set(llmstxt.PrefixHeader, "/api")
	})
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "https://otm.example.org/api/send/text")
	assert.NotContains(t, w.Body.String(), "attacker.example")
}

func TestLLMsTxtConditionalAndHead(t *testing.T) {
	router := SetupRouter(testutil.Config(t), testutil.DB(t))

	first := getLLMs(t, router, nil)
	require.Equal(t, http.StatusOK, first.Code)
	etag := first.Header().Get("ETag")

	again := getLLMs(t, router, func(r *http.Request) { r.Header.Set("If-None-Match", etag) })
	assert.Equal(t, http.StatusNotModified, again.Code)
	assert.Empty(t, again.Body.String())

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodHead, "/llms.txt", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, etag, w.Header().Get("ETag"))
}

// Every API path the document tells an agent to call must be a real route.
func TestLLMsTxtOnlyDocumentsRealRoutes(t *testing.T) {
	router := SetupRouter(testutil.Config(t), testutil.DB(t))
	body := getLLMs(t, router, func(r *http.Request) { r.Host = "h.test" }).Body.String()

	registered := map[string]bool{}
	for _, rt := range router.Routes() {
		registered[rt.Method+" "+rt.Path] = true
	}

	callRe := regexp.MustCompile(`(?:(GET|POST) |-X (POST) "|curl -sS (?:-OJ )?(?:-H "[^"]*" )?")http://h\.test(/[A-Za-z0-9_./<>-]*)`)
	matches := callRe.FindAllStringSubmatch(body, -1)
	require.NotEmpty(t, matches)
	for _, m := range matches {
		method := m[1] + m[2]
		if method == "" {
			method = http.MethodGet
		}
		path := strings.ReplaceAll(m[3], "<hash>", ":id")
		assert.True(t, registered[method+" "+path], "documented %s %s is not a route", method, path)
	}
}

// Follows the document's own request shapes end to end: raw text create, check, read with the
// password header, and the one-time burn.
func TestLLMsTxtDocumentedFlowWorks(t *testing.T) {
	router := SetupRouter(testutil.Config(t), testutil.DB(t))
	do := func(r *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}

	form := url.Values{"data": {"my secret text"}, "password": {"correct horse battery staple"}, "expires": {"24h"}, "onetime": {"true"}}
	req := httptest.NewRequest(http.MethodPost, "/send/text", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := do(req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var created map[string]string
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	assert.Len(t, created["hash"], 16)
	assert.Equal(t, "true", created["one_time"])
	assert.Equal(t, "true", created["password_protected"])
	hash := created["hash"]

	w = do(httptest.NewRequest(http.MethodGet, "/send/"+hash+"/check", nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"requiresPassword":true}`, w.Body.String())

	wrong := httptest.NewRequest(http.MethodGet, "/send/"+hash, nil)
	wrong.Header.Set("X-Send-Password", "nope")
	assert.Equal(t, http.StatusForbidden, do(wrong).Code, "documented: wrong password is 403")

	read := httptest.NewRequest(http.MethodGet, "/send/"+hash, nil)
	read.Header.Set("X-Send-Password", "correct horse battery staple")
	w = do(read)
	require.Equal(t, http.StatusOK, w.Code, "documented: a wrong password does not consume the send")
	assert.Equal(t, "my secret text", w.Body.String())

	read2 := httptest.NewRequest(http.MethodGet, "/send/"+hash, nil)
	read2.Header.Set("X-Send-Password", "correct horse battery staple")
	assert.Equal(t, http.StatusNotFound, do(read2).Code, "documented: one-time send is gone after the first read")
}
