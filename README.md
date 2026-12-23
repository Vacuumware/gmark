# gmark

gmark lets you point at things on a web page during development. Tap an element or drag a box, on your phone or desktop, and the mark is handed to an agent. The agent then asks you in chat what you want done there.

gmark has two parts:

- **Overlay**: one plain JavaScript file, loaded by one `<script>` tag on development builds of your site.
- **Server**: one small Go program. It serves the overlay, saves each mark as a JSON file, runs an optional notify command, and offers MCP tools so agents can list, read, and delete marks.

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
config.json   your configuration
token         the secret token (mode 0600)
marks.lock    lock file for writes
marks/        one file per mark: M-1.json, M-2.json, ...
```

You can read, copy, back up, or delete mark files with ordinary tools. Mark numbers are never reused.

## Configure

Create `config.json` in the data directory:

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

- `listen`: address and port of the server. Use your machine's Tailscale IP so it is not reachable from other networks.
- `origins`: the exact origins (`scheme://host[:port]`, no path, no trailing slash) of the sites you want to mark. Only these may save or read marks.
- `notify`: optional; see [Notify hook](#notify-hook).
- `require_token`: optional, `true` or `false`; default `true`. See [Using gmark without the token](#using-gmark-without-the-token).

Unknown fields are an error. The config is read once at start, so restart `gmark serve` after changing it.

## Run the server

```sh
gmark serve
```

It prints the data directory and listen address. It creates the token on first start but never prints it, so the token stays out of service logs.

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

Without a stored token the overlay does nothing, unless `require_token` is `false`. With one, a small button appears in the bottom-right corner. Tap it, then tap an element or drag a box. Tap the button again, or press Escape, to cancel. When you lift your finger, the mark is shown as a dashed draft and nothing is saved yet: tap the check to save it, or the cross on the left (or Escape) to throw it away. Each saved mark is drawn on the page with its number.

Remove the tag before release.

### HTTPS sites

If your dev site is served over HTTPS, browsers block the plain `http://` script and requests. Put gmark behind [Tailscale Serve](https://tailscale.com/kb/1312/serve) with HTTPS and use that `https://` address in the script tag. gmark itself does not do TLS.

## Rotate the token

```sh
gmark token rotate
```

This replaces the token and prints the new enable links. The running server uses the new token at once; overlays with the old token turn themselves off.

## Using gmark without the token

If you use gmark only over Tailscale, you can turn off the token:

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
- A new mark that contains the token is still refused. If the token file exists but cannot be read, new marks are refused until it is fixed (`gmark token rotate` writes a fresh one).

Then your tailnet and the `origins` list are the only protection, so use this over Tailscale only, never on a network others can reach. The token file is still kept, and setting `require_token` back to `true` (or removing it) and restarting brings the token check back.

The value must be `true` or `false`; anything else, such as `"false"` in quotes or `null`, is a config error. gmark never turns the token off by itself.

## Notify hook

If `notify.command` is set, gmark runs it after each new mark is saved:

- run directly, never through a shell
- the mark ID (such as `M-7`) is added as the last argument
- `GMARK_MARK_ID` holds the ID and `GMARK_MARK_FILE` the absolute path of the mark file
- runs in the background; killed with its child processes after `timeout` (default `10s`)
- failures are logged to stderr and never retried; the mark is kept

Use it to tell your agent that a new mark arrived. `examples/gmark-notify` (generic webhook) and `examples/gmark-notify-grokbot` (signed Grok Bot routine webhook) are small scripts for this; [AGENTS-SETUP.md](AGENTS-SETUP.md) explains how to set them up and how an agent should work with gmark.

## MCP

`gmark mcp` is an MCP server on stdio. Your agent starts it as a local process; no token is needed. It reads the same data directory as `gmark serve` and does not need `config.json`.

Tools:

- `list_marks`: all marks, or only those for one page `url`, ordered by number
- `get_mark`: one mark by `id`, such as `M-7`
- `delete_mark`: delete one mark by `id`; it disappears from the page on the next reload

Most MCP clients take a command and arguments. For example:

```json
{
  "mcpServers": {
    "gmark": { "command": "gmark", "args": ["mcp"] }
  }
}
```

With Claude Code:

```sh
claude mcp add gmark -- gmark mcp
```

Add `"--data", "<dir>"` to the arguments if you use a non-default data directory.

## Tests

```sh
go test ./...
go vet ./...
gofmt -l .
```

The overlay has browser tests with Playwright in `tests/browser/`. See `tests/browser/README.md` to run them.
