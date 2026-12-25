// Test fixtures: every test gets its own gmark server (the real binary, with
// a temporary data directory) and its own test site on another port, so mark
// requests are cross-origin as in real use.
const base = require("@playwright/test");
const { execFileSync, spawn } = require("node:child_process");
const fs = require("node:fs");
const http = require("node:http");
const net = require("node:net");
const os = require("node:os");
const path = require("node:path");

const PAGES = path.join(__dirname, "pages");

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.on("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const { port } = srv.address();
      srv.close(() => resolve(port));
    });
  });
}

// startSite serves tests/browser/pages, with {{GMARK}} replaced by the gmark
// server's base URL. csp.html comes with a Content-Security-Policy that
// blocks inline styles and eval, as strict sites send; strict.html comes with
// Gitomat's policy, which also has no media-src.
function startSite(getGmarkBase) {
  const server = http.createServer((req, res) => {
    const name = path.basename(new URL(req.url, "http://x").pathname.slice(1) || "index.html");
    const file = path.join(PAGES, name);
    if (!fs.existsSync(file)) {
      res.writeHead(404).end("not found");
      return;
    }
    const body = fs.readFileSync(file, "utf8").replaceAll("{{GMARK}}", getGmarkBase());
    const headers = { "Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-store" };
    if (name === "csp.html") {
      headers["Content-Security-Policy"] = `style-src 'self'; script-src 'self' ${getGmarkBase()}`;
    }
    if (name === "strict.html") {
      headers["Content-Security-Policy"] =
        "default-src 'none'; img-src 'self'; style-src 'self'; form-action 'self'; frame-ancestors 'none'; " +
        `script-src ${getGmarkBase()}; connect-src ${getGmarkBase()}`;
    }
    res.writeHead(200, headers);
    res.end(body);
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const port = server.address().port;
      resolve({
        origin: `http://127.0.0.1:${port}`,
        // The same site under a host name mapped to 127.0.0.1, which is not a
        // secure context (playwright.config.js).
        insecureOrigin: `http://gmark-insecure.test:${port}`,
        close: () => server.close()
      });
    });
  });
}

async function waitForServer(url, proc) {
  for (let i = 0; i < 100; i++) {
    if (proc.exitCode !== null) throw new Error(`gmark serve exited with ${proc.exitCode}`);
    try {
      const res = await fetch(url);
      if (res.ok) return;
    } catch {
      // Not listening yet.
    }
    await new Promise((r) => setTimeout(r, 50));
  }
  throw new Error(`gmark serve did not start at ${url}`);
}

// gmarkCLI runs a gmark command. Options for execFileSync, such as input,
// may come before the arguments.
function gmarkCLI(dataDir, ...args) {
  const options = typeof args[0] === "object" ? args.shift() : {};
  return execFileSync(process.env.GMARK_BIN, [...args, "--data", dataDir], { encoding: "utf8", ...options });
}

function tokenFromLinks(out) {
  const m = /#gmark=([A-Za-z0-9_-]{43})/.exec(out);
  if (!m) throw new Error("no enable link in output");
  return m[1];
}

const test = base.test.extend({
  // gmConfig holds extra config.json fields, set with test.use({ gmConfig: {...} }).
  gmConfig: [{}, { option: true }],
  gm: async ({ gmConfig }, use) => {
    let gmarkBase = "";
    const site = await startSite(() => gmarkBase);
    const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "gmark-browser-data-"));
    const port = await freePort();
    gmarkBase = `http://127.0.0.1:${port}`;
    fs.writeFileSync(
      path.join(dataDir, "config.json"),
      JSON.stringify({ listen: `127.0.0.1:${port}`, origins: [site.origin, site.insecureOrigin], ...gmConfig })
    );
    const token = tokenFromLinks(gmarkCLI(dataDir, "link"));
    const proc = spawn(process.env.GMARK_BIN, ["serve", "--data", dataDir], { stdio: ["ignore", "ignore", "pipe"] });
    let stderr = "";
    proc.stderr.on("data", (d) => (stderr += d));
    await waitForServer(`${gmarkBase}/gmark.js`, proc);

    const marksDir = path.join(dataDir, "marks");
    const gm = {
      origin: site.origin,
      base: gmarkBase,
      token,
      dataDir,
      // url returns the site URL for a page, with an enable fragment if tok is given.
      url: (page = "index.html", tok) => `${site.origin}/${page}${tok ? `#gmark=${tok}` : ""}`,
      insecureUrl: (page = "index.html", tok) => `${site.insecureOrigin}/${page}${tok ? `#gmark=${tok}` : ""}`,
      rotate: () => tokenFromLinks(gmarkCLI(dataDir, "token", "rotate")),
      // marks returns the saved mark files, ordered by number.
      marks: () =>
        fs
          .readdirSync(marksDir)
          .filter((f) => /^M-[1-9][0-9]*\.json$/.test(f))
          .sort((a, b) => parseInt(a.slice(2)) - parseInt(b.slice(2)))
          .map((f) => JSON.parse(fs.readFileSync(path.join(marksDir, f), "utf8"))),
      markFile: (id) => fs.readFileSync(path.join(marksDir, `${id}.json`), "utf8"),
      // voiceFiles returns the voice note file names in a mark's folder.
      voiceFiles: (id) => {
        const dir = path.join(marksDir, id);
        return fs.existsSync(dir) ? fs.readdirSync(dir).filter((f) => f.startsWith("voice-")).sort() : [];
      },
      // entries returns every name in the marks directory.
      entries: () => (fs.existsSync(marksDir) ? fs.readdirSync(marksDir).sort() : []),
      deleteMark: (id) => fs.rmSync(path.join(marksDir, `${id}.json`)),
      // mcp calls one tool through `gmark mcp` on stdio, as an agent would,
      // and returns the result text. A tool error throws.
      mcp: (name, args) => {
        const call = { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: args } };
        const out = gmarkCLI(dataDir, { input: JSON.stringify(call) + "\n" }, "mcp");
        const { result } = JSON.parse(out.trim().split("\n")[0]);
        if (!result || result.isError) throw new Error(`${name}: ${out}`);
        return result.content[0].text;
      },
      stderr: () => stderr
    };
    await use(gm);

    proc.kill();
    site.close();
    fs.rmSync(dataDir, { recursive: true, force: true });
  }
});

module.exports = { test, expect: base.expect };
