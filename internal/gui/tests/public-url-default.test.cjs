const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { fixture } = require("./fixtures/caller-keys.cjs");
const { openPart } = require("./reader.cjs");

// #1551: Connect and Gateway sharing use the published address, while local agents use loopback.
const PUBLIC = "https://magpie.example.com";
const LOCAL = "http://127.0.0.1:3999";
const LANGS = ["en", "zh"];
const words = {
  en: "Public address", zh: "对外地址",
};

async function setup(t, engine, lang, width, options) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  t.after(() => browser.close());
  const page = await (await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" })).newPage();
  await page.addInitScript(() => { try { localStorage.setItem("magpie.gwConnectFolded", "0"); } catch {} }); // Connect opened, as a user who reads it
  page.setDefaultTimeout(6000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", fixture(lang, "light", [], { lan: true, ...options }));
  const open = async () => {
    await page.goto("http://magpie.test/?view=gateway");
    await page.locator("#connectAddress").waitFor();
  };
  const shown = (sel) => page.locator(sel).textContent();
  const settingsTab = async (tab) => {
    if (!(await page.locator("#view-settings").isVisible())) await page.locator("#prefs").click();
    await openPart(page, tab);
  };
  const fits = async (where) => assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, where + " wider than the window");
  return { page, errors, open, shown, settingsTab, fits };
}

// the snippets carry the gateway key Connect picked for an address
// elsewhere; its read redraws Connect, which closes a menu open
const keyed = (page, base) => page.waitForFunction((u) => {
  const s = document.querySelector("#connect pre.snip")?.textContent || "";
  return s.includes(u) && s.includes("fixture-laptop");
}, base);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of LANGS) {
    for (const width of [1100, 420]) {
      test(`${engine} ${lang} ${width}: Connect starts at MAGPIE_PUBLIC_URL until an address is picked`, async (t) => {
        const { page, errors, open, shown, settingsTab, fits } = await setup(t, engine, lang, width, { lanURLs: [PUBLIC], publicURL: PUBLIC });

        // nothing picked yet: the public URL, with a gateway key, in the
        // snippet too
        await open();
        assert.equal(await shown("#connectAddress"), PUBLIC + "/v1");
        await keyed(page, PUBLIC + "/v1");
        assert.doesNotMatch(await shown("#connect pre.snip"), /127\.0\.0\.1/);
        // in the app, the gateway's own address stays this computer's
        assert.equal(await shown("#gatewayLan .gw-url:first-child code"), LOCAL);
        assert.equal(await page.locator("#sideGw").count(), 0);
        await page.locator("#view-gateway #lanList .lan-address-text").waitFor();
        assert.equal(await shown("#lanList .lan-address-text"), PUBLIC + "/v1");
        await page.locator("#connectAddress").click();
        assert.match(await page.locator(".proto-menu .pm-item", { hasText: "magpie.example.com" }).textContent(), new RegExp(words[lang]));
        await fits("Gateway");

        // the user's own pick, this computer, wins over the public URL
        await page.locator(".proto-menu .pm-item", { hasText: "127.0.0.1" }).click();
        await page.locator(".proto-menu").waitFor({ state: "detached" });
        assert.equal(await shown("#connectAddress"), LOCAL + "/v1");
        await open();
        assert.equal(await shown("#connectAddress"), LOCAL + "/v1");

        await settingsTab("network");
        assert.equal(await shown("#portList .lan-address-text"), LOCAL + "/v1");
        assert.doesNotMatch(await shown("#setPage-network"), /magpie\.example\.com/);
        await fits("Local gateway");
        await settingsTab("about");
        assert.doesNotMatch(await shown("#about"), /127\.0\.0\.1|magpie\.example\.com/);
        await fits("About");
        await settingsTab("general");
        assert.equal(await page.locator("#searchMcpRow").count(), 0);
        assert.deepEqual(errors, []);
      });
    }
  }
  for (const width of [1100, 420]) {
    test(`${engine} ${width}: megapie web shows MAGPIE_PUBLIC_URL as the gateway's address`, async (t) => {
      const { page, errors, open, shown, settingsTab } = await setup(t, engine, "en", width, { lanURLs: [PUBLIC], publicURL: PUBLIC, web: true });
      await open();
      assert.equal(await shown("#connectAddress"), PUBLIC + "/v1");
      await keyed(page, PUBLIC + "/v1");
      assert.equal(await shown("#gatewayLan .gw-url:first-child code"), PUBLIC);
      assert.equal(await page.locator("#sideGw").count(), 0);
      const selected = page.locator("#view-gateway #lanList .lan-address-text, #view-gateway #lanList .lan-url");
      assert.equal(await selected.textContent(), PUBLIC + "/v1");
      await settingsTab("network");
      assert.equal(await shown("#portList .lan-address-text"), LOCAL + "/v1");
      const local = page.locator("#portList .lan-address-row");
      const bounds = await local.evaluate((row) => [".segs", "code", ".copy"].map((sel) => {
        const { right, left, top, bottom } = row.querySelector(sel).getBoundingClientRect();
        return { right, left, top, bottom };
      }));
      const [selector, address, copy] = bounds;
      assert.ok(selector.right <= address.left || selector.bottom <= address.top, "protocol overlaps address");
      assert.ok(address.right <= copy.left, "copy overlaps address");
      await settingsTab("about");
      await page.locator("#about .row").first().waitFor();
      assert.doesNotMatch(await shown("#about"), /magpie\.example\.com|127\.0\.0\.1/);
      await settingsTab("general");
      assert.equal(await page.locator("#searchMcpRow").count(), 0);
      assert.deepEqual(errors, []);
    });
  }
  // (remote-page-addresses.test.cjs: on magpie web opened from another
  // computer, at the address the page was opened at; KaCli on Discord)
  test(`${engine}: without MAGPIE_PUBLIC_URL Connect starts at this computer's address`, async (t) => {
    const { page, errors, open, shown, settingsTab } = await setup(t, engine, "en", 1100, { lanURLs: ["http://192.168.1.10:3999"] });
    await open();
    assert.equal(await shown("#connectAddress"), LOCAL + "/v1");
    assert.equal(await shown("#gatewayLan .gw-url:first-child code"), LOCAL);
    await settingsTab("about");
    await page.locator("#about .row").first().waitFor();
    assert.doesNotMatch(await shown("#about"), /127\.0\.0\.1|192\.168\.1\.10/);
    assert.deepEqual(errors, []);
  });
}
