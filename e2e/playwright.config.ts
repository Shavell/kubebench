import { defineConfig, devices } from '@playwright/test'

// Chromium only. The browser comes from the local Playwright cache; nothing is downloaded.
export default defineConfig({
  testDir: '.',
  testMatch: '*.spec.ts',
  outputDir: 'test-output',
  globalSetup: './global-setup.ts',
  // The wrapper needs the run passwords to scrub the report before cleanup.
  globalTeardown: process.env.E2E_WRAPPER === '1' ? undefined : './global-teardown.ts',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 90_000,
  expect: { timeout: 15_000 },
  reporter: [['list'], ['json', { outputFile: 'results.json' }]],
  use: {
    baseURL: process.env.KUBEBENCH_URL,
    actionTimeout: 15_000,
    trace: 'off',
    screenshot: 'off',
    viewport: { width: 1440, height: 900 },
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
})
