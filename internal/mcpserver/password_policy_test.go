package mcpserver_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/mcpserver"
	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/sends"
)

const blankPasswordMsg = "invalid input: password must not be blank"

func TestBlankPasswordIsRejectedWithoutConsumingRateLimit(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		for i := 0; i < ratelimit.CreateBurst+2; i++ {
			requireToolError(t, cs, "create_text_send", map[string]any{"text": "x", "password": "   "}, blankPasswordMsg)
			requireToolError(t, cs, "create_file_send", map[string]any{
				"filename": "a.txt", "content_base64": "eA==", "password": "\t\n",
			}, blankPasswordMsg)
		}

		// The bucket still holds its full burst.
		for i := 0; i < ratelimit.CreateBurst; i++ {
			require.True(t, ratelimit.Create.Allow(), "token %d was consumed by a rejected create", i)
		}
	})
}

func TestPaddedPasswordIsTrimmedOnBothTransports(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		var c created
		ok(t, cs, "create_text_send", map[string]any{"text": "padded secret", "password": " pw "}, &c)
		assert.True(t, c.PasswordProtected)

		var g got
		ok(t, cs, "get_send", map[string]any{"hash": c.Hash, "password": "pw"}, &g)
		assert.Equal(t, "padded secret", g.Text)

		ok(t, cs, "get_send", map[string]any{"hash": c.Hash, "password": " pw "}, &g)
		assert.Equal(t, "padded secret", g.Text)

		requireToolError(t, cs, "get_send", map[string]any{"hash": c.Hash, "password": "   "}, "password required or incorrect")
	})
}

func TestHTTPBackendReportsFlagsFromTheServer(t *testing.T) {
	serve := func(body string) *mcpserver.HTTPBackend {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(ts.Close)
		return mcpserver.NewHTTPBackend(ts.URL, nil)
	}
	in := sends.CreateInput{Type: "text", Data: []byte("x"), Password: "pw", OneTime: true}
	ctx := context.Background()

	t.Run("server flags win over the input", func(t *testing.T) {
		b := serve(`{"hash":"AAAAAAAAAAAAAAAA","expires_at":"2030-01-01T00:00:00Z","one_time":"false","password_protected":"false"}`)
		created, err := b.Create(ctx, in)
		require.NoError(t, err)
		assert.False(t, created.PasswordProtected)
		assert.False(t, created.OneTime)
	})

	t.Run("server flags true", func(t *testing.T) {
		b := serve(`{"hash":"AAAAAAAAAAAAAAAA","expires_at":"2030-01-01T00:00:00Z","one_time":"true","password_protected":"true"}`)
		created, err := b.Create(ctx, sends.CreateInput{Type: "text", Data: []byte("x")})
		require.NoError(t, err)
		assert.True(t, created.PasswordProtected)
		assert.True(t, created.OneTime)
	})

	for name, body := range map[string]string{
		"missing flags":    `{"hash":"AAAAAAAAAAAAAAAA","expires_at":"2030-01-01T00:00:00Z"}`,
		"missing one_time": `{"hash":"AAAAAAAAAAAAAAAA","expires_at":"2030-01-01T00:00:00Z","password_protected":"true"}`,
		"unparsable flag":  `{"hash":"AAAAAAAAAAAAAAAA","expires_at":"2030-01-01T00:00:00Z","one_time":"maybe","password_protected":"true"}`,
		"non-string flag":  `{"hash":"AAAAAAAAAAAAAAAA","expires_at":"2030-01-01T00:00:00Z","one_time":true,"password_protected":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := serve(body).Create(ctx, in)
			require.ErrorIs(t, err, mcpserver.ErrUpstream)
		})
	}
}

func TestHTTPBackendCreateRejectsBlankPasswordBeforeAnyRequest(t *testing.T) {
	called := false
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer ts.Close()

	_, err := mcpserver.NewHTTPBackend(ts.URL, nil).Create(context.Background(), sends.CreateInput{Type: "text", Data: []byte("x"), Password: "  "})
	require.ErrorIs(t, err, sends.ErrInvalid)
	assert.False(t, called)
}
