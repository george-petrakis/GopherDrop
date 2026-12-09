# Changelog

## [1.4.1]

### Fixed
- The container stops when the API server exits. The image ran the server in the background behind nginx, so a server that refused to start (for example on a `SECRET_KEY` rejected since 1.3.0) left the UI up and every `/api` request answered 502, with the container still shown as running. A new entrypoint runs nginx as PID 1 and stops it when the server exits, so the container exits and its restart policy applies.
- The image has a `HEALTHCHECK` on `GET /api/limits` through nginx, so a broken backend shows as unhealthy.
- The compose files set `restart: unless-stopped` on the app service.

## [1.4.0]

### Added
- `GET /llms.txt`: plain-text instructions an LLM agent can follow with curl alone (create text and file sends, passwords, expiry, one-time reads, check, read, limits and error codes). Built from the limits the server enforces. Public, `text/plain`, with an `ETag` and `Cache-Control: public, max-age=3600`; `If-None-Match` gets a 304.
- URLs in `/llms.txt` come from `PUBLIC_URL`, otherwise from the request's `Host` and `X-Forwarded-Proto`, plus the `X-Forwarded-Prefix` the proxy sends. Malformed values fall back to a placeholder, so a forged header cannot inject text.
- The bundled nginx serves `/llms.txt` at the site root and sends `X-Forwarded-Prefix: /api` to the backend.

## [1.3.0]

### Added
- **MCP server.** AI agents can create and read sends over the Model Context Protocol.
  - Streamable HTTP endpoint `POST /mcp` (reachable as `/api/mcp` behind the bundled nginx), off by default. Enable with `MCP_ENABLED=true`; `MCP_AUTH_TOKEN` (at least 32 characters) is mandatory and the server refuses to start without it. `PUBLIC_URL` makes the create tools return share links.
  - `gopherdrop-mcp`, a stdio binary built from `./cmd/gopherdrop-mcp` that talks to a GopherDrop instance over its REST API (`GOPHERDROP_URL`, optional `GOPHERDROP_API_URL`). It needs no database credentials or `SECRET_KEY`.
  - Four tools: `create_text_send`, `create_file_send`, `check_send` and `get_send`; two resources: `gopherdrop://limits` and `gopherdrop://stats`. There is no tool that reads local files.
  - MCP creates share the REST rate limiter, size cap and expiry rules.
- New public `GET /limits` endpoint (max file size, default expiry, create rate, stats flag).
- `GET /send/:id` accepts the password in an `X-Send-Password` header, or percent-encoded as UTF-8 in `X-Send-Password-Encoded` (preferred, used by the bundled UI and `gopherdrop-mcp`; it wins over `X-Send-Password`). The `password` query parameter still works but is deprecated.
- Create endpoints now also return `expires_at` (RFC 3339, UTC).
- The create response includes `one_time` and `password_protected`, as strings.
- `LEGACY_SECRET_KEY` and `LEGACY_EMPTY_SECRET_KEY` declare the `SECRET_KEY` that pre-1.3.0 versions used, so old sends without a password stay readable after the key is replaced. They are read-only and never used to encrypt. See "Upgrading to 1.3.0" in the Readme.

### Security
- **Passwords are hashed with argon2id** and compared in constant time, instead of being stored in plain text and compared with `!=`.
- **Real key derivation.** Encryption keys come from argon2id and HKDF-SHA256 with a random per-send salt, replacing zero-padding of the password or `SECRET_KEY`.
- **Authenticated encryption.** Sends are encrypted with AES-256-GCM (`v2:` format) bound to the send, replacing unauthenticated AES-CFB.
- **Migration, read-old/write-new.** Sends created before 1.3.0 stay readable through an isolated legacy AES-CFB reader; all new sends use the new format. On startup the server hashes every legacy plaintext password in place, so a database dump no longer reveals passwords; the migration retries until every legacy password is hashed. Legacy ciphertexts remain AES-CFB until they are read or expire. Relying on expiry alone was rejected because the expiry duration has no maximum.
- **The cipher is chosen by the stored row, not by the data.** Each send stores its crypto format in a new `crypto_format` column; existing rows are legacy. A send whose data does not match its format (for example a stripped `v2:` prefix) is an internal error and is never decrypted with the unauthenticated legacy cipher or burned.
- A legacy plaintext password that happens to start with `$gd-argon2id$` is now migrated and verified like any other legacy password.
- A supplied password is now ignored for sends that have none (previously it silently became the decryption key).
- Log redaction: send hashes, passwords, query strings and the `Authorization` and `X-Send-Password` headers no longer reach the logs, and the "Generated Hash" log line is gone.
- Passwords are trimmed on create and read on every transport (REST, MCP tools, MCP over the REST API), and a whitespace-only password is rejected (400 or a tool error) instead of creating an unprotected send.
- The bundled UI no longer puts passwords in URLs, and the bundled nginx no longer logs query strings, send hashes or referrers (it logs `/api/send/:id` and `/view/:id`) and only logs site errors at `crit` level.
- One-time sends are burned atomically, so two concurrent reads cannot both succeed.
- A concurrent reader that loses the race for a one-time file send gets 404 instead of a 500.
- Create requests are capped before form parsing: oversized uploads are rejected with 413 after reading about the limit instead of being buffered in full, and malformed form bodies get 400.

