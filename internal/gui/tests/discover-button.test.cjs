// Run with Node's test runner and Playwright on the module path; see README.md.
// The title bar has one button to Discover, in the same place on each page
// Discover has something for (the owner, 12-28: 每个模块找个位置加入快速进入
// 发现的按钮), and it opens Discover at that: an agent's plugins from
// Agents, a provider's from Providers, each of the Library's tabs' own, all
// plugins from Plugins, the group gallery from Routing groups. There is
// none on Discover, on a page it has nothing for, where it leaves the
// tab out, nor on a phone, whose More lists Discover's tabs. It stays in
// the window, over nothing and under nothing, down to the narrowest window
// with a sidebar. In every language. `MAGPIE_ASSETS` selects older assets
// to see it fail; `BROWSER`, `LANGS` and `WIDTHS` narrow a run.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));
const langs = process.env.LANGS ? process.env.LANGS.split(",") : ["en", "zh"];
const widths = process.env.WIDTHS ? process.env.WIDTHS.split(",").map(Number) : [1200, 860];
// the sidebar's own word for the page
const word = { en: "Discover", zh: "发现" };
const HOME = "/Users/tester";
const lib = {
  dir: `${HOME}/.config/magpie/library`, backups: `${HOME}/.config/magpie/backups`, home: HOME,
  agents: [{ id: "claude", name: "Claude Code", icon: "claudecode-color", skills: `${HOME}/.claude/skills`, mcp: `${HOME}/.claude.json` }],
  instructions: { agents: [], sets: [] }, foundServers: [], projects: [], foundSkills: [], skills: [], servers: [], plugins: [],
};
// the agent's plugin comes with GitHub's list, after the first: the kind
// asked for waits for it
const listings = [["opencode-kiro-auth", ""], ["tools-one", "tools"]].map(([n, kind]) => ({ package: "@magpie-community/" + n, name: n, kind, community: true, providers: kind ? undefined : ["kiro"], summary: { en: n }, npm: { version: "0.1.0" } }));
const providers = Array.from({ length: 3 }, (_, i) => ({
  id: "p" + i, name: "Provider " + i, icon: "openai", preset: "", host: "api.example.com", chat: "https://api.example.com/v1",
  models: [{ id: "m", name: "", on: true }], agents: [], fallback: [], headers: {}, keyList: [], key: { set: true, masked: "sk-…ab12" }, ready: true,
}));
const models = providers.map((p) => ({ id: p.id + "/m", name: "M", providerName: p.name, icon: "openai" }));
const groups = [0, 1].map((i) => ({ id: "g" + i, name: "Group " + i, members: [models[i].id, models[i + 1].id], ready: true }));

function serve(lang, featuresOff, web) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify({ lang, theme: "light", web, featuresOff })};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers, presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [] });
    if (url.pathname === "/api/groups") return json({ models, pools: [], deciders: [], found: true, groups, templates: [], links: {}, from: {} });
    if (url.pathname === "/api/library") return json(lib);
    if (url.pathname === "/api/library/share/list") return json({ items: [], more: false });
    if (url.pathname.startsWith("/api/library/market/")) return json({ items: [] });
    if (url.pathname === "/api/groups/community") return json({ groups: [], more: false });
    if (url.pathname === "/api/plugins") return json({ bun: true, bunVersion: "1.5.0", plugins: [], movable: [] });
    if (url.pathname === "/api/plugins/listings") return json({ listings });
    if (url.pathname === "/api/plugins/npm") return json({ npm: {} });
    if (url.pathname === "/api/plugins/github") return setTimeout(() => json({ repos: [{ repo: "someone/pig", name: "pig", owner: "someone", url: "https://github.com/someone/pig", spec: "github:someone/pig", kind: "agent", description: "An agent", version: "0.1.0", stars: 3 }] }), 300);
    if (["/api/usage/quotas", "/api/plugin-pages", "/api/plugin-panels", "/api/plugins/builtin"].includes(url.pathname)) return json([]);
    if (url.pathname.startsWith("/api/") || url.pathname.startsWith("/_magpie/")) return json({});
    if (url.host !== "magpie.test") return route.fulfill({ status: 404, body: "" });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

