# 0001 — gmark First Working Version Plan

Build plan for `specs/0001-first-version/spec.md`. Read `VISION.md`, `AGENTS.md`, `intent.md`, and `spec.md` first. Section numbers (§) refer to `spec.md`.

## Approach

- **Small steps.** Six milestones, each a reviewable change with its own tests, ending green on `go test ./...`, `go vet ./...`, and `gofmt -l .`.
- **Tests alongside every feature** (`AGENTS.md`).
- **No network beyond localhost in tests.** Use `t.TempDir()` data directories and `httptest`.
- **One gm ticket per milestone**, one at a time.

## Milestone 1 — Skeleton, config, token, CLI

- **Goal**: the `gmark` binary builds and handles config and the token.
- **Packages**: `cmd/gmark`, `internal/config`, `go.mod`.
- **Spec**: §2, §3.1, §3.2, §4, §5.1, §5.4, §5.5.
- **Work**: strict `config.json` loading; data directory paths; token creation with `os.Link`, rotation, validation of stored tokens; commands `serve` (start-up only, no listener yet), `link`, `token rotate`, `help`; exit codes.
- **Tests**: valid and invalid config; missing config names the path; token mode 0600; concurrent first creation agrees; rotation changes the token; `serve` never prints the token; `link` prints one link per origin; `token rotate` is atomic and prints the new links.
- **Exit**: commands work on a temp data directory; suite green.

## Milestone 2 — Mark store

- **Goal**: create, read, list, and delete marks as JSON files, safely.
- **Package**: `internal/marks`.
- **Spec**: §3.3, §6.2 validation rules, §8.
- **Work**: mark types and validation (required fields, limits in code points, rectangles); ID allocation with `.highest`; per-operation `flock`; atomic writes with fsync; delete rules; malformed-file reporting.
- **Tests**: §12.1 store and validation cases, including concurrency across goroutines and a second process, crash between `.highest` and the mark file, delete when `.highest` is missing, delete of a missing mark, malformed `.highest`, non-ASCII text at the limit.

## Milestone 3 — HTTP server

- **Goal**: serve the overlay and accept marks over HTTP with token and origin checks.
- **Packages**: `internal/httpapi`, embedded `overlay/gmark.js` (a stub file for now).
- **Spec**: §5.3, §5.5, §6.
- **Work**: `serve` starts listening and hands requests to the HTTP handler. Reject bodies that contain the current token, next to the per-request token read. The overlay is embedded by a small Go file in `overlay/` (Go `embed` cannot reach outside its own directory), which exposes the bytes to `internal/httpapi`. `GET /gmark.js`, `POST /marks`, `GET /marks?url=`, preflight, check order, CORS headers, 404 and 405, token read per request.
- **Tests**: §12.1 origin, token, POST, GET, and script cases; rotation takes effect without restart; missing or malformed token file gives 401.

## Milestone 4 — Notify hook

- **Goal**: run the configured command when a new mark is saved.
- **Package**: `internal/notify`.
- **Spec**: §9.
- **Work**: call notify from the HTTP handler after a new mark is saved (only new HTTP-created marks trigger it). Run without a shell, ID as last argument and environment variables, background, timeout killing the process group, failure logging.
- **Tests**: §12.1 notify cases.

## Milestone 5 — Overlay

- **Goal**: the full overlay on touch and mouse.
- **File**: `overlay/gmark.js`.
- **Spec**: §3.3, §3.4, §5.2, §5.3, §7.
- **Work**: enable fragment on load and `hashchange`; server base URL from `document.currentScript.src`; shadow-root host under `<html>`; corner button and states; capture layer; tap versus drag; selectors; box contents; saving with timeout and feedback; numbered marks and repositioning; 401 handling.
- **Tests**: §12.2 browser tests with Playwright in Chromium, touch emulation (CDP touch drags) and mouse. Playwright and Chromium must be installed on the test machine first; they are not installed on the droplet today. Installing them changes the machine, so it needs HC's approval first. The browser-test harness lives in a test-only directory (`tests/browser/`, with its own `package.json`), separate from the shipped overlay, and `node_modules` is ignored by Git and kept out of the Go checks. In M5, the "deleted marks disappear after reload" test deletes the mark by removing its file; the MCP path is tested in M6.
- **Exit**: browser tests green; marks saved as specified files.

## Milestone 6 — MCP and end-to-end

- **Goal**: agents can list, get, and delete marks; the whole loop works.
- **Package**: `internal/mcp`, `gmark mcp`.
- **Spec**: §10, §12.
- **Work**: stdio JSON-RPC, `initialize`, `notifications/initialized`, `ping`, `tools/list`, `tools/call`, the three tools through `internal/marks`.
- **Tests**: §12.1 MCP cases; an end-to-end run: enable, mark, notify fires, MCP lists and deletes, reload hides the deleted mark.
- **Manual**: §12.3 on HC's Android phone over Tailscale.
- **Docs**: a short README with setup, config, enable link, and MCP client setup.

## Definition of Done (every milestone)

- Spec behaviour covered by tests; suite green; fresh output reported.
- No new dependencies; comments explain only current state and non-obvious why.

## Open Judgment Call

- §11: cancel while armed. The spec proposes keeping the corner button visible while armed and hiding it only while the pointer is down. Milestone 5 follows the spec unless HC decides otherwise.
