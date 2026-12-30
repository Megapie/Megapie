const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const listings = Array.from({ length: 16 }, (_, i) => ({
  package: "plugin-" + i, name: "Example " + i, kind: "agent", community: true,
  summary: { en: "Example tools" }, npm: { version: "1.0.0", weekly: 123 + i },
}));
const npm = Object.fromEntries(listings.map(l => [l.package, l.npm]));
const plugins = Object.fromEntries(listings.map((l, i) => [l.package, { users: 100 - i, likes: 40 - i, new: 25 }]));
const presets = [
  { id: "old", name: "Ad placement", icon: "generic", kind: "partner", new: true, chat: "https://old.example/v1" },
  { id: "direct", name: "Direct API", icon: "generic", kind: "vendor", chat: "https://direct.example/v1" },
];

for (const engine of process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"]) {
  test(engine + ": old sponsor data cannot promote a provider or a plugin", async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const page = await browser.newPage({ viewport: { width: 1200, height: 860 }, reducedMotion: "reduce" });
    page.setDefaultTimeout(8000);
    page.setDefaultNavigationTimeout(60000);
    const errors = [], shown = [];
    page.on("pageerror", e => errors.push(e.message));
    let waiting = [], liked = false, haveCounts = true;
    await page.route("**/*", async route => {
      const url = new URL(route.request().url());
      const json = data => route.fulfill({ json: data });
      const p = url.pathname;
      if (url.host !== "magpie.test" || !/^\/[\w./-]*$/.test(p)) return route.fulfill({ status: 404, body: "" });
      if (p === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: 'window.bootPrefs={lang:"en",theme:"light",web:true};' });
      if (p === "/api/state") return json({ agents: [], settings: { lang: "en", theme: "light" } });
      if (p === "/api/providers") return json({
        providers: [{ id: "kept", name: "Saved provider", chat: "https://saved.example/v1", icon: "generic", models: [], agents: [], key: { set: true }, sponsored: true }],
        presets, excluded: [], gateway: { running: true, window: true }, plugins: [],
        pluginPartners: [{ id: "promo", name: "Promoted plugin", plugin: "plugin-0", new: true, icon: "generic" }],
      });
      if (p === "/api/partner") shown.push(route.request().postData());
      if (p === "/api/groups") return json({ groups: [], pools: [] });
      if (p === "/api/plugins") return json({ bun: true, plugins: [{ spec: "plugin-0", version: "1.0.0", name: "Example 0" }] });
      if (p === "/api/plugins/updates") return json({ waiting });
      if (p === "/api/plugins/listings") return json({ listings });
      if (p === "/api/plugins/github") return json({ listings: [] });
      if (p === "/api/plugins/npm") return json({ npm });
      if (p === "/api/plugins/counts") return json({ plugins: haveCounts ? plugins : {} });
      if (p === "/api/plugins/like") {
        const { name, on } = route.request().postDataJSON();
        assert.equal(name, "plugin-0");
        liked = on;
        return json({ liked: liked ? [name] : [], likes: liked ? 41 : 40 });
      }
      if (p === "/api/plugins/search") return json({ hits: [] });
      if (p.startsWith("/api/")) return json({});
      const file = path.join(assets, p === "/" ? "index.html" : p);
      const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
      try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
    });
    await page.goto("http://magpie.test/?view=providers");
    await page.locator('.provider[data-id="kept"]').getByText("Saved provider").waitFor();
    const clean = async () => {
      assert.doesNotMatch(await page.locator("body").innerText(), /Ad placement|Promoted plugin|sponsor|Partners/i);
      assert.equal(await page.locator('#addProvider.has-new, #nav .has-dot, .pm-partners').count(), 0);
    };
    await clean();
    await page.locator("#pvBelow .agent-more").click();
    await page.locator("#pvBelow").getByText("Direct API").waitFor();
    await clean();
    await page.locator("#addProvider").click();
    await page.locator("#addSheet").getByText("Direct API").waitFor();
    await clean();
    await page.goto("http://magpie.test/?view=discover");
    const discover = page.locator("#view-discover");
    await discover.locator(".pm-hero").waitFor();
    for (const title of ["Today's pick", "Most used", "Most liked", "Trending"]) await discover.getByText(title, { exact: true }).first().waitFor();
    await clean();
    await discover.locator(".pm-find input").fill("Example 0");
    const card = discover.locator('.pm-card[data-pkg="plugin-0"]');
    for (const text of ["100", "40", "123/week"]) await card.getByText(text, { exact: true }).waitFor();
    await card.getByText("Example 0", { exact: true }).first().click();
    const like = page.locator(".pm-like");
    for (const on of [true, false]) {
      await like.click();
      await page.locator('.pm-like[aria-pressed="' + on + '"]').waitFor();
      assert.equal(liked, on);
      assert.equal((await like.innerText()).trim(), on ? "41" : "40");
    }
    haveCounts = false;
    await page.reload();
    await discover.getByText("Most downloaded", { exact: true }).first().waitFor();
    await clean();
    assert.deepEqual(shown, []);
    waiting = [{ package: "plugin-0" }];
    await page.reload();
    await page.locator('#nav [data-view="plugins"].has-dot').waitFor();
    assert.deepEqual(errors, []);
  });
}
