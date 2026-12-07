# 🛠️ **GopherDrop** – Secure One-Time Secret Sharing 🏁

![Docker Image Version](https://img.shields.io/docker/v/petrakisg/gopherdrop?sort=semver&label=Docker%20Image%20Version&logo=docker)
![Docker Pulls](https://img.shields.io/docker/pulls/petrakisg/gopherdrop)
![GitHub branch check runs](https://img.shields.io/github/check-runs/kek-Sec/GopherDrop/main)
![Coveralls](https://img.shields.io/coverallsCoverage/github/kek-Sec/GopherDrop)
![GitHub go.mod Go version](https://img.shields.io/github/go-mod/go-version/kek-Sec/GopherDrop)



### Demo: [https://gopherdrop.yup.gr](http://gopherdrop.yup.gr)

GopherDrop is a secure, self-hostable REST API and UI for sharing encrypted one-time secrets and files, inspired by Bitwarden's Send feature. Built with **Go**, **Vue.js**, and **Vuetify**, GopherDrop is designed for simplicity, security, and ease of deployment.

![GopherDrop Banner](ui/src/assets/Images/banner.png)

---

## 📋 **Table of Contents**

1. [Features](#-features)
2. [Installation](#-installation)
3. [Build and Run](#-build-and-run)
4. [Configuration](#-configuration)
5. [Endpoints](#-endpoints)
6. [MCP server](#-mcp-server)
7. [Upgrading to 1.3.0](#-upgrading-to-130)
8. [Encryption](#-encryption)
9. [Docker Deployment](#-docker-deployment)
10. [Contributing](#-contributing)
11. [License](#-license)
12. [Community and Support](#-community-and-support)

---

## 🌟 **Features**

- **Send Text or Files**: Share sensitive information securely.
- **Password Protection**: Encrypt your secrets with a password.
- **MCP Server**: Let AI agents create and read sends over the Model Context Protocol (HTTP or stdio).
- **One-Time Retrieval**: Automatically delete secrets after a single access.
- **Expiration Settings**: Define how long a secret remains available.
- **Responsive UI**: Built with Vue.js and Vuetify for a modern user experience.
- **Dockerized Deployment**: Simple setup with Docker and Docker Compose.
- **Production and Debug Modes**: Easily switch between production and debug builds.


---

## 🐳 **Docker Deployment**

### **Production `docker-compose.yml`**

> docker-compose.prod.sample.yaml

---

## 📥 **Installation**

### **Prerequisites**

- **Docker**: [Install Docker](https://docs.docker.com/get-docker/)
- **Docker Compose**: [Install Docker Compose](https://docs.docker.com/compose/install/)

### **Clone the Repository**

```bash
git clone https://github.com/kek-Sec/gopherdrop.git
cd gopherdrop
```
---

## 🛠️ **Build and Run**

### **Local Setup**

To build and run GopherDrop in production mode:

```bash
make build      # Build the Docker images
make up         # Start the backend, frontend, and database services
```

### **Debug Setup**

To build and run GopherDrop in debug mode:

```bash
make build-debug   # Build the Docker images with debug mode enabled
make up            # Start the backend, frontend, and database services in debug mode
```

### **Stopping Services**

```bash
make down
```

### **Running Tests**

```bash
make test
```

## ⚙️ **Configuration**

### **Using `.env` File**

Create a `.env` file in the project root to securely store your secrets:

```env
DB_HOST=db
DB_USER=user
DB_PASSWORD=pass
DB_NAME=gopherdropdb
DB_SSLMODE=disable
SECRET_KEY=<output of openssl rand -hex 32>
LISTEN_ADDR=:8080
STORAGE_PATH=/app/storage
MAX_FILE_SIZE=10485760
```

### **Environment Variables**

| Variable         | Description                     | Default Value                        |
|------------------|---------------------------------|--------------------------------------|
| `DB_HOST`        | Database host                   | `db`                                |
| `DB_USER`        | Database username               | `user`                              |
| `DB_PASSWORD`    | Database password               | `pass`                              |
| `DB_NAME`        | Database name                   | `gopherdropdb`                      |
| `SECRET_KEY`     | Secret key for encryption. **Required**, at least 32 characters (generate one with `openssl rand -hex 32`). Published example values are rejected, and the server refuses to start without a valid key | none |
| `LEGACY_SECRET_KEY` | The `SECRET_KEY` that pre-1.3.0 versions ran with. Only used to read old sends without a password, never to encrypt. See [Upgrading to 1.3.0](#-upgrading-to-130) | none |
| `LEGACY_EMPTY_SECRET_KEY` | Set to `true` if pre-1.3.0 versions ran with an empty or unset `SECRET_KEY`. Cannot be combined with `LEGACY_SECRET_KEY` | `false` |
| `LISTEN_ADDR`    | API listen address              | `:8080`                             |
| `STORAGE_PATH`   | Path for storing uploaded files | `/app/storage`                      |
| `MAX_FILE_SIZE`  | Maximum file size in bytes      | `10485760` (10 MB)                  |
| `STATS_ENABLED`  | Expose the public `/stats` endpoint and landing-page stats dashboard | `true`         |
| `MCP_ENABLED`    | Mount the MCP endpoint `POST /mcp` (see [MCP server](#-mcp-server)) | `false`         |
| `MCP_AUTH_TOKEN` | Bearer token for `POST /mcp`. **Required** when `MCP_ENABLED=true` (at least 32 characters); the server refuses to start without it | none |
| `PUBLIC_URL`     | Externally visible base URL (for example `https://drop.example.com`), used to build share links returned by the MCP tools and the URLs in `/llms.txt`. Set it behind a TLS-terminating proxy, otherwise `/llms.txt` may show `http://` URLs | none |

### **Build Arguments**

| Argument             | Description                          | Default Value                                |
|----------------------|--------------------------------------|----------------------------------------------|
| `VITE_API_URL`       | API endpoint URL                     | `/api`                                       |
| `VITE_APP_TITLE`     | Custom application title             | `GopherDrop`                                 |
| `VITE_APP_DESCRIPTION` | Custom application description     | `Secure one-time secret and file sharing`    |
| `DEBUG`              | Enable debug mode                    | `false`                                      |
| `GIN_MODE`           | Gin framework mode                   | `release`                                    |
| `VERSION`            | Application version                  | `-`                                          |

---

## 🖥️ **Endpoints**

### **API Endpoints**

| Method | Endpoint           | Description                              |
|--------|--------------------|------------------------------------------|
| `POST` | `/send`            | Create a new send (text or file)         |
| `POST` | `/send/text`       | Create a text send (curl-friendly)       |
| `POST` | `/send/file`       | Create a file send (curl-friendly)       |
| `GET`  | `/send/:id`        | Retrieve a send by its hash. Pass the password in the `X-Send-Password-Encoded` header (preferred, percent-encoded UTF-8, which is what the bundled UI sends) or the `X-Send-Password` header (plain ASCII). The `?password=` query parameter is deprecated: it still works for older clients but ends up in proxy logs. Precedence is `X-Send-Password-Encoded`, `X-Send-Password`, then the query. Malformed percent-encoding returns 400 |
| `GET`  | `/send/:id/check`  | Check if a send requires a password      |
| `GET`  | `/stats`           | Public aggregate stats (no per-secret data); disable via `STATS_ENABLED=false` |
| `GET`  | `/limits`          | Public server limits (max size, default expiry, create rate, stats flag) |
| `GET`  | `/llms.txt`        | Plain-text instructions for LLM agents: how to create, check and read sends with curl, limits and error codes. Public and cacheable (`ETag`, one hour). URLs come from `PUBLIC_URL`, else the request's host. The bundled nginx also serves it at the site root, `/llms.txt` |
| `POST` | `/mcp`             | MCP streamable HTTP endpoint, only when `MCP_ENABLED=true`; requires `Authorization: Bearer <MCP_AUTH_TOKEN>` |

### **curl Examples**

Base URL:

```bash
BASE_URL="http://localhost:8080"
```

Create a text paste from a raw request body:

```bash
curl -sS \
  -X POST "$BASE_URL/send/text?expires=24h&onetime=true&password=my-pass" \
  -H "Content-Type: text/plain" \
  --data-binary "my secret text"
```

Create a text paste using form data:

```bash
curl -sS \
  -X POST "$BASE_URL/send/text" \
  -d "data=my secret text" \
  -d "expires=24h" \
  -d "onetime=true"
```

Create a file paste with multipart upload:

```bash
curl -sS \
  -X POST "$BASE_URL/send/file?expires=24h&onetime=true&password=my-pass" \
  -F "file=@./secret.pdf"
```

Create a file paste from raw binary (no multipart):

```bash
curl -sS \
  -X POST "$BASE_URL/send/file?filename=secret.pdf&expires=24h" \
  -H "Content-Type: application/octet-stream" \
  --data-binary "@./secret.pdf"
```

Backward-compatible create endpoint (`/send`) still works with `type=text` or `type=file`.

Response shape for create endpoints:

```json
{"hash":"<send-hash>","expires_at":"2026-12-08T10:00:00Z","one_time":"false","password_protected":"false"}
```

`one_time` and `password_protected` are strings (`"true"` or `"false"`). A password is trimmed of leading and trailing whitespace on create and on read; a whitespace-only password is rejected with 400.

Extract hash and print a ready-to-share URL:

```bash
HASH=$(curl -sS -X POST "$BASE_URL/send/text" --data-binary "my secret" | jq -r '.hash')
echo "$BASE_URL/send/$HASH"
```

Create options accepted on all create endpoints:
- `password`: Optional decryption password.
- `onetime`: `true` or `false`.
- `expires`: Go duration format (examples: `30m`, `24h`, `7d` is not valid; use `168h`). Zero and negative durations are rejected.

Read a password-protected send, passing the password in a header:

```bash
curl -sS -H "X-Send-Password: my-pass" "$BASE_URL/send/$HASH"
```

For a password with spaces or non-ASCII characters, percent-encode it and use `X-Send-Password-Encoded` instead:

```bash
curl -sS -H "X-Send-Password-Encoded: p%C3%A4ss%20word" "$BASE_URL/send/$HASH"
```

The bundled nginx logs a redacted access line (`/api/send/:id`, `/view/:id`, no query string, no referrer) and only logs errors at `crit` level or above for the site, because nginx error lines contain the raw request line and referrer and cannot be redacted. Raising the `error_log` level for debugging writes send hashes and legacy `?password=` values to the log.


---

## 🤖 **MCP server**

GopherDrop speaks the [Model Context Protocol](https://modelcontextprotocol.io), so an AI agent can create sends and hand back a share link without anyone pasting secrets into a chat. There are two transports:

- **Streamable HTTP**, built into the server at `POST /mcp`. Off by default.
- **stdio**, a small `gopherdrop-mcp` binary that talks to a GopherDrop instance over its public REST API. It needs no database credentials and no `SECRET_KEY`.

### **Enable the HTTP endpoint**

```env
MCP_ENABLED=true
MCP_AUTH_TOKEN=<at least 32 random characters>
PUBLIC_URL=https://drop.example.com
```

- `MCP_AUTH_TOKEN` is **mandatory**: with `MCP_ENABLED=true` the server refuses to start without a token of at least 32 characters. Generate one with `openssl rand -hex 32`. Every request must carry `Authorization: Bearer <token>`, otherwise it gets a 401.
- `PUBLIC_URL` is optional. When set, the create tools return a ready-to-share `https://drop.example.com/view/<hash>` link.
- The endpoint is `https://<host>/api/mcp` behind the bundled nginx (`/api/` is proxied to the Go server, which serves it as `/mcp`). Only `POST` is accepted and responses are plain JSON, so no streaming support is needed from proxies.
- With `MCP_ENABLED` unset or `false`, `/mcp` does not exist (404).

### **Connect Claude Code over HTTP**

```bash
export GOPHERDROP_MCP_TOKEN="<your MCP_AUTH_TOKEN>"
claude mcp add --transport http gopherdrop https://<host>/api/mcp \
  --header "Authorization: Bearer $GOPHERDROP_MCP_TOKEN"
```

Other MCP clients that support streamable HTTP with a custom header work the same way.

### **Connect over stdio**

Build the binary from a clone (the Go module path does not resolve to this repository, so `go install` from the network is not supported):

```bash
git clone https://github.com/kek-Sec/gopherdrop.git
cd gopherdrop
go build -o gopherdrop-mcp ./cmd/gopherdrop-mcp
```

Register it with any MCP client, for example in an `mcpServers` JSON file:

```json
{
  "mcpServers": {
    "gopherdrop": {
      "command": "/path/to/gopherdrop-mcp",
      "env": {
        "GOPHERDROP_URL": "https://drop.example.com"
      }
    }
  }
}
```

| Variable | Description |
|----------|-------------|
| `GOPHERDROP_URL` | **Required.** Public base URL of the GopherDrop site; used for share links |
| `GOPHERDROP_API_URL` | Optional. REST API base URL. Default: `GOPHERDROP_URL` + `/api` |

The stdio binary needs a server running GopherDrop 1.3.0 or newer (it reads `GET /limits`). It runs as your local user, has no authentication of its own and only ever calls the public REST API, so the server enforces every limit.

### **Tools**

| Tool | What it does |
|------|--------------|
| `create_text_send` | Create an encrypted text send. Inputs: `text`, optional `password`, `one_time`, `expires_in` (Go duration such as `30m` or `24h`) |
| `create_file_send` | Create an encrypted file send from `filename` and `content_base64`, plus the same optional inputs. It never reads local files |
| `check_send` | Report whether a send exists and whether it needs a password. Does not read or burn the send |
| `get_send` | Read and decrypt a send by `hash` (and `password` if set). Burns one-time sends |

Create tools return `hash`, `url` (when `PUBLIC_URL` or `GOPHERDROP_URL` is set), `expires_at`, `one_time` and `password_protected`. The password is never echoed back.

### **Resources**

| URI | Content |
|-----|---------|
| `gopherdrop://limits` | JSON with `max_file_size`, `default_expiry`, `create_rate`, `stats_enabled` and `mcp_version` |
| `gopherdrop://stats` | The aggregate `/stats` payload, available only when `STATS_ENABLED` is on |

There is deliberately no resource for individual sends: reading a one-time send destroys it, and a resource read must not have side effects.

### **Security notes**

- **Reading burns.** `get_send` on a one-time send destroys it. Nobody, including the intended recipient, can read it again. The tool is annotated as destructive so clients can ask for confirmation.
- **Secrets enter the model context.** Whatever `get_send` returns is visible to the model and to anything that logs the conversation. Only read a send when the user asked for it, and never put passwords into URLs or chat messages.
- **No local-file upload tool.** `create_file_send` takes base64 content only. A tool that read arbitrary local paths would let a prompt-injected agent publish files such as SSH keys to a link.
- **Same limits as the REST API.** MCP creates draw from the same rate limiter (1 request per second, burst 6) as `POST /send*`, and the `MAX_FILE_SIZE` cap and expiry rules apply unchanged.
- **Nothing sensitive is logged.** The server never logs send hashes, passwords, plaintext, file names, file content, `Authorization` headers or `MCP_AUTH_TOKEN`. The access log shows `/send/:id` instead of the real path and drops query strings. The stdio binary logs only startup information and error classes to stderr.

---

## ⬆️ **Upgrading to 1.3.0**

1. Back up the database and `STORAGE_PATH` before upgrading. This is the only way back.
2. Look up the `SECRET_KEY` your current instance actually runs with (unset counts as empty).
3. If it is at least 32 characters and is not one of the published examples (`supersecretkeysupersecretkey32`, `change-me-to-a-long-random-string`, `supersecret`), keep it and skip to step 5.
4. Otherwise set a new `SECRET_KEY` from `openssl rand -hex 32` and:
   - if the old key was non-empty, set `LEGACY_SECRET_KEY` to the old value exactly (no trimming, no quotes added), or
   - if the old key was empty or unset, set `LEGACY_EMPTY_SECRET_KEY=true`.

   Without this, sends created before 1.3.0 without a password decrypt to garbage and one-time sends among them are consumed.
5. With the bundled compose files, `SECRET_KEY` (and the legacy variable, if any) must now come from your environment or `.env`; compose refuses to start without `SECRET_KEY`.
6. Stop every pre-1.3.0 instance before starting 1.3.0 (stop-then-start, no rolling update). Old instances cannot verify hashed passwords or read new sends.
7. Do not downgrade after the first 1.3.0 start: legacy passwords are hashed in place and new sends use a format older versions cannot read. To roll back, restore the backup from step 1.
8. Keep `LEGACY_SECRET_KEY` or `LEGACY_EMPTY_SECRET_KEY` until no legacy sends remain: `SELECT count(*) FROM sends WHERE crypto_format IS NULL OR crypto_format IN (0, 1);` returns 0.
9. If you run your own reverse proxy instead of the bundled nginx, stop it logging query strings, referrers and `/api/send/<id>`, `/view/<id>` paths (older clients still send `?password=`).

---

## 🔐 **Encryption**

- Passwords are never stored in plain text: they are hashed with **argon2id** and compared in constant time.
- The encryption key is derived with **argon2id + HKDF-SHA256** (from the password, or from `SECRET_KEY` when the send has no password) with a random per-send salt. The old zero-padded key is gone.
- Content is encrypted with **AES-256-GCM** (authenticated), bound to its send so a blob cannot be moved to another record.
- **Existing sends keep working.** Sends created before 1.3.0 use the legacy AES-CFB format. Each send stores its crypto format in a new `crypto_format` column and existing rows count as legacy, so the server still decrypts them while every new send uses the new format. On startup the server also replaces legacy plaintext passwords in the database with argon2id hashes. Legacy ciphertexts stay in the old format until they are read or expire, because a password-protected send cannot be re-encrypted without its password.

---

## 🤝 **Contributing**

1. Fork the repository.
2. Create a new branch: `git checkout -b my-feature-branch`
3. Make your changes and add tests.
4. Submit a pull request.

---

## 📝 **License**

GopherDrop is licensed under the [MIT License](LICENSE).

---

## 💬 **Community and Support**

- **Issues**: [GitHub Issues](https://github.com/kek-Sec/gopherdrop/issues)
- **Discussions**: [GitHub Discussions](https://github.com/kek-Sec/gopherdrop/discussions)
