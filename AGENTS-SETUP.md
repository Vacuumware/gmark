# gmark: setup for agents

This file is for an agent working with a gmark owner. gmark lets the owner point at things on a web page: they tap an element or draw a box, which makes a mark such as `M-7`, and they can add voice notes to it. You read the mark, listen to the voice notes, show proposed visual changes as previews on the page, and change the code only when the owner tells you to.

Addresses below are placeholders. Use the owner's own.

## 1. Add the gmark MCP server

Pick one.

**stdio, on the machine that runs gmark.** No token is needed.

```json
{ "mcpServers": { "gmark": { "command": "gmark", "args": ["mcp"] } } }
```

With Claude Code: `claude mcp add gmark -- gmark mcp`. Add `--data <dir>` after `mcp` if the owner uses a non-default data directory.

**stdio over SSH, from another machine.** Same tools, no token; SSH does the access control.

```json
{ "mcpServers": { "gmark": { "command": "ssh", "args": ["devbox", "gmark", "mcp"] } } }
```

**HTTP, at `/mcp` on `gmark serve`.** Always needs the token in the `X-Gmark-Token` header. `gmark serve` prints the `/mcp` address when it starts. The token is in the file `token` in gmark's data directory; the owner puts it into your MCP config.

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

With Claude Code: `claude mcp add --transport http gmark http://100.64.0.1:7391/mcp --header "X-Gmark-Token: <token>"`.

If `/mcp` answers `403`, your client sends an `Origin` header. Some clients built on browser runtimes, such as Electron, do. `/mcp` refuses every request with an `Origin` header, so use `gmark mcp` on stdio instead, or a client that sends no `Origin`. A `401` means the token is missing or wrong; after `gmark token rotate` the owner must give you the new one.

Tools: `list_marks`, `get_mark`, `delete_mark`, `propose_preview`.

## 2. Get woken for new marks

gmark runs the owner's `notify.command` once for each new mark and once for each new voice note on a mark. Set up a notify routine on your side (a webhook, a chat message, a job, whatever wakes you), then have the owner point `notify.command` in gmark's `config.json` at a small script that calls it:

```json
"notify": { "command": ["/path/to/gmark-notify"], "timeout": "10s" }
```

The command gets `GMARK_EVENT` (`new_mark` or `voice_note`) and `GMARK_MARK_ID` (such as `M-8`). The examples send only this, nothing about the page:

```json
{"source":"gmark","event":"new_mark","id":"M-8","message":"gmark: new mark M-8. Check it via MCP."}
{"source":"gmark","event":"voice_note","id":"M-8","message":"gmark: new voice note on M-8. Check it via MCP."}
```

When you get one, read the mark with `get_mark`.

**Generic example: `examples/gmark-notify`.** Posts the message as JSON with `curl` to `GMARK_NOTIFY_WEBHOOK`, which must be set in the environment of `gmark serve`, for example `GMARK_NOTIFY_WEBHOOK=https://example.invalid/wake-my-agent`. Replace its `curl` line with whatever wakes you.

**Grok Bot example: `examples/gmark-notify-grokbot`.** Posts the same message to a Grok Bot routine webhook, signed with HMAC-SHA256 of `<unix seconds>.<body>` (the current Unix time in seconds, a dot, then the exact JSON body bytes) and sent as `X-Gitomat-Signature: t=<unix seconds>,v1=<hex digest>`. Needs `curl` and `openssl`.

1. Create a routine with a webhook trigger in Grok Bot, and note its webhook address and signing secret.
2. Put them in a file outside the repo, `~/.config/gmark/grokbot.env`, with mode `0600`:
   ```text
   GMARK_GROKBOT_URL=https://example.invalid/grokbot/routine
   GMARK_GROKBOT_SECRET=replace-with-your-secret
   ```
   Or set those two variables in the environment of `gmark serve`, or name another file with `GMARK_GROKBOT_CONFIG`. The file is read as plain `NAME=value` lines, never run.
3. Point `notify.command` at the script and restart `gmark serve`.

Never commit webhook addresses or secrets.

## 3. Rules

1. Read marks only through the gmark MCP tools (`list_marks`, `get_mark`), not by opening mark files directly. Listen to the voice notes at the paths `get_mark` gives. gmark does not transcribe them. Over `/mcp` from another machine you cannot open those paths, so use stdio (or stdio over SSH) if you need the audio.
2. Show a requested visual change straight away as a preview with `propose_preview`. Prefer `css`. A `script` runs once per page load; if the page renders late or redraws, make the script wait for its elements. The overlay loads the script from the gmark server, so it also runs on pages whose Content-Security-Policy blocks `eval` but allows the gmark origin. It runs as the body of a function, so `return` ends it early.
3. Do not change the code, and do not ask the owner to refresh. The page shows new previews within a few seconds by itself.
4. Change the code only when the owner says to apply it, in a voice note on the mark or in chat.
5. To change or undo a preview, propose a new one. Later proposals win, across all marks. Previews stay until their mark is deleted.

## 4. Security

Whoever holds the gmark token can, through `/mcp`, run scripts on the marked pages in the owner's browser. Keep the token private: do not paste it into chat, logs, or files in the repo. If it may have leaked, the owner runs `gmark token rotate` and also checks the stored previews, because rotating does not remove them: each one is listed in its mark's menu and stored as `M-<n>/preview-<k>.json`, and deleting a mark removes its previews.
