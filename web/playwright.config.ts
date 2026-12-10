import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: './e2e',
  timeout: 120_000,
  // One server and one database: the test changes both.
  workers: 1,
  use: {
    baseURL: process.env.E2E_BASE_URL ?? 'http://127.0.0.1:58180',
    // CI uses the Chrome of the runner rather than downloading a browser.
    channel: process.env.E2E_CHANNEL,
    trace: 'retain-on-failure',
  },
});
