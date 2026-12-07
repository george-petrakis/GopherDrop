package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/sends"
)

// hashPattern matches the 16 URL-safe characters of a send hash.
var hashPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16}$`)

type createTextInput struct {
	Text      string `json:"text" jsonschema:"the secret text to share"`
	Password  string `json:"password,omitempty" jsonschema:"optional password the reader must supply"`
	OneTime   bool   `json:"one_time,omitempty" jsonschema:"destroy the send after the first read"`
	ExpiresIn string `json:"expires_in,omitempty" jsonschema:"optional lifetime as a Go duration such as 30m or 24h, default 24h"`
}

type createFileInput struct {
	Filename      string `json:"filename" jsonschema:"file name shown to the reader"`
	ContentBase64 string `json:"content_base64" jsonschema:"file content as standard base64"`
	Password      string `json:"password,omitempty" jsonschema:"optional password the reader must supply"`
	OneTime       bool   `json:"one_time,omitempty" jsonschema:"destroy the send after the first read"`
	ExpiresIn     string `json:"expires_in,omitempty" jsonschema:"optional lifetime as a Go duration such as 30m or 24h, default 24h"`
}

type createOutput struct {
	Hash              string `json:"hash"`
	URL               string `json:"url,omitempty"`
	ExpiresAt         string `json:"expires_at"`
	OneTime           bool   `json:"one_time"`
	PasswordProtected bool   `json:"password_protected"`
}

type checkInput struct {
	Hash string `json:"hash" jsonschema:"the 16 character send hash"`
}

type checkOutput struct {
	Exists           bool `json:"exists"`
	RequiresPassword bool `json:"requires_password"`
}

type getInput struct {
	Hash     string `json:"hash" jsonschema:"the 16 character send hash"`
	Password string `json:"password,omitempty" jsonschema:"the send password, if it has one"`
}

type getOutput struct {
	Type          string `json:"type"`
	Text          string `json:"text,omitempty"`
	Filename      string `json:"filename,omitempty"`
	Size          int    `json:"size,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
}

// fileSummary is the text part of a get_send result for a file: metadata only,
// the content travels in the embedded resource and structured output.
type fileSummary struct {
	Type     string `json:"type"`
	Filename string `json:"filename"`
	Size     int    `json:"size"`
}

func ptr(b bool) *bool { return &b }

// registerTools adds the four GopherDrop tools.
func registerTools(srv *mcp.Server, b Backend, opts Options) {
	maxSize := opts.Limits.MaxFileSize

	mcp.AddTool(srv, &mcp.Tool{
		Name: "create_text_send",
		Description: "Create an encrypted text send and return its hash and share URL. " +
			"Anyone with the hash (and the password, if set) can read it until it expires; " +
			"a one-time send is destroyed on first read. The password is never echoed back.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createTextInput) (*mcp.CallToolResult, createOutput, error) {
		expires, err := parseExpiry(in.ExpiresIn)
		if err != nil {
			return nil, createOutput{}, err
		}
		if in.Text == "" {
			return nil, createOutput{}, errors.New("invalid text: must not be empty")
		}
		if int64(len(in.Text)) > maxSize {
			return nil, createOutput{}, toolError(sends.ErrTooLarge, maxSize)
		}
		return create(ctx, b, opts, maxSize, sends.CreateInput{
			Type: "text", Data: []byte(in.Text), Password: in.Password,
			OneTime: in.OneTime, ExpiresIn: expires,
		})
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "create_file_send",
		Description: "Create an encrypted file send from base64 content and return its hash and share URL. " +
			"This tool never reads local files: pass the bytes as content_base64. Same access rules as create_text_send.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createFileInput) (*mcp.CallToolResult, createOutput, error) {
		expires, err := parseExpiry(in.ExpiresIn)
		if err != nil {
			return nil, createOutput{}, err
		}
		if strings.TrimSpace(in.Filename) == "" {
			return nil, createOutput{}, errors.New("invalid filename: must not be empty")
		}
		encoded := stripASCIISpace(in.ContentBase64)
		if int64(len(encoded)) > encodedLen(maxSize) {
			return nil, createOutput{}, toolError(sends.ErrTooLarge, maxSize)
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, createOutput{}, errors.New("invalid content_base64: must be standard base64")
		}
		return create(ctx, b, opts, maxSize, sends.CreateInput{
			Type: "file", Data: data, FileName: in.Filename, Password: in.Password,
			OneTime: in.OneTime, ExpiresIn: expires,
		})
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "check_send",
		Description: "Report whether a send exists and whether it needs a password. Does not read or burn the send.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in checkInput) (*mcp.CallToolResult, checkOutput, error) {
		if err := validateHash(in.Hash); err != nil {
			return nil, checkOutput{}, err
		}
		requires, err := b.Check(ctx, in.Hash)
		if errors.Is(err, sends.ErrNotFound) {
			return nil, checkOutput{}, nil
		}
		if err != nil {
			return nil, checkOutput{}, toolError(err, maxSize)
		}
		return nil, checkOutput{Exists: true, RequiresPassword: requires}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "get_send",
		Description: "Read and decrypt a send. The secret (text or file content) is returned into this conversation, " +
			"so only call this when the user asked to read it. If the send is one-time, this call destroys it: " +
			"nobody, including the intended recipient, can read it again.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getInput) (*mcp.CallToolResult, getOutput, error) {
		if err := validateHash(in.Hash); err != nil {
			return nil, getOutput{}, err
		}
		got, err := b.Get(ctx, in.Hash, in.Password)
		if err != nil {
			return nil, getOutput{}, toolError(err, maxSize)
		}
		if got.Type == "text" {
			return nil, getOutput{Type: "text", Text: string(got.Data), Size: len(got.Data)}, nil
		}
		summary, err := json.Marshal(fileSummary{Type: "file", Filename: got.FileName, Size: len(got.Data)})
		if err != nil {
			return nil, getOutput{}, errors.New("internal error")
		}
		res := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: string(summary)},
			&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
				URI:      "gopherdrop://send/" + in.Hash,
				MIMEType: http.DetectContentType(got.Data),
				Blob:     got.Data,
			}},
		}}
		return res, getOutput{
			Type: "file", Filename: got.FileName, Size: len(got.Data),
			ContentBase64: base64.StdEncoding.EncodeToString(got.Data),
		}, nil
	})
}

