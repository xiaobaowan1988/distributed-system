// Render an SVG to a PNG at 2x: node scripts/render_png.js in.svg out.png
const { chromium } = require('playwright');
const fs = require('fs');
(async () => {
  const [src, dst] = process.argv.slice(2);
  const svg = fs.readFileSync(src, 'utf8');
  const w = +svg.match(/width="(\d+)"/)[1], h = +svg.match(/height="(\d+)"/)[1];
  const b = await chromium.launch();
  const p = await b.newPage({ viewport: { width: w, height: h }, deviceScaleFactor: 2 });
  await p.setContent(`<html><body style="margin:0">${svg}</body></html>`);
  await p.screenshot({ path: dst, clip: { x: 0, y: 0, width: w, height: h } });
  await b.close();
})();
