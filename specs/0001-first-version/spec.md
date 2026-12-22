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
cmd/gmark/main.go      CLI entry: serve, link, mcp, token rotate, help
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
    ├── .highest       highest mark number ever used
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
- `require_token`: optional, `true` or `false`; default `true`. Any other value (such as `"false"` or `null`) is an error. See §5.6.
- Unknown fields are an error. Missing or invalid config stops `gmark serve` with a plain error message.
- Config is read once at start. Changing it requires a restart. The token lives in its own file and is re-read on every request (§5.4).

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
- `url`: the page URL without its fragment: `location.origin + location.pathname + location.search`. Fragments never identify a page for marks, so a mark saved on `/pricing#faq` is shown on `/pricing`. The overlay uses the same rule when saving and when listing.
- All rectangles are in CSS pixels relative to the document (page) origin, so they stay valid after scrolling. `scroll_x`/`scroll_y` record where the page was scrolled.
- `text`: the element's visible text, whitespace collapsed, at most 200 Unicode code points.
- `html`: the element's `outerHTML`, at most 2000 Unicode code points; `html_truncated` says whether it was cut.
- `box.elements`: elements inside the box (§7.6), at most 20, in document order; `elements_truncated` says whether more were found.
- `client_hints`: from `navigator.userAgentData` when the browser offers it; otherwise omitted.
- The token is never stored in a mark.

### 3.4 Selector

The overlay builds a CSS selector that finds the element again when possible:
1. If the element has an `id` that is unique in the document and a valid CSS identifier, use `#id`.
2. Otherwise walk up from the element to `body` (or to the nearest ancestor with a unique ID). Each step is the tag name, plus `:nth-of-type(n)` when it has siblings with the same tag. Join steps with ` > `.
3. If the element is `body` or `html` itself, the selector is its tag name.
4. If the result does not match exactly the element, keep it anyway; the HTML snippet and rectangle still describe the place.

Selectors are hints for agents, not guaranteed stable identifiers.

## 4. Command Line

```text
gmark serve [--data <dir>]          run the server
gmark link [--data <dir>]           print the enable links
gmark mcp [--data <dir>]            run the MCP server on stdio
gmark token rotate [--data <dir>]   replace the token with a new one
gmark help
```

- `serve` needs a valid `config.json`; if it is missing, it stops with an error that names the path to create. It creates `marks/` if missing. If `token` is missing, it creates one (§5.1). `serve` never prints the token or enable links; it prints the listen address and tells the owner to run `gmark link`. This keeps the token out of service logs (AGENTS.md: never log the token).
- `link` and `token rotate` need a valid `config.json`. `link` creates the token if it is missing.
- Exit code 0 on success, 1 on error, 2 on usage error. Errors go to stderr in plain English.

## 5. Token and Enable Link

### 5.1 Token

- 32 random bytes from `crypto/rand`, encoded as unpadded base64url (43 characters).
- Stored in `<data>/token` with mode 0600.
- **First creation**: `serve` and `link` create a missing token the same way. The new token is written completely to a temporary file (mode 0600, as `os.CreateTemp` creates it), then fsynced, then published with `os.Link` to `token`, which fails if `token` already exists. The temporary file is removed afterwards, whether the link succeeded or not. If `token` already exists, the existing token is read. So two processes starting at once end up with the same token, and no reader sees a partial token. After publishing or rotating, the data directory is fsynced.
- **Rotation** writes a new token to a temporary file, fsyncs it, and renames it over `token`.
- `gmark link` prints one enable link per configured origin:
  `<origin>/#gmark=<token>`
  The owner opens the link for the site they want to mark, or copies only the fragment `#gmark=<token>` onto any page of that site.
- The token is in the URL **fragment**. Browsers never send fragments to any server, so the token does not reach the reviewed site's server or its logs.

### 5.2 Enabling in the overlay