// create runs a validated create and shapes the result.
func create(ctx context.Context, b Backend, opts Options, maxSize int64, in sends.CreateInput) (*mcp.CallToolResult, createOutput, error) {
	// Apply the password policy before the backend, so a rejected password
	// never consumes a rate-limit token. Backends apply it again.
	if _, err := sends.PasswordForCreate(in.Password); err != nil {
		return nil, createOutput{}, toolError(err, maxSize)
	}
	created, err := b.Create(ctx, in)
	if err != nil {
		return nil, createOutput{}, toolError(err, maxSize)
	}
	out := createOutput{
		Hash:              created.Hash,
		ExpiresAt:         created.ExpiresAt.UTC().Format(time.RFC3339),
		OneTime:           created.OneTime,
		PasswordProtected: created.PasswordProtected,
	}
	if opts.PublicURL != "" {
		out.URL = opts.PublicURL + "/view/" + created.Hash
	}
	return nil, out, nil
}

func validateHash(hash string) error {
	if !hashPattern.MatchString(hash) {
		return errors.New("invalid hash: expected 16 URL-safe characters")
	}
	return nil
}

// parseExpiry converts the optional expires_in argument. An empty string means
// the service default (zero).
func parseExpiry(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, errors.New("invalid expires_in: use a positive Go duration such as 30m or 24h")
	}
	return d, nil
}

// stripASCIISpace removes ASCII whitespace, which clients commonly insert when
// wrapping base64.
func stripASCIISpace(s string) string {
	if !strings.ContainsAny(s, " \t\r\n") {
		return s
	}
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, s)
}

// toolError maps a backend error to a fixed message that never contains
// secrets. Unknown errors collapse to "internal error".
func toolError(err error, maxSize int64) error {
	switch {
	case errors.Is(err, sends.ErrNotFound):
		return errors.New("send not found or expired")
	case errors.Is(err, sends.ErrForbidden):
		return errors.New("password required or incorrect")
	case errors.Is(err, ratelimit.ErrLimited):
		return errors.New("rate limited, retry in a few seconds")
	case errors.Is(err, sends.ErrTooLarge):
		return fmt.Errorf("payload exceeds %d bytes", maxSize)
	case errors.Is(err, sends.ErrInvalid):
		return errors.New(err.Error())
	case errors.Is(err, ErrUpstream):
		return errors.New("GopherDrop API request failed")
	default:
		return errors.New("internal error")
	}
}
