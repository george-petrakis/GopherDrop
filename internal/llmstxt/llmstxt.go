// Package llmstxt renders GET /llms.txt: plain instructions an LLM agent can
// follow with curl to create, check and read sends. The text is built from the
// same limits the server enforces, and its URLs from PUBLIC_URL or the request.
package llmstxt

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"text/template"

	"github.com/gin-gonic/gin"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
	"github.com/kek-Sec/gopherdrop/internal/sends"
)

//go:embed llms.txt.tmpl
var tmplText string

var tmpl = template.Must(template.New("llms.txt").Parse(tmplText))

// PrefixHeader names the path prefix a reverse proxy mounts the API under. The
// bundled nginx sets it to /api.
const PrefixHeader = "X-Forwarded-Prefix"

// FallbackSite is used when neither PUBLIC_URL nor a well-formed Host is available.
const FallbackSite = "https://gopherdrop.example.com"

// CacheControl lets clients and shared caches keep the document for an hour.
const CacheControl = "public, max-age=3600"

var (
	// hostRe accepts a DNS name or IPv4 address with an optional port, or a bracketed IPv6 literal.
	hostRe = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?$`)
	// prefixRe accepts an empty prefix or up to four path segments that start
	// with a letter or digit, which rules out "." and ".." segments.
	prefixRe = regexp.MustCompile(`^(/[A-Za-z0-9][A-Za-z0-9._~-]*){0,4}$`)
)

// Params are the values the template is rendered with.
type Params struct {
	Site          string // base of the web UI, for share links
	API           string // base of the REST API
	MaxSize       int64
	MaxSizeHuman  string
	DefaultExpiry string
	CreateRate    string
}

// Render returns the document for p.
func Render(p Params) ([]byte, error) {
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, p); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ParamsFor builds the parameters for one request. PUBLIC_URL wins over the
// request's Host. Only well-formed hosts, http or https, and simple prefixes
// are used, so a forged header cannot inject text into the document.
func ParamsFor(cfg config.Config, r *http.Request) Params {
	site := cfg.PublicURL
	if site == "" {
		site = FallbackSite
		if hostRe.MatchString(r.Host) {
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			if p := strings.ToLower(r.Header.Get("X-Forwarded-Proto")); p == "http" || p == "https" {
				scheme = p
			}
			site = scheme + "://" + r.Host
		}
	}

	prefix := strings.TrimRight(r.Header.Get(PrefixHeader), "/")
	if !prefixRe.MatchString(prefix) {
		prefix = ""
	}

	return Params{
		Site:          site,
		API:           site + prefix,
		MaxSize:       cfg.MaxFileSize,
		MaxSizeHuman:  humanBytes(cfg.MaxFileSize),
		DefaultExpiry: shortDuration(sends.DefaultExpiry.String()),
		CreateRate:    fmt.Sprintf("%g request per second with bursts of %d", float64(ratelimit.CreateRate), ratelimit.CreateBurst),
	}
}

// Handler serves the document as text/plain with an ETag, so repeat fetches
// can be answered with 304. It needs no authentication and touches no data.
func Handler(cfg config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		body, err := Render(ParamsFor(cfg, c.Request))
		if err != nil {
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		sum := sha256.Sum256(body)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`

		h := c.Writer.Header()
		h.Set("Cache-Control", CacheControl)
		h.Set("ETag", etag)
		h.Set("Vary", "Host, X-Forwarded-Proto, "+PrefixHeader)
		h.Set("X-Content-Type-Options", "nosniff")

		if match := c.GetHeader("If-None-Match"); match != "" && etagMatches(match, etag) {
			c.Status(http.StatusNotModified)
			return
		}
		c.Data(http.StatusOK, "text/plain; charset=utf-8", body)
	}
}

func etagMatches(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == "*" || t == etag {
			return true
		}
	}
	return false
}

// humanBytes renders n in MiB or KiB when it divides evenly, otherwise "".
func humanBytes(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return ""
}

// shortDuration turns Go's "24h0m0s" into "24h".
func shortDuration(s string) string {
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