When the overlay loads, and again whenever a `hashchange` event fires (opening the enable link in a tab that already shows the same page changes only the fragment and does not reload the script):
1. If `location.hash` starts with `#gmark=`, save the value after `=` in `localStorage` under key `gmark.token`, then remove the fragment with `history.replaceState`, keeping the path and query.
2. If a token is stored, the overlay turns on and loads saved marks (§6.3). Otherwise it does nothing and adds nothing to the page.
3. The overlay finds the gmark server from the address it was loaded from: it reads `document.currentScript.src` while the script first runs, and uses that URL's origin as the server base URL. The script is served unchanged.
4. The overlay adds its host element once the document is parsed: immediately if `document.readyState` is not `loading`, otherwise on `DOMContentLoaded`. This also works when the script is `async` or injected after parsing.
5. If the server later rejects the token (§6.4, status 401), the overlay checks which token it sent:
   - If that token is no longer the one this overlay is using, the 401 is stale and is ignored.
   - If it is still in use, and `localStorage` holds a different token (another tab enabled a newer one), the overlay switches to the stored token and reloads the saved marks.
   - If it is still in use, and storage holds the same token or none, the overlay deletes the stored token, removes its own elements, and turns off.

`localStorage` is per site origin, so enabling one site does not enable another.

### 5.3 Sending the token

Every request to `/marks` sends the header `X-Gmark-Token: <token>`. The token is never put in a URL or query string.

### 5.4 Rotation

- `gmark token rotate` replaces the token as described in §5.1 (Rotation). It prints the new enable links, the same as `gmark link`.
- The running server reads the token file on every request that needs the token, so rotation takes effect immediately without a restart.
- After rotation the old token gets 401, and overlays handle it as in §5.2 step 5.

### 5.5 Token check

- Compare with `crypto/subtle.ConstantTimeCompare`.
- If the token file is missing, unreadable, empty, or not a 43-character base64url value during a request, the request is rejected with `401` (fail closed), and the error is logged without any token value.
- Never log the token, and never write it to mark files.

### 5.6 Without the token (`"require_token": false`)

The token is required by default. Only when the owner explicitly sets `"require_token": false` in `config.json`:
- The token check (§5.5, §6.4 step 3) is skipped. A token sent by the overlay is ignored, and no request gets `401`.
- The overlay turns on by itself on the listed origins, without the enable link (§5.2 step 2), and sends no token. An enable link is still taken out of the address bar.
- The origin allowlist still applies to every `/marks` request (§6.4 step 1).
- The token file is still created and kept. `POST /marks` still rejects a body that contains the token; if the token file exists but is unreadable or invalid, `POST /marks` returns `500` and saves nothing.
- `serve` says that listed origins need no token.

See the README section "Using gmark without the token".

## 6. HTTP Endpoints

| Method | Path | Token | Purpose |
|---|---|---|---|
| GET | `/gmark.js` | no | The overlay script. |
| POST | `/marks` | yes* | Save a new mark. |
| GET | `/marks?url=<page url>` | yes* | List saved marks for one page URL. |
| OPTIONS | `/marks` | no | CORS preflight. |

\* Not with `"require_token": false` (§5.6). The origin check applies in both modes.

No other endpoints. Unknown paths return 404. Other methods on `/marks` return 405 after the origin and token checks.

### 6.1 `GET /gmark.js`

- `Content-Type: text/javascript; charset=utf-8`, `Cache-Control: no-store`.
- No token: a `<script>` tag cannot send headers. The script contains no secrets.

### 6.2 `POST /marks`

