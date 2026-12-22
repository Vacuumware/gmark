# 0001 — gmark First Working Version Spec

Technical specification for `specs/0001-first-version/intent.md`. Read `VISION.md`, `AGENTS.md`, and `intent.md` first. Where this spec is silent, follow `AGENTS.md`.

## 1. Overview

gmark has two parts:

- **Overlay** (`overlay/gmark.js`): one plain JavaScript file with its CSS inside it. The reviewed development site loads it with one `<script src="...">` tag.
- **Server** (`gmark`): one Go program. It serves the overlay, stores marks as JSON files, checks the token and origins, runs the optional notify command, and offers MCP tools over stdio (`gmark mcp`).

```text
 phone / desktop browser                 gmark server (Tailscale only)
 ┌───────────────────────────┐           ┌──────────────────────────────┐
 │ reviewed dev site         │  GET      │ /gmark.js                    │
 │  <script src=gmark.js>    │ ────────► │                              │
 │  overlay (shadow root)    │  POST/GET │ /marks      token + origin   │
 │                           │ ────────► │ marks/M-7.json               │
 └───────────────────────────┘           │ notify command (on new mark) │
                                         │ gmark mcp (stdio) ◄── agent  │
                                         └──────────────────────────────┘
```

Constraints:
- Go standard library only. Overlay: plain JavaScript, no build step, no dependencies.
- Target server OS: Linux. Target browsers: current Chrome on Android, and current Chrome, Firefox, and Safari on desktop.
- The overlay uses only widely supported browser APIs: pointer events, shadow DOM, `fetch`, `localStorage`, `history.replaceState`.

## 2. Repository Layout

```text
go.mod                 module github.com/vacuumware/gmark
cmd/gmark/main.go      CLI entry: serve, mcp, token rotate, help
internal/config/       config file and data dir paths
internal/marks/        mark store: IDs, read, list, write, delete, locking
internal/httpapi/      HTTP endpoints, token and origin checks, CORS
internal/notify/       notify command runner
internal/mcp/          MCP stdio server
overlay/gmark.js       the overlay, embedded into the binary with embed
```

The overlay is embedded so the single binary is all that needs installing. It is still one plain file in the repo, served unchanged.

## 3. Files and Data Schemas

### 3.1 Data directory

Default: `$XDG_DATA_HOME/gmark`, else `~/.local/share/gmark/`. `--data <dir>` overrides it.

```text
<data>/
├── config.json        owner-edited configuration
├── token              current secret token, one line, file mode 0600
├── marks.lock         flock file serializing mark writes and deletes
└── marks/
    ├── M-1.json
    └── M-2.json
```

### 3.2 `config.json`

```json
{
  "listen": "100.64.0.1:7391",
  "origins": ["http://localhost:3000", "http://mydev.tailnet.ts.net:3000"],
  "notify": {
    "command": ["/home/me/bin/gmark-notify"],
    "timeout": "10s"
  }
}
```

- `listen`: required. Address and port to listen on. The owner sets the Tailscale IP so the server is not reachable from other networks. gmark does not enforce this.
- `origins`: required, at least one. Exact origins of reviewed sites, each `scheme://host[:port]`, no path, no trailing slash. Enable links are printed for these origins (§5.1).
- `notify`: optional. `command` is an argument list; the first item is the program. `timeout` is a Go duration, default `10s`.
- Unknown fields are an error. Missing or invalid config stops `gmark serve` with a plain error message.
- Config is read once at start. Changing it requires a restart, except the token (§5.4).

### 3.3 Mark file: `marks/M-<n>.json`

One file per mark, pretty-printed JSON, file name equal to the ID plus `.json`.

