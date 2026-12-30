const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { fixture } = require("./fixtures/caller-keys.cjs");
const { openPart, reach } = require("./reader.cjs");

const LOCAL = "http://127.0.0.1:3999";
const lanURLs = ["http://192.168.1.10:3999", "http://10.0.0.10:3999"];

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: a shared address stays in Gateway sharing and never replaces the local one`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 1100, height: 800 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(6000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", fixture(lang, "light", [], { lan: true, lanURLs }));
      await page.goto("http://magpie.test/?view=gateway");
      const shared = page.locator("#view-gateway #lanList .lan-url");
      assert.equal(await shared.textContent(), lanURLs[0] + "/v1");
      assert.equal(await page.locator("#sideGw").count(), 0);
      await page.locator("#lanList .lan-address-row").waitFor();
      await reach(page, page.locator("#lanList .lan-interface"));
      await page.locator("#lanList .lan-interface").click();
      await page.locator(".proto-menu .pm-item", { hasText: "10.0.0.10" }).click();
      assert.equal(await shared.textContent(), lanURLs[1] + "/v1");
      await page.locator("#lanList").getByText("Anthropic", { exact: true }).click();
      assert.equal(await shared.textContent(), lanURLs[1]);
      const copy = page.waitForRequest("**/api/copy");
      await page.locator("#lanList .copy").click();
      assert.equal((await copy).postDataJSON().text, lanURLs[1]);
      await page.locator("#prefs").click();
      await openPart(page, "network");
      const local = page.locator("#portList .lan-address-text");
      assert.equal(await local.textContent(), LOCAL + "/v1");
      assert.doesNotMatch(await page.locator("#side").innerText(), /:3999/);
      await page.goto("http://magpie.test/?view=gateway");
      assert.equal(await shared.textContent(), lanURLs[1] + "/v1");
      const toggle = page.locator("#gatewayLan .gw-share .opt");
      await toggle.first().click();
      await shared.waitFor({ state: "detached" });
      assert.equal(await page.locator("#sideGw").count(), 0);
      await toggle.last().click();
      await shared.waitFor();
      assert.equal(await shared.textContent(), lanURLs[1] + "/v1");
      assert.deepEqual(errors, []);
    });
  }
}
