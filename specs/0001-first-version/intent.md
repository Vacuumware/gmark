# 0001 — gmark First Working Version Intent

## Goal
Build the first working version of gmark: a small, self-hosted tool that lets you point at a place on a web page during development, from your Android phone or your desktop, and hands that mark to an agent. You tap an element or draw a box around an area. The agent is told a new mark arrived, asks you in chat what you want done there, and turns your answer into work.

## Users & Operating Model
- **Owner**: one developer running the gmark server on their own machine, reachable over Tailscale only.
- **Reviewed site**: the developer's own site, running as a development build, with one `<script>` tag that loads the overlay from the gmark server. The tag is removed before release.
- **Agent**: any agent the owner chats with. It learns about new marks through the notify command and reads or deletes marks through MCP.

The loop:
1. The owner opens the enable link printed by `gmark link`, which turns on the overlay in that browser.
2. The owner taps the corner button, then taps an element or drags a box.
3. gmark saves the mark and runs the notify command.
4. The agent asks: "You just marked M-7, what do you want done there?"
5. The agent does the work (for example through gm) and reports back.

## Core Capabilities
1. **Overlay**: one plain JavaScript file, no build step, no dependencies. One small corner button. Tap or click selects an element; drag draws a box. Works with touch and mouse. The button hides while selecting or drawing. On load, the overlay shows the page's saved marks as numbered marks on the spot. Numbered marks never block taps, clicks, scrolling, or drawing. No text input on the page.
2. **Mark record**: each mark gets an ID and records enough context for an agent to find the place: page URL, element selector and HTML snippet, or box position and the elements inside it, viewport and screen size, browser and device information, and time.
3. **Server**: one small Go program that serves the overlay and stores each mark as a plain JSON file.
4. **Access**: `gmark link` prints an enable link containing a secret token (not the server on every start, so the token stays out of service logs). The overlay keeps the token, removes it from the address bar, and sends it in a request header. Only listed site origins are accepted. The token can be rotated.
5. **Notify hook**: an optional command runs when a new mark is saved.
6. **MCP**: small MCP tools in the same Go program let an agent list marks, get one mark, and delete one mark.

## Out of Scope for the First Working Version
- Screenshots of marks (deferred; see `VISION.md`).
- Access beyond Tailscale, HTTPS termination, or multiple users.
- Text comments or annotations on the page.
- Marks inside iframes or shadow DOM.
- A web page for browsing marks.

## Success Criteria
1. On an Android phone browser and on a desktop browser, the owner can enable the overlay with the printed link, tap an element, and draw a box, and each action creates a numbered mark on the spot.
2. Numbered marks never block taps, clicks, scrolling, or drawing, and the corner button is hidden while selecting or drawing.
3. Each mark is saved as a readable JSON file with the recorded context above.
4. A request without the token, with a wrong token, or from an unlisted origin is rejected, and the token never appears in a request URL.
5. After rotation, the old token is rejected.
6. When configured, the notify command runs once per new mark with the mark ID.
7. An MCP client can list marks, get one, and delete one; a deleted mark disappears from the page on reload.
8. `go test ./...`, `go vet ./...`, and `gofmt -l .` pass, and the overlay passes its browser tests.
