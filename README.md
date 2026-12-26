# gmark

gmark lets you point at things on a web page during development. Tap an element or drag a box, on your phone or desktop, and the mark is handed to an agent. You can say what you want in a voice note on the mark, or tell the agent in chat. The agent can show its proposed change on the page as a preview before it touches the code.

gmark has two parts:

- **Overlay**: one plain JavaScript file, loaded by one `<script>` tag on development builds of your site.
- **Server**: one small Go program. It serves the overlay, saves each mark as a JSON file with its voice notes and previews next to it, runs an optional notify command, and offers MCP tools so agents can list, read, and delete marks and propose previews.

gmark is a development tool. Use it over [Tailscale](https://tailscale.com) only, not on the public internet, and remove the script tag before release.

MIT licensed. See `LICENSE`.

## Build

Needs Go 1.22 or newer.

```sh
go build -o gmark ./cmd/gmark
```

This gives one binary with the overlay built in. Put it somewhere on your `PATH`.

## Data directory

gmark keeps everything in plain files in one directory:

- default: `$XDG_DATA_HOME/gmark`, else `~/.local/share/gmark/`
- override with `--data <dir>` on any command

```text
config.json              your configuration
token                    the secret token (mode 0600)
marks.lock               lock file for writes
marks/M-7.json           one file per mark: M-1.json, M-2.json, ...
marks/M-7/voice-1.webm   the mark's voice notes, as recorded (.webm, .ogg, or .m4a)
marks/M-7/preview-1.json the agent's proposed previews for the mark
```

A mark's folder `M-7/` exists once it has a voice note or preview. Deleting a mark removes its file and its folder. You can read, copy, back up, or delete these files with ordinary tools. Mark numbers are never reused.

## Configure

Create `config.json` in the data directory:

```json
{
  "listen": "100.64.0.1:7391",
  "origins": ["http://localhost:3000", "https://mydev.tailnet.ts.net"],
  "notify": {
    "command": ["/home/me/bin/gmark-notify"],
    "timeout": "10s"
  }
}
```

- `listen`: address and port of the server. Use your machine's Tailscale IP so it is not reachable from other networks.
- `origins`: the exact origins (`scheme://host[:port]`, no path, no trailing slash) of the sites you want to mark. Only these may save or read marks.
- `notify`: optional; see [Notify hook](#notify-hook).
- `require_token`: optional, `true` or `false`; default `true`. See [Using gmark without the token](#using-gmark-without-the-token).

Unknown fields are an error. The config is read once at start, so restart `gmark serve` after changing it.

## Run the server

```sh
gmark serve
```

It prints the data directory, the listen address, and the `/mcp` address. It creates the token on first start but never prints it, so the token stays out of service logs.

## Enable the overlay

Print the enable links:

```sh
gmark link
```

You get one link per origin, such as `http://localhost:3000/#gmark=<token>`. Open the link in the browser you want to mark from. The overlay stores the token in that site's `localStorage` and removes it from the address bar. You can also add just `#gmark=<token>` to any page of the site.

The token is in the URL fragment, which browsers never send to servers.

## Add the script to your dev site

Add one tag to the development build of your site, pointing at the gmark server:

```html
<script src="http://100.64.0.1:7391/gmark.js"></script>
```

Without a stored token the overlay does nothing, unless `require_token` is `false`. Remove the tag before release.

### HTTPS sites and phones

If your dev site is served over HTTPS, browsers block the plain `http://` script and requests. Put gmark behind [Tailscale Serve](https://tailscale.com/kb/1312/serve) with HTTPS and use that `https://` address in the script tag. gmark itself does not do TLS.

Browsers only allow voice recording on HTTPS pages or on `localhost`. To record on your phone, serve your dev site, and gmark, over Tailscale Serve HTTPS.

## Marking

With the overlay on, a small button appears in the bottom-right corner.

1. Tap the plus, then tap an element or drag a box. Tap the blue X, or press Escape, to stop.
2. The mark is shown as a dashed **draft**. Nothing is saved yet. Three buttons appear along the bottom:
   - **cancel** (left, blue X): throws the draft and its recordings away. Escape does the same.
   - **record** (middle, red dot): tap to record a voice note, tap the red square to stop. Up to 10 notes per draft.
   - **check** (right, filled blue): saves the mark with its voice notes.
3. The saved mark is drawn on the page with its number.

Voice notes stay in the browser until you tap the check. gmark stores the audio exactly as the browser recorded it (WebM, Ogg, or MP4 audio) and does not transcribe it. Each note can be up to 50 MiB (52,428,800 bytes).

If a save fails, the draft stays with its recordings so you can try again. If the server could not confirm the save, the overlay says "save not confirmed" and reloads the marks, so you can see whether it was saved before trying again.

### The mark's menu

Tap a saved mark's number badge to open its menu. It shows:

- a header that stays at the top: the mark's ID on the left, and three round buttons on the right:
  - **record**: add another voice note; it is uploaded when you stop
  - **bin**: tap once, then tap the bin again, or the red "Delete M-7?" that appears just below the header, to delete the mark with its voice notes and previews
  - **close** (×); Escape or a tap outside the menu also closes it, and that tap still reaches the page
- below the header, while busy, "recording…", "uploading…", or "deleting…"
- one list of its voice notes, each with a play button and its size, such as "Voice note 1 (48 KB)", and the agent's previews, each with an eye button, by number and summary, oldest first. Only the list scrolls; the header stays in view. While a note downloads, its row says "loading…"; tap the button again to stop.
- **eye**: switch one preview off or on in this tab (see [Previews](#previews))

While the menu is open, the red outlines and number badges of all marks are hidden, so you can see the page under them. They come back as soon as the menu closes, however it closes.

The rest of a mark lets taps through to the page. Only its badge opens the menu.

While the page is visible, the overlay checks for changes every 2 seconds, so marks and previews added from another device or by the agent show up without a reload.

## Previews

An agent can show a proposed visual change on the page with the MCP tool `propose_preview`, without changing any code. A preview has a one-line summary and some `css`, a `script`, or both. The overlay applies new previews within a few seconds and reapplies all of them on every page load, in the order the agent proposed them, across all marks. Later previews win.

The overlay loads each script preview from the gmark server, at `/preview/<guid>.js`, with a `<script src>`, and waits for it before applying the next preview. Each script preview gets a random `guid` when it is proposed, stored in its preview file. Script previews stored before gmark had guids get one the first time their mark is listed; if the data directory is read-only, they are listed without one and show "preview M-7/2 failed" until it is writable again. The address needs no token, like `/gmark.js`, because a `<script src>` cannot send one; the guid is only given out with the mark's previews. Once the mark is deleted, the address returns 404.

So previews also work on pages with a strict Content-Security-Policy: CSS previews where `style-src` blocks inline styles, and script previews where `script-src` blocks `eval` but allows the gmark origin, as it must for `gmark.js` to load. A script that throws or cannot be loaded shows "preview M-7/2 failed", and later previews still apply. A script still downloading when a single-page app moves to another URL does not run there; it runs when you come back to the mark's page.

Previews stay until their mark is deleted. Deleting a mark removes its CSS previews at once; if it had a script preview, the overlay asks you to reload. When you are happy with a preview, tell the agent to apply it to the code.

To compare with and without a preview, tap its eye in the mark's menu. A CSS preview switches off or back on at once. A preview with a script cannot be undone in place, so its eye reloads the page, and the reloaded page skips it. Switched-off previews are remembered for the tab in `sessionStorage` (`gmark.previewsOff`), never on the server, and stay off until you switch them on or delete the mark.

## Rotate the token

```sh
gmark token rotate
```

This replaces the token and prints the new enable links. The running server uses the new token at once; overlays with the old token turn themselves off. MCP clients that use `/mcp` need the new token too.

## Using gmark without the token

If you use gmark only over Tailscale, you can turn off the token for browsers:

```json
{
  "listen": "100.64.0.1:7391",
  "origins": ["http://mydev.tailnet.ts.net:3000"],
  "require_token": false
}
```

With `"require_token": false`:

- The overlay turns on by itself on the listed sites. You do not need the enable link.
- The server accepts mark requests without a token. A token sent by a browser that was enabled earlier is ignored.
- The origin check stays: only the listed `origins` can save or read marks.
- The server still listens only on `listen`.
- `/mcp` still always needs the token.
- A new mark that contains the token is still refused. If the token file exists but cannot be read, new marks are refused until it is fixed (`gmark token rotate` writes a fresh one).

Then your tailnet and the `origins` list are the only protection for browser requests, so use this over Tailscale only, never on a network others can reach. The token file is still kept, and setting `require_token` back to `true` (or removing it) and restarting brings the token check back.

The value must be `true` or `false`; anything else, such as `"false"` in quotes or `null`, is a config error. gmark never turns the token off by itself.

## Security

The token lets a browser read, save, and delete marks. Through `/mcp` it also lets an MCP client propose previews, and a preview script runs on the marked pages in your browser and on your phone. So treat the token like a key that can run code on your development pages:

- Give it only to agents you trust. Keep it out of chat, logs, shared machines, and files in your repo.
- If it may have leaked, run `gmark token rotate` **and** check the stored previews. Rotating only stops the old token. Previews already stored keep running until their mark is deleted. Each preview is listed in its mark's menu and stored as `marks/M-<n>/preview-<k>.json`; delete any mark with a preview you do not trust.

The token is never written to mark or preview files and never logged.

A preview script can be fetched from `/preview/<guid>.js` without the token by anyone who can reach gmark and knows its guid. The guid is random and appears only where the mark's previews are listed, and a proposal can never contain the token.

## Notify hook

If `notify.command` is set, gmark runs it once after each new mark is saved, including its voice notes, and once after each new voice note is added to a saved mark. Previews and deletes do not run it.

- run directly, never through a shell
- the mark ID (such as `M-7`) is added as the last argument
- `GMARK_EVENT` is `new_mark` or `voice_note`
- `GMARK_MARK_ID` holds the ID and `GMARK_MARK_FILE` the absolute path of the mark file
- runs in the background; killed with its child processes after `timeout` (default `10s`)
- failures are logged to stderr and never retried; the mark is kept

Use it to wake your agent. The notification should only say what is new and name the mark; the agent reads the rest through MCP. The example scripts send exactly this JSON and nothing about the page:

```json
{"source":"gmark","event":"new_mark","id":"M-8","message":"gmark: new mark M-8. Check it via MCP."}
{"source":"gmark","event":"voice_note","id":"M-8","message":"gmark: new voice note on M-8. Check it via MCP."}
```

- `examples/gmark-notify`: posts the message with `curl` to the webhook in `GMARK_NOTIFY_WEBHOOK`. Replace its `curl` line with whatever wakes your agent.
- `examples/gmark-notify-grokbot`: posts the same message, signed, to a Grok Bot routine webhook. It reads `GMARK_GROKBOT_URL` and `GMARK_GROKBOT_SECRET` from the environment or from `~/.config/gmark/grokbot.env`.

[AGENTS-SETUP.md](AGENTS-SETUP.md) explains how to set them up.

## MCP

The same tools are offered two ways:

- `gmark mcp`: an MCP server on stdio. Your agent starts it as a local process; no token is needed. It reads the same data directory as `gmark serve` and does not need `config.json`.
- `/mcp` on `gmark serve`: MCP over HTTP (Streamable HTTP). It always needs the token in the `X-Gmark-Token` header, even with `"require_token": false`, and refuses any request with an `Origin` header, so web pages cannot reach it.

Tools:

- `list_marks`: all marks, or only those for one page `url`, ordered by number
- `get_mark`: one mark by `id`, such as `M-7`, with its voice notes (with file paths) and previews
- `delete_mark`: delete one mark by `id`, with its voice notes and previews; it disappears from open pages within a few seconds
- `propose_preview`: show a proposed change for a mark on the page; see [Previews](#previews)

stdio, for most MCP clients:

```json
{
  "mcpServers": {
    "gmark": { "command": "gmark", "args": ["mcp"] }
  }
}
```

Add `"--data", "<dir>"` to the arguments if you use a non-default data directory.

HTTP:

```json
{
  "mcpServers": {
    "gmark": {
      "type": "http",
      "url": "http://100.64.0.1:7391/mcp",
      "headers": { "X-Gmark-Token": "<token>" }
    }
  }
}
```

With Claude Code:

```sh
claude mcp add gmark -- gmark mcp
claude mcp add --transport http gmark http://100.64.0.1:7391/mcp --header "X-Gmark-Token: <token>"
```

The token is in the file `token` in the data directory. Voice note paths from `get_mark` are files on the gmark machine, so an agent on another machine needs stdio (for example over SSH) to listen to them.

## Agents

[AGENTS-SETUP.md](AGENTS-SETUP.md) is a short file you can hand to your agent. It covers adding the MCP server, getting woken by the notify hook, and the rules: read marks through MCP, show changes as previews first, and change the code only when you say so.

## Tests

```sh
go test ./...
go vet ./...
gofmt -l .
```

The overlay has browser tests with Playwright in `tests/browser/`. See `tests/browser/README.md` to run them.
