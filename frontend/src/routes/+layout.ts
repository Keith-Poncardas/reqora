/**
 * Root SvelteKit load configuration enforcing Pure SPA mode across all routes.
 * Disabling SSR and prerendering guarantees zero server-runtime dependencies
 * when deploying static output via @sveltejs/adapter-static on Vercel.
 */
export const ssr = false;

/**
 * Disable static prerendering so dynamic client routes (/invite/[token],
 * /projects/[id]/*) always resolve through the SPA index.html fallback.
 */
export const prerender = false;
