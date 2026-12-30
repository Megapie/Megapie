const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { fixture } = require("./fixtures/caller-keys.cjs");
const { openPart } = require("./reader.cjs");

const LANGS = ["en", "zh"];

async function setup(t, engine, lang, width, { desktop = false, link = false } = {}) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  t.after(() => browser.close());
  const page = await (await browser.newContext({ viewport: { width, height: 700 }, reducedMotion: "reduce" })).newPage();
  page.setDefaultTimeout(6000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [], posts = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", fixture(lang, "light", [], { web: true }));
  if (desktop) {
    await page.route("**/boot.js*", (r) => r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true,desktop:true};` }));
  }
  await page.route("**/api/window/ask-uninstall", (route) => {
    posts.push(route.request().method() + " " + new URL(route.request().url()).pathname);
    return route.fulfill({ status: 204 });
  });
  await page.route("**/api/uninstall**", (route) => {
    posts.push(route.request().method() + " " + new URL(route.request().url()).pathname);
    return route.fulfill({ status: 403 });
  });
  if (link) {
    await page.goto("http://magpie.test/?view=settings&tab=about&uninstall=1");
  } else {
    await page.goto("http://magpie.test/?view=gateway");
    await page.locator("#prefs").click();
    await openPart(page, "about");
  }
  await page.locator("#about .row").first().waitFor();
  return { page, errors, posts };
}

const dialog = (page) => page.locator("dialog.action-confirm");
const scrolled = (page) => page.evaluate(() => document.querySelector("#view-settings").scrollTop);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of LANGS) {
    for (const width of [1100, 420]) {
      test(`${engine} ${lang} ${width}: the local browser only requests native uninstall confirmation`, async (t) => {
        const { page, errors, posts } = await setup(t, engine, lang, width, { desktop: true });
        const row = page.locator("#uninstallRow");
        await showRow(page, row);
        assert.match(await row.locator(".name").textContent(), lang === "zh" ? /卸载 MegaPie/ : /Uninstall MegaPie/);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        const before = await scrolled(page);
        assert.deepEqual(posts, []);
        await row.locator("button").click();
        await waitFor(() => posts.length);
        assert.deepEqual(posts, ["POST /api/window/ask-uninstall"]);
        assert.equal(await dialog(page).count(), 0);
        assert.equal(await scrolled(page), before);
        assert.deepEqual(errors, []);
      });
    }
  }

  test(`${engine}: megapie web opened at the uninstall link asks nothing`, async (t) => {
    const { page, errors, posts } = await setup(t, engine, "en", 1100, { link: true });
    await page.locator("#about .row").first().waitFor();
    await page.waitForTimeout(300);
    assert.equal(await dialog(page).count(), 0);
    assert.deepEqual(posts, []);
    assert.deepEqual(errors, []);
  });

  test(`${engine}: megapie web never offers it`, async (t) => {
    const { page, errors } = await setup(t, engine, "en", 1100);
    assert.equal(await page.locator("#uninstallRow").count(), 0);
    assert.doesNotMatch(await page.locator("#about").textContent(), /Uninstall/);
    assert.deepEqual(errors, []);
  });
}

// scrolled to as a reader does, with the wheel: a scroll the page makes
// itself is put back by the hold a click keeps on what was clicked
async function showRow(page, row) {
  await page.locator("#view-settings").hover();
  for (let i = 0; i < 40; i++) {
    const box = await row.boundingBox();
    const v = await page.locator("#view-settings").boundingBox();
    if (box && v && box.y >= v.y + 4 && box.y + box.height <= v.y + v.height - 4) break;
    await page.mouse.wheel(0, 180);
    await page.waitForTimeout(16);
  }
  await page.waitForTimeout(250);
}

async function waitFor(ok) {
  for (const until = Date.now() + 5000; Date.now() < until; await new Promise((r) => setTimeout(r, 20))) if (ok()) return;
  assert.fail("waited for state that never came");
}
