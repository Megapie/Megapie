// The MCP servers and tools a gateway key may use (wakaka on Discord):
// picked in the app's own menu, opened from the key row's menu and from
// the key's badge once it holds some, a server whole or some of its
// tools, sent as "mcp-key" when the menu closes; "All MCP servers" takes
// the restriction off, "No MCP server" holds it to none.
const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { fixture } = require("./fixtures/caller-keys.cjs");

const words = {
  en: { item: "MCP permissions", label: "MCP permissions", all: "All servers on this computer only", hint: "Select servers or tools below to allow remote calls when sharing is on.", two: "2 MCP servers", none: "No MCP server", only: /Only these MCP servers and tools: github, docs\/read/ },
  zh: { item: "MCP 权限", label: "MCP 权限", all: "仅本机可用全部服务器", hint: "开启网关共享后，远端可调用下方勾选的服务器或工具。", two: "2 个 MCP 服务器", none: "无 MCP 服务器", only: /仅限这些 MCP 服务器和工具/ },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": MCP contributes key controls only while enabled", async t => {
    const browser = await (engine === "webkit" ? webkit : chromium).launch();
    t.after(() => browser.close());
    const page = await browser.newPage({ reducedMotion: "reduce" });
    page.setDefaultTimeout(6000);
    const events = [], errors = [], loaded = [];
    page.on("pageerror", err => errors.push(err.message));
    page.on("request", r => {
      const path = new URL(r.url()).pathname;
      if (path.startsWith("/plugins/library/") && path.endsWith(".js")) loaded.push(path);
    });
    await page.route("**/*", fixture("en", "light", events, { lan: true, keyHolds: { server: { mcp: ["github"] } } }));
    await page.route("**/boot.js*", r => r.fulfill({ contentType: "text/javascript", body: 'window.bootPrefs = {lang:"en",pluginConfig:{library:{disabled:"mcp"}}};' }));
    await page.goto("http://magpie.test/?view=gateway");
    const row = page.locator('#gatewayKeys .acc[data-key="server"]');
    await row.waitFor();
    const badge = row.locator(".key-mcp");
    const menu = async (count) => {
      await row.locator(".gw-key-more").click();
      await page.locator(".row-menu").waitFor();
      assert.equal(await page.getByRole("menuitem", { name: "MCP permissions" }).count(), count);
      await page.keyboard.press("Escape");
    };
    assert.equal(await badge.count(), 0);
    await menu(0);
    assert.deepEqual(loaded, ["/plugins/library/entry.js"]);
    const set = disabled => page.evaluate(disabled => magpie.configure("library", { disabled }), disabled);
    await set("");
    await badge.waitFor();
    assert.equal((await badge.textContent()).trim(), "github");
    await menu(1);
    await badge.click();
    await page.locator(".key-mcp-menu").waitFor();
    await set("mcp");
    await badge.waitFor({ state: "detached" });
    assert.equal(await page.locator(".key-mcp-menu").count(), 0);
    await menu(0);
    await set("");
    await badge.waitFor();
    await menu(1);
    assert.deepEqual(loaded, ["/plugins/library/entry.js", "/plugins/library/mcp/keys.js"]);
    assert.ok(!events.some(e => e.action === "mcp-key"));
    assert.deepEqual(errors, []);
  });

  for (const width of [1100, 420]) {
    for (const [lang, w] of Object.entries(words)) {
      test(`${engine} ${width} ${lang}: a gateway key is held to the MCP servers and tools picked for it`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width, height: 700 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(6000);
        page.setDefaultNavigationTimeout(60000);
        const events = [], errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", fixture(lang, "light", events, { lan: true, keyHolds: { server: { mcp: ["github", "docs/read"] } } }));
        await page.goto("http://magpie.test/?view=gateway");
        await page.locator("#gatewayKeys .acc[data-key]").last().waitFor();
        const row = (id) => page.locator(`#gatewayKeys .acc[data-key="${id}"]`);
        const badge = (id) => row(id).getByRole("button", { name: w.label, exact: true });
        // a held key says how many servers; a free one has no badge, not
        // even on hover, and is picked from its row's menu
        await page.mouse.move(0, 0);
        assert.equal((await badge("server").textContent()).trim(), w.two);
        assert.match(await badge("server").getAttribute("title"), w.only);
        const more = row("work").locator(".gw-key-more");
        const view = page.locator("#view-gateway");
        const pane = await view.boundingBox(), button = await more.boundingBox();
        if (button.y > pane.y + pane.height) {
          await page.mouse.move(pane.x + pane.width / 2, pane.y + pane.height / 2);
          await page.mouse.wheel(0, button.y - pane.y - pane.height / 2);
          await page.waitForFunction(() => document.querySelector("#view-gateway").scrollTop > 0);
        }
        await more.hover();
        assert.equal(await row("work").locator(".key-mcp").count(), 0);
        const scrolled = async () => [await view.evaluate((v) => v.scrollTop), await page.evaluate(() => window.scrollY)];
        const at = await scrolled();
        await more.click();
        await page.locator(".row-menu").getByRole("menuitem", { name: w.item, exact: true }).click();
        const menu = page.locator(".proto-menu");
        await menu.waitFor();
        assert.equal(await page.locator("select").count(), 0, "no native select");
        assert.equal((await menu.locator(".pm-head").textContent()).trim(), w.label);
        const hint = menu.locator(".pm-item.on .pm-note");
        assert.equal((await hint.textContent()).trim(), w.hint);
        assert.ok(await hint.evaluate((e) => e.clientWidth > 0 && e.scrollWidth <= e.clientWidth && e.scrollHeight <= e.clientHeight), "the remote access notice is fully visible");
        assert.equal(await menu.locator(".pm-item.on").count(), 1, "All MCP servers is ticked for a free key");
        // a server whole, and one tool of another; sent when the menu closes
        await menu.locator('.pm-item:has(.pm-name:text-is("Docs"))').click();
        await menu.locator('.pm-item:has(.pm-note:text-is("github/create_issue"))').click();
        assert.equal(events.filter((e) => e.action === "mcp-key").length, 0, "a pick was sent before the menu closed");
        await page.keyboard.press("Escape");
        await menu.waitFor({ state: "detached" });
        assert.deepEqual(events.filter((e) => e.action === "mcp-key").map((e) => e.body), [{ key: "work", mcp: ["docs", "github/create_issue"] }]);
        await page.waitForFunction(() => document.querySelector('#gatewayKeys .acc[data-key="work"] .key-mcp.set'));
        assert.equal((await badge("work").textContent()).trim(), w.two);
        // "No MCP server" ticked beside the key's servers holds it to none
        await row("server").hover();
        await badge("server").click();
        await menu.waitFor();
        assert.equal(await menu.locator(".pm-item.on").count(), 2);
        await menu.locator(".pm-item", { hasText: w.none }).click();
        await page.keyboard.press("Escape");
        await menu.waitFor({ state: "detached" });
        assert.deepEqual(events.filter((e) => e.action === "mcp-key").at(-1).body, { key: "server", mcp: ["-"] });
        await page.waitForFunction((none) => document.querySelector('#gatewayKeys .acc[data-key="server"] .key-mcp')?.textContent.trim() === none, w.none);
        assert.equal((await badge("server").textContent()).trim(), w.none);
        // All MCP servers takes it off
        await badge("server").click();
        await menu.waitFor();
        await menu.locator(".pm-item", { hasText: w.all }).first().click();
        await menu.waitFor({ state: "detached" });
        assert.deepEqual(events.filter((e) => e.action === "mcp-key").at(-1).body, { key: "server", mcp: [] });
        await page.waitForFunction(() => !document.querySelector('#gatewayKeys .acc[data-key="server"] .key-mcp'));
        assert.deepEqual(await scrolled(), at, "a click moved the page");
        // the row still fits
        const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
        assert.ok(over <= 0, `the page scrolls sideways by ${over}px`);
        const lefts = await page.locator("#gatewayKeys .key-mcp").evaluateAll((els) => els.map((e) => getComputedStyle(e).borderLeftStyle));
        assert(lefts.every((s) => s === "none"), "a coloured left border");
        assert.deepEqual(errors, []);
      });
    }
  }
}
