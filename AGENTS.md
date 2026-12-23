# gmark — Agent Instructions

## What This Repo Is
gmark is a minimal, MIT-licensed, free and open-source, development-only UI marking tool. You tap an element or draw a box on a web page, and the mark is handed to an agent. See `VISION.md`.

## Parts
- **Overlay**: one plain JavaScript file with its CSS inside it. It is served to development builds as one external `<script>`.
- **Server**: one small Go program that serves the overlay, stores marks with their voice notes and previews, checks the token and origins, runs the notify command, and offers the MCP tools over stdio and at `/mcp`.

## Core Principles
- **Minimal & boring**: Keep code small, readable, and easy to audit. Prefer the standard library over packages, and plain solutions over clever ones.
- **Overlay rules**: Plain JavaScript only. No build step, no bundler, no transpiler, no dependencies, no TypeScript, no WebAssembly, no frameworks. The overlay must not change the host page's own content, layout, or behaviour, except to show previews the agent proposed for a mark, and its own elements must not pick up the page's styles.
- **Server rules**: Go standard library only (`net/http`, `encoding/json`, `os/exec`, `embed`, and so on). Add a Go dependency only with explicit owner approval.
- **License hygiene**: MIT license. Any owner-approved Go dependency must be MIT, BSD, Apache-2.0, or ISC licensed.
- **Plain-file state, zero lock-in**: Marks, config, and the token live in human- and agent-readable plain files. No databases. Files can be read, copied, backed up, or deleted with ordinary tools.
- **One data path**: HTTP endpoints, MCP tools, and any other access to marks use the same internal functions for reading, writing, and deleting marks.
- **Nothing hidden**: No silent background behaviour, automatic cleanup, or hidden defaults that change stored data. Anything automatic must be configured explicitly by the owner and described in the docs.
- **Security by default**: Never log or store the token in mark files. Compare tokens in constant time. By default, every endpoint that reads, writes, or deletes marks requires the token; it is not required only when the owner explicitly sets `"require_token": false` in `config.json`. In both modes, mark requests from browsers are accepted only from listed origins. `/mcp` always requires the token, even with `"require_token": false`. Keep the server simple, but do not weaken these checks.
- **Readable code, state-only comments**: Write clean, self-explanatory Go and JavaScript. Comments explain only current state and non-obvious "why" — never restate obvious code, and never include chat or code-evolution history.
- **Plain-English docs**: Documentation is short and in plain English.

## Workflow
1. Read `VISION.md`, `AGENTS.md`, and the relevant `specs/<id>-<slug>/intent.md`, `spec.md`, and `plan.md` before changing code.
2. Non-trivial changes follow `intent.md` → `spec.md` → `plan.md` under `specs/<id>-<slug>/`.
3. Write tests for every new feature and bug fix.
4. Never merge to `main`, make the repository public, publish releases, or change infrastructure or DNS without explicit owner approval.

## Protected Paths
Do not modify these without explicit owner approval:
- `VISION.md`
- `AGENTS.md`
- `LICENSE`
- `.gitomat/`

## Verification Before Completion
Run and report fresh output before claiming work is done:
- `go test ./...`, `go vet ./...`, and `gofmt -l .` (must return empty), once Go code exists.
- The overlay checks named in the current spec, including a real browser test on touch and mouse where the spec requires it.