### Changed
- Built with Go 1.26 (required by the MCP SDK and the updated `golang.org/x/crypto`); the Dockerfile and CI follow.
- `SECRET_KEY` is now required and needs at least 32 characters. The server refuses to start without a valid key and rejects the published example values (`supersecretkeysupersecretkey32`, `change-me-to-a-long-random-string`, `supersecret`). The compose files no longer ship a key and fail when `SECRET_KEY` is unset.
- An `expires` of zero or less is rejected with 400 instead of creating an already expired send.
- Empty file uploads are rejected with 400, and the `data` form field is size checked (413 above `MAX_FILE_SIZE`).
- Request handling now lives in the new `internal/sends` service shared by REST and MCP.

## [1.2.0]

### Changed
- **Headerless, "straight to the point" landing page.** Removed the top app-bar entirely; brand wordmark and theme toggle now live in a quiet, borderless utility line that renders on every page.
- **Seamless create form.** The floating elevated card is gone — the form is now set directly into the page as one continuous "sheet" alongside the stats ledger, joined by a single hairline divider. New "Drop a secret." hero, grouped fields under shared eyebrow labels, a compact Text/File switch, a tinted secret well, "Delete after first view" toggle, and an integrated "receipt" success panel.
- File mode now accepts **drag-and-drop** onto the well (previously the "drop it here" label was decorative).

### Fixed
- **Dark mode now paints a dark ground.** Previously the global stylesheet forced `.v-application { background: transparent !important }` over a hard-coded light gradient, so the dark theme's background never actually applied. The page now uses the Vuetify theme background token with a theme-aware radial wash, and the mobile browser chrome color (`theme-color`) tracks the active theme.

## [1.1.0]

### Added
- **Gamified server stats dashboard** on the landing page — a live "server ledger" beside the create form showing lifetime KPIs (Secrets Delivered, Text Secrets, Files Shared, Data Encrypted) and a live "Held right now" count.
  - The hero "Secrets delivered" figure **ticks +1 with a count-up animation** the moment you create a secret.
  - A 30-day stacked activity chart (text vs. file), a text/file split bar, and a milestone progress meter — all hand-rolled inline SVG (no charting-library dependency, keeps the bundle lean).
- New public, aggregate-only **`GET /stats`** endpoint (30s in-memory cache, no per-secret data ever exposed). Toggle with the `STATS_ENABLED` env var (default `true`).
- Lifetime counters (`stat_counters`) and per-day activity (`stat_days`) tables. Counters are **monotonic**: incremented at creation and never decremented by expiry or one-time retrieval, so totals are honest despite secrets being ephemeral. A `since` timestamp keeps the "lifetime" figure honest on pre-existing installs.

### Changed
- Modernized the landing page: new "Share secrets that vanish." hero, refined two-column layout (form + ledger), Space Grotesk display type, and a tasteful, `prefers-reduced-motion`-aware motion budget.
- Extracted the post-create success panel into a reusable `SecretResult` component.
- Send creation now verifies the database write succeeded before returning a link (previously the insert error was ignored).

### Privacy
- **Removed all third-party CDN requests on page load.** Inter and Space Grotesk fonts are now self-hosted via `@fontsource`, and the `animate.css` CDN link was dropped (its handful of animations are re-implemented locally). A privacy tool no longer phones home.

## [10.0.10]

