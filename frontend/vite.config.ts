import { resolve } from 'node:path';
import adapter from '@sveltejs/adapter-static';
import tailwindcss from '@tailwindcss/vite';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig, type Plugin } from 'vite';
import { defineConfig as defineVitestConfig, mergeConfig } from 'vitest/config';

const apiProxyTarget = process.env.VITE_API_PROXY_TARGET || 'http://localhost:8080';

/**
 * Dev-only helper ensuring `@tailwindcss/vite` re-scans `src/app.css` whenever
 * Svelte or TypeScript files add new utility classes under Vite 8 on Windows.
 * Has zero effect on production builds or Vitest runs.
 */
function tailwindDevHmrSync(): Plugin {
	const appCssPath = resolve(import.meta.dirname, 'src/app.css').replace(/\\/g, '/');
	return {
		name: 'reqora-tailwind-dev-hmr-sync',
		apply: 'serve',
		handleHotUpdate({ file, modules, server }) {
			const normalized = file.replace(/\\/g, '/');
			if (!normalized.endsWith('.svelte') && !normalized.endsWith('.ts')) {
				return;
			}
			const cssMods = server.moduleGraph.getModulesByFile(appCssPath);
			if (!cssMods || cssMods.size === 0) {
				return;
			}
			for (const mod of cssMods) {
				server.moduleGraph.invalidateModule(mod);
			}
			return [...modules, ...cssMods];
		}
	};
}

/**
 * Vite, SvelteKit 3 pure SPA, and Vitest configuration for Reqora.
 *
 * Configures @sveltejs/adapter-static with fallback "index.html" for Vercel
 * static deployment, mirrors Vercel's same-origin /api/* rewrite proxy during
 * local development, maps the $lib alias for shadcn-svelte compatibility, and
 * enables Svelte 5 browser mount conditions inside Vitest jsdom suites.
 */
export default mergeConfig(
	defineConfig({
		plugins: [
			tailwindcss(),
			tailwindDevHmrSync(),
			sveltekit({
				adapter: adapter({
					pages: 'build',
					assets: 'build',
					fallback: 'index.html',
					precompress: false,
					strict: true
				})
			})
		],
		server: {
			port: 5173,
			strictPort: false,
			proxy: {
				'/api': {
					target: apiProxyTarget,
					changeOrigin: true,
					ws: true
				}
			}
		},
		build: {
			// Emit all self-hosted woff2 font subsets as same-origin files so
			// vercel.json's strict `font-src 'self'` CSP never blocks inlined data: fonts.
			assetsInlineLimit: 0
		},
		resolve: {
			alias: {
				$lib: resolve(import.meta.dirname, 'src/lib')
			},
			...(process.env.VITEST ? { conditions: ['browser'] } : {})
		}
	}),
	defineVitestConfig({
		test: {
			environment: 'jsdom',
			globals: true,
			setupFiles: ['./src/test/setup.ts'],
			include: ['src/**/*.{test,spec}.{js,ts}']
		}
	})
);
