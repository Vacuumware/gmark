# 0002 — Voice Notes, Draft Controls, and Agent Previews Spec

Technical specification for `specs/0002-voice-notes-and-previews/intent.md`. Read `VISION.md`, `AGENTS.md`, `intent.md`, and `specs/0001-first-version/spec.md` first. "0001 §n" refers to that spec. Anything this spec does not change stays as 0001 describes it.

## 1. Overview

```text
 phone / desktop browser                  gmark serve (Tailscale only)
 ┌────────────────────────────┐           ┌───────────────────────────────────┐
 │ overlay                    │  /marks   │ marks/M-7.json         (as 0001)  │
 │  draft → record → check ───┼─────────► │ marks/M-7/voice-1.webm            │
 │  badge → menu              │  poll 2 s │ marks/M-7/preview-1.json          │
 │  applies previews ◄────────┼───────────│ notify (new mark, new voice note) │
 └────────────────────────────┘           │ /mcp  (HTTP, token always) ◄─ agent│
                                          └───────────────────────────────────┘
                                            gmark mcp (stdio) ◄── agent
```

Constraints are unchanged: Go standard library only. The overlay stays plain JavaScript with no build step and no dependencies. New browser APIs used: `MediaRecorder`, `navigator.mediaDevices.getUserMedia`, `FormData`, `Blob`, and the Web Audio API (`AudioContext`, `decodeAudioData`, `AudioBufferSourceNode`) for playback, which needs no `media-src` in a page's Content-Security-Policy.

## 2. Files

### 2.1 Data directory

```text
<data>/marks/
├── .highest
├── M-7.json            the mark, unchanged from 0001 (schema_version 1)
└── M-7/                the mark's folder; exists once it has a voice note or preview
    ├── voice-1.webm
    ├── voice-2.webm
    ├── preview-1.json
    └── preview-2.json
```

- Mark files keep exactly the 0001 format. They do not list voice notes or previews. Those are read from the mark's folder each time, so the folder is the only record of them.
- `voice-<k>.<ext>` and `preview-<k>.json` are numbered from 1 within each mark, separately for voice notes and previews. Each new item gets the highest existing number of its kind plus 1. Single items are never deleted, so numbers are never reused.
- File names in a mark folder that do not match these two patterns are ignored. This includes temporary files.
- A folder `M-<n>/` without `M-<n>.json` is an **orphan folder**. Readers ignore it. Only a crash during a create or a delete (§3.1, §3.3), or a hand edit, leaves one. Its number is never given to a new mark (§3.1), so a new mark can never pick up an old mark's voice notes or previews. gmark never removes it automatically, and the owner can delete it by hand.
- Uploads are first written to temporary files `marks/.upload-*`. The store makes them with `NewUpload()`, which creates `marks/` (mode 0700) if it is missing and then calls `os.CreateTemp`, so the first upload into a new data directory works. When the last byte is written, the upload file is fsynced and closed; if the fsync or close fails, the request fails and nothing is saved. Only a synced upload is handed to `Create` or `AddVoice`, so a directory fsync later in the write never publishes audio whose contents are not yet on disk. A request that fails removes its own temporary files. Files left behind by a crash are ignored and never deleted automatically; the owner can delete them by hand.

### 2.2 Voice note files

- The bytes are stored exactly as the browser sent them. gmark does not inspect, convert, or transcribe audio.
- The extension comes from the request's media type, with any parameters (such as `;codecs=opus`) ignored:

  | Media type | Extension |
  |---|---|
  | `audio/webm` | `.webm` |
  | `audio/ogg` | `.ogg` |
  | `audio/mp4` | `.m4a` |

  These are the types current Chrome, Firefox, and Safari record. Any other media type is rejected with `415`.
- When serving a voice note, the media type comes from the extension using the same table.
- Size: at least 1 byte, at most 50 MiB (52,428,800 bytes) per voice note.
- Voice notes are not checked for the token. They are audio, not text.

### 2.3 Preview files: `preview-<k>.json`

```json
{
  "schema_version": 1,
  "number": 2,
  "order": 5,
  "created_at": "2026-12-23T10:00:00Z",
  "summary": "Make the Choose Pro button green",
  "css": "main > section:nth-of-type(2) > button.primary { background: #2a9d4b !important; }",
  "script": "document.title = 'Pro';",
  "guid": "3f2b8c1e-5d4a-4b7e-9c2f-1a6d8e0b4c57"
}
```

- `summary`: required. One line of plain text, 1 to 200 Unicode code points, with no line breaks. It is shown in the mark's menu.
- `css`: a stylesheet. It may be empty.
- `script`: JavaScript that runs once per page load (§6.8). It may be empty.
- At least one of `css` and `script` must be non-empty. Together they may be at most 64 KiB (65,536 bytes, UTF-8).
- The server sets `schema_version`, `number`, `order`, and `created_at` (UTC, RFC 3339).
- `guid`: set by the server only when `script` is non-empty. A random version 4 UUID in lower case, from `crypto/rand`. The script is served at `/preview/<guid>.js` (§4.7), an address that names neither the mark nor the preview number. A preview without a script has no `guid` field.
- Script previews stored before guids existed have no `guid`. `Get` and `List` give each one a new guid the first time they read it and store it in its preview file (§3.4), so `GET /marks`, `list_marks`, and `get_mark` all do it through the same store code. Only the `guid` field is added; the other fields are kept.
- `number` counts proposals within one mark and names the preview, as in "M-7/2".
- `order` is the proposal's place among **all** proposals in the store, across every mark. The next proposal gets 1 plus the highest `order` in any existing preview file, chosen under the lock (§3.2). Previews are always applied by `order` (§6.8), so the result is the same live and after a reload, even when proposals on different marks change the same thing. If the mark holding the highest `order` is deleted, that value may be given again; it is still higher than every remaining proposal, so the order stays correct.
- A proposal that contains the current token in any field is rejected, as in 0001 §6.2. If the token file is missing, there is nothing to check. If the token file exists but cannot be read or is invalid, the proposal is rejected.
- Written atomically inside the mark's folder: a temporary file `M-<n>/.preview.tmp`, fsync, rename to `preview-<k>.json`, then fsync of `M-<n>/`. The 0001 `writeFile` helper works only in `marks/`, so it takes the target folder as a parameter.

### 2.4 Attachments in responses

Wherever a mark is returned (from `GET /marks`, the new endpoints, `list_marks`, and `get_mark`), two lists are added to it. They are built from the mark's folder and are never written into the mark file:

```json
"voice_notes": [
  { "number": 1, "file": "voice-1.webm", "type": "audio/webm", "bytes": 48211, "created_at": "2026-12-23T09:58:12Z" }
],
"previews": [
  { "schema_version": 1, "number": 1, "order": 3, "created_at": "...", "summary": "...", "css": "...", "script": "" },
  { "schema_version": 1, "number": 2, "order": 4, "created_at": "...", "summary": "...", "css": "", "script": "...", "guid": "..." }
]
```

- Each script preview carries its `guid`, so the overlay can load the script (§6.8). It is never put into the notify command's arguments, environment, or message (§7).

- Both are ordered by number. Within one mark, `number` and `order` rise together. Both are empty arrays when the mark has no folder.
- Each voice note has `created_at` (UTC, RFC 3339, whole seconds, like previews): the voice file's modification time, read when the mark is listed. The file is renamed into place when the note is saved, so that is when it was saved. There is no sidecar file, and voice files are stored as before.
- If a preview file has no `created_at`, or one that is not RFC 3339, the response gives that file's modification time instead, in the same form. The file is not changed. When a guid is later stored in such a file (§3.4), only the guid is added, and the file keeps its modification time, so later reads give the same `created_at`.
- These times are read by the same store code for `GET /marks`, the voice and create replies, `list_marks`, and `get_mark`. Reading them never writes a file.
- In MCP results only, each voice note also has `path`, the absolute path of the file, so a local agent can open it. HTTP responses to browsers never include filesystem paths.
- If a preview file cannot be parsed, reading that mark fails with an error that names the file, as 0001 §8 does for mark files.

## 3. Store (`internal/marks`)

All new reads and writes go through `internal/marks`, which the HTTP handlers and MCP tools share (one data path). Writes take the same `marks.lock` flock as 0001 §8.

### 3.1 Create with voice notes

`Create` takes the mark and, optionally, a list of voice notes that have already been uploaded to temporary files and synced (§2.1). Under the lock, for every new mark, with or without voice notes:
1. Choose the next number: 1 plus the highest of `.highest`, any `M-<n>.json` file name, and any `M-<n>/` folder name. Counting folders means an orphan folder's number is never reused. Write `.highest`, as in 0001 §8.
2. Check that `M-<n>/` does not exist. If it does (only possible through a hand edit during the request), fail and save nothing, so old files are never mixed into a new mark.
3. If there are voice notes, create `M-<n>/` with `os.Mkdir`, rename each temporary file to `voice-<k>.<ext>` in the order received, and fsync the folder.
4. Write `M-<n>.json` last, as in 0001: a temporary file, fsync, rename to `M-<n>.json`, then fsync of `marks/`. The rename **publishes** the mark.

