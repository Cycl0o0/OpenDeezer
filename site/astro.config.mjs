// @ts-check
import { defineConfig } from 'astro/config';

// Served by GitHub Pages from Cycl0o0/OpenDeezer under the custom domain
// opendeezer.cyclooo.fr, at the root.
export default defineConfig({
  site: 'https://opendeezer.cyclooo.fr',
  trailingSlash: 'ignore',
  build: { assets: 'assets' },
});
