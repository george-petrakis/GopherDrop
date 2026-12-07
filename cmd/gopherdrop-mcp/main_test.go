package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// env returns a getenv over a fixed map.
func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadConfig(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want cliConfig
	}{
		{
			name: "api url defaults to url plus /api",
			env:  map[string]string{"GOPHERDROP_URL": "https://drop.example.com"},
			want: cliConfig{URL: "https://drop.example.com", APIURL: "https://drop.example.com/api"},
		},
		{
			name: "trailing slashes are trimmed",
			env:  map[string]string{"GOPHERDROP_URL": " https://drop.example.com/// "},
			want: cliConfig{URL: "https://drop.example.com", APIURL: "https://drop.example.com/api"},
		},
		{
			name: "api url override",
			env: map[string]string{
				"GOPHERDROP_URL":     "https://drop.example.com",
				"GOPHERDROP_API_URL": "http://localhost:8080/",
			},
			want: cliConfig{URL: "https://drop.example.com", APIURL: "http://localhost:8080"},
		},
		{
			name: "path prefix is kept",
			env:  map[string]string{"GOPHERDROP_URL": "http://example.com:8080/drop"},
			want: cliConfig{URL: "http://example.com:8080/drop", APIURL: "http://example.com:8080/drop/api"},
		},
		{
			name: "blank api url override falls back to the default",
			env: map[string]string{
				"GOPHERDROP_URL":     "https://drop.example.com",
				"GOPHERDROP_API_URL": "  ",
			},
			want: cliConfig{URL: "https://drop.example.com", APIURL: "https://drop.example.com/api"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(env(tc.env))
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestLoadConfigErrors(t *testing.T) {
	const secretish = "xxxx-user:xxxx-pass"
	cases := []struct {
		name    string
		env     map[string]string
		wantMsg string
	}{
		{"missing", map[string]string{}, "GOPHERDROP_URL is required (e.g. https://drop.example.com)"},
		{"blank", map[string]string{"GOPHERDROP_URL": "   "}, "GOPHERDROP_URL is required"},
		{"relative", map[string]string{"GOPHERDROP_URL": "drop.example.com"}, "GOPHERDROP_URL must be an absolute http or https URL"},
		{"wrong scheme", map[string]string{"GOPHERDROP_URL": "ftp://drop.example.com"}, "GOPHERDROP_URL must be an absolute http or https URL"},
		{"no host", map[string]string{"GOPHERDROP_URL": "https://"}, "GOPHERDROP_URL must be an absolute http or https URL"},
		{"credentials", map[string]string{"GOPHERDROP_URL": "https://" + secretish + "@drop.example.com"}, "GOPHERDROP_URL must not contain credentials"},
		{"query", map[string]string{"GOPHERDROP_URL": "https://drop.example.com?x=1"}, "GOPHERDROP_URL must not contain credentials, a query or a fragment"},
		{"fragment", map[string]string{"GOPHERDROP_URL": "https://drop.example.com/#x"}, "GOPHERDROP_URL must not contain credentials, a query or a fragment"},
		{
			"bad api url",
			map[string]string{"GOPHERDROP_URL": "https://drop.example.com", "GOPHERDROP_API_URL": "nope"},
			"GOPHERDROP_API_URL must be an absolute http or https URL",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadConfig(env(tc.env))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantMsg)
			assert.NotContains(t, err.Error(), secretish, "values are never echoed")
		})
	}
}

func TestRealMainMissingURLExitsTwo(t *testing.T) {
	var stderr bytes.Buffer
	code := realMain(context.Background(), env(nil), &stderr)
	assert.Equal(t, 2, code)
	assert.Equal(t, "gopherdrop-mcp: GOPHERDROP_URL is required (e.g. https://drop.example.com)\n", stderr.String())
}

func TestRealMainInvalidURLExitsTwo(t *testing.T) {
	var stderr bytes.Buffer
	code := realMain(context.Background(), env(map[string]string{"GOPHERDROP_URL": "not a url"}), &stderr)
	assert.Equal(t, 2, code)
	assert.Contains(t, stderr.String(), "GOPHERDROP_URL")
}

func TestRealMainUnreachableAPIExitsOne(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	url := ts.URL
	ts.Close()

	var stderr bytes.Buffer
	code := realMain(context.Background(), env(map[string]string{"GOPHERDROP_URL": url}), &stderr)
	assert.Equal(t, 1, code)
	assert.Equal(t, "gopherdrop-mcp: cannot reach the GopherDrop API (needs GopherDrop 1.3.0 or newer)\n", stderr.String())
	assert.NotContains(t, stderr.String(), url, "the URL is not echoed")
}

func TestRealMainOldServerWithoutLimitsExitsOne(t *testing.T) {
	// A GopherDrop older than 1.3.0 has no /limits endpoint.
	ts := httptest.NewServer(http.NotFoundHandler())
	defer ts.Close()

	var stderr bytes.Buffer
	code := realMain(context.Background(), env(map[string]string{"GOPHERDROP_URL": ts.URL}), &stderr)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "needs GopherDrop 1.3.0 or newer")
}
