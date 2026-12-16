import { defineConfig, devices } from '@playwright/test';

// Browser tests of the admin (docs/accessibility.md, "Automated checks in
// CI"). e2e/global-setup.ts builds the reference app in app/, gives it a
// fresh SQLite database with the sample content and a test admin in a
// temporary directory, and serves it on a free port; the tests read that
// address from PANNIER_E2E_URL. The admin under test is the one embedded in
// the binary, so run `npm run build` first after changing admin/src.
//
//   npm run test:e2e                      every project
//   npm run test:e2e -- --project=dark    one of them
const desktop = { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 } };

export default defineConfig({
    testDir: 'e2e',
    testMatch: '**/*.e2e.ts',
    globalSetup: './e2e/global-setup.ts',
    fullyParallel: true,
    forbidOnly: !!process.env.CI,
    retries: process.env.CI ? 1 : 0,
    reporter: process.env.CI ? [['github'], ['list']] : 'list',
    timeout: 30_000,
    use: {
        storageState: 'e2e/.state/admin.json',
        trace: 'retain-on-failure',
    },
    projects: [
        { name: 'light', use: { ...desktop, colorScheme: 'light' } },
        { name: 'dark', use: { ...desktop, colorScheme: 'dark' }, testMatch: 'axe.e2e.ts' },
        // WCAG 1.4.10 Reflow: 320 CSS px wide.
        {
            name: 'narrow',
            use: { ...desktop, colorScheme: 'light', viewport: { width: 320, height: 640 } },
            testMatch: 'axe.e2e.ts',
        },
    ],
});
