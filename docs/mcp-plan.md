# GopherDrop MCP server: plan

Status: implemented in 1.3.0.

Sections 1 to 9 are the original design. Section 1 describes GopherDrop as it was before 1.3.0
(including the plaintext password and AES-CFB storage that the crypto change replaced). Where the
code differs in detail (for example statistics live in `internal/stats`, and `Backend` has no
`Limits()` method), the code and sections 5, 10 and 11 are authoritative.

## 1. What GopherDrop does today

GopherDrop is a self-hosted, Bitwarden-Send-style service for sharing secrets.

- **Create** a text or file "send" (`POST /send`, `/send/text`, `/send/file`). Optional
  `password`, `onetime` flag, `expires` (Go duration, default `24h`). Payload capped at
  `MAX_FILE_SIZE` (default 10 MiB). Returns a random 16-char URL-safe `hash`.
- **Store**: text is AES-256-CFB encrypted into Postgres; files are encrypted to
  `STORAGE_PATH/<hash>`. The key is the padded password if one is set, otherwise `SECRET_KEY`.
- **Retrieve** (`GET /send/:id?password=`): 404 if missing or expired (expired rows are deleted
  on access), 403 on a wrong password, otherwise the plaintext or file download. One-time sends
  are deleted after the first successful read.
- **Check** (`GET /send/:id/check`): `{requiresPassword}`.
- **Stats** (`GET /stats`, only when `STATS_ENABLED`): cached aggregate counters, no per-send data.
- A background loop deletes expired sends hourly.
- The Vue UI shares links as `<site>/view/<hash>`; nginx proxies `/api/` to the Go server.

### Security model (what the MCP must inherit, not bypass)

There are no user accounts. Access control is:

1. **Capability**: knowing the unguessable `hash`.
2. **Optional password** per send, which is also the encryption key.
3. **One-time burn** and **expiry**, enforced at read time.
4. **Global rate limit** on creation (`golang.org/x/time/rate`, 1 req/s, burst 6).
5. **Size cap** `MAX_FILE_SIZE`.

The MCP exposes exactly these operations through the same code path. It adds no read-by-id
without the hash, no listing of sends, no admin or delete tool, and no way around the password,
burn, expiry, rate limit or size cap.

### Existing leaks this work fixes (they also affect MCP traffic)

- `handlers.go` logs `"Generated Hash:", hash`. The hash is the capability, so this is a token in
  the logs. Remove it.
- `gin.Default()`'s logger prints the path and raw query, i.e. `/send/<hash>?password=<pw>`.
  Replace with a gin logger whose formatter redacts the query string and the `:id` segment.
- `GetSend` only takes the password as a query parameter. Also accept an `X-Send-Password`
  header (query stays supported for the UI and old clients). The MCP HTTP client uses the header.

## 2. SDK

**`github.com/modelcontextprotocol/go-sdk` v1.9.0** (the official Go SDK, the latest stable
release when this was implemented). Reasons: maintained with the spec, typed `mcp.AddTool[In, Out]` with JSON Schema
inference and validation, stdio and streamable HTTP transports, `auth.RequireBearerToken`
middleware, and `mcp.NewInMemoryTransports` for tests.

Consequence: the SDK needs **Go 1.26**. Bump `go.mod` (`go 1.26`), `Dockerfile`
(`golang:1.26-alpine`) and `setup-go` in `.github/workflows/build&test.yaml` (all three jobs).

## 3. Architecture

```
            REST (gin)            MCP streamable HTTP (/mcp)        MCP stdio (gopherdrop-mcp)
                \                         |                                  |
                 \                  mcpserver.New(LocalBackend)      mcpserver.New(HTTPBackend)
                  \                       |                                  |
                   +--------> internal/sends.Service <------ REST API <------+
                                (one implementation of create/get/check/stats)
```

### 3.1 `internal/sends` (new): extract the business logic

Move the logic out of the gin handlers into a transport-agnostic service:

