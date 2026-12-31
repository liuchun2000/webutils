# webutils

[中文](README.md) | **English**

A local network utility suite: a single binary serving a local Web UI. All protocol connections are initiated by the local service, so your traffic and credentials stay on your machine.

## Features

- No login: start the binary and open `http://localhost:8421/` in your browser. Page requests via `127.0.0.1` redirect to `localhost` so browser-local data such as SSH connection history is not split across origins.
- Six pluggable protocol drivers: HTTP/HTTPS, TCP, UDP, WebSocket (`ws`/`wss`), SSH, and MQTT 3.1 / 3.1.1 / 5.0.
- Optional proxies (`socks5h`, `socks5`, `http` CONNECT, `https` CONNECT) for HTTP, WS, SSH, TCP and MQTT. UDP is direct-only.
- HTTP console auto-fills from pasted `curl`, `fetch` / Node.js `fetch`, and PowerShell commands; shows final URL, headers (multi-value headers such as `Set-Cookie` are kept separate), body, a truncation notice above 4 MB, and a body read-error warning when a response is cut short. Binary or non-UTF-8 responses (GBK pages, images, compressed data) are returned as Base64 with `binary: true`, previewed as Hex by default with a lossy text toggle, and can be exported as a file with the original bytes (filename from `Content-Disposition`, falling back to the URL basename). Text bodies can be toggled between pretty-printed JSON and raw text, and searched within the response (optional case sensitivity, match count, previous/next navigation with highlighting, up to 500 listed matches). The panel supports request timeout, follow-redirects, skip-TLS-verification, cancel-in-flight, streaming view, and repeated request headers. With streaming view enabled, status and headers appear as soon as they arrive and the body is shown incrementally as a UTF-8 preview (capped at 128 KB; the final complete response remains authoritative); while streaming you can also save the bytes received so far to a file (up to the 4 MB server limit, independent of the preview cap). The Body editor switches between Raw and Multipart: in Multipart mode add text or file fields (files are submitted as Base64 with an optional content type, defaulting to `application/octet-stream`), and the driver generates and overrides `Content-Type: multipart/form-data; boundary=...`. The top bar manages saved request collections (method, URL, headers, body, multipart fields, and request options) and named environments; when an environment is selected, `{{name}}` placeholders in the URL, headers, body, and multipart text fields are substituted before sending (undefined variables block the request with a message; with no environment selected placeholders are sent literally). It keeps the last 50 responses of the HTTP session; pick any entry from the history selector and use Compare to diff status, duration, size, final URL, headers, and body lines against a baseline response (binary bodies are compared by bytes; oversized text prompts to export and compare).
- SSH supports password, PEM/OpenSSH private key (optionally passphrase-protected), and local `ssh-agent`; host keys use TOFU with a server-side trust store and change blocking. A corrupted or unsupported trust store is reported as an error instead of silently falling back to TOFU.
- WebSocket supports text and binary (Base64) frames, configurable heartbeat, handshake headers, skip-TLS-verification, and a frame log. UDP probes accept text or Base64 binary payloads and report binary responses losslessly as Base64. MQTT supports subscriptions, QoS, retained messages, wills, binary payloads (Base64) on all versions, and subscription recovery after automatic reconnect; MQTT 5.0 publish/subscribe also support message properties (content type, response topic, correlation data, message expiry, payload format, and user properties), while 3.1/3.1.1 reject non-empty properties with a clear error.
- Command history, connection history, saved panel parameters, and persistent connection status bars for long-lived sessions.

## Screenshots

| HTTP request / response | SSH terminal | WebSocket console |
| --- | --- | --- |
| ![HTTP console](docs/screenshots/http-request.png) | ![SSH terminal](docs/screenshots/ssh-terminal.png) | ![WebSocket console](docs/screenshots/ws-console.png) |

## Download