- Body: JSON with the fields the overlay knows: `kind`, `url`, `title`, `element` or `box`, `viewport`, `screen`, `user_agent`, optional `client_hints`. Maximum body size 64 KiB.
- Unknown fields anywhere in the body are rejected.
- Required for every mark: `kind` (`element` or `box`), `url` (an absolute `http` or `https` URL without a fragment), `viewport` (`width`, `height`, `device_pixel_ratio`, `scroll_x`, `scroll_y`), `screen` (`width`, `height`), and `user_agent`. `title` is optional.
- Element mark: `element` is required, with `selector`, `tag`, `text`, `html`, `html_truncated`, and `rect`. `box` must be absent.
- Box mark: `box` is required, with `rect`, `elements` (may be empty; each item needs `selector`, `tag`, `text`, `rect`), and `elements_truncated`. `element` must be absent.
- Rectangles need numeric `x`, `y`, `width`, and `height`, with `width` and `height` zero or more. Sizes (viewport, screen) must be greater than zero.
- Length limits from §3.3 (`text` 200, `html` 2000, `box.elements` 20) are enforced; longer values are rejected. Character limits count Unicode code points on both sides: the overlay truncates by code points (for example with `Array.from`), and the server counts with `utf8.RuneCountInString`.
- If any string in the decoded body contains the current token, the request is rejected, so the token can never be stored in a mark.
- The server sets `schema_version`, `id`, `number`, and `created_at`. A body that includes any of these is rejected as an unknown field.
- Success: `201` with the saved mark as JSON.
- Errors: `400` invalid body, `401` missing or wrong token, `403` origin not allowed, `413` body too large. Error body: `{"error": "<message>"}`.

### 6.3 `GET /marks?url=<page url>`

- Returns `200` with a JSON array of the saved marks whose `url` equals the given URL exactly, ordered by number. Empty array if none.
- Same token and origin checks as POST.

### 6.4 Order of checks for `/marks`

1. `Origin` header missing or not in `origins`: `403`, no CORS headers.
2. Preflight (`OPTIONS`): `204` with CORS headers.
3. Token missing or wrong: `401` with CORS headers, so the overlay can read the status and turn itself off. Skipped with `"require_token": false` (§5.6).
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

- The overlay adds one host element as the last child of `<html>` (not `<body>`) and attaches an open shadow root. Mounting under `<html>` leaves `<body>`'s children unchanged, so page rules such as `body > main:last-child` keep matching. The host sets all its own styles inline with `!important` (fixed position, no margin, padding, or border), so page CSS cannot restyle it. All overlay UI (capture layer, corner button, marks, drag rectangle) lives inside it, with its own CSS, so page styles do not affect it and it does not style the page.
- The host element is `position: fixed; inset: 0; pointer-events: none;` with a very high `z-index`, so it covers the viewport without blocking anything.
- Known limits: a page rule that requires `body` to be the last child of `<html>` (such as `body:last-child`) stops matching while the overlay is on. Content in the browser's top layer (a modal `<dialog>`, a popover, fullscreen) is drawn above any `z-index`, and a modal dialog makes the rest of the page inert, so the overlay cannot be used while such UI is open. Page elements with `pointer-events: none` cannot be selected by tap; they can still be inside a drawn box.
- Text from the server or the page (numbers, messages) is written with `textContent`, never `innerHTML`.
- The overlay never changes the page's own elements, styles, or event handling.

### 7.2 States

```text
 off ──(enable link opened, token stored)──► idle
 idle ──(tap corner button)──► armed
 armed ──(tap corner button, or Escape)──► idle      cancel, no mark
 armed ──(tap/click element, or drag box)──► saving ──(saved, or failed)──► idle
 any ──(server returns 401)──► off
```

With `"require_token": false`, the overlay starts in idle on the listed origins, and the server never returns 401 (§5.6).

- **off**: nothing is drawn.
- **idle**: the small corner button is shown in the bottom-right corner, and saved marks are drawn. The page works normally.
- **armed**: the next tap/click or drag creates a mark. The corner button stays visible and looks active (for example filled), so tapping it again cancels. There is no separate cancel control. `Escape` also cancels: while armed, the overlay listens for `keydown` on `window` in the capture phase, and on `Escape` it cancels and calls `stopPropagation`, so the page does not react to that key.
- While the pointer is down during a selection or drag, the corner button is hidden.

The owner asked that controls hide while selecting or drawing. Keeping the button visible while armed, and hiding it only while the pointer is down, gives a visible way to cancel on a phone without adding a second control. This is an open judgment call (§11).

