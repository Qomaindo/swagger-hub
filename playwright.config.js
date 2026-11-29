// Playwright browser tests (npm run e2e). They run against cmd/e2eserver: the real app on a
// throwaway test_e2e_<random> schema in TEST_DATABASE_URL, seeded with the demo data.
// Requires Go, PostgreSQL (TEST_DATABASE_URL in .env) and `npx playwright install chromium`.

const { defineConfig, devices } = require('@playwright/test');
const { BASE_URL, PASSWORD } = require('./e2e/fixtures');

module.exports = defineConfig({
  testDir: 'e2e',
  // The tests share one seeded database, so they run one at a time.
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  timeout: 30_000,
  expect: { timeout: 7_000 },
  reporter: [['list'], ['html', { outputFolder: 'e2e/report', open: 'never' }]],
  outputDir: 'e2e/results',
  globalTeardown: require.resolve('./e2e/teardown.js'),
  use: {
    baseURL: BASE_URL,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } } }],
  webServer: {
    command: 'go run ./cmd/e2eserver',
    url: `${BASE_URL}/healthz`,
    reuseExistingServer: false,
    timeout: 180_000,
    stdout: 'pipe',
    env: { E2E_ADMIN_PASSWORD: PASSWORD, E2E_MAIL_DIR: 'e2e/.mail' },
  },
});
