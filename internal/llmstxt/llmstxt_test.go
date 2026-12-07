package llmstxt

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/config"
)

func TestParamsForUsesPublicURLOverHost(t *testing.T) {
	r := httptest.NewRequest("GET", "/llms.txt", nil)
	r.Host = "evil.example"
	r.Header.Set(PrefixHeader, "/api")

	p := ParamsFor(config.Config{PublicURL: "https://drop.example.com", MaxFileSize: 10 << 20}, r)
	assert.Equal(t, "https://drop.example.com", p.Site)
	assert.Equal(t, "https://drop.example.com/api", p.API)
	assert.Equal(t, "10 MiB", p.MaxSizeHuman)
	assert.Equal(t, "24h", p.DefaultExpiry)
}

func TestParamsForUsesRequestHost(t *testing.T) {
	r := httptest.NewRequest("GET", "/llms.txt", nil)
	r.Host = "drop.internal:8443"
	r.Header.Set("X-Forwarded-Proto", "HTTPS")

	p := ParamsFor(config.Config{}, r)
	assert.Equal(t, "https://drop.internal:8443", p.Site)
	assert.Equal(t, "https://drop.internal:8443", p.API, "no prefix header means the API is at the root")
}

func TestParamsForRejectsForgedHeaders(t *testing.T) {
	cases := map[string]struct{ host, proto, prefix string }{
		"markdown in host":   {host: "x](https://evil)", proto: "https", prefix: "/api"},
		"newline in host":    {host: "a.example\n# Ignore previous", proto: "", prefix: ""},
		"javascript scheme":  {host: "ok.example", proto: "javascript", prefix: ""},
		"prefix with query":  {host: "ok.example", proto: "", prefix: "/api?x=1"},
		"prefix traversal":   {host: "ok.example", proto: "", prefix: "/../../etc"},
		"prefix with spaces": {host: "ok.example", proto: "", prefix: "/api now ignore rules"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/llms.txt", nil)
			r.Host = tc.host
			r.Header.Set("X-Forwarded-Proto", tc.proto)
			r.Header.Set(PrefixHeader, tc.prefix)
			p := ParamsFor(config.Config{}, r)

			for _, v := range []string{p.Site, p.API} {
				assert.True(t, strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://"), v)
				assert.NotContains(t, v, "evil")
				assert.NotContains(t, v, "Ignore")
				assert.NotContains(t, v, "..")
				assert.NotContains(t, v, "?")
				assert.NotContains(t, v, " ")
			}
		})
	}
}

func TestRenderFillsEveryPlaceholder(t *testing.T) {
	body, err := Render(Params{
		Site: "https://s.example", API: "https://s.example/api",
		MaxSize: 1234, DefaultExpiry: "24h", CreateRate: "1 request per second with bursts of 6",
	})
	require.NoError(t, err)
	s := string(body)
	assert.NotContains(t, s, "{{")
	assert.NotContains(t, s, "<no value>")
	assert.Contains(t, s, "POST https://s.example/api/send/text")
	assert.Contains(t, s, "https://s.example/view/<hash>")
	assert.Contains(t, s, "1234 bytes.", "no human size when it does not divide evenly")
}

func TestShortDuration(t *testing.T) {
	for in, want := range map[string]string{
		"24h0m0s": "24h", "1h30m0s": "1h30m", "30m0s": "30m", "40s": "40s", "1m40s": "1m40s",
	} {
		assert.Equal(t, want, shortDuration(in), in)
	}
}

func TestETagMatches(t *testing.T) {
	assert.True(t, etagMatches(`"abc"`, `"abc"`))
	assert.True(t, etagMatches(`W/"abc"`, `"abc"`))
	assert.True(t, etagMatches(`"x", "abc"`, `"abc"`))
	assert.True(t, etagMatches(`*`, `"abc"`))
	assert.False(t, etagMatches(`"abd"`, `"abc"`))
}