### 7.3 Input handling

- Pointer events (`pointerdown`, `pointermove`, `pointerup`, `pointercancel`) cover touch, mouse, and pen.
- **Capture layer**: while armed or saving, the shadow root shows one transparent layer covering the viewport, with `pointer-events: auto`, `touch-action: none`, and `user-select: none`. Because the layer is the touch target, the browser does not scroll the page or any nested scroll container, and page elements are never the target of the pointer, mouse, touch, or click events. The layer calls `stopPropagation` on its pointer, mouse, touch, and click events, so page listeners on `document` or `body` in the bubble phase do not see them either. Page listeners registered on `window` or `document` in the capture phase still see these events; that is a known limit, acceptable for a development-only tool. In idle state the layer is not shown, so the page works normally. No page style is changed.
- The layer listens to pointer events on itself and calls `setPointerCapture` on `pointerdown`, so the drag continues even if the pointer leaves the viewport.
- To find what is under a point, the overlay uses `document.elementsFromPoint(x, y)`. Elements inside the overlay's shadow root are reported as the overlay host, which is skipped.
- The corner button sits above the capture layer and handles its own pointer events (`pointer-events: auto`).
- Multi-touch: only the first pointer is tracked; other pointers are ignored until it ends.
- `pointercancel` (for example the browser takes over the gesture) cancels the gesture and stays armed.

### 7.4 Tap or drag

- On `pointerdown` on the capture layer in armed state, record the start point.
- If the pointer moves less than 10 CSS pixels from the start before `pointerup`, it is a **tap/click**: select the element at the start point.
- If it moves 10 CSS pixels or more, it is a **drag**: the box is the rectangle between the start point and the release point. While dragging, draw the rectangle outline.
- A drag that ends with a box whose width and height are both less than 10 CSS pixels is treated as a tap at the start point. A thin but long box stays a box.

### 7.5 Element under a point

- Use `document.elementsFromPoint(x, y)` (§7.3) and take the first element that is not the overlay host.
- If that element is an `iframe` or `frame`, no mark is made; the overlay shows a short "not supported here" message near the point for 2 seconds and stays armed. Marks inside iframes are out of scope in `intent.md`.
- An element that hosts a shadow root of the page is marked as itself. The page's internal shadow elements are not separately selectable.

### 7.6 Elements inside a box

- Consider visible elements in the document (visible means the element has a client rectangle with non-zero width and height, and its computed `visibility` is not `hidden`), excluding `html`, `body`, and the overlay host.
- An element is inside if its border rectangle intersects the drawn box.
- Drop an element if one of its descendants is also inside, so the list holds the innermost elements rather than their containers.
- Keep document order, at most 20.

### 7.7 Saving and feedback

- The overlay sends `POST /marks` with a 10 second timeout (`AbortController`) and enters **saving**: the capture layer stays, so the page does not react, and new gestures and the corner button are ignored until the request ends.
- On success, it draws the new numbered mark, returns to idle, and shows the corner button.
- A 401 is handled by the rules in §5.2 step 5 first: if the overlay turns off, no message is shown and marks are not reloaded; if it switches to a newer stored token, it returns to idle and reloads the saved marks with that token; if the 401 is stale, the mark was still rejected, so it shows "mark not saved", returns to idle, and reloads marks. Other rejections with a 4xx status show "mark not saved" near the corner button. On a 5xx status, timeout, or network error, the server may still have saved the mark, so it shows "save not confirmed; reload to check". In both cases it returns to idle, reloads the saved marks for the page, and retries nothing automatically.

### 7.8 Numbered marks

- Each saved mark for the current page URL is drawn on the spot:
  - Element mark: an outline around the element's current position, found again with its selector, plus a small number badge at the outline's top-left corner. If the selector no longer finds the element, use the stored rectangle.
  - Box mark: an outline of the stored rectangle, plus a number badge at its top-left corner.
