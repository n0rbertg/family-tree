// Browser tests: Chromium headless shell only, Hungarian locale, a desktop
// and a phone window. They run inside the builder (`make e2e`), never on the
// host: the real server binary behind a stand-in for nginx, over HTTPS on the
// site's host names (e2e/site/standin.mjs, e2e/support/app.ts).
//
// Results go to $E2E_OUT: report.json (Playwright), screenshots/,
// measurements/, server-logs/.
import { defineConfig, devices } from '@playwright/test';
import {
  CONTROL_PORT,
  CONTROL_URL,
  HOSTS,
  ORIGIN,
  TLS_PORT,
  hostResolverRules,
} from './e2e/support/settings';

const out = process.env.E2E_OUT ?? 'test-results';

export default defineConfig({
  testDir: 'e2e',
  outputDir: `${out}/artifacts`,
  // One test at a time: some specs measure time, and the application under
  // test is one server that every test starts afresh.
  fullyParallel: false,
  workers: 1,
  forbidOnly: true,
  retries: 0,
  timeout: 60_000,
  reporter: [['list'], ['json', { outputFile: `${out}/report.json` }]],
  use: {
    baseURL: ORIGIN,
    locale: 'hu-HU',
    timezoneId: 'Europe/Budapest',
    trace: 'off',
    video: 'off',
    screenshot: 'only-on-failure',
    // The stand-in's certificate is made at start and signed by nobody.
    ignoreHTTPSErrors: true,
    launchOptions: {
      args: [
        // The builder gives /dev/shm only a few MB.
        '--disable-dev-shm-usage',
        hostResolverRules(),
      ],
    },
  },
  projects: [
    {
      name: 'desktop',
      use: { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 } },
    },
    {
      name: 'phone',
      use: { ...devices['Pixel 7'], viewport: { width: 390, height: 844 } },
    },
  ],
  webServer: {
    command: 'node e2e/site/standin.mjs',
    url: `${CONTROL_URL}/healthz`,
    reuseExistingServer: false,
    stdout: 'pipe',
    stderr: 'pipe',
    timeout: 30_000,
    gracefulShutdown: { signal: 'SIGTERM', timeout: 10_000 },
    env: {
      E2E_HOSTS: HOSTS.join(','),
      E2E_TLS_PORT: String(TLS_PORT),
      E2E_CONTROL_PORT: String(CONTROL_PORT),
      E2E_OUT: out,
    },
  },
});
