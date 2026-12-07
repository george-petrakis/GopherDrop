// Package routes wires the HTTP router, middleware and handlers together.
package routes

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"runtime/debug"
	"strings"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/jinzhu/gorm"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/handlers"
	"github.com/kek-Sec/gopherdrop/internal/llmstxt"
	"github.com/kek-Sec/gopherdrop/internal/mcpserver"
	"github.com/kek-Sec/gopherdrop/internal/ratelimit"
)

// rateLimiterMiddleware applies the shared create rate limit to the endpoint.
func rateLimiterMiddleware(c *gin.Context) {
	if !ratelimit.Create.Allow() {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
		c.Abort()
		return
	}
	c.Next()
}

// redactPath maps a request path to a loggable form that never contains a
// send hash. Unknown paths collapse to "/<other>" so a stray URL that embeds a
// hash (for example a UI link) cannot leak into the logs either.
func redactPath(p string) string {
	switch p {
	case "/send", "/send/text", "/send/file", "/stats", "/limits", "/llms.txt", "/mcp":
		return p
	}
	if rest, ok := strings.CutPrefix(p, "/send/"); ok && rest != "" {
		if id, ok := strings.CutSuffix(rest, "/check"); ok && id != "" && !strings.Contains(id, "/") {
			return "/send/:id/check"
		}
		return "/send/:id"
	}
	return "/<other>"
}

// accessLogFormatter is a redacting replacement for gin's default log format.
// It deliberately avoids param.Path (which carries the raw query string, and
// with it passwords) and param.ErrorMessage.
func accessLogFormatter(param gin.LogFormatterParams) string {
	return fmt.Sprintf("[GIN] %s | %3d | %13v | %15s | %-7s %q\n",
		param.TimeStamp.Format("2006/01/02 - 15:04:05"),
		param.StatusCode,
		param.Latency,
		param.ClientIP,
		param.Method,
		redactPath(param.Request.URL.Path),
	)
}

// recoverHandler logs a panic without the request line or headers, which gin's
// default recovery would dump (query passwords, X-Send-Password).
func recoverHandler(c *gin.Context, rec any) {
	log.Printf("panic: %v (%s %s)\n%s", rec, c.Request.Method, redactPath(c.Request.URL.Path), debug.Stack())
	c.AbortWithStatus(http.StatusInternalServerError)
}

// SetupRouter initializes the Gin router with routes and middleware.
func SetupRouter(cfg config.Config, db *gorm.DB) *gin.Engine {
	r := gin.New()
	r.Use(gin.LoggerWithConfig(gin.LoggerConfig{Formatter: accessLogFormatter}))
	r.Use(gin.CustomRecoveryWithWriter(io.Discard, recoverHandler))

	// Enable CORS middleware
	r.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"*"},
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization", "X-Send-Password", "X-Send-Password-Encoded"},
		ExposeHeaders:    []string{"Content-Length", "Content-Disposition"},
		AllowCredentials: true,
	}))

	// Apply rate limiting only to the POST /send endpoints
	r.POST("/send", rateLimiterMiddleware, handlers.CreateSend(cfg, db))
	r.POST("/send/text", rateLimiterMiddleware, handlers.CreateTextSend(cfg, db))
	r.POST("/send/file", rateLimiterMiddleware, handlers.CreateFileSend(cfg, db))

	// Other routes without rate limiting
	r.GET("/send/:id", handlers.GetSend(cfg, db))
	r.GET("/send/:id/check", handlers.CheckPasswordProtection(db))

	// Public, cached, aggregate-only stats endpoint. No rate limiter needed
	// since responses are served from an in-memory cache.
	if cfg.StatsEnabled {
		r.GET("/stats", handlers.GetStats(db))
	}

	// Server limits for clients such as the stdio MCP binary. Static, public
	// and free of anything secret, so it needs no rate limiter.
	limits := mcpserver.LimitsFromConfig(cfg)
	r.GET("/limits", func(c *gin.Context) {
		c.JSON(http.StatusOK, limits)
	})

	// Instructions for LLM agents that use the REST API with curl. Public,
	// static per host and free of anything secret.
	llms := llmstxt.Handler(cfg)
	r.GET("/llms.txt", llms)
	r.HEAD("/llms.txt", llms)

	if cfg.MCPEnabled {
		r.POST("/mcp", gin.WrapH(newMCPHandler(cfg, db)))
	}

	return r
}

// newMCPHandler builds the streamable HTTP MCP endpoint behind the mandatory
// bearer token gate. The verifier fails closed when no token is configured.
func newMCPHandler(cfg config.Config, db *gorm.DB) http.Handler {
	srv := mcpserver.New(mcpserver.NewLocalBackend(cfg, db), mcpserver.Options{
		Version:   cfg.Version,
		PublicURL: cfg.PublicURL,
		Limits:    mcpserver.LimitsFromConfig(cfg),
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// The SDK rejects requests that arrive on a loopback address with a
		// non-loopback Host, which breaks a reverse proxy on the same host
		// that forwards Host. DNS rebinding cannot succeed here because /mcp
		// always requires a bearer token the attacking page does not have.
		DisableLocalhostProtection: true,
		MaxRequestBodyBytes:        mcpserver.MaxRequestBodyBytes(cfg.MaxFileSize),
	})
	gate := auth.RequireBearerToken(mcpserver.NewTokenVerifier(cfg.MCPAuthToken), &auth.RequireBearerTokenOptions{
		// The static token has no expiry; without this the middleware
		// rejects every token info with a zero expiration.
		AllowMissingExpiration: true,
	})
	return gate(h)
}
