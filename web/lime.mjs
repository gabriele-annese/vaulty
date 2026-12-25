import { chromium } from '@playwright/test';
const b = await chromium.launch();
const p = await b.newPage({ viewport: { width: 900, height: 900 } });
await p.goto('http://localhost:5180/informazioni', { waitUntil: 'networkidle' });
const r = await p.evaluate(async () => {
  const c = document.querySelector('canvas');
  const g = c.getContext('2d', { willReadFrequently: true });
  const out = [];
  for (let i = 0; i < 16; i++) {
    await new Promise(r => setTimeout(r, 500));
    const d = g.getImageData(0, 0, c.width, c.height).data;
    let lime = 0;
    for (let j = 0; j < d.length; j += 4) {
      if (d[j+3] > 10 && d[j+1] > 150 && d[j+1] - d[j+2] > 50 && d[j+1] - d[j] > 20) lime++;
    }
    out.push(lime);
  }
  return out;
});
console.log('pixel lime per campione (ogni 0.5s, 8s totali):', r.join(' '));
await b.close();