A reader sees the mark only once `M-<n>.json` exists, and by then its voice notes are already in place. Step 3 needs no separate fsync of `marks/` for the new folder: the fsync of `marks/` in step 4 makes the folder's entry and the mark file's entry durable together, and if it fails the whole create is unconfirmed (below).

Failures:
- **Before the mark is published** (any failure in steps 1 to 3, or in step 4 before the rename succeeds): `Create` undoes its own work. It removes each voice file it moved in step 3, by name, then removes `M-<n>/` with `os.Remove` (never a recursive remove), then removes the request's remaining temporary files. It returns an error and nothing is saved; the number is skipped. If this cleanup itself fails, the error also names the folder that was left. That folder is an orphan folder (§2.1): readers ignore it, and its number is never reused.
- **After the mark is published** (the rename succeeded, but the fsync of `marks/` failed): the mark exists and readers can see it, but it may not survive a power loss. `Create` leaves it in place, because removing it could fail the same way, and returns the mark together with an error wrapping `ErrUnconfirmed`, whose message names the mark ("mark M-7 was saved but not confirmed on disk").
- A crash before the rename skips the number and may leave an orphan folder (§2.1).

`AddVoice` and `Propose` follow the same rule: a failure before their rename changes nothing (their own temporary files are removed, and a folder they created is removed with `os.Remove`), and a failure of any fsync after it (the folder, or `marks/`, §3.2) returns an error wrapping `ErrUnconfirmed` that names the new item, which stays in place. For `Delete`, see §3.3.

### 3.2 Add a voice note or a proposal

`AddVoice(id, tempFile, ext)` and `Propose(id, preview)`. Under the lock:
1. If `M-<n>.json` does not exist, return "not found" and change nothing.
2. Create `M-<n>/` with `os.Mkdir` if it is missing.
3. Add the item with the next number of its kind (§2.1), then fsync the folder. A proposal also gets the next `order` (§2.3). A voice note is the synced upload file (§2.1), renamed into the folder; a proposal is written as in §2.3.
4. Fsync `marks/`, every time. Without it, a power loss could drop a new folder's entry, and with it the item, even though the call reported success. Doing it every time, not only when step 2 created the folder, also covers a folder whose entry was never confirmed: an earlier call may have created it and then failed to fsync `marks/`, and a later call that finds the folder must not report success until that entry is durable.

The call succeeds only when every fsync it needs has succeeded. If the fsync in step 3 or step 4 fails, the item stays in place and the call returns `ErrUnconfirmed` (§3.1).

### 3.3 Delete

`Delete` (0001 §8) now also removes the mark's folder. Under the lock:
1. Check the mark exists and raise `.highest` if needed, as in 0001.
2. Remove `M-<n>.json` and fsync `marks/`. The mark is now deleted.
3. Remove `M-<n>/` and everything in it, then fsync `marks/`.

Failures:
- If the remove in step 2 fails, nothing is deleted.
- If the remove in step 2 succeeds but its fsync fails, `Delete` stops there. It does **not** do step 3: the folder stays intact, and `Delete` returns an error wrapping `ErrUnconfirmed` ("mark M-7 was deleted but not confirmed on disk; its folder M-7/ was kept"). If a crash then brings the mark file back, the mark comes back with all its voice notes and previews. If it does not, the folder is an orphan folder (§2.1) and is ignored. The owner can delete it by hand.
- If step 3 fails, the error says the mark was deleted but its folder could not be removed, and names the folder. The folder is then an orphan folder.

Removing the mark file first, and removing the folder only once that is confirmed on disk, means a crash can never bring back a mark that has lost some of its voice notes or previews.

### 3.4 Read

`Get` and `List` return each mark with its `voice_notes` and `previews` (§2.4). `VoiceFile(id, k)` returns the path and media type of one voice note, or "not found". `PreviewScript(guid)` returns the script of the preview of a saved mark with that guid, or "not found" for an unknown or malformed guid, or one whose mark was deleted; orphan folders are ignored.

Missing guids (§2.3): if what `Get` or `List` read under the shared lock holds a script preview without a `guid`, they release it, take the exclusive lock, read again, and give each such preview a guid. Each preview file is rewritten as in §2.3 (`.preview.tmp`, fsync, rename), then its folder is fsynced. A preview whose file cannot be rewritten, for example in a read-only data directory, is returned without a `guid` and tried again on the next read. If the exclusive lock cannot be taken, the result of the first read is returned as it is. Reading never fails because a guid could not be stored; the overlay then reports that preview as failed (§6.8). If the lock file cannot be opened for writing, the shared lock opens it read-only, so a read-only data directory can still be read. If `marks.lock` is missing and cannot be created because its location is not writable, `Get` and `List` read without the lock and create nothing: no writer can take the lock or write marks there.

`Get` and `List` now hold the same lock while reading. Without it, a reader could see a proposal on one mark but miss an earlier proposal on another mark that was written in between, and a live page would then apply them out of order. If the marks directory does not exist, they return nothing without taking the lock. The lock is held only while reading small files; audio is streamed by the HTTP handler after `VoiceFile` returns, outside the lock. This replaces 0001's rule that reads need no lock. It means every open page's 2-second poll waits for any write, and writes wait for polls. With one owner and a few open pages that cost is small, and it is accepted for previews that keep their order.

## 4. HTTP Endpoints

| Method | Path | Token | Purpose |
|---|---|---|---|
| GET | `/gmark.js` | no | The overlay script (as 0001). |
| GET | `/preview/<guid>.js` | no | The script of one preview (§4.7). No origin check. |
| POST | `/marks` | yes* | Save a new mark, optionally with voice notes. |
| GET | `/marks?url=<page url>` | yes* | Marks for one page, with voice notes and previews. |
| DELETE | `/marks/M-<n>` | yes* | Delete a mark, its voice notes, and its previews. |
| POST | `/marks/M-<n>/voice` | yes* | Add a voice note to a saved mark. |
| GET | `/marks/M-<n>/voice/<k>` | yes* | The audio of one voice note. |
| OPTIONS | `/marks`, `/marks/...` | no | CORS preflight. |
| POST | `/mcp` | always | MCP over HTTP (§5). |

\* Not with `"require_token": false` (0001 §5.6). The origin check applies to every `/marks` path in both modes.

- Every `/marks` path follows the order of checks in 0001 §6.4: origin, then preflight, then token, then the request itself. Unknown paths under `/marks/` return 404 after these checks. A wrong method returns 405.
- CORS headers as in 0001 §6.4, but with `Access-Control-Allow-Methods: GET, POST, DELETE`.
- An ID that does not match `M-<n>` (0001 §3.3), or a voice number that is not a positive integer without leading zeros, returns 404.

### 4.1 `POST /marks`

There are two body formats:
- `Content-Type: application/json`: a mark without voice notes, exactly as in 0001 §6.2.
- `Content-Type: multipart/form-data`: a mark with voice notes.
  - The first part must be named `mark`. It holds the same JSON as 0001 §6.2, at most 64 KiB, and gets the same validation and token check. The server checks it before reading any audio.
  - It is followed by 1 to 10 parts named `voice`. Each part's `Content-Type` is the recording's media type (§2.2), and each holds 1 byte to 50 MiB.
  - Any other part name, a missing `mark` part, or more than 10 voice parts is rejected with `400`.
  - The server reads the body as a stream (`Request.MultipartReader`) and writes each voice part straight to a temporary file (§2.1). Audio is never held in memory as a whole.
- Success: `201` with the saved mark, including `voice_notes` (§2.4). Then notify runs once (§7).
- Errors as in 0001 §6.2, plus `413` for a voice note over 50 MiB and `415` for an unsupported media type (§2.2). On any error before the mark is published (§3.1), nothing is saved and the request's temporary files are removed.
- If `Create` returns `ErrUnconfirmed` (§3.1), the reply is `500` with that message. The mark stays, notify does not run, and the overlay's "save not confirmed" handling (§6.4) shows the mark after reloading. The same applies to `POST /marks/M-<n>/voice` (§4.4) and to `DELETE` (§4.3), and `propose_preview` reports it as a tool error naming the preview.
- So a `500` from any of these endpoints does not tell the client whether the change took effect. The overlay never reports it as a definite failure; it reloads the marks and shows what the server now has (§6.4, §6.6).

### 4.2 `GET /marks?url=`

As in 0001 §6.3, with `voice_notes` and `previews` on each mark (§2.4).

### 4.3 `DELETE /marks/M-<n>`

Calls the same `Delete` as `delete_mark`. Returns `204` on success, or `404` if the mark does not exist.

### 4.4 `POST /marks/M-<n>/voice`

- The body is the raw audio. `Content-Type` is its media type (§2.2). Limits and errors are the same as for a voice part in §4.1. It is streamed to a temporary file and synced (§2.1) before `AddVoice` is called.
- The server returns `404` before reading the body if the mark does not exist. It checks again under the lock when adding the note (§3.2).
- Success: `201` with the whole mark, including the updated `voice_notes`. Then notify runs once (§7).

### 4.5 `GET /marks/M-<n>/voice/<k>`

Returns `200` with the audio bytes, the media type from §2.2, `Cache-Control: no-store`, and `X-Content-Type-Options: nosniff`. Returns `404` if the mark or the note does not exist.