Official builds are published on [GitHub Releases](https://github.com/liuchun2000/webutils/releases) with a `checksums.txt` file:

| Platform | Architecture | Archive |
| --- | --- | --- |
| Linux | amd64 / arm64 | `.tar.gz` |
| macOS | amd64 / arm64 | `.tar.gz` |
| Windows | amd64 / arm64 | `.zip` |

Extract and run `webutils` (`webutils.exe` on Windows); no runtime dependencies. Verify downloads with `shasum -a 256 -c checksums.txt`.

### Install scripts

macOS / Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/liuchun2000/webutils/main/install.sh | sh
# or download it and pass a version / install directory (defaults: latest stable, ~/.local/bin)
sh install.sh -v v0.1.0 -d ~/.local/bin
```

Windows (no admin rights required; installs to `%LOCALAPPDATA%\Programs\webutils` and adds it to the user PATH):

```bat
curl -fsSL -o install.bat https://raw.githubusercontent.com/liuchun2000/webutils/main/install.bat
.\install.bat
.\install.bat v0.1.0
```

Both scripts detect platform and architecture, download the matching archive, verify its SHA-256 against `checksums.txt`, and install the binary. PATH handling differs: `install.sh` never edits shell profiles and only prints the `export PATH=...` line to add when the directory is not on PATH; `install.bat` appends the directory to the user PATH, which takes effect in new terminals. The `WEBUTILS_VERSION` and `WEBUTILS_INSTALL_DIR` environment variables override the version and install directory (command-line arguments win). The start command is unchanged: `webutils -open`.

## Quick start

Building from source requires Go 1.27.5+ (see `.go-version` and `go.mod`) and Node 20+.

```bash
make web           # build the frontend into web/dist
make run           # go run ./cmd/webutils -open
make build         # build a single binary with the embedded frontend: bin/webutils
make build VERSION=1.0.0    # inject the version returned by /api/info and WS info
./bin/webutils -open        # default port 8421
./bin/webutils -port 9000 -open
WEBUTILS_PORT=9000 ./bin/webutils
```

| Flag | Default | Description |
| --- | --- | --- |
| `-port` | `8421` | Listen port; `WEBUTILS_PORT` is used when the flag is not set |
| `-host` | `127.0.0.1` | Bind address; `0.0.0.0` exposes the service to your LAN and breaks the local-only privacy model (non-loopback binds log a warning that authentication is disabled) |
| `-open` | `false` | Open the browser after starting |

## Architecture

```
Browser SPA ──ws──> Gateway ──> Session Manager ──> Protocol Drivers
```

A read-only `GET /api/info` endpoint returns `{"name":"webutils","version":"0.1.0","protocolVersion":"1","drivers":[...]}` without opening a WebSocket.

- Wire protocol, method list, event envelope and limits: [RPC protocol](docs/rpc-protocol.md)
- Runnable client example: [RPC examples](docs/rpc-examples.md) and [`examples/ws-rpc.mjs`](examples/ws-rpc.mjs)
- Adding a driver: [Driver authoring guide](docs/driver-authoring.md)
- Security model, intentional boundaries and private vulnerability disclosure: [SECURITY.md](SECURITY.md)
- Code of conduct and issue/PR templates: [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)
- Build, tests and release process: [CONTRIBUTING.md](CONTRIBUTING.md)
- Changelog: [CHANGELOG.md](CHANGELOG.md)

## Testing

```bash
go test ./cmd/... ./internal/... .                     # backend unit tests
go vet ./cmd/... ./internal/... .                      # static checks
gofmt -l .                                             # formatting check (no output)
cd web && npm ci && npm run lint && npm test && npm run build
```

Explicit package lists avoid picking up third-party Go files inside `web/node_modules`. CI runs a 6-platform native matrix (Linux/macOS/Windows × amd64/arm64), frontend checks, a WS RPC end-to-end smoke test (`cmd/e2etest`), and `govulncheck`. Local step-by-step instructions are in [README.md#测试](README.md#测试).

## FAQ

**Why is there no login or token?**
webutils is designed for a single local user on loopback (`127.0.0.1`). Token auth and Origin checks would add friction without a real isolation boundary on a loopback interface. See [SECURITY.md](SECURITY.md) for details.

**Where are credentials and SSH host keys stored?**
Panel parameters, passwords, and histories are convenience storage in browser `localStorage` (plain text); saved HTTP request collections and environment variables (including any saved multipart file Base64) are stored under `webutils.http.collections`; private keys and their passphrases stay in page memory only. SSH host fingerprints are stored server-side in `~/.webutils/ssh_known_hosts.json` (mode `0600`, atomic write) and shared by browser, CLI and RPC clients. Use "清除已保存凭据" in the top bar to clear saved passwords.

**How do I reset SSH host key trust?**
Delete `~/.webutils/ssh_known_hosts.json` while the service is stopped, then restart. A changed fingerprint is blocked by default until explicitly confirmed.

**Why are some SSH commands missing from command history?**
Command history is captured from the terminal screen on Enter, and only lines that look like a shell prompt are used as a command snapshot: non-empty, no leading whitespace, and (after trimming trailing whitespace) ending in a common prompt character (`$ # % > ❯ » ➜ ]`). Input that is not at such a prompt — top-level lines while `cat > file` or a heredoc reads stdin, or anything inside a full-screen program in the alternate buffer (vim, nano, less) — is not recorded. If your custom prompt ends with another character, add it in the SSH connection parameters under “自定义提示符结尾字符” (matched per character, e.g. `: λ`), or end the prompt with one of the preset characters; otherwise commands under that prompt are skipped.

**Why doesn't UDP support a proxy?**
HTTP CONNECT cannot carry UDP, and SOCKS5 UDP requires a separate UDP ASSOCIATE flow, so UDP probes always connect directly.

## Roadmap

- Ongoing dependency maintenance and release automation improvements.
- Optional debugging efficiency enhancements.

Licensed under [Apache License 2.0](LICENSE).
