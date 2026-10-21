import { defineConfig, loadEnv } from 'vite-plus';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import adapter from '@sveltejs/adapter-cloudflare';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
function origin(value: string) {
  const url = new URL(value);
  if (
    !['http:', 'https:'].includes(url.protocol) ||
    url.pathname !== '/' ||
    url.search ||
    url.hash ||
    url.username ||
    url.password
  )
    throw new Error('API/Web URL must be an HTTP(S) origin');
  return url.origin;
}
export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), 'PUBLIC_');
  const api = origin(env.PUBLIC_API_BASE_URL || 'http://localhost:8080');
  const web = origin(env.PUBLIC_WEB_ORIGIN || 'http://localhost:5173');
  return {
    fmt: { singleQuote: true },
    define: {
      'import.meta.env.PUBLIC_API_BASE_URL': JSON.stringify(api),
      'import.meta.env.PUBLIC_WEB_ORIGIN': JSON.stringify(web),
    },
    plugins: [
      tailwindcss(),
      sveltekit({
        preprocess: vitePreprocess(),
        adapter: adapter(),
        csp: {
          mode: 'hash',
          directives: {
            'default-src': ['self'],
            'script-src': ['self'],
            'style-src': ['self', 'unsafe-inline'],
            'connect-src': ['self', api as `${string}://${string}.${string}`],
            'media-src': ['self', 'blob:'],
            'object-src': ['none'],
            'base-uri': ['self'],
            'frame-ancestors': ['none'],
          },
        },
      }),
    ],
  };
});