### 4.6 Timeouts

The server's 30-second read and write timeouts (`cmd/gmark`) stay for every request except these three:
- `POST /marks` with a multipart body
- `POST /marks/M-<n>/voice`
- `GET /marks/M-<n>/voice/<k>`

For these, the handler uses `http.ResponseController` to set new deadlines 10 minutes from the start of the handler, so a long voice note can upload or download over a slow phone connection:
- The two uploads extend **both** the read and the write deadline. The server's write deadline starts when the request headers are read, so without this the `201` reply after a long upload would fail.
- The download extends the write deadline.

### 4.7 `GET /preview/<guid>.js`

Serves one preview's script, so the overlay can run it with a `<script src>` (§6.8).
- Served like `/gmark.js`: no token and no origin check, in both modes. A `<script src>` cannot send `X-Gmark-Token`, and a classic script request may send no `Origin`. The guid is random and is given out only where previews are listed (§2.4), which needs the token when it is required. The token checks on `/marks`, voice notes, and `/mcp` are unchanged.
- `GET` and `HEAD` only; other methods get `405`.
- `<guid>` must be a lower-case version 4 UUID. A malformed address, an unknown guid, or the guid of a deleted mark returns `404`.
- The script is read from its `preview-<k>.json` through `PreviewScript` (§3.4); there is no separate script file.
- Headers: `Content-Type: text/javascript; charset=utf-8`, `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`.
- Body: the script as the body of a function, as `new Function` would run it. It runs only while the page URL, without its fragment, equals the `data-gmark-url` attribute the overlay put on the loading script element; otherwise the element is marked `data-gmark-skipped`. Once the function has returned without an error, the element is marked `data-gmark-ran`:

  ```js
  if (document.currentScript && document.currentScript.getAttribute("data-gmark-url") === location.origin + location.pathname + location.search) {
  (function () {
  <script>
  })();
  document.currentScript.setAttribute("data-gmark-ran", "");
  } else if (document.currentScript) document.currentScript.setAttribute("data-gmark-skipped", "");
  ```

  The URL check is needed because the browser runs a loaded script before its `load` event, so the overlay cannot stop a script that is still downloading when the page navigates client-side. The script comes from another origin than the page, so an error in it reaches the page only as "Script error.". A load with neither attribute is how the overlay tells that the script failed, including a syntax error.

## 5. Network MCP: `POST /mcp`

`gmark serve` serves the same MCP tools as `gmark mcp` at `/mcp`, using the MCP Streamable HTTP transport. It is always on and there is no setting for it. `gmark mcp` on stdio stays as it is and still needs no token.

Order of checks:
1. If the request has an `Origin` header, return `403` with no CORS headers. MCP clients are not browsers, and this blocks web pages and DNS-rebinding attacks from reaching it.
2. The token in `X-Gmark-Token` is checked as in 0001 §5.5. This happens even when `"require_token": false`. If it is missing or wrong, or the token file is missing or invalid, return `401`. The token is the one in `<data>/token`. `gmark serve` creates that file on first start in both modes, so an owner who runs without the token still has one for `/mcp`. If it is missing or invalid, `gmark token rotate` writes a fresh one.
3. If the method is not `POST`, return `405` with `Allow: POST`. This includes `GET`, because there is no server-to-client stream.
4. If the body is over 1 MiB, return `413`.
5. If an `MCP-Protocol-Version` header is present but its version is not supported, return `400`.
6. Handle the request.

Handling:
- The body is one JSON-RPC message. It is answered by the same `internal/mcp` handler as stdio, so both transports behave the same.
- A request gets `200` with `Content-Type: application/json` and the JSON-RPC response.
- A notification or a response from the client gets `202` with no body.
- A body that is not valid JSON, or not a single JSON-RPC object, gets `400` with the JSON-RPC error.
- The server is stateless: it never sends `Mcp-Session-Id`, and it ignores that header if a client sends it.
- The token is never logged. Errors are logged without it.
- When the token is rotated, MCP clients must be updated with the new token. `gmark serve` prints the `/mcp` address at start, without the token.

## 6. Overlay Behaviour

0001 §7 still applies except where changed here.

### 6.1 States

```text
 off ──(token stored, or require_token false)──► idle
 idle ──(tap plus)──► armed
 armed ──(tap X, or Escape)──► idle
 armed ──(tap or drag ends)──► draft
 draft ──(tap record)──► recording ──(tap stop)──► finishing ──► draft
 draft ──(tap cancel, or Escape)──► idle             draft and recordings dropped
 draft ──(tap check)──► saving ──(201)──► idle       new mark drawn
 saving ──(failed)──► draft                          message, recordings kept
 saving ──(not confirmed)──► draft                   message, marks reloaded (§6.4)
 idle ──(tap a badge)──► menu
 menu ──(tap record)──► menu-recording ──(tap stop)──► menu-uploading ──► menu
 menu-uploading ──(not confirmed)──► menu            message, marks reloaded (§6.6)
 menu ──(tap close, or Escape)──► idle
 menu ──(tap bin, then bin again)──► deleting ──► idle
 deleting ──(not confirmed, mark still listed)──► menu   message, marks reloaded (§6.6)
 deleting ──(not confirmed, mark gone)──► idle            message, mark removed (§6.6)
 any ──(server returns 401 and the token is not replaced)──► off   recording stopped, draft dropped
```

- **armed** is unchanged from 0001. The corner button shows a filled blue X, and tapping it cancels. While the pointer is down, the button is hidden.
- The capture layer (0001 §7.3) is shown in armed, draft, recording, finishing, and saving. In draft and the states after it, new gestures on the layer are ignored, so the page does not react and the draft stays put. The layer keeps `touch-action: none`, so the page cannot be scrolled while a draft is open, including during a long recording. This is a known limit; the owner can cancel, scroll, and mark again.
- Escape cancels a draft, or closes the menu, unless a recording is running or being finished or uploaded. It is caught as in 0001 §7.2.

### 6.2 Draft controls and colours

When the finger or mouse is lifted, the overlay draws the draft and shows three buttons along the bottom edge (the same `safe-area-inset-bottom` handling as the corner button):

| Position | Button | Look |
|---|---|---|
| left | cancel | blue outline, blue X |
| middle | record | red outline, red dot |
| right (the corner button) | check | filled blue, white check |

- The blue (`#2f6fed`) and red (`#e5484d`) are the colours the overlay already uses.
- The primary action is always the filled blue button: the X while armed, the check on a draft.
- The draft is drawn like a saved mark, but with a dashed outline and no number. An element draft follows its element, like saved marks do (0001 §7.8).
- While recording, the record button shows a red square (stop). While finishing, it shows a small spinner. Check and cancel are greyed out and ignore taps in both states.
- There is no timer and no speech bubble.
- If the element under a tap is an iframe, the overlay stays armed and shows "not supported here", as in 0001 §7.5.

### 6.3 Recording

- Tapping record calls `getUserMedia({ audio: true })`, then starts a `MediaRecorder` with the browser's default format. The overlay does not choose a format.
- Tapping stop stops the recorder, joins its data into one `Blob`, and stops the microphone tracks so the browser's microphone indicator goes off.
- The recording's media type is `recorder.mimeType`, or, if that is empty, the type of the first recorded chunk. Some Chromium versions report `video/webm` for an audio-only recording; the overlay sends that as `audio/webm`. If the type is still empty or not in the table in §2.2, the recording is dropped with the message "recording format not supported", so it never reaches the server only to be refused.
- **On a draft, recordings stay in the browser until the check is tapped**, so nothing reaches the server before then. The spinner shows only while the browser finishes the recording, which is usually a moment.
- A draft can hold up to 10 voice notes. After the tenth, the record button is greyed out.
- Messages, shown near the bottom buttons:
  - No secure page (`window.isSecureContext` is false) or no `MediaRecorder`: "recording needs HTTPS or localhost". The record button still shows, so the reason can be seen.
  - Microphone permission refused or unavailable: "microphone not available".
  - A recording over 50 MiB: "voice note too long". The recording is dropped.
  - A recorder error while recording is treated as a stop.
- Recording continues only while the page is open. If the tab is closed, the draft and its recordings are lost and nothing is saved.

**Stopping without keeping.** Some changes end a recording without a tap on stop:
- the menu closes because its mark disappeared from a poll (§6.6, §6.9);
- the server returns `401` and the overlay turns off (§6.1).

In both cases the overlay, before it removes any controls:
1. Stops the `MediaRecorder` if it is running and throws away its data. Nothing is uploaded.
2. Stops every microphone track, so the browser's microphone indicator goes off.
3. If a `getUserMedia` request is still waiting for the owner's permission, marks it abandoned. When it later succeeds, the overlay stops the returned tracks at once and starts no recorder. When it fails, nothing is shown.
4. Stops any voice note that is playing.
5. Ignores the result of any upload or save still in flight. On `401`, the draft and its recordings are dropped.

The same cleanup runs on `pagehide`. The recorder and tracks are kept in one place in the overlay, so this cleanup is one function.

### 6.4 Saving a draft

