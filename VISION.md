# gmark — Vision

## North Star
gmark is a minimal, MIT-licensed, free and open-source tool for pointing at things on a web page during development. You tap an element or draw a box around an area, on your phone or desktop, and the mark is handed to an agent. You can say what you want in a voice note on the mark, or tell the agent in chat. gmark records *where* you pointed and keeps your voice notes; it does not transcribe them.

## Core Philosophy

- **Point, don't annotate.** A mark is a place on a page, not a comment. There is no text box on the page. A mark can carry voice notes; you explain the rest to the agent in chat.
- **Two gestures, nothing in the way.** Tap or click selects an element; drag draws a box. After selecting or drawing, you confirm or cancel the draft. One small corner button holds the controls and hides while you select or draw. Numbered marks stay visible on the page but never block taps, clicks, or drawing, except their small number badge, which opens the mark's menu.
- **Development only, gone before release.** The overlay is one plain JavaScript file, loaded by one external `<script>` tag on development builds and dropped before release. No build step, no dependencies, no TypeScript, no WebAssembly.
- **Enough context for an agent.** Each mark gets an ID and records enough about the page, the selected element or drawn box, and the browser and screen to help an agent find that place in the code.
- **Plain files, small server, zero lock-in.** One small Go server serves the script and stores each mark as a plain file. The reviewed site only includes the script from that server. Marks can be read, copied, backed up, or deleted with ordinary tools.
- **Simple, explicit, reasonably secure.** The server prints a link containing a secret token; opening it enables the overlay. Only listed site origins are accepted, and the token can be rotated. For now, gmark is meant to be used over Tailscale only, not on the public internet.
- **Agents pick up marks their own way.** A configurable command can run when a new mark arrives, to alert an agent or do anything else. A small MCP server lets an agent list, read, and delete marks, and propose previews. It runs over stdio, and also at `/mcp` on the gmark server, which always requires the token.
- **Nothing hidden.** Behaviour is explicit and visible. gmark does only what you asked or configured, and never acts on its own behind your back.

## Permanent Non-Goals
- **Never a production feature.** gmark is not shipped to end users and is not analytics, session replay, or a customer feedback widget.
- **Never a typed-comment tool.** No typed comments, text boxes, or threads on the page. A mark can carry voice notes; discussion otherwise happens in chat with the agent.
- **Never a page editor or design tool.** gmark never changes the page on its own and never edits the page's code. It only shows previews the agent proposes for a mark through MCP, in the browser, until the mark is deleted.
- **Never a client build pipeline or framework.** The overlay stays plain JavaScript with no build step and no dependencies.
- **Never a hosted service or vendor platform.** gmark is self-hosted and stores plain files you own.

## Deferred, Not Rejected
- **Screenshots of marks.** Phone browsers cannot take screenshots from JavaScript. Later, the server could optionally render the page headless at the recorded viewport. Not needed for the first working version.
- **Exposure beyond Tailscale.** Public or other network access can be reconsidered later.
