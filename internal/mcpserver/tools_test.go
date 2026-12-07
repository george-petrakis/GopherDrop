package mcpserver_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"log"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
)

// syncBuffer is a goroutine-safe log sink.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestToolsListExactSetAndAnnotations(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		res, err := cs.ListTools(context.Background(), nil)
		require.NoError(t, err)

		byName := map[string]*mcp.Tool{}
		for _, tool := range res.Tools {
			byName[tool.Name] = tool
		}
		require.Len(t, byName, 4)
		for _, name := range []string{"create_text_send", "create_file_send", "check_send", "get_send"} {
			require.Contains(t, byName, name)
			require.NotNil(t, byName[name].Annotations, name)
			require.NotNil(t, byName[name].Annotations.OpenWorldHint, name)
			assert.False(t, *byName[name].Annotations.OpenWorldHint, name)
			assert.False(t, byName[name].Annotations.IdempotentHint, name)
		}

		for _, name := range []string{"create_text_send", "create_file_send"} {
			a := byName[name].Annotations
			assert.False(t, a.ReadOnlyHint, name)
			require.NotNil(t, a.DestructiveHint, name)
			assert.False(t, *a.DestructiveHint, name)
		}
		check := byName["check_send"].Annotations
		assert.True(t, check.ReadOnlyHint)
		assert.Nil(t, check.DestructiveHint)

		get := byName["get_send"].Annotations
		assert.False(t, get.ReadOnlyHint)
		require.NotNil(t, get.DestructiveHint)
		assert.True(t, *get.DestructiveHint)
	})
}

func TestTextRoundTrip(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		var c created
		ok(t, cs, "create_text_send", map[string]any{"text": "hello secret"}, &c)
		require.Len(t, c.Hash, 16)
		assert.Equal(t, testPublicURL+"/view/"+c.Hash, c.URL)
		assert.False(t, c.OneTime)
		assert.False(t, c.PasswordProtected)
		exp, err := time.Parse(time.RFC3339, c.ExpiresAt)
		require.NoError(t, err)
		assert.WithinDuration(t, time.Now().Add(24*time.Hour), exp, time.Minute)

		var ch checked
		ok(t, cs, "check_send", map[string]any{"hash": c.Hash}, &ch)
		assert.Equal(t, checked{Exists: true}, ch)

		var g got
		ok(t, cs, "get_send", map[string]any{"hash": c.Hash}, &g)
		assert.Equal(t, "text", g.Type)
		assert.Equal(t, "hello secret", g.Text)

		// Not one-time: still readable.
		ok(t, cs, "get_send", map[string]any{"hash": c.Hash}, &g)
		assert.Equal(t, "hello secret", g.Text)
	})
}

func TestURLOmittedWithoutPublicURL(t *testing.T) {
	eachBackend(t, func(c *config.Config) { c.PublicURL = "" }, func(t *testing.T, e env) {
		cs := e.cs

		var c created
		ok(t, cs, "create_text_send", map[string]any{"text": "x"}, &c)
		assert.Empty(t, c.URL)
	})
}

func TestFileRoundTripBinary(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		data := make([]byte, 4096)
		_, err := rand.Read(data)
		require.NoError(t, err)
		data = append([]byte("\x89PNG\r\n\x1a\n"), data...)

		var c created
		ok(t, cs, "create_file_send", map[string]any{
			"filename":       "report.png",
			"content_base64": base64.StdEncoding.EncodeToString(data),
		}, &c)
		assert.Equal(t, testPublicURL+"/view/"+c.Hash, c.URL)

		var g got
		res := ok(t, cs, "get_send", map[string]any{"hash": c.Hash}, &g)
		assert.Equal(t, "file", g.Type)
		assert.Equal(t, "report.png", g.Filename)
		assert.Equal(t, len(data), g.Size)
		decoded, err := base64.StdEncoding.DecodeString(g.ContentBase64)
		require.NoError(t, err)
		assert.Equal(t, data, decoded)

		require.Len(t, res.Content, 2, "summary text plus embedded resource, no third copy")
		summary, isText := res.Content[0].(*mcp.TextContent)
		require.True(t, isText)
		assert.NotContains(t, summary.Text, g.ContentBase64)
		assert.Contains(t, summary.Text, "report.png")
		emb, isRes := res.Content[1].(*mcp.EmbeddedResource)
		require.True(t, isRes)
		assert.Equal(t, "gopherdrop://send/"+c.Hash, emb.Resource.URI)
		assert.Equal(t, http.DetectContentType(data), emb.Resource.MIMEType)
		assert.Equal(t, data, emb.Resource.Blob)
	})
}

