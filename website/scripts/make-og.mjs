// Renders public/og.png, the image link previews show. Run it after changing
// the logo or tagline: node scripts/make-og.mjs
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import sharp from 'sharp';

const cog = readFileSync(new URL('../src/assets/logo.svg', import.meta.url), 'utf8').match(/<path[^>]+d="([^"]+)"/)[1];
const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630" viewBox="0 0 1200 630">
  <defs>
    <radialGradient id="glow" cx="18%" cy="30%" r="60%">
      <stop offset="0" stop-color="#e0722f" stop-opacity="0.35"/>
      <stop offset="1" stop-color="#e0722f" stop-opacity="0"/>
    </radialGradient>
    <linearGradient id="txt" x1="0" x2="1">
      <stop offset="0" stop-color="#ff9b5c"/><stop offset="0.5" stop-color="#e0722f"/><stop offset="1" stop-color="#f4b26f"/>
    </linearGradient>
  </defs>
  <rect width="1200" height="630" fill="#0b0d10"/>
  <rect width="1200" height="630" fill="url(#glow)"/>
  <g transform="translate(860 150) scale(5.4)" opacity="0.13"><path fill-rule="evenodd" fill="#e0722f" d="${cog}"/></g>
  <g transform="translate(88 92) scale(1.25)"><path fill-rule="evenodd" fill="#e0722f" d="${cog}"/><circle cx="32" cy="32" r="3.2" fill="#e0722f"/></g>
  <text x="182" y="148" font-family="Helvetica Neue, Arial, sans-serif" font-size="46" font-weight="700" fill="#e8ecf1">Cogwheel</text>
  <text x="88" y="330" font-family="Helvetica Neue, Arial, sans-serif" font-size="78" font-weight="800" fill="#e8ecf1" letter-spacing="-2">Laravel's productivity.</text>
  <text x="88" y="420" font-family="Helvetica Neue, Arial, sans-serif" font-size="78" font-weight="800" fill="url(#txt)" letter-spacing="-2">Go's speed.</text>
  <text x="88" y="520" font-family="Helvetica Neue, Arial, sans-serif" font-size="30" fill="#9aa5b1">A batteries-included web framework for Go · v1.0</text>
</svg>`;
await sharp(Buffer.from(svg)).png().toFile(fileURLToPath(new URL('../public/og.png', import.meta.url)));
console.log('wrote public/og.png');
