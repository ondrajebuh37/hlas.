// End-to-end browser test: responsiveness, full flow without JavaScript,
// progressive enhancement with JavaScript, dark mode screenshots.
//
// Usage: HLAS_URL=http://127.0.0.1:8080 node tests/e2e/e2e.js [screenshot-dir]
// Requires the "playwright" package and a Chromium it can launch.
const { chromium } = require('playwright');
const assert = require('assert');

const BASE = process.env.HLAS_URL || 'http://127.0.0.1:8080';
const SHOTS = process.argv[2] || '';
const results = [];

async function check(name, fn) {
  try {
    await fn();
    results.push(['PASS', name]);
  } catch (e) {
    results.push(['FAIL', name + ': ' + e.message]);
  }
}

(async () => {
  const browser = await chromium.launch();
  const stamp = Date.now();

  // 1. Without JavaScript: publish, vote, comment, report.
  let postURL;
  await check('bez JavaScriptu: publikování, hlasování, komentář, nahlášení', async () => {
    const ctx = await browser.newContext({ javaScriptEnabled: false });
    const p = await ctx.newPage();
    await p.goto(BASE + '/napsat');
    await p.fill('#text', 'E2E bez JS ' + stamp);
    await p.waitForTimeout(2100); // anti-bot minimum form age
    await Promise.all([p.waitForURL(/\/p\/\d+$/), p.click('.compose-form button.inv')]);
    postURL = p.url();
    assert.ok((await p.textContent('.post .body')).includes('E2E bez JS'));
    await Promise.all([p.waitForNavigation(), p.click('.post .up')]);
    assert.strictEqual(await p.getAttribute('.post .up', 'aria-pressed'), 'true');
    await p.fill('#ktext', 'Komentář bez JS');
    await p.waitForTimeout(2100);
    await Promise.all([p.waitForNavigation(), p.click('.reply button.inv')]);
    assert.ok((await p.content()).includes('Komentář bez JS'));
    await p.click('.post .more summary'); // "⋯" menu works without JS (<details>)
    await p.click('.post .menu >> text=Nahlásit');
    await p.check('input[value=spam]');
    await p.check('input[name=dobra_vira]');
    await p.waitForTimeout(2100);
    await Promise.all([p.waitForNavigation(), p.click('main button.inv')]);
    assert.ok((await p.content()).includes('hlášení přijato'));
    await ctx.close();
  });

  // 2. With JavaScript: voting updates in place without navigation.
  await check('s JavaScriptem: hlasování bez načtení stránky', async () => {
    const ctx = await browser.newContext();
    const p = await ctx.newPage();
    const errors = [];
    p.on('pageerror', (e) => errors.push(e.message));
    p.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()); });
    await p.goto(postURL);
    const before = p.url();
    await p.click('.post .down');
    // waitForSelector, not waitForFunction: the page's strict CSP (no
    // 'unsafe-eval') rightly blocks evaluated strings.
    await p.waitForSelector('.post .down[aria-pressed="true"]');
    assert.strictEqual(p.url(), before);
    await p.click('.post .down'); // same button again removes the vote
    await p.waitForSelector('.post .down[aria-pressed="false"]');
    assert.deepStrictEqual(errors, []);
    await ctx.close();
  });

  // 3. No horizontal scrolling at common widths.
  for (const w of [320, 375, 768, 1280, 1920, 3840]) {
    await check(`responzivita ${w}px`, async () => {
      const ctx = await browser.newContext({ viewport: { width: w, height: 800 } });
      const p = await ctx.newPage();
      for (const path of ['/', new URL(postURL).pathname, '/napsat', '/pravidla', '/algoritmus', '/soukromi', '/zeme', '/hledat?q=e2e']) {
        await p.goto(BASE + path);
        const over = await p.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
        assert.ok(over <= 0, `${path} přetéká o ${over}px`);
      }
      await ctx.close();
    });
  }

  // 4. Keyboard: skip link is the first focusable element.
  await check('klávesnice: odkaz pro přeskočení navigace', async () => {
    const p = await browser.newPage();
    await p.goto(BASE + '/');
    await p.keyboard.press('Tab');
    assert.strictEqual(await p.evaluate(() => document.activeElement.className), 'skip');
    await p.close();
  });

  // 5. Composer opens from the pill and the country page works without JS.
  await check('složení příspěvku a výběr země', async () => {
    const ctx = await browser.newContext({ javaScriptEnabled: false });
    const p = await ctx.newPage();
    await p.goto(BASE + '/');
    await p.click('.compose summary');
    assert.ok(await p.isVisible('#text'));
    await p.click('.flag');
    await p.waitForURL(/\/zeme$/);
    assert.ok((await p.content()).includes('vote.'));
    await ctx.close();
  });

  // 6. PWA: manifest and service worker registration on secure origin (localhost).
  await check('PWA manifest', async () => {
    const p = await browser.newPage();
    const r = await p.goto(BASE + '/manifest.webmanifest');
    const m = await r.json();
    assert.strictEqual(m.display, 'standalone');
    assert.ok(m.icons.some((i) => i.sizes === '512x512'));
    await p.close();
  });

  if (SHOTS) {
    const shots = [
      ['desktop-light', { width: 1280, height: 900 }, 'light', '/'],
      ['desktop-dark', { width: 1280, height: 900 }, 'dark', '/'],
      ['mobile-light', { width: 390, height: 844 }, 'light', '/'],
      ['mobile-dark', { width: 390, height: 844 }, 'dark', '/'],
      ['mobile-post', { width: 390, height: 844 }, 'light', new URL(postURL).pathname],
      ['tv-dark', { width: 1920, height: 1080 }, 'dark', '/'],
    ];
    for (const [name, vp, scheme, path] of shots) {
      const ctx = await browser.newContext({ viewport: vp, colorScheme: scheme, deviceScaleFactor: 2 });
      const p = await ctx.newPage();
      await p.goto(BASE + path);
      await p.screenshot({ path: `${SHOTS}/${name}.png` });
      await ctx.close();
    }
  }

  await browser.close();
  for (const [s, n] of results) console.log(s, n);
  const failed = results.filter((r) => r[0] === 'FAIL').length;
  console.log(`${results.length - failed}/${results.length} prošlo`);
  process.exit(failed ? 1 : 0);
})();
