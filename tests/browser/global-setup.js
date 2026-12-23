// Builds the gmark binary once for all browser tests.
const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

module.exports = async function globalSetup() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "gmark-browser-bin-"));
  const bin = path.join(dir, "gmark");
  execFileSync("go", ["build", "-o", bin, "./cmd/gmark"], {
    cwd: path.resolve(__dirname, "../.."),
    stdio: "inherit"
  });
  process.env.GMARK_BIN = bin;
  return () => fs.rmSync(dir, { recursive: true, force: true });
};
