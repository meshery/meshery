const { chromium } = require('playwright');
const path = require('path');

(async () => {
  const browser = await chromium.launch();
  const context = await browser.newContext({ viewport: { width: 375, height: 812 } });
  const page = await context.newPage();
  const abs = path.resolve('.tmp-mobile-check/drawer.html');
  const base = 'file:///' + abs.replace(/\\/g, '/');
  const results = [];
  for (const state of ['open', 'closed']) {
    await page.goto(base + '?state=' + state, { waitUntil: 'load' });
    await page.waitForTimeout(300);
    const paper = page.locator('#paper');
    const box = await paper.boundingBox();
    const vw = page.viewportSize().width;
    const scrollWidth = await page.evaluate(() => document.documentElement.scrollWidth);
    const slBox = await page.locator('.side-list').boundingBox();
    const dBox = await page.locator('.details').boundingBox();
    const mBox = await page.locator('.menu').boundingBox();
    const screenshot = path.resolve('.tmp-mobile-check/drawer-' + state + '.png');
    await page.screenshot({ path: screenshot, fullPage: true });
    results.push({
      state,
      vw,
      scrollWidth,
      horizontalOverflow: scrollWidth > vw,
      paper: box,
      sideList: slBox,
      details: dBox,
      menu: mBox,
      screenshot,
    });
  }
  await browser.close();
  console.log(JSON.stringify(results, null, 2));
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