```go
type CreateInput struct {
    Type      string        // "text" | "file"
    Data      []byte
    FileName  string
    Password  string
    OneTime   bool
    ExpiresIn time.Duration // 0 => 24h
}
type Created struct { Hash string; ExpiresAt time.Time; OneTime, PasswordProtected bool }
type Retrieved struct { Type string; Data []byte; FileName string }

func (s *Service) Create(ctx context.Context, in CreateInput) (Created, error)
func (s *Service) Get(ctx context.Context, hash, password string) (Retrieved, error)   // burns one-time
func (s *Service) Check(ctx context.Context, hash string) (requiresPassword bool, err error)

var ErrNotFound, ErrForbidden, ErrTooLarge, ErrInvalid = ...
```

Gin handlers become thin adapters (parse form/body, call the service, map errors to the same
status codes). The existing `handlers_test.go` must pass **unchanged**: that is the proof the
refactor preserves REST behaviour. The stats cache and `recordSendStats` stay in `handlers` but
expose a `handlers.StatsSnapshot(db)` function the MCP can call.

### 3.2 Shared rate limiter

Move `limiter` from `routes` to `internal/ratelimit` (`ratelimit.Create`). The REST middleware and
the MCP create tools draw from the **same** bucket. A separate MCP bucket would double creation
throughput, which is a bypass.

### 3.3 `internal/mcpserver` (new)

```go
type Backend interface {
    Create(ctx, sends.CreateInput) (sends.Created, error)
    Get(ctx, hash, password string) (sends.Retrieved, error)
    Check(ctx, hash string) (bool, error)
    Stats(ctx) (map[string]any, error) // ErrStatsDisabled when off
    Limits() Limits                     // max size, default expiry, stats enabled
}
func New(b Backend, opts Options) *mcp.Server // Options{Version, PublicURL}
```

Two backends:

- `LocalBackend`: wraps `sends.Service` + `ratelimit.Create` + `handlers.StatsSnapshot`. Used by
  the in-server HTTP endpoint.
- `HTTPBackend`: calls a GopherDrop instance's public REST API (`/send/text`, `/send/file`,
  `/send/:id` with `X-Send-Password`, `/send/:id/check`, `/stats`). Used by the stdio binary, so a
  laptop never needs DB credentials or `SECRET_KEY`, and the server enforces everything.

### 3.4 Where the code lives

| Path | What |
| --- | --- |
| `internal/sends/` | service + tests |
| `internal/ratelimit/` | shared create limiter |
| `internal/mcpserver/` | server, tools, resources, both backends, tests |
| `internal/routes/routes.go` | mount `/mcp` when `MCP_ENABLED=true`, redacting logger |
| `internal/config/config.go` | `MCP_ENABLED`, `MCP_AUTH_TOKEN`, `PUBLIC_URL` |
| `cmd/gopherdrop-mcp/main.go` | stdio binary (`GOPHERDROP_URL`, optional `GOPHERDROP_API_URL`) |

## 4. Transports

**Both.**

- **Streamable HTTP**, mounted in the existing server at `POST /mcp` (reachable as `/api/mcp`
  through the bundled nginx). Off by default: `MCP_ENABLED=true` turns it on.
  `mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: ...})`.
  Stateless because no tool needs server-to-client requests, and it scales behind a load balancer
  with no session affinity. JSON responses avoid SSE, so the existing nginx `/api/` proxy and the
  15 s `WriteTimeout` work unchanged. `MaxRequestBodyBytes` = `ceil(MAX_FILE_SIZE * 4/3) + 64 KiB`
  so a max-size base64 file fits. (Option names verified against v1.9.0.)
- **stdio**: `gopherdrop-mcp`, an MCP client of nobody and a REST client of one GopherDrop
  instance. For Claude Code / Claude Desktop / any local agent.

## 5. Auth

- The MCP inherits the capability model in section 1 through `sends.Service`; nothing new is
  readable or writable.
- **Mandatory bearer token** for the HTTP endpoint: `/mcp` is always wrapped in
  `auth.RequireBearerToken` with a verifier that hashes both tokens with SHA-256 and compares the
  digests with `crypto/subtle.ConstantTimeCompare` (hashing first hides the token length). With
  `MCP_ENABLED=true` the server refuses to start unless `MCP_AUTH_TOKEN` is set and at least 32
  characters long, and the verifier rejects every request if the configured token is ever empty
  (fail closed). When MCP is disabled, `/mcp` is not registered at all (404).
