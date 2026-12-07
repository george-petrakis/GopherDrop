// Command gopherdrop-mcp serves GopherDrop as an MCP server over stdio.
//
// It is a thin client of the GopherDrop REST API: it needs no database and no
// server secret, only the address of a running GopherDrop (GOPHERDROP_URL).
// Stdout carries JSON-RPC only; all diagnostics go to stderr and never include
// hashes, passwords, file names or content.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kek-Sec/gopherdrop/internal/mcpserver"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// limitsTimeout bounds the startup call that fetches the server limits.
const limitsTimeout = 15 * time.Second

// Process exit codes.
const (
	exitOK       = 0
	exitRuntime  = 1
	exitBadUsage = 2
)

// cliConfig is the configuration read from the environment.
type cliConfig struct {
	// URL is the public base URL of the GopherDrop web app, without a trailing slash.
	URL string
	// APIURL is the base URL of the REST API.
	APIURL string
}

func main() {
	os.Exit(realMain(context.Background(), os.Getenv, os.Stderr))
}

// loadConfig reads GOPHERDROP_URL (required) and GOPHERDROP_API_URL
// (optional, default GOPHERDROP_URL + "/api"). Errors never echo the values.
func loadConfig(getenv func(string) string) (cliConfig, error) {
	base := strings.TrimSpace(getenv("GOPHERDROP_URL"))
	if base == "" {
		return cliConfig{}, errors.New("GOPHERDROP_URL is required (e.g. https://drop.example.com)")
	}
	base, err := cleanURL("GOPHERDROP_URL", base)
	if err != nil {
		return cliConfig{}, err
	}

	api := base + "/api"
	if v := strings.TrimSpace(getenv("GOPHERDROP_API_URL")); v != "" {
		if api, err = cleanURL("GOPHERDROP_API_URL", v); err != nil {
			return cliConfig{}, err
		}
	}
	return cliConfig{URL: base, APIURL: api}, nil
}

// cleanURL validates an absolute http(s) URL and trims trailing slashes. It
// rejects embedded credentials, queries and fragments, which would otherwise
// leak into share links.
func cleanURL(name, raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%s must be an absolute http or https URL", name)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Contains(raw, "?") || strings.Contains(raw, "#") {
		return "", fmt.Errorf("%s must not contain credentials, a query or a fragment", name)
	}
	return strings.TrimRight(raw, "/"), nil
}

// realMain runs the server and returns the process exit code. It serves on the
// real stdin and stdout; only the paths that fail before serving are testable.
func realMain(ctx context.Context, getenv func(string) string, stderr io.Writer) int {
	logger := log.New(stderr, "gopherdrop-mcp: ", 0)

	cfg, err := loadConfig(getenv)
	if err != nil {
		logger.Print(err)
		return exitBadUsage
	}

	backend := mcpserver.NewHTTPBackend(cfg.APIURL, nil).WithVersion(version)
	limitsCtx, cancel := context.WithTimeout(ctx, limitsTimeout)
	limits, err := backend.FetchLimits(limitsCtx)
	cancel()
	if err != nil {
		logger.Print("cannot reach the GopherDrop API (needs GopherDrop 1.3.0 or newer)")
		return exitRuntime
	}

	srv := mcpserver.New(backend, mcpserver.Options{Version: version, PublicURL: cfg.URL, Limits: limits})
	logger.Printf("starting version %s", version)

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	transport := &mcp.StdioTransport{
		MaxLineLength: max(mcp.DefaultMaxLineLength, int(mcpserver.MaxRequestBodyBytes(limits.MaxFileSize))),
	}
	if err := srv.Run(ctx, transport); err != nil && ctx.Err() == nil {
		logger.Print("server stopped with an error")
		return exitRuntime
	}
	return exitOK
}
