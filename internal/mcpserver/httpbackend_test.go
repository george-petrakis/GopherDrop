package mcpserver_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/mcpserver"
	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/routes"
	"github.com/kek-Sec/gopherdrop/internal/sends"
	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

// recordedRequest is what a recordingTransport saw of one request.
type recordedRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   string
}

// recordingTransport records every request, then forwards it.
type recordingTransport struct {
	mu   sync.Mutex
	reqs []recordedRequest
	next http.RoundTripper
}

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body string
	if req.Body != nil {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		body = string(raw)
		req.Body = io.NopCloser(strings.NewReader(body))
	}
	r.mu.Lock()
	r.reqs = append(r.reqs, recordedRequest{Method: req.Method, URL: req.URL.String(), Header: req.Header.Clone(), Body: body})
	r.mu.Unlock()
	return r.next.RoundTrip(req)
}

func (r *recordingTransport) requests() []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recordedRequest(nil), r.reqs...)
}

// newRealServerBackend returns an HTTPBackend over the real router with every
// request recorded.
func newRealServerBackend(t *testing.T) (*mcpserver.HTTPBackend, *recordingTransport) {
	t.Helper()
	ratelimit.Create.Reset()
	ts := httptest.NewServer(routes.SetupRouter(testutil.Config(t), testutil.DB(t)))
	t.Cleanup(ts.Close)
	rec := &recordingTransport{next: http.DefaultTransport}
	return mcpserver.NewHTTPBackend(ts.URL, &http.Client{Transport: rec}), rec
}

func TestHTTPBackendPasswordNeverInURL(t *testing.T) {
	const password = "xxxx-fake-pw"
	b, rec := newRealServerBackend(t)
	ctx := context.Background()

	text, err := b.Create(ctx, sends.CreateInput{Type: "text", Data: []byte("hello"), Password: password})
	require.NoError(t, err)
	file, err := b.Create(ctx, sends.CreateInput{Type: "file", Data: []byte("bytes"), FileName: "a.txt", Password: password, OneTime: true, ExpiresIn: time.Hour})
	require.NoError(t, err)
	assert.True(t, text.PasswordProtected)
	assert.False(t, text.OneTime)
	assert.True(t, file.OneTime)

	got, err := b.Get(ctx, text.Hash, password)
	require.NoError(t, err)
	assert.Equal(t, sends.Retrieved{Type: "text", Data: []byte("hello")}, got)
	got, err = b.Get(ctx, file.Hash, password)
	require.NoError(t, err)
	assert.Equal(t, sends.Retrieved{Type: "file", Data: []byte("bytes"), FileName: "a.txt"}, got)

	requires, err := b.Check(ctx, text.Hash)
	require.NoError(t, err)
	assert.True(t, requires)

	reqs := rec.requests()
	require.Len(t, reqs, 5)
	for _, r := range reqs {
		assert.NotContains(t, r.URL, password, "%s %s", r.Method, r.URL)
		assert.NotContains(t, r.URL, "?", "no query string is ever sent: %s", r.URL)
		assert.Equal(t, "gopherdrop-mcp/dev", r.Header.Get("User-Agent"))
	}

	// Create: password rides in the body only.
	assert.Equal(t, "application/x-www-form-urlencoded", reqs[0].Header.Get("Content-Type"))
	assert.Contains(t, reqs[0].Body, "password="+password)
	assert.Empty(t, reqs[0].Header.Get("X-Send-Password"))
	assert.True(t, strings.HasPrefix(reqs[1].Header.Get("Content-Type"), "multipart/form-data"))
	assert.Contains(t, reqs[1].Body, password)
	assert.Contains(t, reqs[1].Body, "1h0m0s")
	assert.Contains(t, reqs[1].Body, "true")

	// Get: password rides in the header only.
	for _, r := range reqs[2:4] {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, url.PathEscape(password), r.Header.Get("X-Send-Password-Encoded"))
		assert.Empty(t, r.Header.Get("X-Send-Password"))
		assert.Empty(t, r.Body)
	}
	// Check never sends it.
	assert.Empty(t, reqs[4].Header.Get("X-Send-Password"))
	assert.Empty(t, reqs[4].Header.Get("X-Send-Password-Encoded"))
}

