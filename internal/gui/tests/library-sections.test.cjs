// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const HOME = "/Users/tester";
const agent = (id, name) => ({ id, name, icon: "", skills: `${HOME}/.${id}/skills`, mcp: `${HOME}/.${id}/mcp.json` });
const view = {
  dir: `${HOME}/.magpie/library`, backups: `${HOME}/.magpie/backups`, home: HOME,
  agents: [agent("claude", "Claude Code"), agent("pi", "Pi"), agent("omp", "omp")],
  instructions: { agents: [], sets: [] }, servers: [], foundServers: [], projects: [], foundSkills: [], skills: [], problems: [],
};

// as plugins/library's manifest says it, and pluginrt.SchemaOf its settings
const SCHEMA = {
  type: "object",
  properties: { disabled: { type: "string", title: "Disabled sections", default: "" } },
  "x-order": ["disabled"],
};
const TABS = ["instructions", "mcp", "skills", "plugins"];

const words = {
  en: { off: "MCP servers turned off", mcp: "MCP servers", skills: "Skills", instructions: "Instructions" },
  zh: { off: "MCP 服务器已关闭", mcp: "MCP 服务器", skills: "技能", instructions: "指令" },
};

function serve(lang, config, posts) {
  const list = () => [{ id: "library", name: "Library", sub: "Instructions, MCP servers, skills and plugins, kept once and given to every agent", on: true, chosen: true, source: "preset", state: "active", inUse: 0, page: "library", schema: SCHEMA, config: { ...config } }];
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    // what the page asks to change: the built-ins and the library (what agents are given)
    if (req.method() === "POST" && /^\/api\/(plugins\/builtin|library)/.test(url.pathname)) posts.push([url.pathname, req.postDataJSON()]);
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:${JSON.stringify(lang)},theme:"light",featuresOff:[],pluginConfig:{library:${JSON.stringify(config)}}};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light", builtins: list() } });
    if (url.pathname === "/api/settings") return json({ lang, theme: "light", builtins: list() });
    if (url.pathname === "/api/plugins/builtin") {
      if (req.method() === "POST") Object.assign(config, req.postDataJSON().config);
      return json(list());
    }
    if (url.pathname === "/api/plugins") return json({ bun: true, bunVersion: "1.4.2", plugins: [], picker: false, movable: [] });
    if (url.pathname === "/api/plugins/listings") return json({ listings: [] });
    if (url.pathname === "/api/plugins/github") return json({ repos: [] });
    if (url.pathname === "/api/library") return json(view);
    if (url.pathname === "/api/library/market/servers" || url.pathname === "/api/library/market/skills") return json({ items: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname.startsWith("/api/")) return json({});
    if (url.host !== "magpie.test") return route.fulfill({ status: 404, body: "" });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    const body = await fs.readFile(file).catch(() => null);
    await (body ? route.fulfill({ body, contentType }) : route.fulfill({ status: 404, body: "" }));
  };
}

