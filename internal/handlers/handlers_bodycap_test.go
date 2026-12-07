package handlers

import (
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kek-Sec/gopherdrop/internal/testutil"
)

// countingReader counts the bytes handed to the server.
type countingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func newBodyCapRouter(t *testing.T, maxFileSize int64) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := testutil.DB(t)
	cfg := testutil.Config(t)
	cfg.MaxFileSize = maxFileSize
	r := gin.New()
	r.POST("/send", CreateSend(cfg, db))
	r.POST("/send/text", CreateTextSend(cfg, db))
	r.POST("/send/file", CreateFileSend(cfg, db))
	return r
}

func TestRequestBodyLimit(t *testing.T) {
	const max = int64(1<<63 - 1)
	tests := []struct {
		name       string
		size       int64
		urlEncoded bool
		want       int64
	}{
		{"multipart", 100, false, 100 + formOverhead},
		{"url-encoded", 100, true, 300 + formOverhead},
		{"multipart saturates", max - 10, false, max},
		{"url-encoded saturates", max / 2, true, max},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := requestBodyLimit(tt.size, tt.urlEncoded); got != tt.want {
				t.Fatalf("got %d want %d", got, tt.want)
			}
		})
	}
}

func TestChunkedUploadIsCutOffAtTheLimit(t *testing.T) {
	const maxFileSize = 64 << 10
	r := newBodyCapRouter(t, maxFileSize)
	limit := requestBodyLimit(maxFileSize, false)

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		part, err := mw.CreateFormFile("file", "big.bin")
		if err == nil {
			chunk := make([]byte, 64<<10)
			for i := 0; i < 320 && err == nil; i++ { // 20 MiB, far above the limit
				_, err = part.Write(chunk)
			}
		}
		if err == nil {
			err = mw.Close()
		}
		_ = pw.CloseWithError(err)
	}()
	body := &countingReader{r: pr}

	req := httptest.NewRequest(http.MethodPost, "/send/file", body)
	req.ContentLength = -1
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	_ = pr.CloseWithError(io.ErrClosedPipe)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), fileTooLargeMsg) {
		t.Fatalf("unexpected message: %s", w.Body.String())
	}
	if got := body.n.Load(); got > limit+64<<10 {
		t.Fatalf("read %d bytes, limit is %d", got, limit)
	}
}

func TestDeclaredContentLengthAboveTheLimitIsRejectedUnread(t *testing.T) {
	const maxFileSize = 1 << 10
	r := newBodyCapRouter(t, maxFileSize)
	limit := requestBodyLimit(maxFileSize, true)

	tests := []struct {
		path string
		want string
	}{
		{"/send/text", textTooLargeMsg},
		{"/send/file", fileTooLargeMsg},
		{"/send", bodyTooLargeMsg},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			body := &countingReader{r: strings.NewReader("data=x")}
			req := httptest.NewRequest(http.MethodPost, tt.path, body)
			req.ContentLength = limit + 1
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), tt.want) {
				t.Fatalf("expected 413 %q got %d: %s", tt.want, w.Code, w.Body.String())
			}
			if body.n.Load() != 0 {
				t.Fatalf("body was read (%d bytes)", body.n.Load())
			}
		})
	}
}

func TestURLEncodedTextAtMaxFileSizeIsAccepted(t *testing.T) {
	const maxFileSize = 4 << 20
	r := newBodyCapRouter(t, maxFileSize)

	// Every newline is percent-encoded to three bytes, so the encoded body is 12 MiB, above the
	// 10 MiB cap net/http applies to URL-encoded forms by default.
	form := url.Values{"data": {strings.Repeat("\n", maxFileSize)}}
	encoded := form.Encode()
	if len(encoded) <= 10<<20 {
		t.Fatalf("test setup: encoded body is only %d bytes", len(encoded))
	}
	req := httptest.NewRequest(http.MethodPost, "/send/text", strings.NewReader(encoded))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 got %d: %s", w.Code, w.Body.String())
	}

	// One byte more than the decoded limit is still refused by the service.
	form = url.Values{"data": {strings.Repeat("\n", maxFileSize+1)}}
	req = httptest.NewRequest(http.MethodPost, "/send/text", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 got %d", w.Code)
	}
}

func TestMalformedFormBodyIsBadRequest(t *testing.T) {
	r := newBodyCapRouter(t, 1<<20)
	tests := []struct {
		name        string
		contentType string
		body        string
	}{
		{"multipart header without a colon", "multipart/form-data; boundary=xx", "--xx\r\nnot a header\r\n\r\nvalue\r\n--xx--\r\n"},
		{"multipart without a boundary parameter", "multipart/form-data", "--xx\r\n\r\n"},
		{"url-encoded with a bad escape", "application/x-www-form-urlencoded", "data=%zz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/send/text", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", tt.contentType)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Invalid form data") {
				t.Fatalf("expected 400 Invalid form data got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestRawBodiesAreStillAccepted(t *testing.T) {
	r := newBodyCapRouter(t, 1<<20)
	req := httptest.NewRequest(http.MethodPost, "/send/text", strings.NewReader("raw text body"))
	req.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 got %d: %s", w.Code, w.Body.String())
	}
}