- Without recordings, the overlay sends `POST /marks` as JSON, as in 0001. With recordings, it sends multipart (§4.1): the mark first, then each recording in order. The timeout is 10 seconds for JSON and 10 minutes for multipart.
- While saving, the check shows a spinner and all buttons ignore taps.
- On `201`, the overlay draws the new mark and returns to idle.
- A `401` is handled as in 0001 §7.7.
- On any other failure, the overlay goes back to the draft and keeps its recordings, so the owner can tap check again or cancel:
  - 4xx: "mark not saved".
  - 5xx, timeout, or network error: the save may have taken effect (§4.1), so this is never reported as a failure. The message is "save not confirmed; check the marks before saving again", and the overlay at once reloads the saved marks with `GET /marks`, so a mark that was saved after all appears on the page next to the draft. The owner can then cancel the draft, or tap check again if no new mark appeared.

### 6.5 Badges

- In idle, each saved mark's number badge takes taps (`pointer-events: auto`). Its tap area is at least 32 × 32 CSS pixels, made with transparent padding around the badge, which keeps its visible size. The rest of the mark still lets taps through.
- Badge events are stopped like other overlay control events (0001 §7.3), so the page never sees them.
- Outside idle, badges ignore taps. While armed or in a draft, the capture layer sits above them, so drawing over a badge works.

### 6.6 The mark's menu

- The menu is a panel across the full width of the viewport (with an 8-pixel margin), inside the overlay's shadow root.
- When the menu opens, the overlay reads the badge's current position on screen. If the badge's centre is in the top half of the viewport, the panel sits at the bottom; otherwise it sits at the top. It does not move while open.
- The panel is a flex column (`display: flex; flex-direction: column`) with `overflow: hidden`, so the panel itself never scrolls. Its header and notice stay in place and only the list body scrolls.
- Contents, top to bottom, all written with `textContent`:
  - A header that does not scroll: the heading "M-7" on the left, and three matching round buttons on the right, in this order: record, bin, close. Each is a 32 × 32 CSS-pixel white circle with a light `#d0d7de` 1-pixel ring (`border-radius: 50%`), its inline SVG icon centred with flexbox, 8 pixels apart, level with the heading. Close sits in the panel's top-right corner. A transparent `::after` widens each button's tap area to 40 × 40 pixels without overlapping its neighbour's.
    - Record: a filled red (`#e5484d`) dot; a red square while recording; a small spinner while uploading. Its name is "gmark: record a voice note", or "gmark: stop recording" while recording.
    - Bin: a `#1f2328` outline bin icon. Its name is "gmark: delete M-7".
    - Close: the quiet `#57606a` × icon, `#1f2328` on hover. Its name is "gmark: close menu".
  - A notice right below the header, outside the list, so it is seen however far the list is scrolled. It is empty and takes no space unless the bin waits for its second tap ("Delete M-7?", see **Bin**), or the menu is busy: "recording…", "uploading…", or "deleting…".
  - One list of the mark's voice notes and previews together, oldest first, so it reads as a back-and-forth: for example "Voice note 1", "1. <summary>", "Voice note 2", "2. <summary>". A voice note row has a play button and "Voice note 1", followed by the note's size in brackets when its `bytes` (§2.4) is a number greater than 0, such as "Voice note 1 (48 KB)"; a preview row has an eye button and "1. <summary>". The size reads "<n> B" under 1024 bytes, whole kilobytes and " KB" under 1024 × 1024 bytes, and otherwise megabytes with one decimal and " MB" (for example "1.2 MB"). A missing, non-numeric, or zero size shows no brackets. There are no bubbles, avatars, or times shown. A mark with neither shows one line, "No voice notes or previews", and the card stays compact with no empty scroll area. The list sits in its own body (`flex: 1 1 auto; min-height: 0; overflow-y: auto`) under the header's divider; only it scrolls.
  - There is no action row at the bottom. The corner button stays a lone `+`; no control is added next to it.
- **List order**: by `created_at` (§2.4), compared in whole seconds. Within the same second a voice note comes before a preview, and between two of the same kind the lower number comes first. If any voice note or preview has no usable `created_at` (for example from an older server), the list falls back to all voice notes, then all previews, each by number. This order is only for the list; previews are still applied by `order` (§6.8).
- **Look**: the panel is a light card that reads as gmark's own developer overlay on top of any site. It is white (`#ffffff`) with a fine border (`1px solid rgba(0, 0, 0, 0.08)`), 16-pixel rounded corners, a soft shadow (`0 12px 32px rgba(0, 0, 0, 0.18)`), and padding of 20 pixels top and bottom and 22 pixels at the sides. The heading, short labels ("Voice note 1", preview numbers), and sizes use the system monospace stack `ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace`; the heading and labels are dark charcoal (`#1f2328`), the heading in medium weight with a little letter-spacing. Summaries, the empty line, and sizes are muted grey (`#57606a`); summaries and messages use the system sans-serif. Line height is 1.5. Light dividers (`#eef0f2`) sit under the header and between rows (at least 44 pixels high), with generous space around each. The panel keeps its maximum height (half the viewport less the margins); when the list is longer, only the list scrolls. Only system fonts are used, so nothing is downloaded and a strict page Content-Security-Policy does not affect it. The separate message bubble keeps its own look. While the menu is open, a message without a point shows just below the header and notice, over the top of the list and inside the card, so it is seen however far the list is scrolled.
- While the menu is open, the corner button is hidden. The page stays usable outside the panel: a tap outside it closes the menu, as Escape does (so not while recording, uploading, or deleting), and the tap still reaches the page. Badges ignore taps outside idle (§6.5), so a tap on another badge only closes the menu.
- **Play**: plays the note with the Web Audio API, so it works on pages with a strict Content-Security-Policy: no media element or `blob:` URL is used, so the page's `media-src` does not apply, and the download only needs `connect-src`.
  - Inside the tap, before the download, the overlay makes the page's one `AudioContext` (`AudioContext` or `webkitAudioContext`) or reuses it, and resumes it if it is suspended. This keeps the tap's user gesture, so a slow download still plays.
  - It fetches `GET /marks/M-7/voice/<k>` with the token header (10-minute timeout), decodes the reply with `decodeAudioData`, and plays it with an `AudioBufferSourceNode` connected to the context's output. Nothing is added to the page.
  - The play button is a 32-pixel circle with a light `#d0d7de` border. Its icon is a filled `#1f2328` inline SVG, about 16 × 16 pixels, centred with flexbox: a right-pointing triangle, placed so its centroid (not its box) is at the centre, or a square for stop. The SVG has `aria-hidden="true"`, so a row's text is only its label and size. The button's `data-state` is `idle`, `loading`, or `playing`:
    - `idle`: the triangle; its name is "gmark: play voice note 1".
    - `loading`, only while the note's download and `decodeAudioData` are in flight: the square in a quieter grey with a dashed border, and the row shows "loading…" after the size. Its name is "gmark: stop voice note 1", and tapping it cancels the load. There is no spinner or animation.
    - `playing`, from the moment `start()` is called: the square; its name is "gmark: stop voice note 1". "loading…" is gone.
    - On stop, cancel, error, or the note's natural end, the button returns to `idle` and "loading…" is gone.
  - Tapping the button while loading or playing stops the note; so do playing another note, closing the menu, recording in the menu, the page being hidden (including switching tabs or minimizing the browser), deleting the mark, and turning gmark off. Only one note plays at a time. A note that ends by itself puts the button back to play. A reply or decoded note that arrives after the note was stopped is not played.
  - A `401` turns gmark off as elsewhere. Any other error reply, a network error or timeout, a decode error, or a missing or failing `AudioContext` shows "voice note cannot be played" for 4 seconds.
