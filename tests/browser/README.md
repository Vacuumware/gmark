# Overlay browser tests

Playwright tests for `overlay/gmark.js`, run against the real `gmark` binary. Playwright (Apache-2.0) is a test tool only. It is not a gmark dependency and is not shipped.

The global setup builds `gmark` once with `go build`. Each test then starts its own `gmark serve` with a temporary data directory, plus a small test site on another port, so mark requests are cross-origin as in real use. Touch tests use Chromium touch emulation. Touch drags are sent with the DevTools Protocol command `Input.dispatchTouchEvent`.

## Run

Needs Go and Node. From this directory:

```sh
npm install
PLAYWRIGHT_BROWSERS_PATH=0 npx playwright install chromium-headless-shell
PLAYWRIGHT_BROWSERS_PATH=0 npm test
```

`PLAYWRIGHT_BROWSERS_PATH=0` keeps the browser inside `node_modules/`, which Git ignores. Without it, Playwright stores browsers in `~/.cache/ms-playwright`. Chromium also needs some system libraries; `npx playwright install-deps` lists them, but installs them system-wide.