Element mark:
```json
{
  "schema_version": 1,
  "id": "M-7",
  "number": 7,
  "kind": "element",
  "created_at": "2026-12-22T10:15:30Z",
  "url": "http://localhost:3000/pricing?plan=pro",
  "title": "Pricing",
  "element": {
    "selector": "main > section:nth-of-type(2) > button.primary",
    "tag": "button",
    "text": "Choose Pro",
    "html": "<button class=\"primary\">Choose Pro</button>",
    "html_truncated": false,
    "rect": { "x": 24, "y": 612, "width": 160, "height": 44 }
  },
  "viewport": { "width": 412, "height": 915, "device_pixel_ratio": 2.625, "scroll_x": 0, "scroll_y": 480 },
  "screen": { "width": 412, "height": 915 },
  "user_agent": "Mozilla/5.0 (Linux; Android 15; ...) Chrome/...",
  "client_hints": { "platform": "Android", "mobile": true }
}
```

Box mark: same, but with `kind: "box"` and a `box` object instead of `element`:
```json
"box": {
  "rect": { "x": 20, "y": 600, "width": 370, "height": 180 },
  "elements": [
    { "selector": "...", "tag": "h2", "text": "Pro", "rect": { "x": 24, "y": 612, "width": 80, "height": 30 } },
    { "selector": "...", "tag": "button", "text": "Choose Pro", "rect": { "x": 24, "y": 660, "width": 160, "height": 44 } }
  ],
  "elements_truncated": false
}
```

Field rules:
- `id`: `M-` plus `number`. Numbers start at 1 and are never reused, even after deletion.
- `kind`: `element` or `box`.
- `created_at`: set by the server, UTC, RFC 3339.
- `url`: the page URL without the gmark fragment (§5.2).
- All rectangles are in CSS pixels relative to the document (page) origin, so they stay valid after scrolling. `scroll_x`/`scroll_y` record where the page was scrolled.
- `text`: the element's visible text, whitespace collapsed, at most 200 characters.
- `html`: the element's `outerHTML`, at most 2000 characters; `html_truncated` says whether it was cut.
- `box.elements`: elements inside the box (§7.6), at most 20, in document order; `elements_truncated` says whether more were found.
- `client_hints`: from `navigator.userAgentData` when the browser offers it; otherwise omitted.
- The token is never stored in a mark.

### 3.4 Selector

The overlay builds a CSS selector that finds the element again when possible:
1. If the element has an `id` that is unique in the document and a valid CSS identifier, use `#id`.
2. Otherwise walk up from the element to `body` (or to the nearest ancestor with a unique ID). Each step is the tag name, plus `:nth-of-type(n)` when it has siblings with the same tag. Join steps with ` > `.
3. If the result does not match exactly the element, keep it anyway; the HTML snippet and rectangle still describe the place.

Selectors are hints for agents, not guaranteed stable identifiers.

## 4. Command Line

```text
gmark serve [--data <dir>]          run the server; prints enable links
gmark mcp [--data <dir>]            run the MCP server on stdio
gmark token rotate [--data <dir>]   replace the token with a new one
gmark help
```

- `serve` creates the data directory and `marks/` if missing. If `token` is missing, it creates one (§5.1).
- Exit code 0 on success, 1 on error, 2 on usage error. Errors go to stderr in plain English.

## 5. Token and Enable Link

### 5.1 Token

- 32 random bytes from `crypto/rand`, encoded as unpadded base64url (43 characters).
- Stored in `<data>/token` with mode 0600.
- On start, `gmark serve` prints one enable link per configured origin:
  `<origin>/#gmark=<token>`
  The owner opens the link for the site they want to mark, or copies only the fragment `#gmark=<token>` onto any page of that site.
- The token is in the URL **fragment**. Browsers never send fragments to any server, so the token does not reach the reviewed site's server or its logs.

### 5.2 Enabling in the overlay

When the overlay loads:
1. If `location.hash` is `#gmark=<value>`, save `<value>` in `localStorage` under key `gmark.token`, then remove the fragment with `history.replaceState`, keeping any other part of the URL. If the page had another fragment, only a gmark fragment is removed; other fragments are left alone. (A URL cannot hold two fragments, so this only matters for the stored URL.)
2. If a token is stored, the overlay turns on and loads saved marks (§6.3). Otherwise it does nothing and adds nothing to the page.
3. If the server later rejects the token (§6.4, status 401), the overlay deletes the stored token, removes its own elements, and shows nothing more.