- **Eye** (switch one preview off or on, in this tab only): each preview row starts with a round button, the same 32-pixel circle as the play button, holding a centred 18 × 18 outline SVG (`aria-hidden="true"`). Every preview starts on.
  - On: an open eye; its name is "gmark: hide preview 2 of M-7" and `aria-pressed` is `"false"`.
  - Off: the eye with a slash, a dashed border, a light grey fill, and grey `#8c959f` icon and row text; its name is "gmark: show preview 2 of M-7" and `aria-pressed` is `"true"` (the button's job is hiding the preview).
  - A CSS-only preview switches at once, without a reload: its style is taken off, or put back in its place in the proposal `order` (§6.8): just after the closest earlier preview style still on the page, else just before the closest later one, else at the end. Only that style moves; other previews and the page's own style sheets keep their places, so the cascade between them does not change.
  - A preview with a script cannot be undone in place, and running it late would break the order, so tapping its eye, off or back on, reloads the page. The reloaded page applies only the previews that are on; a switched-off script does not run. This reload happens only when the owner taps the eye; gmark still never reloads by itself.
  - The previews switched off are kept in `sessionStorage` under `gmark.previewsOff`, as a JSON object from "M-7:2" (mark ID and preview number) to the mark's page URL. So the choice lasts across reloads of the tab, but not in other tabs, and it is never sent to the server. A later poll or a new proposal never switches a preview back on.
  - If `sessionStorage` is blocked, CSS previews still switch for the current page load. A script preview's eye then changes nothing and shows "script previews can be switched only when this tab can store data", because a reload would forget the choice.
  - Deleting a mark, from its menu or through MCP (seen by a poll), removes its entries.
  - The eye is greyed out and ignores taps while recording, uploading, or deleting.
- **Outlines while open**: while the menu is open, including while recording, uploading, or deleting in it, the red outlines and number badges of every mark on the page are hidden, so the page under them, previews included, can be seen. There is no button for this. However the menu closes (close, Escape, a tap outside it, delete, or its mark disappearing), the outlines and badges come back at once.
- Taps on the eye are stopped like other menu events, so the page never sees them.
- **Record**: works as on a draft (§6.3), but stopping uploads the note straight away with `POST /marks/M-7/voice` (10-minute timeout). The button shows a spinner while uploading. While recording or uploading, the bin, close, and play buttons are greyed out and ignore taps. Results:
  - `201`: the menu updates from the response.
  - `401`: as in 0001 §7.7.
  - `404`: the mark is gone; it is removed from the page (§6.9) and the menu closes.
  - Other 4xx (such as `413` or `415`): "voice note not saved". The note is dropped.
  - 5xx, timeout, or network error: the note may have been saved (§4.1). The menu shows "voice note not confirmed; check the list before recording again", and the overlay at once reloads the marks with `GET /marks` and redraws the menu's voice note list from the reply, so the owner can see whether the note is there before recording it again. If the mark is no longer in the reply, it is handled as removed (§6.9).
- **Bin**: the first tap turns it filled red with a white bin icon, keeping its size, and shows a red "Delete M-7?" button in the notice right below the header. Its accessible name stays "gmark: delete M-7". A second tap, on the bin or on "Delete M-7?", sends `DELETE /marks/M-7`. Any other tap resets it, and the question goes away. Results:
  - `204` or `404`: the mark is removed from the page (§6.9) and the menu closes.
  - `401`: as in 0001 §7.7.
  - Other 4xx: "mark not deleted". The menu stays open.
  - 5xx, timeout, or network error: the delete may have taken effect (§4.1). The overlay shows "delete not confirmed" and at once reloads the marks with `GET /marks`. If the mark is not in the reply, it is removed from the page (§6.9) and the menu closes, with the message still shown. If it is, the menu stays open and is redrawn from the reply, so the owner can tap the bin again.
- These reloads are ordinary poll requests (§6.7): they apply new previews and handle removed marks in the same way. If the reload itself fails, the "not confirmed" message stays and the next poll updates the page.
- If the mark disappears while its menu is open (deleted by the agent), the menu closes. If it was recording, uploading, or waiting for microphone permission, the recording is stopped and thrown away first (§6.3, "Stopping without keeping").

### 6.7 Polling

- While the overlay is on and the page is visible (`document.visibilityState` is `"visible"`), the overlay sends `GET /marks?url=...` every 2 seconds. It waits for the previous request to finish, and for the previews of its reply to be applied (§6.8), before starting a new one.
- Each reply redraws the saved marks, as on load. It never touches a draft. It also updates an open menu, applies new previews (§6.8), and handles deleted marks (§6.9).
- So marks and previews added from another device or by the agent appear without a reload.
- A `401` is handled as in 0001 §5.2 step 5.

### 6.8 Applying previews

Applying previews is the only way the overlay changes the page, and it does so only with what the agent proposed (`intent.md`, "How This Fits the Vision").

- Previews are always applied in ascending `order` (§2.3), across all of the page's marks, never grouped by mark. This is the order in which the agent proposed them.
- On every page load, the first successful `GET /marks` applies every preview of every mark for this page, by `order`.
- After that, each poll applies any preview not yet applied in this page load, by `order`. The overlay remembers which previews it has applied (by mark ID and preview number) until the page is unloaded. A preview is never applied twice in one page load.
- Previews the owner switched off with their eye button (§6.6) are skipped, on load and on every poll, until they are switched on again.
- The menu works while a batch waits for a script, so the owner can switch a later CSS preview on before the batch reaches it. The batch therefore puts each style it adds just before the closest later preview style already on the page, or at the end if there is none. So styles still end up in proposal `order`, and in the usual case, with no later style on the page, this is the end of the list as described below.
- Because the store gives out `order` and reads under one lock (§3.2, §3.4), a poll never returns a proposal without every earlier one. So a page that stays open ends in the same state as a reload. For example: a proposal on M-2 makes a button green, then a later proposal on M-1 makes it red. The open page and a reloaded page both show red.
- `css`: the overlay makes one constructed style sheet (`new CSSStyleSheet()`, `replaceSync(css)`), sets its `gmarkPreview` property to the preview name, such as `"M-7/2"`, and adds it to the end of `document.adoptedStyleSheets`. A page Content-Security-Policy whose `style-src` lacks `'unsafe-inline'` blocks `<style>` elements but not constructed sheets, so CSS previews show on such pages too. The list is always assigned as a new array, never changed in place. Adding in `order` means a later proposal wins over an earlier one with the same CSS specificity. Where constructed sheets are not available, the overlay instead adds one `<style>` element, with the attribute `data-gmark-preview="M-7/2"` and the CSS as its `textContent`, to the end of `document.head` (or of `<html>` if there is no head). Everything below about "styles" means whichever of the two is used.
- `script`: run once by adding a `<script src="<gmark origin>/preview/<guid>.js" data-gmark-url="<the mark's page URL>">` (§4.7) to the end of `document.head` (or of `<html>`), so the browser runs it. The overlay never uses `eval` or `new Function`. A page Content-Security-Policy that blocks `eval` but allows the gmark origin in `script-src`, as it must for `gmark.js` to load, lets script previews run.
  - The overlay waits for the script's `load` or `error` event before applying the next preview, because inserted scripts load asynchronously. The script element is then removed.
  - It failed if the `error` event fires (a load error or a 404), if `load` fires with neither `data-gmark-ran` nor `data-gmark-skipped` on the element (the script threw or did not parse, §4.7), or if the preview has no `guid` (§2.3). Then the overlay logs `gmark: preview M-7/2 failed` and the reason with `console.warn`, shows "preview M-7/2 failed", and goes on with the next preview.
- A load counts as in flight until its previews are applied, so while a batch waits for a script, polls are skipped and other loads are queued (§6.7). No second batch starts, and no preview is applied twice. A preview counts as applied as soon as its script element is added, so a script never runs twice in one page load.
- While the batch waits for a script, the page URL may change (the script navigated), or the marks may change (a mark is deleted from its menu, or another confirmed change), or the overlay may turn off. Then the batch stops after that script, and the marks are loaded again; that load applies the rest.
- If the page URL changed while the script was still downloading, the served file does not run it and marks the element `data-gmark-skipped` (§4.7). The overlay then takes that preview back off, its style included, as if it had never been applied, stops the batch, and loads the marks again. Back on the mark's page, a later load applies it in its turn. This is not a failure and shows no message.
- Previews apply only on the page whose URL matches their mark (0001 §3.3). They apply in any browser where the overlay is on for that page. So an agent that opens the page in its own browser, with the overlay enabled, sees the same previews.
- If the page's own code redraws part of the page, it may overwrite a preview until the next reload. Preview scripts on pages that render late should wait for their elements themselves. `AGENTS-SETUP.md` says so.

### 6.9 Removed marks

When a mark is deleted from the menu, or disappears from a poll:
- Its outline, badge, and any open menu for it go away.
- Its preview styles are removed at once: sheets are taken off `document.adoptedStyleSheets`, and `<style>` elements are removed.
- If any of its applied previews had a script, the overlay shows "reload to remove the preview of M-7". Script changes cannot be undone without a reload, and gmark never reloads the page by itself; it reloads only when the owner taps a script preview's eye (§6.6).
- Its entries in the switched-off previews (§6.6) are removed.

### 6.10 Isolation

0001 §7.1 still applies to the overlay's own elements. The only page changes are the preview styles, the short-lived `<script>` element that loads a preview script, and whatever preview scripts do (§6.8). All come from the agent's proposals.

## 7. Notify

0001 §9 still applies: the command runs directly, the mark ID is the last argument, it runs in the background with the timeout, and failures are logged and never retried.

- It runs once after a new mark is fully saved, including its voice notes (§3.1).
- It runs once after a new voice note is fully saved on an existing mark (§4.4).
- Nothing else runs it: not previews, not deletes, and not marks or voice notes added by hand.

Environment:

| Variable | Value |
|---|---|
| `GMARK_EVENT` | `new_mark` or `voice_note` (new) |
| `GMARK_MARK_ID` | the mark ID, such as `M-7` (as 0001) |
| `GMARK_MARK_FILE` | absolute path of the mark file (as 0001) |

No other variables are added. The page URL, title, marked texts, and voice note paths are not passed.

**The notification.** The notify command only wakes the agent. It says that there is something new to check, names the mark, and tells the agent to check it through MCP. It never includes marked texts, the page URL, or the page title (HC, 23 Dec 2026). The agent reads everything else with `get_mark`. The example scripts (§9) send exactly this JSON:

```json
{"source":"gmark","event":"new_mark","id":"M-8","message":"gmark: new mark M-8. Check it via MCP."}
{"source":"gmark","event":"voice_note","id":"M-8","message":"gmark: new voice note on M-8. Check it via MCP."}
```

gmark itself does not build or send this message. It runs the owner's command, as in 0001.

## 8. MCP Tools

The same tools on stdio (`gmark mcp`) and on `/mcp` (§5).

- `list_marks`, `get_mark`: as in 0001, and each mark now includes `voice_notes` (with `path`) and `previews` (§2.4).
- `delete_mark`: as in 0001, and it also deletes the mark's voice notes and previews (§3.3). Its description says so.
- `propose_preview`: new.
  - Arguments: `id` (required, `^M-[1-9][0-9]*$`), `summary` (required string), `css` (optional string), and `script` (optional string). Unknown arguments are rejected, as with the other tools.
  - Validates the rules in §2.3 and stores the proposal with `Propose` (§3.2). Returns the stored proposal as JSON text.
  - A missing mark, or invalid arguments, gives a tool result with `isError: true` and a plain message.
  - Description: "Show a proposed visual change for a mark as a preview on the page, without changing code. css is added as a stylesheet; script runs once per page load. Previews stay until the mark is deleted. Use a new preview to change or undo an earlier one."
- Proposals can only be made through MCP. No browser endpoint creates them, so with `"require_token": false` a listed origin still cannot add a script to the page.

## 9. Docs and Examples

- **`AGENTS-SETUP.md`**, a short plain instruction file for agents. It covers:
  - Adding gmark as an MCP server, with stdio (`gmark mcp`) or HTTP (`/mcp` with the `X-Gmark-Token` header).
  - A troubleshooting line: `/mcp` returns `403` to any request with an `Origin` header (§5). Some MCP clients built on browser runtimes, such as Electron, send one. Such a client cannot use `/mcp`; use `gmark mcp` on stdio instead, or a client that sends no `Origin`.
  - Setting up a notify routine, and pointing `notify.command` at a small script that wakes the agent, such as one of the examples below. The notification only says what is new and names the mark (§7).
  - The rules:
    1. Read marks only through the gmark MCP tools (`list_marks`, `get_mark`), not by opening mark files directly. Listen to the voice notes at the paths `get_mark` gives.
    2. Show requested visual changes straight away as a preview with `propose_preview`. Prefer CSS, and make scripts wait for their elements.
    3. Do not change the code, and do not ask the owner to refresh.
    4. Change the code only when the owner says to apply it.
    5. To change or undo a preview, propose a new one. Later proposals win, across all marks.
  - A short security note: whoever holds the gmark token can, through `/mcp`, run scripts on the marked pages in the owner's browser (§10). Keep the token private and do not paste it into chat, logs, or files in the repo.
- **`examples/gmark-notify`**: a generic POSIX `sh` script. It reads only `GMARK_EVENT` and `GMARK_MARK_ID`, and builds the JSON message from §7. Before building it, it checks that the event is `new_mark` or `voice_note` and that the ID matches `^M-[1-9][0-9]*$`, and stops with an error otherwise, so nothing unexpected is put into the JSON. It posts the message with `curl` (`Content-Type: application/json`) to the address in the environment variable `GMARK_NOTIFY_WEBHOOK`, and stops with an error if that is not set. A comment says to replace the `curl` line with whatever wakes your agent.
- **`examples/gmark-notify-grokbot`**: a POSIX `sh` script that builds the same JSON message, with the same checks, signs it, and posts it to a Grok Bot routine webhook.
  - It reads the webhook address and signing secret from the environment variables `GMARK_GROKBOT_URL` and `GMARK_GROKBOT_SECRET`. If either is unset, it reads them from the file named by `GMARK_GROKBOT_CONFIG`, default `$HOME/.config/gmark/grokbot.env`, which holds the two `NAME=value` lines. It reads that file line by line and never runs it as shell code. If either value is still missing, it stops with an error that names the missing one and never prints the secret.
  - It signs with HMAC-SHA256, computed by `openssl` and keyed with the secret, over `<unix seconds>.<exact body bytes>`: the current Unix time in seconds, a dot, then the exact body bytes it sends. It sends the signature as `X-Gitomat-Signature: t=<unix seconds>,v1=<lowercase hex digest>`, with the same timestamp (§11). It never prints the secret or the signature.
  - Comments show placeholder values only, such as `https://example.invalid/grokbot/routine` and `replace-with-your-secret`.
- Neither example, nor any other file in the repo, contains a real webhook address or secret.
- **README**: covers the draft controls, voice notes, with the limit stated as 50 MiB (52,428,800 bytes) per note and the need for Tailscale Serve HTTPS on the phone, the menu, previews, `/mcp`, the `GMARK_EVENT` notify variable and the notification JSON, both example scripts, and links to `AGENTS-SETUP.md`. Its security section says that the token now also lets an MCP client run preview scripts on marked pages (§10).

## 10. Security Notes

- **Previews run code in the page.** A preview script, and to a lesser degree preview CSS, runs with the page's own permissions in every browser where the overlay is on for a marked page. That includes the owner's phone and the agent's browser. Proposals can be made in two ways:
  - Through stdio MCP (`gmark mcp`). This is limited to the operating-system user who runs gmark, who can already change what `gmark.js` serves. Nothing new here.
  - Through `/mcp`. This is new. **The gmark token now also grants the power to run JavaScript on the marked pages in other people's browsers.** In 0001 the token only allowed reading, writing, and deleting marks. Now anyone who holds the token and can reach `gmark serve` (that is, anyone on the owner's tailnet) can propose a script that runs the next time the owner or the agent opens that page with the overlay on.