- The stdio binary has no auth of its own: it runs as the local user and speaks to a public API.
- **Never logged**, anywhere: send hashes, passwords, plaintext, file names, file content,
  `Authorization` headers, `MCP_AUTH_TOKEN`. No `mcp.LoggingTransport` (it dumps RPC payloads).
  The stdio binary logs only to stderr and only startup info and error classes.
- **Not added on purpose**: a tool that reads a local file path for upload. A prompt-injected agent
  could use it to publish `~/.ssh/*` to a world-readable link. Callers pass base64 content.

## 6. Tools

All inputs validated by the SDK's inferred JSON Schema plus explicit checks. Errors are returned as
tool errors (`IsError: true`) with short messages that do not distinguish "never existed" from
"expired" (same as REST 404).

| Tool | Input | Output (structured) | Annotations |
| --- | --- | --- | --- |
| `create_text_send` | `text` (string, required, <= max size), `password?`, `one_time?` (bool, default false), `expires_in?` (Go duration, default `24h`, must be > 0) | `hash`, `url?`, `expires_at` (RFC 3339), `one_time`, `password_protected` | readOnly false, destructive false, idempotent false, openWorld false |
| `create_file_send` | `filename` (required, sanitised), `content_base64` (required, decoded <= max size), `password?`, `one_time?`, `expires_in?` | same as above | same |
| `check_send` | `hash` (required, 16 chars `[A-Za-z0-9_-]`) | `exists`, `requires_password` | readOnly true |
| `get_send` | `hash`, `password?` | text: `type:"text"`, `text`. file: `type:"file"`, `filename`, `size`, `content_base64`; also an `EmbeddedResource` blob with the file's MIME type sniffed via `http.DetectContentType` | readOnly false, **destructive true** (burns one-time sends), idempotent false |

`url` is `<PUBLIC_URL>/view/<hash>` when `PUBLIC_URL` (server) or `GOPHERDROP_URL` (stdio) is set.
The password is never put in the URL or in any output.

`get_send`'s description tells the model plainly that the secret will enter its context and that a
one-time send is destroyed by the call, so clients that ask for confirmation on destructive tools do.

Error mapping: `ErrNotFound` -> "send not found or expired"; `ErrForbidden` -> "password required or
incorrect"; rate limit -> "rate limited, retry in a few seconds"; `ErrTooLarge` -> "payload exceeds
N bytes"; bad base64 / duration / hash shape -> invalid-params message naming the field.

## 7. Resources

| URI | Content | Notes |
| --- | --- | --- |
| `gopherdrop://limits` | JSON: `max_file_size`, `default_expiry`, `create_rate` (`1/s burst 6`), `stats_enabled`, `mcp_version` | static per process |
| `gopherdrop://stats` | JSON: the `/stats` payload | registered only when stats are enabled |

No resource template for sends: a resource read must not have side effects, and reading a one-time
send burns it.

## 8. Tests

All with the existing in-memory sqlite pattern (`setupTestDB`), no network beyond `httptest`.

- `internal/sends`: text and file round-trip, password required / wrong / right, one-time burn
  (second `Get` is `ErrNotFound`), expiry, size cap, default expiry, stats counters incremented.
- `internal/handlers`: existing tests unchanged and green; new tests for `X-Send-Password`, and a
  log-capture test asserting no hash, password or query string appears in log output.
- `internal/mcpserver` via `mcp.NewInMemoryTransports` and a real `mcp.Client`, run as a **table over
  both backends** (`LocalBackend` directly; `HTTPBackend` against an `httptest` server running the
  real gin router):
  - `tools/list` returns exactly the four tools with the annotations above.
  - create -> check -> get round-trip for text and file (binary bytes intact).
  - one-time: second `get_send` errors.
  - wrong/missing password errors; `check_send` reports `requires_password`.
  - invalid base64, invalid/negative `expires_in`, malformed hash, oversize payload.
  - rate limit exhausted: create returns a tool error, and the REST limiter is drained by MCP calls
    (shared bucket).
  - resources: `limits` readable; `stats` present only when enabled.
  - log capture over the whole run: no secret, hash or password in output.
- `internal/routes`: `/mcp` is 404 when `MCP_ENABLED` is false; with `MCP_AUTH_TOKEN` set, no/wrong
  bearer -> 401, right bearer -> `initialize` succeeds via `mcp.StreamableClientTransport`.
