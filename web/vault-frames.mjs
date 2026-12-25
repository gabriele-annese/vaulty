import { chromium } from '@playwright/test';
const D = '/tmp/claude-1000/-home-boba-Projects-vaulty/36f1d20a-55f7-4fe7-aa08-d6569f62a667/scratchpad';
const b = await chromium.launch();
const p = await b.newPage({ viewport: { width: 900, height: 900 }, deviceScaleFactor: 2 });
await p.goto('http://localhost:5180/informazioni', { waitUntil: 'networkidle' });
const c = p.locator('canvas').first();
for (let i = 0; i < 5; i++) { await p.waitForTimeout(1400); await c.screenshot({ path: `${D}/v${i}.png` }); }
await b.close(); console.log('ok');
