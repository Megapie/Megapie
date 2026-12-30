const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { fixture } = require("./fixtures/caller-keys.cjs");

// A loopback tunnel needs a key even when the gateway only listens locally.
for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const locale of ["en", "zh"]) {
    for (const width of [1100, 420]) {
      test(`${engine} ${locale} ${width}: Access offers keys for a local tunnel and Connect adds a picker on the network`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce" })).newPage();
        await page.addInitScript(() => { try { localStorage.setItem("magpie.gwConnectFolded", "0"); } catch {} }); // Connect opened, as a user who reads it
        page.setDefaultTimeout(20000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", fixture(locale, "dark", [], { keys: [], settings: { tunnels: true }, web: width === 420 }));
        await page.goto("http://localhost/?view=gateway");
        await page.locator("#connect .snip").waitFor();

        const access = page.getByRole("region", { name: locale === "zh" ? "访问控制" : "Access", exact: true });
        const empty = access.locator("#gatewayKeys .none");
        await empty.waitFor();
        assert.equal(await empty.textContent(), locale === "zh" ? "尚无网关密钥" : "No gateway keys yet");
        assert.equal(await page.locator("#connectKey").count(), 0);
        const tunnel = page.locator("#tunnelsList .segs button").last();
        assert.equal(await tunnel.getAttribute("aria-pressed"), "true", "a tunnel makes Access available before the first key");
        const add = access.locator("#addGatewayKey");
        assert(await add.isEnabled());
        assert(await add.evaluate((b) => b.getBoundingClientRect().right <= document.documentElement.clientWidth + 1));
        const view = page.locator("#view-gateway");
        const y = await view.evaluate((v) => v.scrollTop);
        await page.locator("#gatewayLan .segs button").last().click();
        await access.locator('#gatewayKeys .acc[data-key^="lan-key"]').waitFor();
        await page.locator("#connectKey").waitFor();
        assert.equal(await empty.count(), 0);
        const overflow = await page.evaluate(() => [...document.querySelectorAll("#gateway, #gatewayLan *, #gatewayKeys .acc, #connect")]
          .filter((e) => e.scrollWidth > e.clientWidth + 1 && !e.matches("code, .gw-url-label, .plan, .rename, .n")).map((e) => e.className));
        assert.deepEqual(overflow, []);
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1));
        assert.equal(await view.evaluate((v) => v.scrollTop), y, "sharing moved the page");
        assert.deepEqual(errors, []);
      });
    }
  }
}
