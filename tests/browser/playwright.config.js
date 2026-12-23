// @ts-check
const { defineConfig } = require("@playwright/test");

module.exports = defineConfig({
  testDir: ".",
  testMatch: "*.spec.js",
  globalSetup: "./global-setup.js",
  timeout: 30000,
  reporter: "list",
  use: {
    browserName: "chromium",
    launchOptions: {
      args: [
        // Recording works without a microphone and without a permission prompt.
        "--use-fake-ui-for-media-stream",
        "--use-fake-device-for-media-stream",
        // A host name that is not a secure context, unlike localhost and 127.0.0.1.
        "--host-resolver-rules=MAP gmark-insecure.test 127.0.0.1"
      ]
    }
  }
});
