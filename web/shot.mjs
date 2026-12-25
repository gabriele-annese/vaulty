import { chromium } from '@playwright/test';
const D = '/tmp/claude-1000/-home-boba-Projects-vaulty/36f1d20a-55f7-4fe7-aa08-d6569f62a667/scratchpad';
const b = await chromium.launch();
const errs = [];
for (const [path, name, w, h, full] of JSON.parse(process.argv[2])) {
  const p = await b.newPage({ viewport: { width: w, height: h } });
  p.on('pageerror', e => errs.push(name + ': ' + e.message));
  p.on('console', m => { if (m.type() === 'error' && !/502|404/.test(m.text())) errs.push(name + ': ' + m.text()); });
  await p.route('**/api/me', r => r.fulfill({ json: { user_id:'u-1', email:'a@b.c', is_company_member:true, csrf_token:'x' }}));
  await p.goto('http://localhost:5180' + path, { waitUntil: 'networkidle' });
  await p.waitForTimeout(2200);
  await p.screenshot({ path: `${D}/${name}.png`, fullPage: !!full });
  const over = await p.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
  console.log(name.padEnd(16), 'overflow-x:', over);
  await p.close();
}
console.log(errs.length ? errs.join('\n') : 'no errors');
await b.close();