func TestHTTPBackendReadsPasswordWithSpecialCharacters(t *testing.T) {
	const password = "päss wörd+%"
	b, rec := newRealServerBackend(t)
	ctx := context.Background()

	created, err := b.Create(ctx, sends.CreateInput{Type: "text", Data: []byte("hello"), Password: password})
	require.NoError(t, err)

	got, err := b.Get(ctx, created.Hash, password)
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got.Data))

	_, err = b.Get(ctx, created.Hash, "wrong")
	assert.Error(t, err)

	for _, r := range rec.requests() {
		assert.NotContains(t, r.URL, "p%C3%A4ss", "password must not appear in any URL: %s", r.URL)
		assert.NotContains(t, r.URL, "?", r.URL)
		assert.Empty(t, r.Header.Get("X-Send-Password"))
	}
}

func TestHTTPBackendUserAgentVersion(t *testing.T) {
	var ua string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte(`{"max_file_size":10,"default_expiry":"24h0m0s","create_rate":"1/s burst 6","stats_enabled":false}`))
	}))
	defer ts.Close()

	limits, err := mcpserver.NewHTTPBackend(ts.URL+"/", nil).WithVersion("1.2.3").FetchLimits(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "gopherdrop-mcp/1.2.3", ua)
	assert.EqualValues(t, 10, limits.MaxFileSize)
	assert.False(t, limits.StatsEnabled)
}

func TestHTTPBackendStatusMapping(t *testing.T) {
	const bodySecret = "xxxx-body-secret"
	cases := []struct {
		status int
		read   error // expected for get/check
		create error // expected for create
	}{
		{http.StatusNotFound, sends.ErrNotFound, mcpserver.ErrUpstream},
		{http.StatusForbidden, sends.ErrForbidden, mcpserver.ErrUpstream},
		{http.StatusTooManyRequests, ratelimit.ErrLimited, ratelimit.ErrLimited},
		{http.StatusRequestEntityTooLarge, sends.ErrTooLarge, sends.ErrTooLarge},
		{http.StatusBadRequest, sends.ErrInvalid, sends.ErrInvalid},
		{http.StatusInternalServerError, mcpserver.ErrUpstream, mcpserver.ErrUpstream},
		{http.StatusBadGateway, mcpserver.ErrUpstream, mcpserver.ErrUpstream},
		{http.StatusUnauthorized, mcpserver.ErrUpstream, mcpserver.ErrUpstream},
	}
	for _, tc := range cases {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(bodySecret))
			}))
			defer ts.Close()
			b := mcpserver.NewHTTPBackend(ts.URL, nil)
			ctx := context.Background()

			_, err := b.Get(ctx, "AAAAAAAAAAAAAAAA", "")
			require.ErrorIs(t, err, tc.read)
			requireNoLeak(t, err, ts.URL, bodySecret)

			_, err = b.Check(ctx, "AAAAAAAAAAAAAAAA")
			require.ErrorIs(t, err, tc.read)
			requireNoLeak(t, err, ts.URL, bodySecret)

			_, err = b.Create(ctx, sends.CreateInput{Type: "text", Data: []byte("x")})
			require.ErrorIs(t, err, tc.create)
			requireNoLeak(t, err, ts.URL, bodySecret)

			_, err = b.Create(ctx, sends.CreateInput{Type: "file", Data: []byte("x"), FileName: "a"})
			require.ErrorIs(t, err, tc.create)

			_, err = b.Stats(ctx)
			if tc.status == http.StatusNotFound {
				require.ErrorIs(t, err, mcpserver.ErrStatsDisabled)
			} else {
				require.ErrorIs(t, err, tc.read)
			}
			requireNoLeak(t, err, ts.URL, bodySecret)
		})
	}
}

func requireNoLeak(t *testing.T, err error, secrets ...string) {
	t.Helper()
	require.Error(t, err)
	for _, s := range secrets {
		assert.NotContains(t, err.Error(), s)
	}
	assert.NotContains(t, err.Error(), "127.0.0.1")
	assert.NotContains(t, err.Error(), "AAAAAAAAAAAAAAAA")
}

func TestHTTPBackendTransportFailureIsGeneric(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	url := ts.URL
	ts.Close()

	b := mcpserver.NewHTTPBackend(url, nil)
	_, err := b.Get(context.Background(), "AAAAAAAAAAAAAAAA", "xxxx-pw")
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
	requireNoLeak(t, err, url, "xxxx-pw")

	_, err = b.FetchLimits(context.Background())
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
	requireNoLeak(t, err, url)

	// A malformed base URL fails request construction, also without echoing it.
	_, err = mcpserver.NewHTTPBackend("http://bad host\x7f", nil).Check(context.Background(), "AAAAAAAAAAAAAAAA")
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
	assert.NotContains(t, err.Error(), "bad host")
}

