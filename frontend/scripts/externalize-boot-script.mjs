import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

/**
 * Externalizes any inline <script> blocks emitted by SvelteKit's static SPA
 * fallback build (build/index.html) into content-hashed external classic scripts
 * under build/_app/.
 *
 * Why classic <script src="..."> instead of type="module":
 * SvelteKit's static bootstrap snippet references document.currentScript.parentElement,
 * which is only populated on classic scripts. Externalizing preserves identical
 * runtime behavior while satisfying strict CSP `script-src 'self'` with zero
 * `'unsafe-inline'` exceptions.
 */
function externalizeBootScripts() {
	const buildDir = resolve(process.cwd(), 'build');
	const indexPath = join(buildDir, 'index.html');
	const appDir = join(buildDir, '_app');

	const html = readFileSync(indexPath, 'utf8');
	const inlineScriptPattern = /<script(?![^>]*\bsrc=)[^>]*>([\s\S]*?)<\/script>/gi;

	let extractedCount = 0;
	const updatedHtml = html.replace(inlineScriptPattern, (_match, scriptBody) => {
		const content = scriptBody.trim();
		if (!content) {
			return '';
		}
		const hash = createHash('sha256').update(content).digest('hex').slice(0, 10);
		const fileName = `spa-boot.${hash}.js`;

		mkdirSync(appDir, { recursive: true });
		writeFileSync(join(appDir, fileName), `${content}\n`, 'utf8');
		extractedCount += 1;

		return `<script src="/_app/${fileName}"></script>`;
	});

	if (inlineScriptPattern.test(updatedHtml)) {
		throw new Error('CSP build guard failed: inline <script> tag remains in build/index.html');
	}

	writeFileSync(indexPath, updatedHtml, 'utf8');
	console.log(
		`[csp-build] Externalized ${extractedCount} inline script(s) in build/index.html for strict script-src 'self' compliance.`
	);
}

externalizeBootScripts();