- The number shown is `number`.
- Marks use `pointer-events: none`, so they never block taps, clicks, scrolling, or drawing.
- Both kinds of marks are positioned in document coordinates and drawn inside the fixed host, so both are redrawn on scroll and resize.
- Element marks also follow their element: about four times per second while the overlay is on, it reads each marked element's current position and moves the outline if it changed. This catches layout changes that move an element without scrolling or resizing, such as an expanding section. The check only reads positions and changes nothing on the page.
- On load, and after saving, the overlay shows marks for the current URL from `GET /marks?url=...`. Marks deleted through MCP disappear on the next page load.
- Client-side route changes without a page load are not tracked in this version; marks for the new URL appear after reload.

## 8. Storage, IDs, and Concurrency

- All writes and deletes of marks take an exclusive `flock` on `marks.lock`. Each operation opens the lock file itself, so concurrent goroutines in one process are serialized too. Reads do not need the lock because files are replaced atomically.
- **Next number**: under the lock, `max(highest number among files in marks/, number stored in marks/.highest) + 1`. `marks/.highest` holds a single integer. If it is missing, only the files count. If it exists but is not a single positive integer, creating a mark fails with an error; nothing is guessed.
- **Create order**: first write the new number to `.highest` (temporary file, `fsync`, rename), then write the mark file (`marks/.M-<n>.json.tmp`, `fsync`, rename to `marks/M-<n>.json`). If the process crashes between the two, that number is skipped. A gap is fine; reuse is not.
- Temporary files left by a crash are ignored by readers and never deleted automatically. The next write to the same temporary path replaces it, under the lock.
- **Delete**: under the lock, first check that `marks/M-<n>.json` exists; if not, return "not found" and change nothing. Then make sure `.highest` is at least the number of the mark being deleted (write it if needed, as in create order), then remove the file. This keeps the high-water mark even if `.highest` was missing. If `.highest` exists but is malformed, delete fails with an error, like create. After removal, the `marks/` directory is fsynced before deletion is confirmed.
- Every rename is followed by an `fsync` of the directory that holds the file, so the order also survives power loss.
- Readers only treat files whose names match `M-<n>.json`, where `<n>` is a positive decimal integer without leading zeros, as marks; `.highest` and temporary files are ignored. The next-number scan uses the number in the file name, not the contents.
- A file that disappears between listing the directory and reading it (a concurrent delete) is skipped. Only a file that exists but cannot be parsed is reported.
- If an `M-<n>.json` file cannot be parsed (for example after a hand edit), list and get report an error naming that file instead of silently skipping it, so the owner can see and fix it.
- The HTTP server and `gmark mcp` are separate processes that share the same files, so the file lock is what serializes them.
- One data path: HTTP handlers and MCP tools call the same `internal/marks` functions.

## 9. Notify Hook

- After a new mark file is fully written, if `notify.command` is configured, the server runs it.
- The command runs directly with `os/exec`, never through a shell. The mark ID is appended as the last argument, and also set in the environment as `GMARK_MARK_ID`. `GMARK_MARK_FILE` holds the absolute path of the mark file.
- It runs in the background so the browser does not wait. It is killed after `timeout`, including its child processes (own process group).
- Failures are logged to stderr. A failed notify never removes or changes the mark, and is not retried.
- Only new marks trigger notify. Deletes do not.

## 10. MCP Tools

- Transport: stdio, newline-delimited JSON-RPC 2.0, as defined by the MCP specification. `initialize` returns protocol version `2025-06-18`, or the client's requested version if the server supports it. The agent starts `gmark mcp` as a local process, so no token is needed; access is limited by the operating system user.
- Implements `initialize`, `notifications/initialized`, `ping`, `tools/list`, and `tools/call`.
- Tools:
  - `list_marks`: optional `url` filter. Returns all marks, or those for that URL, ordered by number.
  - `get_mark`: `id`. Returns the full mark, or an error if not found.
  - `delete_mark`: `id`. Deletes the mark file and confirms, or reports not found.