func TestHTTPBackendCanceledContext(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	defer ts.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := mcpserver.NewHTTPBackend(ts.URL, nil).Check(ctx, "AAAAAAAAAAAAAAAA")
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
}

func TestHTTPBackendOversizeResponseIsCapped(t *testing.T) {
	const max = 64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/limits" {
			_, _ = w.Write([]byte(`{"max_file_size":` + strconv.Itoa(max) + `,"default_expiry":"24h0m0s","create_rate":"1/s burst 6","stats_enabled":true}`))
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="big.bin"`)
		n := max
		if strings.HasSuffix(r.URL.Path, "/oversize") {
			n = max + 1
		}
		_, _ = w.Write([]byte(strings.Repeat("a", n)))
	}))
	defer ts.Close()

	b := mcpserver.NewHTTPBackend(ts.URL, nil)
	_, err := b.FetchLimits(context.Background())
	require.NoError(t, err)

	got, err := b.Get(context.Background(), "AAAAAAAAAAAAAAAA", "")
	require.NoError(t, err, "a body of exactly the maximum is accepted")
	assert.Len(t, got.Data, max)
	assert.Equal(t, "big.bin", got.FileName)

	_, err = b.Get(context.Background(), "oversize", "")
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
}

func TestHTTPBackendOversizeResponseCapWithoutLimits(t *testing.T) {
	// Until FetchLimits runs, a 32 MiB cap applies. Stream just over it.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		chunk := []byte(strings.Repeat("a", 1<<20))
		for i := 0; i < 33; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer ts.Close()

	_, err := mcpserver.NewHTTPBackend(ts.URL, nil).Get(context.Background(), "AAAAAAAAAAAAAAAA", "")
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
}

func TestHTTPBackendFileNameHandling(t *testing.T) {
	cases := []struct {
		name, disposition, want string
	}{
		{"plain", `attachment; filename="report.pdf"`, "report.pdf"},
		{"non-ascii", `attachment; filename="résumé.pdf"`, "résumé.pdf"},
		{"missing header", "", "upload.bin"},
		{"unparsable header", `attachment; filename=`, "upload.bin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/octet-stream")
				if tc.disposition != "" {
					w.Header().Set("Content-Disposition", tc.disposition)
				}
				_, _ = w.Write([]byte("data"))
			}))
			defer ts.Close()

			got, err := mcpserver.NewHTTPBackend(ts.URL, nil).Get(context.Background(), "AAAAAAAAAAAAAAAA", "")
			require.NoError(t, err)
			assert.Equal(t, "file", got.Type)
			assert.Equal(t, tc.want, got.FileName)
		})
	}
}

func TestHTTPBackendDoesNotFollowRedirectToAnotherHost(t *testing.T) {
	var hits int
	var seenPassword string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		seenPassword = r.Header.Get("X-Send-Password")
	}))
	defer other.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/send/x", http.StatusFound)
	}))
	defer redirector.Close()

	_, err := mcpserver.NewHTTPBackend(redirector.URL, nil).Get(context.Background(), "AAAAAAAAAAAAAAAA", "xxxx-pw")
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
	assert.Zero(t, hits, "the password header must not reach another host")
	assert.Empty(t, seenPassword)
}

func TestHTTPBackendUnusableResponses(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer ts.Close()
	b := mcpserver.NewHTTPBackend(ts.URL, nil)
	ctx := context.Background()

	_, err := b.FetchLimits(ctx)
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
	_, err = b.Check(ctx, "AAAAAAAAAAAAAAAA")
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
	_, err = b.Create(ctx, sends.CreateInput{Type: "text", Data: []byte("x")})
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
	_, err = b.Stats(ctx)
	require.ErrorIs(t, err, mcpserver.ErrUpstream)
}

func TestHTTPBackendCreateRejectsUnknownType(t *testing.T) {
	_, err := mcpserver.NewHTTPBackend("http://127.0.0.1:1", nil).Create(context.Background(), sends.CreateInput{Type: "other", Data: []byte("x")})
	require.ErrorIs(t, err, sends.ErrInvalid)
}
