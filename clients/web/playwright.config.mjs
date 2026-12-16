// Screenshot tests of the web dashboard, against the demo deck (e2e/deck.mjs).
// The baselines in e2e/baselines are made on the CI image (ubuntu, the
// browser Playwright installs): a screenshot from another system differs in
// font rendering, so compare there. See docs/frontend.md.
import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: 'e2e',
  globalSetup: './e2e/global-setup.mjs',
  snapshotPathTemplate: '{testDir}/baselines/{projectName}/{arg}{ext}',
  fullyParallel: true,
  workers: process.env.CI ? 2 : undefined,
  retries: 0,
  forbidOnly: !!process.env.CI,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  timeout: 60_000,
  expect: {
    // Not one pixel may change. A pixel counts as changed when its colour
    // moves by more than the default threshold: the browser's anti-aliasing of
    // icons and scaled images wobbles by a shade from run to run.
    toHaveScreenshot: { maxDiffPixels: 0, animations: 'disabled', caret: 'hide', scale: 'css' },
  },
  use: {
    browserName: 'chromium',
    locale: 'en-US',
    timezoneId: 'UTC',
    colorScheme: 'dark',
    deviceScaleFactor: 1,
    // The same pixels every time: no partial or GPU raster, one colour
    // profile, plain anti-aliased text.
    launchOptions: {
      args: ['--force-color-profile=srgb', '--disable-partial-raster', '--disable-gpu-rasterization',
        '--disable-skia-runtime-opts', '--font-render-hinting=none', '--disable-lcd-text', '--disable-font-subpixel-positioning',
        '--run-all-compositor-stages-before-draw', '--disable-checker-imaging'],
    },
  },
  projects: [
    { name: 'w1440', use: { viewport: { width: 1440, height: 900 } } },
    { name: 'w1024', use: { viewport: { width: 1024, height: 768 } } },
    // The menu bar app's Settings window: 960 by 660, the page in its web view
    // (the user agent tells the page it sits in the app).
    { name: 'settings', use: { viewport: { width: 960, height: 660 }, userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) AgentsDeckApp/macos' } },
  ],
});