`localStorage` is per site origin, so enabling one site does not enable another.

### 5.3 Sending the token

Every request to `/marks` sends the header `X-Gmark-Token: <token>`. The token is never put in a URL or query string.

### 5.4 Rotation

- `gmark token rotate` writes a new token to a temporary file and renames it over `token` (atomic). It prints the new enable links.
- The running server reads the token file on every request that needs the token, so rotation takes effect immediately without a restart.
- After rotation the old token gets 401, and browsers that stored it turn the overlay off (§5.2).

### 5.5 Token check

- Compare with `crypto/subtle.ConstantTimeCompare`.
- Never log the token, and never write it to mark files.

## 6. HTTP Endpoints

| Method | Path | Token | Purpose |
|---|---|---|---|
| GET | `/gmark.js` | no | The overlay script. |
| POST | `/marks` | yes | Save a new mark. |
| GET | `/marks?url=<page url>` | yes | List saved marks for one page URL. |
| OPTIONS | `/marks` | no | CORS preflight. |

No other endpoints. Unknown paths return 404.

### 6.1 `GET /gmark.js`

- `Content-Type: text/javascript; charset=utf-8`, `Cache-Control: no-store`.
- No token: a `<script>` tag cannot send headers. The script contains no secrets.

### 6.2 `POST /marks`

- Body: JSON with the fields the overlay knows: `kind`, `url`, `title`, `element` or `box`, `viewport`, `screen`, `user_agent`, optional `client_hints`. Maximum body size 64 KiB.
- The server rejects unknown fields, a missing or invalid `kind`, `element` on a box mark, `box` on an element mark, and missing `url`.
- The server sets `schema_version`, `id`, `number`, and `created_at`.
- Success: `201` with the saved mark as JSON.
- Errors: `400` invalid body, `401` missing or wrong token, `403` origin not allowed, `413` body too large. Error body: `{"error": "<message>"}`.

### 6.3 `GET /marks?url=<page url>`

- Returns `200` with a JSON array of the saved marks whose `url` equals the given URL exactly, ordered by number. Empty array if none.
- Same token and origin checks as POST.

### 6.4 Order of checks for `/marks`

1. `Origin` header missing or not in `origins`: `403`, no CORS headers.
2. Preflight (`OPTIONS`): `204` with CORS headers.
3. Token missing or wrong: `401` with CORS headers, so the overlay can read the status and turn itself off.
4. Handle the request.

CORS headers on allowed origins:
- `Access-Control-Allow-Origin: <the request origin>`
- `Vary: Origin`
- `Access-Control-Allow-Methods: GET, POST`
- `Access-Control-Allow-Headers: X-Gmark-Token, Content-Type`

`Access-Control-Allow-Origin: *` is never used.

If the reviewed site is served over HTTPS, the browser blocks loading `http://` scripts and requests (mixed content). In that case the owner puts gmark behind Tailscale Serve HTTPS. gmark itself does not terminate TLS.

## 7. Overlay Behaviour

### 7.1 Isolation

- The overlay adds one host element to `<body>` and attaches an open shadow root. All overlay UI (corner button, marks, drag rectangle) lives inside it, with its own CSS, so page styles do not affect it and it does not style the page.
- The host element is `position: fixed; inset: 0; pointer-events: none;` with a very high `z-index`, so it covers the viewport without blocking anything.
- The overlay does not change the page's own elements, and does not listen to events except as described below.

### 7.2 States

```text
 off ──(enable link opened, token stored)──► idle
 idle ──(tap corner button)──► armed
 armed ──(tap corner button, or Escape)──► idle      cancel, no mark
 armed ──(tap/click element, or drag box)──► saving ──► idle
 any ──(server returns 401)──► off
```