func TestFileRoundTripText(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		content := "line one\nline two\n"
		var c created
		ok(t, cs, "create_file_send", map[string]any{
			"filename": "notes.txt",
			// Whitespace in base64 is tolerated.
			"content_base64": " " + base64.StdEncoding.EncodeToString([]byte(content)) + "\n",
		}, &c)

		var g got
		res := ok(t, cs, "get_send", map[string]any{"hash": c.Hash}, &g)
		emb, isRes := res.Content[1].(*mcp.EmbeddedResource)
		require.True(t, isRes)
		assert.Equal(t, content, string(emb.Resource.Blob))
		assert.Contains(t, emb.Resource.MIMEType, "text/plain")
	})
}

func TestOneTimeBurn(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		var c created
		ok(t, cs, "create_text_send", map[string]any{"text": "burn me", "one_time": true}, &c)
		assert.True(t, c.OneTime)

		var ch checked
		ok(t, cs, "check_send", map[string]any{"hash": c.Hash}, &ch)
		assert.True(t, ch.Exists, "check must not burn")

		var g got
		ok(t, cs, "get_send", map[string]any{"hash": c.Hash}, &g)
		assert.Equal(t, "burn me", g.Text)

		requireToolError(t, cs, "get_send", map[string]any{"hash": c.Hash}, "send not found or expired")
		ok(t, cs, "check_send", map[string]any{"hash": c.Hash}, &ch)
		assert.False(t, ch.Exists)
	})
}

func TestPasswordCases(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		var c created
		ok(t, cs, "create_text_send", map[string]any{"text": "guarded", "password": "xxxx-fake-pw"}, &c)
		assert.True(t, c.PasswordProtected)

		var ch checked
		ok(t, cs, "check_send", map[string]any{"hash": c.Hash}, &ch)
		assert.Equal(t, checked{Exists: true, RequiresPassword: true}, ch)

		const forbidden = "password required or incorrect"
		requireToolError(t, cs, "get_send", map[string]any{"hash": c.Hash}, forbidden)
		requireToolError(t, cs, "get_send", map[string]any{"hash": c.Hash, "password": "xxxx-wrong"}, forbidden)

		var g got
		ok(t, cs, "get_send", map[string]any{"hash": c.Hash, "password": "xxxx-fake-pw"}, &g)
		assert.Equal(t, "guarded", g.Text)
	})
}

func TestPasswordNeverEchoed(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		res := call(t, cs, "create_text_send", map[string]any{"text": "s", "password": "xxxx-fake-pw"})
		require.False(t, res.IsError)
		assert.NotContains(t, errText(res), "xxxx-fake-pw")
		assert.NotContains(t, strings.ToLower(errText(res)), "password\":\"")
	})
}

func TestUnknownHashCheck(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		var ch checked
		ok(t, cs, "check_send", map[string]any{"hash": "AAAAAAAAAAAAAAAA"}, &ch)
		assert.Equal(t, checked{}, ch)

		requireToolError(t, cs, "get_send", map[string]any{"hash": "AAAAAAAAAAAAAAAA"}, "send not found or expired")
	})
}