### Added
- Added dedicated curl-friendly creation endpoints:
  - `POST /send/text` for text pastes
  - `POST /send/file` for file pastes
- Added support for raw-body paste creation:
  - Text via raw request body to `/send/text`
  - Files via raw binary body to `/send/file` with `filename` query param (or `X-Filename` header)
- Expanded API documentation in `Readme.md` with practical curl examples for text and file flows.

### Changed
- Kept `POST /send` backward-compatible while improving create handling for CLI workflows.
- Hardened file storage handling to fall back to a safe temp directory when `STORAGE_PATH` is unset.

## [1.0.9]

### Changed
- Improved the "Type" selector on the Create Secret page to use a visually appealing slider toggle with icons for "Text" and "File".
- After creating a secret, all input fields are now cleared for a better user experience.
- Enhanced file upload validation to reliably detect selected files and prevent false "Please select a file" errors.

### Fixed
- Fixed an issue where file uploads would sometimes incorrectly show "Please select a file" even when a file was chosen.

### UI/UX
- The form now resets when navigating to the Create page via the logo or Create+ button.

## [1.0.8]
### UI Enhancements
- **Redesigned Header and Footer**: Modernized header/footer with theme toggle and improved visual consistency.
- **Improved 404 Page**: Updated design for better responsiveness and refined typography.

### Theme and Styling Updates
- **Custom Themes**: Introduced custom light/dark themes and theme switching functionality.
- **Global Styling Updates**: Updated font to "Inter" and added a gradient background.

### Component Enhancements
- **Reusable Password Input**: Created a component for password handling, including visibility and generation.
- **Secret Display Component**: Added a component for secret copying and file downloading with alerts.

### Code Cleanup and Refactoring
- **Removed Unused API Code**: Deleted obsolete `api.js` to simplify codebase.
- **Form Reset Logic**: Refactored `Create.vue` to use a centralized store for form reset.

## [1.0.7]
### Added
- Customizable application title and description through environment variables
- New build arguments in Dockerfile: VITE_APP_TITLE and VITE_APP_DESCRIPTION
- Support for title and description customization in docker-compose configuration

### [1.0.6]
* `cmd/server/main.go`: Added rate limiting to POST requests.
* `ui/src/pages/Create.vue`: Added error handling for 429 responses.

### [1.0.5]
UI Enhancements:

* `ui/index.html`: Added a link to the Animate.css library for animation effects.
* [`ui/src/App.vue`: Integrated animation classes into various elements, including the header logo, buttons, and alerts.

Password Management Enhancements:
* `ui/src/pages/Create.vue`: Added functionality to toggle password visibility and generate random passwords, along with corresponding tooltips and animations.
404 Error Page Improvements:
* `ui/src/pages/Error404.vue`: Redesigned the 404 error page with a more user-friendly card layout, including an icon, message, and a button to navigate back home.

Other Enhancements:
* `ui/src/pages/Create.vue`, `ui/src/pages/View.vue`: Applied animation classes to various elements to provide a more dynamic user experience.

### [1.0.4]
- Reworked CD pipelines to follow semver tagging
- added version.yaml

### [1.0.1]

#### Added
- Initial unified Dockerfile combining backend and frontend.
- Support for Traefik reverse proxy configuration.
- Environment variables for configuring API URLs dynamically.
- Ability to copy the generated shareable link with improved formatting.
- New CORS configuration to support wildcard origins in development mode.
- Automatic HTTPS redirection using Traefik middlewares.

#### Fixed
- Corrected Vite's `VITE_API_URL` handling to avoid hardcoded URLs.
- Resolved 404 errors for static assets when accessed via Traefik.
- Fixed MIME type issues for serving CSS files behind Traefik.

---

### [1.0.0] - 2024-12-18

#### Added
- Secure one-time secret sharing with encrypted text and file support.
- Password protection for shared secrets.
- One-time retrieval mechanism to ensure secrets are accessed only once.
- Expiration settings for shared secrets.
- Responsive UI built with Vue.js and Vuetify.
- Dockerized deployment with `docker-compose.yml` for easy setup.
- Nginx reverse proxy configuration for serving the frontend and API.
- Health checks for PostgreSQL in `docker-compose.yml`.

#### Changed
- Updated Docker images to use multi-stage builds for backend and frontend.
- Improved project documentation and added sections for installation, configuration, and deployment.

---