- **off**: nothing is drawn.
- **idle**: the small corner button is shown in the bottom-right corner, and saved marks are drawn. The page works normally.
- **armed**: the next tap/click or drag creates a mark. The corner button stays visible and looks active (for example filled), so tapping it again cancels. There is no separate cancel control. `Escape` also cancels.
- While the pointer is down during a selection or drag, the corner button is hidden.

The owner asked that controls hide while selecting or drawing. Keeping the button visible while armed, and hiding it only while the pointer is down, gives a visible way to cancel on a phone without adding a second control. This is an open judgment call (§11).

### 7.3 Input handling

- Pointer events (`pointerdown`, `pointermove`, `pointerup`, `pointercancel`) cover touch, mouse, and pen.
- In **armed** state, the overlay listens on `window` in the capture phase, so the page does not receive the selection tap or drag. It calls `preventDefault` and `stopPropagation` on those events, and on the `click` that follows, so links and buttons on the page are not activated.
- To stop touch scrolling and mouse text selection while armed, the overlay sets `touch-action: none` and `user-select: none` on `document.documentElement` while armed and restores the previous inline values when leaving armed. This is the only page style the overlay touches, and only while armed.
- The corner button handles its own pointer events (`pointer-events: auto` on the button only).
- Multi-touch: only the first pointer is tracked; other pointers are ignored until it ends.
- `pointercancel` (for example the browser takes over the gesture) cancels the gesture and stays armed.

### 7.4 Tap or drag

- On `pointerdown` in armed state, record the start point.
- If the pointer moves less than 10 CSS pixels from the start before `pointerup`, it is a **tap/click**: select the element at the start point.
- If it moves 10 CSS pixels or more, it is a **drag**: the box is the rectangle between the start point and the release point. While dragging, draw the rectangle outline.
- A drag that ends with a box smaller than 10 by 10 CSS pixels is treated as a tap at the start point.

### 7.5 Element under a point

- Use `document.elementsFromPoint(x, y)` and take the first element that is not the overlay host.
- If the element is inside a shadow root of the page, or inside an iframe, no mark is made; the overlay shows a short "not supported here" message near the point for 2 seconds and stays armed. (Out of scope in `intent.md`.)

### 7.6 Elements inside a box

- Consider visible elements in the document, excluding `html`, `body`, and the overlay host.
- An element is inside if its border rectangle intersects the drawn box.
- Drop an element if one of its descendants is also inside, so the list holds the innermost elements rather than their containers.
- Keep document order, at most 20.

### 7.7 Saving and feedback

- The overlay sends `POST /marks`. While waiting, it stays armed but ignores new gestures.
- On success, it draws the new numbered mark, returns to idle, and shows the corner button.
- On network error or other failure, it shows a short message near the corner button ("mark not saved") and returns to idle. Nothing is retried automatically.

### 7.8 Numbered marks

- Each saved mark for the current page URL is drawn on the spot:
  - Element mark: an outline around the element's current position, found again with its selector, plus a small number badge at the outline's top-left corner. If the selector no longer finds the element, use the stored rectangle.
  - Box mark: an outline of the stored rectangle, plus a number badge at its top-left corner.
- The number shown is `number`.
- Marks use `pointer-events: none`, so they never block taps, clicks, scrolling, or drawing.
- Marks are repositioned on scroll, resize, and layout changes (`ResizeObserver` on `document.documentElement`), using `requestAnimationFrame` to avoid repeated work.
- On load, and after saving, the overlay shows marks for the current URL from `GET /marks?url=...`. Marks deleted through MCP disappear on the next page load.
- Client-side route changes without a page load are not tracked in this version; marks for the new URL appear after reload.

## 8. Storage, IDs, and Concurrency

