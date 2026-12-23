# 0002 — Voice Notes, Draft Controls, and Agent Previews Plan

Build plan for `specs/0002-voice-notes-and-previews/spec.md`. Read `VISION.md`, `AGENTS.md`, `intent.md`, and `spec.md` first. Section numbers (§) refer to this `spec.md`.

## Approach

- **Nine tickets, done one at a time, in the order below.** Each is a reviewable change with its own tests. Each ends green on `go test ./...`, `go vet ./...`, `gofmt -l .`, and the browser tests.
- **Tests come with every feature and fix** (`AGENTS.md`). Use temporary data directories and `httptest`, and use no network beyond localhost.
- **No new dependencies.** Playwright stays a test-only tool, as in 0001.
- **The app works after every ticket.** A ticket may leave a later feature missing, but never half-built.

## Ticket 1 — Vision and AGENTS wording

- **Goal**: make `VISION.md` and `AGENTS.md` match the approved scope before any code changes.
- **Files**: `VISION.md`, `AGENTS.md`. Both are protected. HC approved these changes on 23 Dec 2026, and this ticket carries out that approval. No other files change.
- **Proposed wording** (the ticket may tighten it, but not change its meaning):
  - **North Star**: "The agent then asks you in chat what you want done there" becomes "You can say what you want in a voice note on the mark, or tell the agent in chat. gmark records where you pointed and keeps your voice notes; it does not transcribe them."
  - **Point, don't annotate**: "There is no text box on the page. A mark can carry voice notes; you explain the rest to the agent in chat."
  - **Two gestures**: add "After selecting or drawing, you confirm or cancel the draft." Numbered marks never block taps, clicks, or drawing, "except their small number badge, which opens the mark's menu."
  - **Agents pick up marks**: the MCP server lets an agent "list, read, and delete marks, and propose previews", over stdio or over HTTP with the token.
  - **Non-goal "Never an on-page annotation tool"** becomes: "Never a typed-comment tool. No typed comments, text boxes, or threads on the page. A mark can carry voice notes. Discussion happens with the agent."
  - **Non-goal "Never a page editor or design tool"** becomes: "gmark never changes the page or its code on its own. It only shows previews the agent proposes for a mark, in the browser, until the mark is deleted."
  - **`AGENTS.md`, What This Repo Is / Parts**: the server also stores voice notes and previews, and offers the MCP tools over stdio and at `/mcp`.
  - **`AGENTS.md`, Overlay rules**: "The overlay must not change the host page's own content, layout, or behaviour, except to show previews the agent proposed for a mark."
  - **`AGENTS.md`, Security by default**: add "`/mcp` always requires the token, even with `"require_token": false`."
- **Tests**: none (documents only). Check that the wording matches `intent.md`, "How This Fits the Vision".

## Ticket 2 — Draft, then confirm

- **Goal**: a tap or drawn box makes a draft, which is saved only when the check is tapped.
- **Files**: `overlay/gmark.js`, `tests/browser/`.
- **Spec**: §6.1 (without the recording and menu states), §6.2 (without the record button), §6.4 (JSON only).
- **Work**:
  - Add the draft state: a dashed draft outline that follows its element, cancel on the left, and the corner button as a filled blue check.
  - Escape cancels the draft.
  - The capture layer stays during the draft and ignores gestures.
  - A failed save returns to the draft with the new messages. A 5xx, timeout, or network error shows "save not confirmed" and reloads the marks (§6.4).
- **Tests** (§12.2, "Draft", "Failed save", and the draft-save part of "Unconfirmed results" with a JSON save): on touch and mouse; nothing is posted before check; cancel and Escape post nothing; button positions and colours; a failed save returns to the draft; an unconfirmed save that took effect shows the new mark, and one that did not shows none.

## Ticket 3 — Voice notes on a draft

- **Goal**: record voice notes on a draft and save them with the mark.
- **Packages and files**: `internal/marks`, `internal/httpapi`, `internal/mcp` (output only), `cmd/gmark` (deadlines), `overlay/gmark.js`, `tests/browser/`.
- **Spec**: §2.1, §2.2, §2.4 (voice notes, and `previews` as an empty array), §3.1, §3.3, §3.4, §4.1, §4.2, §4.6 (multipart `POST /marks`), §6.2 (record button), §6.3, §6.4, §8 (`voice_notes` in `list_marks` and `get_mark`, and `delete_mark` removing the folder).
- **Work**:
  - Mark folders, and `Create` with voice notes. Every create, with or without voice notes, counts `M-<n>/` folder names when choosing the number and refuses a number whose folder exists (§3.1).
  - The failure rules in §3.1: undo before the mark is published, `ErrUnconfirmed` after it, and the `500` reply without notify (§4.1). `NewUpload` creates `marks/` if it is missing.
  - `Delete` removes the folder. This comes here, so marks with voice notes never leave folders behind. If the fsync after removing the mark file fails, the folder is kept and `ErrUnconfirmed` is returned (§3.3).
  - Multipart `POST /marks`, streamed to `.upload-*` temporary files, each fsynced and closed before `Create` is called (§2.1), with cleanup on error.
  - `voice_notes` in responses (with `path` in MCP), and `previews: []` on every mark from this ticket on, so the response shape does not change in ticket 5.
  - The 10-minute read and write deadlines for multipart uploads (§4.6).
  - Overlay: the record button, recording, the media type fallback, the 10-note limit, multipart save, and the messages, including the "save not confirmed" reload for multipart saves (§6.4).
  - Overlay: the one cleanup function from §6.3, "Stopping without keeping", used on `401` and `pagehide`, including an abandoned permission request.
  - Notify still runs once per new mark, now after the voice notes are saved. The new notify variables come in ticket 7.