const sideTabs = (page) => page.evaluate(() => [...document.querySelectorAll(".nav-sub:not(.leaving) .nav-s")].map((b) => b.textContent.trim()));

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(words)) {
    const w = words[lang];
    test(`${engine} ${lang}: Library sections switch independently without a reload`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ executablePath: process.env.CHROMIUM_EXECUTABLE }));
      t.after(() => browser.close());
      for (const width of [1100, 800, 420]) {
        const where = `${width}px`;
        const context = await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce" });
        // the reader had Hooks open last
        await context.addInitScript(() => { try { localStorage.setItem("magpie.libTab", "skills"); } catch {} });
        const page = await context.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("request", (r) => {
          const path = new URL(r.url()).pathname;
          if (/^\/api\/(memory|library\/(?:rtk|bili|ctxmode|hooks|env|subagents|commands|rules))(\/|$)/.test(path)) errors.push(path);
        });
        page.on("pageerror", (e) => errors.push(e.message));
        const config = { disabled: "" }, posts = [];
        await page.route("**/*", serve(lang, config, posts));
        await page.goto("http://magpie.test/?view=plugins");
        const builtinTab = async () => {
          const entry = page.locator('.nav-sub:not(.leaving) .nav-s:visible, #view-plugins .lib-tabs .opt:visible').first();
          if (await entry.isVisible()) await entry.click();
          await page.locator('#builtinList .feat-row[data-id="library"]:visible').waitFor();
        };
        await builtinTab();
        await page.evaluate(() => document.querySelector('#nav button[data-view="library"]').click());
        await page.waitForFunction((n) => document.querySelectorAll("#view-library .lib-tabs .opt").length === n, TABS.length);
        for (const id of TABS) {
          const tab = page.locator('#view-library .lib-tabs .opt[data-seg="' + id + '"]');
          await tab.evaluate((b) => b.click());
          await page.waitForFunction((id) => document.querySelector("#view-library .lib-tabs .opt.on")?.dataset.seg === id &&
            document.querySelector("#view-library .lib-body")?.innerText.trim().length > 0, id);
        }
        assert.deepEqual(errors, [], where);
        await page.evaluate(() => document.querySelector('#nav button[data-view="plugins"]').click());
        await builtinTab();
        await page.evaluate(() => localStorage.setItem("magpie.libTab", "skills"));
        await page.reload();
        await builtinTab();
        const navigations = [];
        page.on("load", () => navigations.push(page.url()));
        const row = page.locator('#builtinList .feat-row[data-id="library"]');
        await row.waitFor();

        // a switch per tab under the row, all on, and the row doesn't list them again
        const section = (id) => page.locator(`#builtinList .lib-section[data-section="${id}"]`);
        const isOn = (id) => section(id).locator('[role="switch"]').getAttribute("aria-checked").then((v) => v === "true");
        const turned = (id) => Promise.all([page.waitForResponse((r) => r.request().method() === "POST" && new URL(r.url()).pathname === "/api/plugins/builtin"), section(id).locator('[role="switch"]').click()]);
        const undo = page.locator("#status .status-act");
        assert.deepEqual(await page.locator("#builtinList .lib-section").evaluateAll((rs) => rs.map((r) => r.dataset.section)), TABS, where);
        assert.equal(await section("mcp").locator(".name").textContent(), w.mcp, where);
        assert.equal(await page.locator('#builtinList .lib-section [aria-checked="true"]').count(), TABS.length, `${where}: all on`);
        assert.equal(await row.locator(".sub:not(.feat-go)").count(), 0, `${where}: the row lists its sections too`);
        // read at once: the list is drawn again as the plugins are read
        const at = await page.evaluate(() => {
          const box = (q) => { const b = document.querySelector("#builtinList " + q).getBoundingClientRect(); return { left: b.left, right: b.right, mid: b.top + b.height / 2 }; };
          return { row: box('.feat-row[data-id="library"] .name'), name: box('.lib-section[data-section="mcp"] .name'), knob: box('.lib-section[data-section="mcp"] [role="switch"]') };
        });
        assert.ok(at.name.left > at.row.left + 8, `${where}: the sections stand under Library: ${JSON.stringify(at)}`);
        assert.ok(at.knob.left > at.name.left && at.knob.right <= width + 0.5 && Math.abs(at.knob.mid - at.name.mid) < 4, `${where}: the switch is level with its name: ${JSON.stringify(at)}`);

        // MCP servers off, saved at once, and Undo puts it back
        await turned("mcp");
        await undo.waitFor();
        assert.ok((await page.locator("#status").textContent()).startsWith(w.off), where);
        assert.equal(await isOn("mcp"), false, where);
        await Promise.all([page.waitForResponse((r) => r.request().method() === "POST"), undo.click()]);
        await page.waitForFunction(() => document.querySelector('.lib-section[data-section="mcp"] [aria-checked="true"]'));
        await undo.waitFor({ state: "detached" });

        // two at once: both are saved, the second over the first
        await page.evaluate(() => { for (const id of ["mcp", "skills"]) document.querySelector(`.lib-section[data-section="${id}"] [role="switch"]`).click(); });
        await page.waitForFunction((name) => document.querySelector("#status").textContent.startsWith(name), w.skills);
        assert.deepEqual(posts.map(([p, b]) => [p, b.config.disabled]), ["mcp", "", "mcp", "mcp,skills"].map((x) => ["/api/plugins/builtin", x]), where);
        assert.deepEqual([await isOn("mcp"), await isOn("skills")], [false, false], where);
        assert.deepEqual(navigations, [], where);

        // the Library page: MCP servers and Skills gone from its
        // tabs and the sidebar's list, and Skills, open last, gives way to
        // the first tab
        await page.evaluate(() => document.querySelector('#nav button[data-view="library"]').click());
        // (the tabs are drawn at every width; from 1024 points the sidebar shows them instead)
        await page.waitForFunction((n) => document.querySelectorAll("#view-library .lib-tabs .opt").length === n, TABS.length - 2);
        const ids = await page.evaluate(() => [...document.querySelectorAll("#view-library .lib-tabs .opt")].map((b) => b.dataset.seg));
        assert.deepEqual(ids, TABS.filter((x) => x !== "mcp" && x !== "skills"), where);
        assert.equal(await page.locator("#view-library .lib-tabs .opt.on").getAttribute("data-seg"), "instructions", where);
        if (width >= 1024) {
          await page.waitForFunction((n) => document.querySelectorAll(".nav-sub:not(.leaving) .nav-s").length === n, TABS.length - 2);
          const side = await sideTabs(page);
          assert.ok(!side.some((n) => n.startsWith(w.mcp) || n.startsWith(w.skills)), `${where}: the sidebar lists a hidden tab: ${side}`);
        }
        assert.equal(await page.evaluate(() => document.scrollingElement.scrollWidth - innerWidth <= 1), true, `${where}: the page scrolls sideways`);

        await page.evaluate(() => document.querySelector('#nav button[data-view="plugins"]').click());
        await section("mcp").waitFor();
        assert.deepEqual([await isOn("instructions"), await isOn("mcp"), await isOn("skills")], [true, false, false], where);
        // a change refused goes back
        await page.route("**/api/plugins/builtin", (r) => r.request().method() === "POST"
          ? r.fulfill({ status: 400, json: { error: "Section change refused" } }) : r.fallback(), { times: 1 });
        await turned("instructions");
        await page.waitForFunction(() => document.querySelector('.lib-section[data-section="instructions"] [aria-checked="true"]'));
        assert.equal(await page.locator("#status").textContent(), "Section change refused", where);
        assert.deepEqual(navigations, [], where);

        // the last section can be switched off too
        config.disabled = TABS.filter((x) => x !== "instructions").join(",");
        await page.goto("http://magpie.test/?view=plugins");
        await builtinTab();
        assert.equal(await page.locator('#builtinList .lib-section [aria-checked="true"]').count(), 1, `${where}: one on`);
        const before = posts.length;
        await turned("instructions");
        await undo.waitFor();
        assert.equal(posts.length, before + 1);
        assert.equal(posts.at(-1)[1].config.disabled, TABS.join(","));
        assert.equal(await page.locator('#builtinList .lib-section [aria-checked="true"]').count(), 0);
        assert.deepEqual([...new Set(posts.map(([p]) => p))], ["/api/plugins/builtin"], where);
        assert.deepEqual(errors, [], where);
        await context.close();
      }
    });
  }
}