- All writes and deletes of marks take an exclusive `flock` on `marks.lock`. Reads do not need the lock because files are replaced atomically.
- **Next number**: largest existing number in `marks/` (including none = 0) plus 1, computed under the lock. To avoid reusing numbers of deleted marks, the store also keeps the highest number ever used in `marks/.next`? No: instead, the next number is `max(highest number in marks/, number stored in marks/.highest) + 1`, and `.highest` is updated on every create. `.highest` holds a single integer.
- **Write**: write to `marks/.M-<n>.json.tmp`, `fsync`, then rename to `marks/M-<n>.json`. Temporary files left by a crash are ignored by readers and removed at the next `gmark serve` start; this cleanup is logged.
- **Delete**: remove the file. Deleting a missing mark returns "not found".
- The HTTP server and `gmark mcp` are separate processes that share the same files, so the file lock is what serializes them.
- One data path: HTTP handlers and MCP tools call the same `internal/marks` functions.

## 9. Notify Hook

- After a new mark file is fully written, if `notify.command` is configured, the server runs it.
- The command runs directly with `os/exec`, never through a shell. The mark ID is appended as the last argument, and also set in the environment as `GMARK_MARK_ID`. `GMARK_MARK_FILE` holds the absolute path of the mark file.
- It runs in the background so the browser does not wait. It is killed after `timeout`, including its child processes (own process group).
- Failures are logged to stderr. A failed notify never removes or changes the mark, and is not retried.
- Only new marks trigger notify. Deletes do not.

## 10. MCP Tools

- Transport: stdio, newline-delimited JSON-RPC 2.0, as defined by the MCP specification. The agent starts `gmark mcp` as a local process, so no token is needed; access is limited by the operating system user.
- Implements `initialize`, `notifications/initialized`, `ping`, `tools/list`, and `tools/call`.
- Tools:
  - `list_marks`: optional `url` filter. Returns all marks, or those for that URL, ordered by number.
  - `get_mark`: `id`. Returns the full mark, or an error if not found.
  - `delete_mark`: `id`. Deletes the mark file and confirms, or returns an error if not found.
- Tool results are the mark JSON as text content.

## 11. Open Judgment Calls

1. **Cancel while armed**: keep the corner button visible while armed so tapping it again cancels (proposed), or hide it for the whole armed state and use another cancel gesture.

## 12. Test Plan

### 12.1 Go tests (`go test ./...`)

- Config: valid config loads; unknown fields, missing `listen`, empty or malformed `origins` fail.
- Token: created on first start with mode 0600; constant-time check accepts the right token and rejects wrong, missing, and old tokens after rotation; rotation is atomic.
- Origin checks: listed origin allowed; unlisted or missing origin gets 403 without CORS headers; preflight returns the right CORS headers.
- `POST /marks`: valid element and box marks are saved with server-set fields; unknown fields, wrong kind, oversized body rejected; token never appears in the saved file.
- `GET /marks`: filters by exact URL, ordered by number; 401 without token.
- Store: IDs increase and are never reused after delete; concurrent creates from several goroutines and a second process get distinct numbers; leftover temp files are ignored.
- Notify: runs once per new mark with the ID argument and environment variables; not run through a shell; timeout kills it; failure does not affect the mark.
- MCP: initialize, list tools, `list_marks`, `get_mark`, `delete_mark`, not-found errors.
- `GET /gmark.js` returns the embedded overlay.

### 12.2 Overlay browser tests

Use Playwright (MIT) as a development-only test tool, run with Node. It is not a dependency of gmark itself and is not shipped. It drives Chromium with touch emulation and desktop mouse.

- Enable link: opening `<origin>/#gmark=<token>` stores the token and removes the fragment; without a token nothing is drawn.
- Tap/click selects an element; drag draws a box; both on touch emulation and mouse.
- The corner button is hidden while the pointer is down; tapping it while armed cancels.
- Numbered marks are drawn and do not block clicks or taps on the page beneath them.
- Requests carry `X-Gmark-Token` and never put the token in a URL.
- A 401 turns the overlay off and clears the stored token.
- Deleted marks disappear after reload.

### 12.3 Manual check

- On HC's Android phone over Tailscale: enable, tap, drag, cancel, and confirm marks appear and do not block the page.

### 12.4 Standard checks

- `go vet ./...` and `gofmt -l .` (empty).