// a page, the tab of it to be on, Discover's tab its button leads to, and
// the kind of plugin picked there
const ways = [
  ["agents", "", "discover", "ag"], ["library", "instructions", "instructions"], ["library", "mcp", "mcp"], ["library", "skills", "skills"], ["library", "plugins", "claude"],
  ["providers", "", "discover", "pv"], ["groups", "", "gallery"], ["plugins", "builtin", "discover", ""], ["plugins", "installed", "discover", ""],
];
const none = ["routing", "gateway", "usage", "discover"];
const shorts = { ag: "Agents", pv: "Subscriptions", "": "All" };

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: a page leads to its own tab in Discover`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const open = async (st, lang, width, featuresOff = [], web = false) => {
      const context = await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce" });
      st.after(() => context.close());
      const page = await context.newPage();
      page.setDefaultTimeout(8000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, featuresOff, web));
      await page.goto("http://magpie.test/");
      await page.locator("#nav button.on").waitFor({ state: "attached" });
      return { page, errors };
    };
    const go = async (page, v, tab) => {
      await page.locator(`#nav button[data-view="${v}"]`).click();
      await page.waitForFunction((v) => !document.getElementById("view-" + v).hidden, v);
      if (tab) await page.locator(`#view-${v} .lib-tabs [data-seg="${tab}"]`).evaluate((b) => b.click());
    };

    const button = (page) => page.locator("#toDiscover");
    for (const lang of langs) for (const width of widths) await t.test(`${lang} ${width}px`, async (st) => {
      const { page, errors } = await open(st, lang, width);
      await button(page).waitFor(); // on the page it opens on, with nothing pressed
      let first;
      for (const [v, tab, to, kind] of ways) {
        const where = `${v} ${tab}`;
        await go(page, v, tab);
        const b = button(page);
        await b.waitFor();
        await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
        // its name is said where its word gives way to its mark
        assert.equal((await b.evaluate((e) => e.getAttribute("aria-label") || e.textContent)).trim(), word[lang], where);
        const at = await b.evaluate((e) => {
          const r = e.getBoundingClientRect(), hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2), title = document.querySelector("#crumb b").getBoundingClientRect();
          const own = [...document.querySelectorAll(".view:not([hidden]) :is(button, input), .actions > button")].filter((x) => x !== e && x.checkVisibility()).map((x) => x.getBoundingClientRect());
          return { right: r.right, mid: r.top + r.height / 2, left: r.left, over: innerWidth, clear: e.contains(hit), title: r.left < title.right,
            on: own.filter((o) => o.left < r.right - .5 && o.right > r.left + .5 && o.top < r.bottom - .5 && o.bottom > r.top + .5).length };
        });
        assert.ok(at.left >= 0 && at.right <= at.over && at.clear && !at.on && !at.title, `${where}: in the window, over and under nothing ${JSON.stringify(at)}`);
        first ??= at;
        assert.deepEqual([at.right, at.mid], [first.right, first.mid], `${where}: where it is on ${ways[0][0]}`);
        assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), `${where}: the window scrolls sideways`);
        await b.click();
        await page.waitForFunction((to) => !document.querySelector("#view-discover").hidden && document.querySelector("#view-discover .lib-tabs .on")?.dataset.seg === to, to);
        if (kind !== undefined) await page.waitForFunction((want) => document.querySelector("#view-discover .pm-kinds .opt.on")?.firstChild.textContent === t(want), shorts[kind]);
        assert.equal(await b.isVisible(), false, "Discover leads nowhere of its own");
      }
      for (const v of none) {
        await go(page, v);
        assert.equal(await button(page).isVisible(), false, `${v}: Discover has nothing for it`);
      }
      assert.deepEqual(errors, []);
    });

    await t.test("none where Discover leaves the tab out", async (st) => {
      const { page, errors } = await open(st, "en", 1200, ["library"]);
      assert.equal(await page.evaluate(() => openDiscover("skills")), false, "the Library off, Discover has no Skills");
      await go(page, "groups");
      await button(page).waitFor();
      assert.equal(await page.evaluate(() => openDiscover("gallery") !== false), true);
      assert.deepEqual(errors, []);
    });

    await t.test("none on a phone, whose More lists Discover's tabs", async (st) => {
      const { page, errors } = await open(st, "en", 390, [], true);
      await page.locator("#nav .nav-more").waitFor();
      assert.equal(await button(page).isVisible(), false);
      await page.locator("#nav .nav-more").click();
      await page.locator(".nav-more-menu .nm-sub").filter({ hasText: "MCP servers" }).last().waitFor();
      assert.deepEqual(errors, []);
    });
  });
}