- Each tool's `inputSchema` is a JSON Schema object: `list_marks` takes optional string `url`; `get_mark` and `delete_mark` require string `id` matching `^M-[1-9][0-9]*$`.
- Tool results are the mark JSON as text content. A missing mark, or an invalid `id`, is a tool result with `isError: true` and a plain message, not a JSON-RPC error. Unknown methods return JSON-RPC error `-32601`.

## 11. Open Judgment Calls

1. **Cancel while armed**: keep the corner button visible while armed so tapping it again cancels (proposed), or hide it for the whole armed state and use another cancel gesture.

## 12. Test Plan

### 12.1 Go tests (`go test ./...`)

- Config: valid config loads; unknown fields, missing `listen`, empty or malformed `origins` fail.
- Token: created on first start with mode 0600; constant-time check accepts the right token and rejects wrong, missing, and old tokens after rotation; rotation is atomic.
- Origin checks: listed origin allowed; unlisted or missing origin gets 403 without CORS headers; preflight returns the right CORS headers.
- `POST /marks`: valid element and box marks are saved with server-set fields; unknown fields, wrong kind, missing `element` or `box`, missing nested fields, invalid rectangles, over-long text, and oversized body are rejected; a body containing the token in any string is rejected.
- `GET /marks`: filters by exact URL, ordered by number; 401 without token.
- Text limits count Unicode code points: a mark with non-ASCII text at the limit is accepted.
- `serve` never prints the token; `link` prints the enable links.
- Store: IDs increase and are never reused after delete; concurrent creates from several goroutines and a second process get distinct numbers; leftover temp files are ignored and not deleted; a crash simulated between writing `.highest` and the mark file leaves a gap, and after deleting the previous mark the next number is not reused; a malformed `.highest` makes create fail; deleting the highest mark when `.highest` is missing does not allow its number to be reused.
- Notify: runs once per new mark with the ID argument and environment variables; not run through a shell; timeout kills it; failure does not affect the mark.
- MCP: initialize, list tools, `list_marks`, `get_mark`, `delete_mark`, not-found errors.
- `GET /gmark.js` returns the embedded overlay.
- `"require_token": false`: config accepts only `true` or `false`; `/marks` works without a token; unlisted or missing origins still get 403; a body containing the token is still rejected; an unreadable or invalid token file rejects `POST /marks`; the served script turns on without the enable link.

### 12.2 Overlay browser tests

Use Playwright (Apache-2.0) as a development-only test tool, run with Node. It is not a dependency of gmark itself and is not shipped. It drives Chromium with touch emulation and desktop mouse. Touch drags are sent with the Chrome DevTools Protocol command `Input.dispatchTouchEvent`, because Playwright's touchscreen helper only taps. Playwright and its browser are test tools only and are installed separately.

- Enable link: opening `<origin>/#gmark=<token>` stores the token and removes the fragment; without a token nothing is drawn. Adding the fragment to an already open tab enables it too (`hashchange`). A script loaded `async` still mounts.
- Tap/click selects an element; drag draws a box; both on touch emulation and mouse.
- A touch drag that starts inside a nested scroll container draws a box and does not scroll.
- While armed, taps do not reach the page; after cancel, the page works normally again.
- Tapping an iframe while armed shows "not supported here" and saves nothing.
- The corner button is hidden while the pointer is down; tapping it while armed cancels.
- Numbered marks are drawn and do not block clicks or taps on the page beneath them.
- Requests carry `X-Gmark-Token` and never put the token in a URL.
- A 401 turns the overlay off and clears the stored token; a late 401 for an old token does not clear a newer stored token (two tabs, rotation).
- Deleted marks disappear after reload.
- With `"require_token": false`: the overlay turns on without the enable link and sends no token; an old stored token is ignored and kept; an enable link is still taken out of the address bar.

### 12.3 Manual check

- On HC's Android phone over Tailscale: enable, tap, drag, cancel, and confirm marks appear and do not block the page.

### 12.4 Standard checks

- `go test ./...`, `go vet ./...`, and `gofmt -l .` (empty).