- **What this means for the owner.** HC approved one shared token for the browser and `/mcp` (23 Dec 2026), and this spec keeps that. The owner should treat the token like a key that can run code on their development pages: give it only to agents they trust, keep it out of shared machines and chat logs, and rotate it (0001 §5.4) if it may have leaked. Rotating it revokes the old token only. It does not undo what a holder of the old token already did, and it does not affect access that never needed the token: browsers on listed origins when `"require_token": false`, and stdio MCP (`gmark mcp`) for the local user. Proposals already stored keep running on every later page load until their mark is deleted. So after a possible leak, the owner rotates the token **and** checks the stored proposals: every proposal is listed in its mark's menu and stored as a plain file `M-<n>/preview-<k>.json`, and deleting a mark removes its proposals. `AGENTS-SETUP.md` and the README state this in plain words (§9).
- **`/mcp`** refuses browsers (any `Origin` header) and always needs the token, even with `"require_token": false`. So turning off the browser token never lets anyone propose a script without it.
- **The token** is never stored in proposals (§2.3) or mark files, and is never logged.
- **Voice notes** are served only to listed origins, behind the same checks as other mark requests.
- **Preview scripts** (§4.7) are served without the token or an origin check, like `/gmark.js`, to anyone on the tailnet who knows the guid. The guid has 122 random bits and is given out only where previews are listed, behind the usual checks. A proposal never contains the token (§2.3), and serving a script only shows code that runs in the owner's browser anyway; it cannot change anything.

## 11. Open Judgment Calls

1. **Draft recordings stay in the browser until check** (§6.3). This keeps "nothing is saved until check", and means notify runs only once the voice notes exist. On a draft, the spinner covers only finishing the recording; the upload happens with the check. On a saved mark, the spinner covers the upload.
2. **Bin needs a second tap** (§6.6). This guards against deleting a mark and its voice notes with one accidental tap. Remove the second tap if it gets in the way.
3. **At most 10 voice notes per draft** (§4.1, §6.3). This bounds a single request. Saved marks have no limit, one note per request.
4. **Preview format: `css` plus `script`.** This allows any kind of change with very little overlay code. CSS covers most visual changes and survives page redraws. Scripts cover the rest.
5. **Remote agents and audio.** An agent using `/mcp` from another machine gets voice note paths it cannot open. This version adds no tool to download audio over MCP. If that is needed, a later version could add one.
6. **A play button in the menu** (§6.6), so the owner can check what a note says. It reuses the token-protected voice endpoint.
7. **No notify for an unconfirmed save** (§3.1, §4.1). If the mark was written but the disk did not confirm it, the request reports a failure and notify does not run, so the agent is only woken for saves gmark could confirm. The owner sees "save not confirmed", and the mark shows on the page. Saving again makes a second mark; the owner can delete either one.
8. **One token for the browser and `/mcp`.** HC decided this. It means the browser token now also allows running preview scripts (§10). If that is too broad later, a separate MCP token would be a small change; this version does not add one.
9. **Grok Bot signature format** (§9). HC confirmed the scheme from a live notify script that posts to a Grok Bot routine webhook: HMAC-SHA256 of `<unix seconds>.<body>`, sent as `X-Gitomat-Signature: t=<unix seconds>,v1=<hex>`.
10. **A kept folder after an unconfirmed delete** (§3.3). If the disk does not confirm that the mark file is gone, its folder is kept rather than removed, so a mark that comes back after a crash is whole. The price is a possible orphan folder, which the owner can delete by hand.

## 12. Test Plan

### 12.1 Go tests

