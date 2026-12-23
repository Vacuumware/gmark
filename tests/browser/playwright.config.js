// @ts-check
const { defineConfig } = require("@playwright/test");

module.exports = defineConfig({
  testDir: ".",
  testMatch: "*.spec.js",
  globalSetup: "./global-setup.js",
  timeout: 30000,
  reporter: "list",
  use: { browserName: "chromium" }
});