- **Tests**: §12.1, "Store" (except the `AddVoice` and preview cases, which come in tickets 4 and 5) and the multipart and JSON parts of "HTTP", including the orphan-folder cases, the failure-path cases before and after publication, the unconfirmed-delete case that keeps the folder, the fresh-data-directory case, the upload-sync failure case for multipart creates, and the slow-upload deadline case; a check that every mark in HTTP and MCP responses has `voice_notes` and `previews`, both arrays; §12.2, "Recording on a draft" (including the insecure-origin case via `--host-resolver-rules`), "Failed save", and the draft-save part of "Unconfirmed results", using the fake microphone.

## Ticket 4 — Saved-mark menu

- **Goal**: tap a badge to see a mark's voice notes, play them, add one, or delete the mark.
- **Packages and files**: `internal/marks` (`AddVoice`, `VoiceFile`), `internal/httpapi`, `overlay/gmark.js`, `tests/browser/`.
- **Spec**: §3.2 (voice), §4.3, §4.4, §4.5, §4.6, §6.5, §6.6 (without previews), §6.9 (outline and menu only).
- **Work**:
  - `DELETE /marks/M-<n>`, `POST /marks/M-<n>/voice`, and `GET /marks/M-<n>/voice/<k>`, with CORS allowing `DELETE` (`Access-Control-Allow-Methods: GET, POST, DELETE`; update the existing test in `internal/httpapi/httpapi_test.go` that expects `GET, POST`) and the 10-minute deadlines (read and write for the upload, write for the download).
  - `AddVoice` takes only a synced upload file (§2.1). On every call it fsyncs the mark's folder and then `marks/`, whether or not it created the folder, and a failure of either fsync returns `ErrUnconfirmed` with the note kept (§3.2).
  - Tappable badges with a 32-pixel tap area.
  - The menu: top or bottom placement, play, record and upload, the two-tap bin, close, and Escape.
  - The result handling in §6.6: definite 4xx failures, and the "not confirmed" handling for 5xx, timeouts, and network errors, which reloads the marks with one `GET /marks` and redraws the menu or removes the mark. Polling comes in ticket 5; until then this reload is a single request, handled like the load on page start.
  - No notify for a voice note on a saved mark yet. That is ticket 7.
- **Tests**: §12.1, "Store" (upload sync for `POST /marks/M-<n>/voice`, the always-sync rule for `AddVoice`, and a second `AddVoice` after an unconfirmed first one), "HTTP" (`DELETE`, voice add and get, CORS, check order, `"require_token": false`, and `ErrUnconfirmed` from `AddVoice` and `Delete` giving `500`); §12.2, "Badges", "Menu", and the menu voice note and menu delete parts of "Unconfirmed results", each where the change took effect and where it did not.

## Ticket 5 — Agent previews

- **Goal**: agents propose previews, and the overlay shows them live and after every reload.
- **Packages and files**: `internal/marks` (`Propose`, previews in reads), `internal/mcp` (`propose_preview`), `overlay/gmark.js`, `tests/browser/`.
- **Spec**: §2.3, §2.4 (previews), §3.2, §6.6 (previews list), §6.7, §6.8, §6.9, §6.10, §8, §10.
- **Work**:
  - Preview files with a per-mark `number` and a store-wide `order`, written atomically inside the mark's folder (the write helper takes the folder as a parameter), with `marks/` fsynced after every `Propose` (§3.2), and the token check on proposals.
  - `Get` and `List` read under the store lock (§3.4).
  - The `propose_preview` tool.
  - Fill `previews` in all responses from the mark's folder (the field already exists, as an empty array, since ticket 3).
  - Overlay: polling every 2 seconds while the page is visible, which can now close a recording menu or turn the overlay off mid-recording, so both run the §6.3 cleanup; applying previews by `order` across all marks, once per page load; removing CSS previews and showing the reload message on delete; the previews list in the menu.
