import { defineConfig, devices } from '@playwright/test';

const WEB_PORT = Number.parseInt(process.env.E2E_WEB_PORT || '14173', 10);
const BASE_URL = `http://127.0.0.1:${WEB_PORT}`;

/**
 * Playwright E2E configuration for Reqora.
 *
 * Launches the self-contained E2E harness (`scripts/e2e-harness.mjs`) which
 * prepares an isolated PostgreSQL test database, starts the compiled Go API
 * server (using the least-privilege `reqora_app` role and strictly non-prod
 * OAuth stub), runs a loopback Cloudflare Turnstile mock, and serves the real
 * `frontend/build` static SPA under `vercel.json` CSP & security headers.
 */
export default defineConfig({
	testDir: './e2e',
	fullyParallel: false,
	workers: 1,
	retries: process.env.CI ? 1 : 0,
	timeout: 60_000,
	expect: {
		timeout: 15_000
	},
	reporter: process.env.CI
		? [['list'], ['html', { open: 'never', outputFolder: 'playwright-report' }]]
		: [['list']],
	use: {
		baseURL: BASE_URL,
		trace: 'retain-on-failure',
		screenshot: 'only-on-failure',
		video: 'off',
		viewport: { width: 1440, height: 900 }
	},
	projects: [
		{
			name: 'chromium',
			use: { ...devices['Desktop Chrome'] }
		}
	],
	webServer: {
		command: 'node ../scripts/e2e-harness.mjs',
		url: `${BASE_URL}/api/healthz`,
		reuseExistingServer: !process.env.CI && process.env.E2E_REUSE_SERVER === '1',
		timeout: 120_000,
		stdout: 'pipe',
		stderr: 'pipe'
	}
});