- `cmd/gopherdrop-mcp`: config parsing (missing `GOPHERDROP_URL` exits non-zero with a clear message).

Gate for every step: `go build ./...`, `go vet ./...`, `go test ./...` green.

## 9. Docs

- `Readme.md`: new "MCP server" section (and TOC entry):
  - enabling HTTP (`MCP_ENABLED`, `MCP_AUTH_TOKEN`, `PUBLIC_URL`), endpoint `https://<host>/api/mcp`;
  - connecting Claude Code over HTTP: `claude mcp add --transport http gopherdrop https://<host>/api/mcp --header "Authorization: Bearer $GOPHERDROP_MCP_TOKEN"`;
  - stdio: `go build -o gopherdrop-mcp ./cmd/gopherdrop-mcp` and a generic `mcpServers` JSON
    snippet with `GOPHERDROP_URL`;
  - tool and resource table, and the security notes from section 5 (burn-on-read, secrets enter the
    model's context, no local-file upload).
- Environment variable table: the three new variables.
- Endpoints table: `POST /mcp`, and the `X-Send-Password` header on `GET /send/:id`.
- `CHANGELOG.md` entry; `version.yaml` -> `1.3.0`; compose files tag stays until release.
- Readme also gains a short "Encryption" section and `GET /limits` in the endpoints table.

## 10. Delivery order

One feature branch (`feat/mcp-server`), one PR to `main`, commits in this order, each green:

1. `refactor`: `internal/sends`, `internal/stats` and `internal/ratelimit`, thin handlers, log
   redaction, `X-Send-Password`.
2. `fix(security)`: argon2id password hashes, HKDF key derivation and AES-256-GCM, with the
   read-old/write-new migration.
3. `feat(mcp)`: `internal/mcpserver` with `LocalBackend`, tools, resources, the `/mcp` route behind
   the mandatory bearer gate, config and the Go 1.26 toolchain bump.
4. `feat(mcp)`: `HTTPBackend`, `cmd/gopherdrop-mcp`, `GET /limits` and backend-table tests.
5. `docs`: README section, CHANGELOG, version bump, this plan.

## 11. Decisions on the open questions

- **Module path.** Unchanged: `github.com/kek-Sec/gopherdrop`, although the repository is
  `george-petrakis/GopherDrop`. `go install .../cmd/gopherdrop-mcp@latest` therefore does not work,
  and the Readme documents building the stdio binary from a clone. Renaming the module is a separate
  change.
- **Auth.** `MCP_AUTH_TOKEN` is mandatory for the HTTP transport: with `MCP_ENABLED=true` the server
  refuses to start without a token of at least 32 characters. The stdio transport needs no token
  because it runs as the local user and only calls the public REST API. Tokens are never logged.
- **Crypto fixes folded in.** The earlier follow-up (plaintext passwords compared with `!=`,
  zero-padding instead of a KDF, unauthenticated AES-CFB) is part of this work: passwords are
  hashed with argon2id and compared in constant time, keys come from argon2id and HKDF-SHA256, and
  content is sealed with AES-256-GCM in a versioned `v2:` envelope.

> **Migration of existing sends: read-old/write-new.** All new sends use argon2id password hashes,
> HKDF-derived keys and AES-256-GCM (`v2:` format). Sends created before 1.3.0 stay readable: the
> server decrypts them with the old AES-CFB path. Each send stores its crypto format in a new
> `crypto_format` column; existing rows are legacy. The column, never the data, selects the cipher.
> Relying on expiry was rejected because expiry is a user-supplied Go duration with no maximum (`876000h` is accepted), so
> legacy links can outlive any deploy window, and there is no admin tooling to find or warn their
> owners. Breaking them silently is worse than carrying a small, isolated legacy reader. At startup
> the server also replaces every legacy plaintext password with an argon2id hash in place, so a
> database dump no longer reveals passwords (which were also the legacy encryption keys) from the
> first boot of 1.3.0. Residual risk: legacy ciphertexts stay unauthenticated AES-CFB until they are
> read or expire. The legacy reader can be removed in a later major release once a maximum expiry exists.