- **Tests**: §12.1, "MCP" (`propose_preview`) and the preview cases under "Store" (order across marks, folder-local temporary file, the always-sync rule for `Propose`, a `Propose` after an unconfirmed first attachment, `List` waiting for the lock); §12.2, "Previews" (including conflicting proposals on different marks, live and after reload) "Polling", and "Recording interrupted".

## Ticket 6 — Network MCP

- **Goal**: `gmark serve` offers the MCP tools at `/mcp`.
- **Packages**: `internal/mcp` (a transport-neutral handle function shared by stdio and HTTP), `internal/httpapi` or a small HTTP handler in `internal/mcp`, `cmd/gmark` (routing and the start message).
- **Spec**: §5.
- **Work**:
  - Split the stdio loop from message handling, so both transports call the same handler.
  - Add `POST /mcp` with the order of checks in §5: `Origin` refused, the token always checked, 405, the 1 MiB limit, the protocol version header, 200 or 202 replies, and no sessions.
  - `gmark serve` prints the `/mcp` address.
- **Tests**: §12.1, "`/mcp`"; the existing stdio MCP tests pass unchanged.

## Ticket 7 — Notify on a new voice note

- **Goal**: a new voice note on a saved mark wakes the agent, and every notification says which event happened.
- **Packages**: `internal/notify`, `internal/httpapi`.
- **Spec**: §7.
- **Work**:
  - Pass the event to the notifier.
  - Set `GMARK_EVENT` to `new_mark` or `voice_note`. No other new variables.
  - Run notify after `POST /marks/M-<n>/voice` succeeds.
- **Tests**: §12.1, "Notify".

## Ticket 8 — Agent setup docs and example notify script

- **Goal**: an agent can set itself up from one plain file.
- **Files**: `AGENTS-SETUP.md`, `examples/gmark-notify` and `examples/gmark-notify-grokbot` (both executable), and a Go test that runs the scripts (for example in `cmd/gmark` or a small test-only package under `examples/`).
- **Spec**: §7 (the notification JSON), §9.
- **Work**:
  - Write `AGENTS-SETUP.md`: MCP setup over stdio and HTTP, the `403` for requests with an `Origin` header, the notify routine, the rules (read marks only through the gmark MCP tools, never by opening mark files), and the security note that the token lets `/mcp` clients run preview scripts on marked pages (§9, §10).
  - Write the generic POSIX `sh` example script, which posts the §7 JSON and nothing else: no marked texts, page URL, or title.
  - Before writing the Grok Bot script, confirm the signature header and format from the Grok Bot routine webhook documentation or with HC (§11). Then write it: the same JSON, signed, with the address and secret read from the environment or from a config file outside the repo.
  - Placeholders only. No real addresses or secrets anywhere in the repo.
- **Tests**: §12.1, "Example scripts", with stub `curl` and `openssl` on `PATH`. Both scripts must pass `sh -n`.

## Ticket 9 — README

- **Goal**: the README describes the new version.
- **Files**: `README.md`.
- **Spec**: §9.
- **Work**:
  - Add the draft controls, voice notes (the limit stated as 50 MiB, that is 52,428,800 bytes, per note, and that recording on the phone needs Tailscale Serve HTTPS), the menu, previews, and `/mcp` with a client config example that uses the token header.
  - Add `GMARK_EVENT`, the notification JSON, both example scripts, the mark folder layout, and a link to `AGENTS-SETUP.md`.
  - In the security section, say that the token now also lets an MCP client run preview scripts on marked pages, and that the owner should guard it, and after a possible leak rotate it and also check and delete untrusted stored proposals, since rotation revokes only the old token (§10).
  - Keep it short and plain.
- **Manual**: §12.3 on HC's Android phone, reported with the ticket.

## Definition of Done (every ticket)

- The spec behaviour for the ticket is covered by tests.
- `go test ./...`, `go vet ./...`, `gofmt -l .`, and the browser tests pass, with fresh output reported.
- No new dependencies. Comments explain only current state and non-obvious reasons.
- `VISION.md`, `AGENTS.md`, `LICENSE`, and `.gitomat/` change only in ticket 1.

## Open Judgment Calls

See spec §11. The tickets follow the spec's proposals unless HC decides otherwise:
- Draft recordings stay in the browser until check.
- The bin needs a second tap.
- At most 10 voice notes per draft.
- Previews are `css` plus `script`.
- No audio download over MCP.
- A play button in the menu.
- No notify for a save that was written but not confirmed on disk.
- One shared token for the browser and `/mcp` (HC's decision), with its wider reach documented.
- The Grok Bot signature format is confirmed in ticket 8, not guessed here.
- An unconfirmed delete keeps the mark's folder.