- **Store**:
  - Create with voice notes writes the folder before the mark file.
  - An orphan folder `M-<n>/` holding a voice note and a preview, with a higher number than any mark file or `.highest`: a JSON-only new mark gets number n+1, with empty `voice_notes` and `previews`. A new mark with two voice notes also gets n+1, and its `voice_notes` are exactly the two new notes (`voice-1`, `voice-2`, with the uploaded bytes), with empty `previews`. Nothing from the orphan folder appears in either.
  - If `M-<n>/` appears for the chosen number (simulated with a test hook), create fails and saves nothing.
  - Failure before publication (test hooks): a rename of the second voice note fails, or writing the mark's temporary file fails. Create returns an error; no `M-<n>.json`, no `M-<n>/`, and no `.upload-*` files remain; the next create skips the number. When the cleanup is also made to fail, the error names the folder left behind, and that folder is then ignored as an orphan.
  - Failure after publication (a test hook makes the fsync of `marks/` fail after the rename): Create returns the mark and an error wrapping `ErrUnconfirmed` that names it; the mark and its voice notes are readable with `Get`. The same hook on `AddVoice` and `Propose` leaves the new item in place and returns `ErrUnconfirmed`.
  - Upload sync (test hook makes the fsync or close of an upload file fail): for a multipart create and for `POST /marks/M-<n>/voice`, the request fails, `Create` or `AddVoice` is never called, nothing is saved, and no `.upload-*` files remain. A successful upload is synced before it is renamed (checked with the hook's call order).
  - Attachments always sync `marks/`: `AddVoice` and `Propose` fsync the mark's folder and then `marks/` on every call, whether or not they created the folder (checked with the hook's call order). When a test hook makes the fsync of `marks/` fail on the first attachment, the call returns an error wrapping `ErrUnconfirmed` that names the new item, and the folder and item stay in place and are readable with `Get`.
  - A second write after an unconfirmed first one: the first `AddVoice` fails its fsync of `marks/` (test hook); then, with the hook cleared, a second `AddVoice`, and separately a `Propose`, on the same mark fsyncs `marks/` again and succeeds. With the hook still set, the second call also returns `ErrUnconfirmed`.
  - `NewUpload` on a data directory without `marks/` creates it, and a multipart create then succeeds.
  - Voice and preview numbers increase per mark.
  - Preview `order` increases across marks: a proposal on M-2, then on M-1, then on M-2 gets orders 1, 2, 3. After deleting the mark with the highest order, the next order is still above every remaining one.
  - A preview is written through a temporary file inside `M-<n>/`, and no temporary file is left in `marks/`.
  - `List` waits for a writer that holds the lock (checked with a held lock and a timeout).
  - `AddVoice` and `Propose` on a missing mark change nothing.
  - Delete removes the mark file and then the folder.
  - Delete when the fsync of `marks/` after removing the mark file fails (test hook): the error wraps `ErrUnconfirmed` and names the kept folder; `M-<n>/` and every voice note and preview in it are still on disk; `Get` reports the mark as not found. Restoring the mark file by hand (simulating the crash case) makes `Get` return the mark with all its voice notes and previews.
  - An orphan folder is ignored by `Get` and `List`.
  - Temporary `.upload-*` files are ignored.
  - A malformed preview file is reported by name.
  - Mark files never contain `voice_notes` or `previews`.
  - `Propose` stores a fresh version 4 `guid` for each script preview and none for a CSS-only preview. `PreviewScript` finds it, and returns "not found" for a malformed or unknown guid, after the mark is deleted, and for an orphan folder.
  - A script preview stored without a `guid` gets one stored the first time `List` or `Get` reads it, with its other fields kept and no temporary file left; later reads return the same guid.
  - Each voice note's `created_at` is its file's modification time in UTC, RFC 3339, whole seconds (a time with a fraction and another zone is cut and converted), from `Get` and `List`. Reading changes no file.
  - A preview without `created_at`, or with one that is not RFC 3339, is returned with its file's modification time; one with a valid `created_at` keeps it. The CSS preview files are unchanged afterwards, and a script preview without a guid gets only its guid stored, without a time, and keeps its modification time, so repeated reads return the same `created_at`.
  - With the mark folder, `marks/`, the data directory, and `marks.lock` made read-only, `List` and `Get` still succeed and return the preview without a `guid`; once writable again, the next `List` stores one. The same holds when `marks.lock` is missing: no `marks.lock` is created while the directory is read-only.
  - While a writer holds the exclusive lock, `List` waits for it.
- **HTTP**:
  - `/preview/<guid>.js` gives `200` with the wrapped script (§4.7) and its headers, with no token and with no, a listed, or an unlisted `Origin`, with and without `"require_token": false`, and no CORS headers. `HEAD` works; `POST` gives `405`. Malformed addresses, upper-case or unknown guids, and the guid of a deleted mark give `404`.
  - `GET /marks` gives a guid to a script preview stored without one, and that guid then serves the script.
  - Voice notes in `GET /marks` and in the `POST /marks/M-<n>/voice` reply have exactly `number`, `file`, `type`, `bytes`, and `created_at`, which is the file's modification time.
  - Multipart `POST /marks`: `mark` must come first; zero voice parts and more than 10 voice parts are rejected; a part over 50 MiB gives `413`; an unsupported type gives `415`; on errors nothing is saved and no temporary files remain.
  - JSON `POST /marks` still works.
  - The first multipart `POST /marks` on a fresh data directory, before any mark exists, gets `201`.
  - A create that returns `ErrUnconfirmed` gives `500` with the message naming the mark, and notify does not run.
  - `POST /marks/M-<n>/voice`: works, gives `404` for a missing mark, and uses the same limits.
  - `GET` voice: correct bytes, media type, and headers; `404` for a missing note.
  - `DELETE`: `204`, then `404`.
  - CORS allows `DELETE`.
  - Every new path checks origin then token, and works without a token when `"require_token": false`.
  - The 10-minute deadline applies only to the three upload and download paths. With the server's write timeout set very short in the test, a slow multipart upload and a slow `POST /marks/M-<n>/voice` still get their `201`, and a slow voice download completes.
- **`/mcp`**:
  - Any `Origin` gives `403`.
  - A missing or wrong token gives `401`, also with `"require_token": false`.
  - `GET` gives `405`.
  - A body over 1 MiB gives `413`.
  - A bad `MCP-Protocol-Version` gives `400`.
  - initialize, `tools/list`, and `tools/call` work.
  - A notification gets `202`.
  - The token never appears in the logs.
