package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/sends"
	"github.com/kek-Sec/gopherdrop/internal/stats"
)

const (
	// defaultHTTPTimeout bounds a whole API call when the caller supplies no client.
	defaultHTTPTimeout = 60 * time.Second
	// unknownMaxFileSize caps response bodies until FetchLimits has run.
	unknownMaxFileSize int64 = 32 << 20
	// maxMetadataBytes caps the small JSON responses (limits, create, check, stats).
	maxMetadataBytes int64 = 1 << 20
	// passwordHeader carries the send password on reads, percent-encoded as
	// UTF-8, never in the URL.
	passwordHeader = "X-Send-Password-Encoded"
	// fallbackFileName is used when the server sends no usable file name.
	fallbackFileName = "upload.bin"
)

// HTTPBackend implements Backend over the REST API of a remote GopherDrop
// server. Passwords travel in the request body (create) or the X-Send-Password-Encoded
// header (read), never in a URL. Errors never carry URLs, headers or response
// bodies, so nothing secret reaches a log or a tool result.
type HTTPBackend struct {
	api       string
	client    *http.Client
	userAgent string
	maxFile   atomic.Int64
}

// NewHTTPBackend returns a backend that talks to the REST API rooted at
// apiURL (for example https://drop.example.com/api). A nil client selects one
// with a 60 second timeout that follows redirects only within the same host
// and never from https to http, so the password header cannot be forwarded to
// another site.
func NewHTTPBackend(apiURL string, client *http.Client) *HTTPBackend {
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout, CheckRedirect: sameHostRedirect}
	}
	b := &HTTPBackend{
		api:       trimSlashes(apiURL),
		client:    client,
		userAgent: "gopherdrop-mcp/dev",
	}
	b.maxFile.Store(unknownMaxFileSize)
	return b
}

// WithVersion sets the version reported in the User-Agent header. It must be
// called before the backend is used.
func (b *HTTPBackend) WithVersion(version string) *HTTPBackend {
	b.userAgent = "gopherdrop-mcp/" + version
	return b
}

// sameHostRedirect refuses redirects that leave the original host or downgrade
// from https to http. A refused redirect surfaces as the 3xx response itself,
// which the status mapping reports as an upstream failure.
func sameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return http.ErrUseLastResponse
	}
	first := via[0].URL
	if req.URL.Host != first.Host || (first.Scheme == "https" && req.URL.Scheme != "https") {
		return http.ErrUseLastResponse
	}
	return nil
}

func trimSlashes(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

// FetchLimits reads GET {api}/limits and remembers the maximum file size to
// cap response bodies. It needs a GopherDrop server that serves /limits.
func (b *HTTPBackend) FetchLimits(ctx context.Context) (Limits, error) {
	var limits Limits
	resp, err := b.do(ctx, http.MethodGet, "/limits", nil, "", "")
	if err != nil {
		return Limits{}, err
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode, opRead); err != nil {
		return Limits{}, err
	}
	if err := decodeJSON(resp.Body, &limits); err != nil {
		return Limits{}, err
	}
	if limits.MaxFileSize <= 0 {
		return Limits{}, fmt.Errorf("%w: unusable limits response", ErrUpstream)
	}
	b.maxFile.Store(limits.MaxFileSize)
	return limits, nil
}

// Create posts the send as a form (text) or multipart body (file).
func (b *HTTPBackend) Create(ctx context.Context, in sends.CreateInput) (sends.Created, error) {
	pw, err := sends.PasswordForCreate(in.Password)
	if err != nil {
		return sends.Created{}, err
	}
	in.Password = pw

	var (
		path        string
		body        bytes.Buffer
		contentType string
	)
	switch in.Type {
	case "text":
		path = "/send/text"
		contentType = "application/x-www-form-urlencoded"
		form := url.Values{"data": {string(in.Data)}}
		addCommonFields(in, form.Set)
		body.WriteString(form.Encode())
	case "file":
		path = "/send/file"
		mw := multipart.NewWriter(&body)
		part, err := mw.CreateFormFile("file", in.FileName)
		if err != nil {
			return sends.Created{}, fmt.Errorf("%w: build request", ErrUpstream)
		}
		if _, err := part.Write(in.Data); err != nil {
			return sends.Created{}, fmt.Errorf("%w: build request", ErrUpstream)
		}
		var werr error
		addCommonFields(in, func(k, v string) {
			if werr == nil {
				werr = mw.WriteField(k, v)
			}
		})
		if werr != nil || mw.Close() != nil {
			return sends.Created{}, fmt.Errorf("%w: build request", ErrUpstream)
		}
		contentType = mw.FormDataContentType()
	default:
		return sends.Created{}, fmt.Errorf("%w: unsupported send type", sends.ErrInvalid)
	}

	resp, err := b.do(ctx, http.MethodPost, path, &body, contentType, "")
	if err != nil {
		return sends.Created{}, err
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode, opCreate); err != nil {
		return sends.Created{}, err
	}
	var out struct {
		Hash              string `json:"hash"`
		ExpiresAt         string `json:"expires_at"`
		OneTime           string `json:"one_time"`
		PasswordProtected string `json:"password_protected"`
	}
	if err := decodeJSON(resp.Body, &out); err != nil {
		return sends.Created{}, err
	}
	expires, err := time.Parse(time.RFC3339, out.ExpiresAt)
	if err != nil || out.Hash == "" {
		return sends.Created{}, fmt.Errorf("%w: unusable create response", ErrUpstream)
	}
	// The flags come from the server, never from the request, so the tool
	// reports what was actually stored.
	oneTime, errOT := strconv.ParseBool(out.OneTime)
	protected, errPW := strconv.ParseBool(out.PasswordProtected)
	if errOT != nil || errPW != nil {
		return sends.Created{}, fmt.Errorf("%w: unusable create response", ErrUpstream)
	}
	return sends.Created{
		Hash:              out.Hash,
		ExpiresAt:         expires.UTC(),
		OneTime:           oneTime,
		PasswordProtected: protected,
	}, nil
}

// addCommonFields emits the optional create fields shared by text and file sends.
func addCommonFields(in sends.CreateInput, set func(key, value string)) {
	if in.Password != "" {
		set("password", in.Password)
	}
	if in.OneTime {
		set("onetime", "true")
	}
	if in.ExpiresIn > 0 {
		set("expires", in.ExpiresIn.String())
	}
}

// Get reads a send. A file is recognised by its application/octet-stream
// content type, its name comes from Content-Disposition.
func (b *HTTPBackend) Get(ctx context.Context, hash, password string) (sends.Retrieved, error) {
	password = sends.PasswordForRead(password)
	resp, err := b.do(ctx, http.MethodGet, "/send/"+url.PathEscape(hash), nil, "", password)
	if err != nil {
		return sends.Retrieved{}, err
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode, opRead); err != nil {
		return sends.Retrieved{}, err
	}

	limit := b.maxFile.Load()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return sends.Retrieved{}, fmt.Errorf("%w: read response", ErrUpstream)
	}
	if int64(len(data)) > limit {
		return sends.Retrieved{}, fmt.Errorf("%w: response too large", ErrUpstream)
	}

	if mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err == nil && mt == "application/octet-stream" {
		name := fallbackFileName
		if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil && params["filename"] != "" {
			name = params["filename"]
		}
		return sends.Retrieved{Type: "file", Data: data, FileName: name}, nil
	}
	return sends.Retrieved{Type: "text", Data: data}, nil
}

