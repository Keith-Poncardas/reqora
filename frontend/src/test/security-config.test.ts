import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

const frontendRoot = process.cwd();

describe('Static security assets, tokens & Vercel CSP configuration', () => {
	it('configures Disallow-all robots.txt', () => {
		const robots = readFileSync(resolve(frontendRoot, 'static/robots.txt'), 'utf8').trim();
		expect(robots).toBe('User-agent: *\nDisallow: /');
	});

	it('provides adaptive light/dark geometric Reqora favicon.svg', () => {
		const favicon = readFileSync(resolve(frontendRoot, 'static/favicon.svg'), 'utf8');
		expect(favicon).toContain('viewBox="0 0 24 24"');
		expect(favicon).toContain('@media (prefers-color-scheme: dark)');
		expect(favicon).toContain('width="20" height="20" rx="5"');
	});

	it('loads external pre-paint theme-init.js in app.html with zero inline scripts or external CDNs', () => {
		const appHtml = readFileSync(resolve(frontendRoot, 'src/app.html'), 'utf8');
		expect(appHtml).toContain('<script src="/theme-init.js"></script>');
		expect(appHtml).toContain('<link rel="icon" type="image/svg+xml" href="/favicon.svg" />');
		expect(appHtml).toContain('<meta name="robots" content="noindex, nofollow, noarchive" />');
		expect(appHtml).not.toMatch(/https?:\/\//i);
		expect(appHtml).not.toMatch(/<script(?![^>]*\bsrc=)[^>]*>/i);
	});

	it('renders a minimal html.dark-aware Reqora boot loader with reduced-motion and smooth exit in app.html', () => {
		const appHtml = readFileSync(resolve(frontendRoot, 'src/app.html'), 'utf8');
		expect(appHtml).toContain('id="reqora-boot-loader"');
		expect(appHtml).toContain('html.dark');
		expect(appHtml).toContain('reqora-boot-bar');
		expect(appHtml).toContain('reqora-boot-loader-exit');
		expect(appHtml).toContain('@media (prefers-reduced-motion: reduce)');
		expect(appHtml).toContain('viewBox="0 0 24 24"');
		expect(appHtml).not.toContain('<img src="/favicon.svg"');
		expect(appHtml).not.toContain('Loading Reqora…');
	});

	it('configures vercel.json /api/* proxy rewrite, SPA fallback, and strict security headers', () => {
		const vercel = JSON.parse(readFileSync(resolve(frontendRoot, 'vercel.json'), 'utf8')) as {
			outputDirectory: string;
			rewrites: Array<{ source: string; destination: string }>;
			headers: Array<{ source: string; headers: Array<{ key: string; value: string }> }>;
		};

		expect(vercel.outputDirectory).toBe('build');
		expect(vercel.rewrites.length).toBeGreaterThanOrEqual(2);
		expect(vercel.rewrites[0].source).toBe('/api/:path*');
		expect(vercel.rewrites[0].destination).toMatch(/^https:\/\/.+\/api\/:path\*$/);
		expect(vercel.rewrites[1].destination).toBe('/index.html');

		const headerMap = new Map(vercel.headers[0].headers.map((h) => [h.key, h.value]));
		const csp = headerMap.get('Content-Security-Policy') ?? '';
		expect(csp).toContain("default-src 'self'");
		expect(csp).toContain("script-src 'self' https://challenges.cloudflare.com");
		expect(csp).toContain('frame-src https://challenges.cloudflare.com');
		expect(csp).not.toMatch(/script-src[^;]*'unsafe-inline'/);
		expect(csp).not.toMatch(/script-src[^;]*'unsafe-eval'/);
		expect(csp).toContain("font-src 'self'");
		expect(csp).toContain("frame-ancestors 'none'");
		expect(csp).toContain("object-src 'none'");

		expect(headerMap.get('Strict-Transport-Security')).toContain('max-age=31536000');
		expect(headerMap.get('X-Content-Type-Options')).toBe('nosniff');
		expect(headerMap.get('X-Frame-Options')).toBe('DENY');
		expect(headerMap.get('Referrer-Policy')).toBe('strict-origin-when-cross-origin');
		expect(headerMap.get('Permissions-Policy')).toContain('camera=()');
		expect(headerMap.get('X-Robots-Tag')).toBe('noindex, nofollow, noarchive');
	});

	it('defines Light, Dark, all 6 workflow status tokens, and prefers-reduced-motion in app.css', () => {
		const appCss = readFileSync(resolve(frontendRoot, 'src/app.css'), 'utf8');
		expect(appCss).toContain("@import '@fontsource-variable/inter';");
		expect(appCss).toContain("@import '@fontsource-variable/jetbrains-mono';");
		expect(appCss).toContain('@media (prefers-reduced-motion: reduce)');
		for (const status of [
			'submitted',
			'under-review',
			'in-progress',
			'ready-for-testing',
			'completed',
			'declined'
		]) {
			expect(appCss).toContain(`--status-${status}-bg:`);
			expect(appCss).toContain(`--status-${status}-text:`);
			expect(appCss).toContain(`--status-${status}-dot:`);
			expect(appCss).toContain(`--status-${status}-border:`);
		}
	});

	it('guarantees zero inline <script> tags in built SPA index.html when build output exists', () => {
		const builtIndexPath = resolve(frontendRoot, 'build/index.html');
		if (!existsSync(builtIndexPath)) {
			return;
		}
		const builtHtml = readFileSync(builtIndexPath, 'utf8');
		expect(builtHtml).not.toMatch(/<script(?![^>]*\bsrc=)[^>]*>/i);
		expect(builtHtml).toContain('<script src="/theme-init.js"></script>');
		const bootMatch = builtHtml.match(/<script src="(\/_app\/spa-boot\.[a-f0-9]+\.js)"><\/script>/);
		expect(bootMatch).not.toBeNull();
		if (bootMatch) {
			const bootAssetPath = resolve(frontendRoot, `build${bootMatch[1]}`);
			expect(existsSync(bootAssetPath)).toBe(true);
		}
	});
});
