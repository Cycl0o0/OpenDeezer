// @ts-check
import { defineConfig } from 'astro/config';

// Served by GitHub Pages from Cycl0o0/OpenDeezer under the custom domain
// opendeezer.cyclooo.fr, at the root.
export default defineConfig({
  site: 'https://opendeezer.cyclooo.fr',
  trailingSlash: 'ignore',
  build: { assets: 'assets' },
  // The default drops line breaks beside an element, and with them the space
  // between a word and the code or link on the next line.
  compressHTML: true,
});