// Check asks whether a send exists and needs a password.
func (b *HTTPBackend) Check(ctx context.Context, hash string) (bool, error) {
	resp, err := b.do(ctx, http.MethodGet, "/send/"+url.PathEscape(hash)+"/check", nil, "", "")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode, opRead); err != nil {
		return false, err
	}
	var out struct {
		RequiresPassword bool `json:"requiresPassword"`
	}
	if err := decodeJSON(resp.Body, &out); err != nil {
		return false, err
	}
	return out.RequiresPassword, nil
}

// Stats reads the public statistics. A 404 means the server turned them off.
func (b *HTTPBackend) Stats(ctx context.Context) (stats.Payload, error) {
	resp, err := b.do(ctx, http.MethodGet, "/stats", nil, "", "")
	if err != nil {
		return stats.Payload{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return stats.Payload{}, ErrStatsDisabled
	}
	if err := statusError(resp.StatusCode, opRead); err != nil {
		return stats.Payload{}, err
	}
	var out stats.Payload
	if err := decodeJSON(resp.Body, &out); err != nil {
		return stats.Payload{}, err
	}
	return out, nil
}

// do sends one request. Transport and request-construction errors are
// replaced by a generic ErrUpstream because the originals embed the URL.
func (b *HTTPBackend) do(ctx context.Context, method, path string, body *bytes.Buffer, contentType, password string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = body
	}
	req, err := http.NewRequestWithContext(ctx, method, b.api+path, reader)
	if err != nil {
		return nil, fmt.Errorf("%w: build request", ErrUpstream)
	}
	req.Header.Set("User-Agent", b.userAgent)
	req.Header.Set("Accept", "*/*")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if password != "" {
		req.Header.Set(passwordHeader, url.PathEscape(password))
	}
	resp, err := b.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: request canceled", ErrUpstream)
		}
		return nil, fmt.Errorf("%w: transport error", ErrUpstream)
	}
	return resp, nil
}

// operation selects which statuses carry send-specific meaning.
type operation int

const (
	opRead   operation = iota // get, check, stats, limits
	opCreate                  // create
)

// statusError maps an HTTP status to the shared error values. It reports the
// status code only, never a body, URL or header. A 404 or 403 on create means
// the API URL is wrong rather than that a send is missing, so it is upstream.
func statusError(code int, op operation) error {
	if code >= 200 && code < 300 {
		return nil
	}
	switch code {
	case http.StatusNotFound:
		if op == opRead {
			return sends.ErrNotFound
		}
	case http.StatusForbidden:
		if op == opRead {
			return sends.ErrForbidden
		}
	case http.StatusTooManyRequests:
		return ratelimit.ErrLimited
	case http.StatusRequestEntityTooLarge:
		return sends.ErrTooLarge
	case http.StatusBadRequest:
		return fmt.Errorf("%w: rejected by server", sends.ErrInvalid)
	}
	return fmt.Errorf("%w: status %d", ErrUpstream, code)
}

// decodeJSON reads a bounded JSON body into v.
func decodeJSON(r io.Reader, v any) error {
	if err := json.NewDecoder(io.LimitReader(r, maxMetadataBytes)).Decode(v); err != nil {
		return fmt.Errorf("%w: unusable response", ErrUpstream)
	}
	return nil
}