func TestInvalidInputs(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs
		cfg := e.cfg

		const expiryMsg = "invalid expires_in: use a positive Go duration such as 30m or 24h"
		// The local backend reports the service reason; over HTTP the 400 is
		// mapped to a fixed message because response bodies are never relayed.
		emptyMsg := "invalid input: data must not be empty"
		if e.backend == backendHTTP {
			emptyMsg = "invalid input: rejected by server"
		}
		const hashMsg = "invalid hash: expected 16 URL-safe characters"

		for _, exp := range []string{"-1h", "0s", "abc"} {
			requireToolError(t, cs, "create_text_send", map[string]any{"text": "x", "expires_in": exp}, expiryMsg)
			requireToolError(t, cs, "create_file_send", map[string]any{
				"filename": "a.txt", "content_base64": "eA==", "expires_in": exp,
			}, expiryMsg)
		}

		requireToolError(t, cs, "create_text_send", map[string]any{"text": ""}, "invalid text: must not be empty")
		requireToolError(t, cs, "create_file_send", map[string]any{
			"filename": "a.txt", "content_base64": "not base64!!",
		}, "invalid content_base64: must be standard base64")
		requireToolError(t, cs, "create_file_send", map[string]any{
			"filename": "  ", "content_base64": "eA==",
		}, "invalid filename: must not be empty")
		requireToolError(t, cs, "create_file_send", map[string]any{
			"filename": "a.txt", "content_base64": "",
		}, emptyMsg)

		for _, h := range []string{"short", "AAAAAAAAAAAAAAAAA", "AAAAAAAAAAAAAAA!", "../../etc/passwd!!"} {
			requireToolError(t, cs, "check_send", map[string]any{"hash": h}, hashMsg)
			requireToolError(t, cs, "get_send", map[string]any{"hash": h}, hashMsg)
		}

		tooLarge := "payload exceeds " + "1048576" + " bytes"
		assert.EqualValues(t, 1<<20, cfg.MaxFileSize)
		requireToolError(t, cs, "create_text_send", map[string]any{"text": strings.Repeat("x", int(cfg.MaxFileSize)+1)}, tooLarge)
		requireToolError(t, cs, "create_file_send", map[string]any{
			"filename":       "big.bin",
			"content_base64": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, int(cfg.MaxFileSize)+1)),
		}, tooLarge)
		// A decoded size just over the cap that fits the encoded-length cap is
		// still rejected by the service.
		requireToolError(t, cs, "create_file_send", map[string]any{
			"filename":       "big.bin",
			"content_base64": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, int(cfg.MaxFileSize)-1)) + "AAAA",
		}, tooLarge)

		// A file at exactly the cap is accepted.
		var c created
		ok(t, cs, "create_file_send", map[string]any{
			"filename":       "max.bin",
			"content_base64": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, int(cfg.MaxFileSize))),
		}, &c)
	})
}

func TestInvalidInputDoesNotConsumeRateLimit(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		for i := 0; i < 20; i++ {
			requireToolError(t, cs, "create_text_send", map[string]any{"text": "x", "expires_in": "abc"},
				"invalid expires_in: use a positive Go duration such as 30m or 24h")
		}
		var c created
		ok(t, cs, "create_text_send", map[string]any{"text": "x"}, &c)
	})
}

func TestSharedRateLimit(t *testing.T) {
	eachBackend(t, nil, func(t *testing.T, e env) {
		cs := e.cs

		for i := 0; i < ratelimit.CreateBurst; i++ {
			var c created
			ok(t, cs, "create_text_send", map[string]any{"text": "x"}, &c)
		}
		requireToolError(t, cs, "create_text_send", map[string]any{"text": "x"}, "rate limited, retry in a few seconds")
		requireToolError(t, cs, "create_file_send", map[string]any{
			"filename": "a.txt", "content_base64": "eA==",
		}, "rate limited, retry in a few seconds")

		// The bucket is the one REST uses, so MCP creates drained it.
		assert.False(t, ratelimit.Create.Allow())

		// Reads are not rate limited.
		var ch checked
		ok(t, cs, "check_send", map[string]any{"hash": "AAAAAAAAAAAAAAAA"}, &ch)
	})
}

func TestNoSecretsInLogs(t *testing.T) {
	for _, name := range backendNames {
		t.Run(name, func(t *testing.T) {
			var buf syncBuffer
			prevOut, prevFlags, prevGin := log.Writer(), log.Flags(), gin.DefaultWriter
			log.SetOutput(&buf)
			// The gin access log of the HTTP backend's router writes here; it
			// has to be set before the router is built.
			gin.DefaultWriter = &buf
			t.Cleanup(func() { log.SetOutput(prevOut); log.SetFlags(prevFlags); gin.DefaultWriter = prevGin })

			cs := newEnv(t, name, nil).cs

			const (
				password = "xxxx-log-password"
				text     = "xxxx-log-plaintext"
				filename = "xxxx-log-filename.txt"
			)
			var c, f created
			ok(t, cs, "create_text_send", map[string]any{"text": text, "password": password}, &c)
			ok(t, cs, "create_file_send", map[string]any{
				"filename": filename, "content_base64": base64.StdEncoding.EncodeToString([]byte(text)),
			}, &f)
			var g got
			ok(t, cs, "get_send", map[string]any{"hash": c.Hash, "password": password}, &g)
			call(t, cs, "get_send", map[string]any{"hash": c.Hash, "password": "xxxx-wrong"})
			ok(t, cs, "get_send", map[string]any{"hash": f.Hash}, &g)
			call(t, cs, "create_text_send", map[string]any{"text": "x", "expires_in": "abc"})

			logged := buf.String()
			for _, secret := range []string{c.Hash, f.Hash, password, text, filename} {
				assert.NotContains(t, logged, secret)
			}
		})
	}
}