- **MCP**:
  - `propose_preview`: valid proposals are stored with `number` and `order`; a missing summary, a line break in the summary, empty `css` and `script` together, over 64 KiB, the token in any field, an unknown argument, or a missing mark are rejected.
  - `get_mark` lists voice notes with absolute `path`, and previews.
  - In `get_mark` and `list_marks`, voice notes have exactly `number`, `file`, `type`, `bytes`, `created_at` (the file's modification time, in UTC), and `path`.
  - `propose_preview`, `get_mark`, and `list_marks` show the `guid` of a script preview.
  - `delete_mark` removes the folder.
- **Notify**:
  - Runs once per new mark, after its voice notes exist, with `GMARK_EVENT=new_mark`.
  - Runs once per new voice note, with `GMARK_EVENT=voice_note`.
  - `GMARK_MARK_ID` and `GMARK_MARK_FILE` are set as in 0001, and no page URL, title, text, or voice path is passed.
  - Does not run for previews, deletes, or unconfirmed saves.
- **Example scripts**, each run with stub `curl` (and, for Grok Bot, stub `openssl`) on `PATH` that record their arguments and input:
  - `examples/gmark-notify` posts exactly the §7 JSON for `new_mark` and for `voice_note`, and fails clearly without `GMARK_NOTIFY_WEBHOOK`.
  - `examples/gmark-notify-grokbot` posts the same JSON with the signature header, reading the address and secret from the environment, and also from a config file when they are not in the environment. It fails clearly, without printing the secret, when either is missing.
  - Both reject an unknown event and an ID that is not `M-<n>`, and send nothing.
  - Neither message contains the page URL, the title, or any marked text.
  - Both pass `sh -n`.

### 12.2 Overlay browser tests (Playwright, as 0001 §12.2)

Chromium runs with `--use-fake-ui-for-media-stream` and `--use-fake-device-for-media-stream`, so recording works without a microphone.

- **Draft, on touch and mouse**:
  - Tap and drag both make a draft.
  - Nothing is posted until check.
  - Cancel and Escape post nothing.
  - Check saves and draws the mark.
  - The buttons have the agreed positions and colours.
- **Recording on a draft**:
  - Record shows stop; check and cancel are disabled while recording and finishing.
  - Check sends multipart with the recordings in order.
  - Cancel drops them.
  - After 10 recordings, record is disabled.
  - On a page that is not a secure context, tapping record shows the message. Pages on `localhost` and `127.0.0.1` are secure contexts, so this test serves the fixture page under a made-up host name, `http://gmark-insecure.test:<port>`, mapped to 127.0.0.1 with Chromium's `--host-resolver-rules="MAP gmark-insecure.test 127.0.0.1"`. The test server lists that origin. No browser API is stubbed.
  - A recorder that reports `video/webm` is sent as `audio/webm`; one with no usable type shows "recording format not supported" and is not sent (the recorder's `mimeType` is overridden in the test page for these two cases).
- **Failed save**: returns to the draft with its recordings kept.
- **Unconfirmed results.** Each case is tested twice with Playwright's `page.route`: once where the request reaches the gmark server and takes effect, and the reply is then replaced by a `500` (`route.fetch`, then `route.fulfill`); and once where the route answers `500` without forwarding, so nothing changes on the server.
  - Draft save: both cases show "save not confirmed; check the marks before saving again", keep the draft and its recordings, and send a `GET /marks`. When the save took effect, the new mark is drawn next to the draft; when it did not, no new mark appears. "mark not saved" is never shown.
  - Menu voice note: both cases show "voice note not confirmed; check the list before recording again" and reload. When the upload took effect, the menu lists the new note; when it did not, the list is unchanged. "voice note not saved" is never shown.
  - Menu delete: both cases show "delete not confirmed" and reload. When the delete took effect, the mark is removed from the page and the menu closes; when it did not, the menu stays open with the mark and "mark not deleted" is never shown.
- **Badges**:
  - In idle, a badge tap opens the menu and the page does not see the tap.
  - Taps elsewhere on a mark still reach the page.
  - Drawing over a badge while armed works.
- **Menu**:
  - It opens at the bottom for a badge in the top half, and at the top for a badge in the bottom half.
  - Record uploads a note, and the list updates.
  - A `413` on upload (answered by `page.route`) shows "voice note not saved".
  - Bin needs two taps, then the mark is gone after a reload too.
  - Close and Escape close it.
  - The header holds the heading on the left and, on the right, record, bin, and close in that order: 32 × 32 circles with a 1-pixel `#d0d7de` ring and a white fill, 8 pixels apart, their icons centred within half a pixel, level with the heading, and close in the top-right corner. A tap just outside a ring still reaches it. The name of close is "gmark: close menu". There is no bottom action row. Close is greyed out and ignores taps while recording, uploading, and deleting.
  - Sticky header: with a long list (14 previews proposed through MCP) on the strict-CSP page (Gitomat's policy), the panel is a flex column with `overflow: hidden` and only the list body scrolls. Scrolled to the end, by script and by the mouse wheel, the panel and its header do not move, and the heading, record, bin, and close are each the topmost element at their centres. The bin's first tap shows "Delete M-1?" between the header and the list without scrolling the list back, and a tap on it deletes the mark. No CSP violation is recorded. A mark with nothing listed gives a compact card whose body does not scroll.
  - While recording in a menu with a scrolled long list, "recording…" shows between the header and the list. A message ("voice note not saved", from a `413`) shows inside the card just below the header.
  - The heading and labels use the monospace stack, summaries do not. The panel is a white card (`rgb(255, 255, 255)`) with a dark `#1f2328` heading, muted `#57606a` body text, a 1-pixel border, a shadow, corners of at least 14 pixels, and at least 20 pixels of padding.
  - Each voice note shows its `bytes` in brackets (a reply rewritten with `page.route` gives "(500 B)", "(48 KB)", and "(1.2 MB)"), and no brackets when `bytes` is 0, not a number, or missing.
  - The bin's first tap turns it red, keeps its 32-pixel size, and shows "Delete M-1?" below the header and above the list. Any other tap takes it back.
  - A mark with no voice notes and no previews shows only "No voice notes or previews".
  - Voice notes and previews recorded and proposed in turn (with file times and `created_at` set by the test) appear as voice 1, preview 1, voice 2, preview 2, preview 3, where voice 2 and preview 2 share a second. Play works on each note in that list.
  - When a reply (rewritten with `page.route`) has a voice note without `created_at`, the list falls back to voice notes first, then previews, by number, with no page error.
  - On the strict-CSP page, the menu keeps its look (white card, SVG play icon) and the header's close button closes it, with no CSP violation.
- **Playing voice notes**. The test page wraps `AudioContext` and `AudioBufferSourceNode` only to count contexts and started, stopped, and ended notes; the real APIs still run, except in tests that only need the button, where notes are decoded but not really started.
  - Play fetches the note with the token header (none without a required token), the button switches to stop and back, closing the menu stops the note, and the page keeps one `AudioContext`. No media element is added to the page.
  - The play triangle and stop square are 16 × 16 SVG icons with `aria-hidden="true"` and no text. The square's centre is within half a pixel of the button's centre; the triangle's box is up to 2.5 pixels right of it (its centroid is centred) and within half a pixel vertically.
  - While `page.route` holds the note's reply, the button is `data-state="loading"`, named "gmark: stop voice note 1", and the row shows "loading…"; nothing has started. Once the note starts, "loading…" is gone and the button is `playing`. Tapping while loading cancels and clears it, and the late reply is not played. A held reply answered with `500` clears it and shows "voice note cannot be played". Rows show no "loading…" when nothing is loading.
  - On a page sent with Gitomat's policy, `Content-Security-Policy: default-src 'none'; img-src 'self'; style-src 'self'; form-action 'self'; frame-ancestors 'none'; script-src <gmark origin>; connect-src <gmark origin>`, a note plays and the button shows stop; stop returns it to play, and so does a note that ends by itself. A `securitypolicyviolation` listener added with `page.addInitScript` records no violation.
  - When `page.route` holds the note's reply for over 5 seconds, the `AudioContext` is already made and running before the reply, and the note then plays with no "voice note cannot be played".
  - Hiding the page with a `visibilitychange` (as when switching tabs) stops a note that is playing, and a note whose download finishes after the page was hidden does not start.
- **Recording interrupted**. The test page wraps `navigator.mediaDevices.getUserMedia` only to keep the returned tracks and, in one case, to hold back its answer; the real API still runs.
  - While recording in a menu, the mark is deleted through MCP: on the next poll the menu closes, nothing is uploaded, and every track's `readyState` is `"ended"`.
  - While recording on a draft, the token is rotated: on the next `401` the overlay turns off, nothing is posted, and every track is ended.
  - While the permission request is held back, the mark is deleted (menu) or the token is rotated (draft). When the request is then answered, its tracks are ended at once and no recorder starts.
- **Previews**:
  - A preview proposed while the page is open appears within 3 seconds.
  - After a reload, all previews are reapplied in order, each once.
  - Conflicting proposals on different marks: with M-1 and M-2 on the page open, propose "button green" on M-2, then "button red" on M-1 (once as CSS, once as a script). The open page shows red, and after a reload it still shows red.
  - Deleting the mark removes CSS previews at once.
  - A script preview shows the reload message.
  - A failing script shows "preview M-7/2 failed" and the overlay keeps working.
  - On a page sent with `Content-Security-Policy: style-src 'self'; script-src 'self' <gmark origin>`, which really blocks inline styles and `new Function`: a CSS preview shows; a script preview changes the text and adds HTML; deleting the mark removes the CSS preview, shows the reload message, and its guid then returns 404.
  - On that page, CSS and script previews apply in proposal order, each once, live and after a reload, even when the first script is answered late.
  - A script that gets a 404, does not parse, or throws shows "preview M-7/2 failed", and later previews still apply in order.
  - A script preview stored without a `guid` gets one stored when listed, and runs.
  - `/preview/<guid>.js` answers without a token or `Origin` header while `GET /marks` still needs the token, and returns 404 after the mark is deleted.
  - Without constructed style sheets, CSS previews are `<style>` elements at the end of the head, in order, and are removed with their mark.
- **Switching previews and outlines**:
  - Each preview row has a 32-pixel round eye whose icon is centred within half a pixel, named "gmark: hide preview k of M-1" with `aria-pressed="false"`. Switching a CSS preview off takes only its sheet off, at once, in the same page load; the button then shows the slashed eye, dashed and grey, named "gmark: show preview k of M-1" with `aria-pressed="true"`, and `sessionStorage` holds `{"M-1:k": <page URL>}`. A poll and a new proposal leave it off. Switching it on puts its sheet back in proposal order. With a page sheet adopted after the previews, switching either preview off and on leaves the order, and so the page's colour, unchanged. It stays off after a reload, and switching it on then applies it in order. With a script preview held while loading after a reload, switching on a later, switched-off CSS preview applies it at once; when the script has run, the earlier CSS preview is put before it, so the later one still wins. Deleting the mark from its menu, or through MCP, removes its entries.
  - On the strict-CSP page (Gitomat's policy), switching a script preview off reloads the page and the script does not run; switching it on reloads and it runs once. No CSP violation is recorded.
  - With `sessionStorage` blocked, CSS previews still switch, and a script preview's eye shows the storage message and does not reload.
  - Opening a mark's menu hides every outline and badge, with no outline button in the menu, and taps inside the menu leave them hidden. Closing the menu with close, with Escape, with a tap on the page outside it, by deleting its mark from the menu, or by deleting its mark through MCP shows them again. The corner button is still the only `+`, and no control is added next to it.
  - On touch, taps on the eye never reach the page, the outlines are hidden while the menu is open, and a tap outside the menu shows them again.
- **Polling**: polling stops while the page is hidden, and a mark deleted through MCP disappears without a reload.

### 12.3 Manual check

On HC's Android phone, over Tailscale Serve HTTPS:
- Draw a mark, record a note, confirm it.
- Open the menu, play the note, add a note, delete the mark.
- See a preview the agent proposes appear without a reload.

### 12.4 Standard checks

`go test ./...`, `go vet ./...`, and `gofmt -l .` (empty).
