# 0002 — Voice Notes, Draft Controls, and Agent Previews Intent

Scope approved by HC on 23 Dec 2026. Builds on `specs/0001-first-version/`.

## Goal
Make marking faster on the phone. You mark a spot, optionally say what you want right there in a voice note, and confirm or cancel before anything is saved. Later you can add more voice notes to a mark or delete it from the page. The agent can show proposed changes on the page as previews, and those previews stay until the mark is deleted.

## Users & Operating Model
Unchanged from 0001: one owner, their own development site, gmark over Tailscale only, and any agent the owner works with.

The loop:
1. The owner taps the plus, then taps an element or draws a box. This makes a **draft**; nothing is saved yet.
2. Optionally, the owner records one or more voice notes on the draft.
3. The owner taps the check. gmark saves the mark with its voice notes and runs the notify command.
4. The agent reads the mark through MCP and listens to the voice notes (gmark does not transcribe).
5. If the owner asked for a visual change, the agent shows it straight away as a **preview** with `propose_preview`. The overlay shows it on the page within a few seconds, without a reload.
6. The owner tells the agent "apply it", in a new voice note on the mark or in chat. Only then does the agent change the code.
7. The owner deletes the mark from its menu, or the agent deletes it. Its voice notes and previews go with it.

## Core Capabilities
1. **Draft, then confirm**: after drawing, the draft shows cancel, record, and check. Nothing is saved until the check is tapped. Cancel throws the draft and its recordings away.
2. **Voice notes**: tap to record, tap to stop. Audio is stored unchanged as plain files next to the mark, up to 50 MiB per note.
3. **Saved-mark menu**: tapping a mark's number badge opens its menu: its voice notes, the agent's previews, record another note, delete the mark, close.
4. **Agent previews**: a new MCP tool, `propose_preview`, stores a numbered proposal with the mark. The overlay applies new proposals within about two seconds and reapplies all of them on every page load, in the order they were proposed.
5. **Network MCP**: `gmark serve` also offers the MCP tools at `/mcp` (Streamable HTTP), always with the token.
6. **Notify on voice notes**: a new voice note on a saved mark runs the notify command again. Notifications only say what is new and name the mark, and the agent checks it through MCP. They never carry marked texts, the page URL, or the title.
7. **Agent setup docs**: `AGENTS-SETUP.md`, a generic example notify script `examples/gmark-notify`, and a Grok Bot example `examples/gmark-notify-grokbot`. Agents read marks through the gmark MCP tools, not by opening mark files.

## How This Fits the Vision
- **No typed comments.** There is still no text box or thread on the page. A mark can carry voice notes, which gmark stores but does not transcribe or interpret.
- **Not a page editor.** gmark never decides on a change, and never edits the page's source code or files. Previews show only what the agent proposed for a mark, only in the browser, only on that mark's page, and only until the mark is deleted. Nothing gmark does on its own changes the page. The overlay's own controls still never touch the page.
- **Nothing hidden.** Proposals are plain files that the owner can read. Every preview is listed in the mark's menu.
- **Security by default.** Previews can include scripts, and `/mcp` uses the same token as the browser. So the token now also lets an MCP client run scripts on the marked pages in the owner's browser. HC chose one shared token; the spec (§10), `AGENTS-SETUP.md`, and the README say this plainly so the owner can guard the token accordingly.

The wording changes to `VISION.md` and `AGENTS.md` are their own ticket (plan, ticket 1), approved by HC on 23 Dec 2026.

## Out of Scope
- Transcription, speech recognition, or any processing of audio.
- Typed comments, text boxes, or threads on the page.
- Approve or reject buttons for previews. The owner tells the agent.
- Removing a single voice note or a single preview. They go when the mark is deleted.
- Resize handles on a draft.
- Full DOM snapshots. Marks keep the small snapshot from 0001.
- A new command. Network MCP is part of `gmark serve`.
- Any change to how the token works, apart from `/mcp` always requiring it.

## Success Criteria
1. On an Android phone (over Tailscale Serve HTTPS) and on a desktop browser, the owner can draw a mark, record a voice note, and confirm it. Cancel leaves nothing on the server.
2. Check and cancel are greyed out while recording or finishing a recording. The buttons use the agreed colours.
3. Tapping a saved mark's badge opens its menu at the top or bottom of the screen, away from the badge. A voice note can be added, and the mark can be deleted from there.
4. Deleting a mark, from the menu or with `delete_mark`, removes its voice notes and previews.
5. A preview proposed with `propose_preview` appears on an open page within about two seconds, and again after a reload. Previews apply in the order they were proposed, across all marks, so an open page and a reloaded page always look the same.
6. `/mcp` works with an MCP client over HTTP and rejects requests without the token, even with `"require_token": false`.
7. A new mark and a new voice note each run the notify command once. The example scripts send only the §7 JSON, which carries just the event and the mark ID.
8. A save, voice note, or delete whose result the server could not confirm is shown as "not confirmed", never as failed, and the overlay reloads the marks so the owner sees what was actually stored.
9. `go test ./...`, `go vet ./...`, and `gofmt -l .` pass, and the overlay passes its browser tests, including touch and mouse.
