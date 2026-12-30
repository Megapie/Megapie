// Run with Node's test runner and Playwright on the module path; see README.md.
// Library's Skills and Claude plugins hold no field at first: a line with a
// magnifier over the list read as a second Discover (the owner, 12-30).
// Install from address opens it. No backend: the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const HOME = "/Users/tester";
const view = {
  dir: `${HOME}/.magpie/library`, backups: `${HOME}/.magpie/backups`, home: HOME,
  agents: [{ id: "claude", name: "Claude Code", icon: "", skills: `${HOME}/.claude/skills`, mcp: `${HOME}/.claude.json` }],
  instructions: { agents: [], sets: [] }, servers: [], foundServers: [], projects: [], foundSkills: [], skills: [], plugins: [], problems: [],
};
const words = {
  en: { open: "Install from address", skills: "No skills yet", plugins: "No Claude plugins in the library yet" },
  zh: { open: "从地址安装", skills: "还没有技能", plugins: "资源库里还没有 Claude 插件" },
};
const tabs = {
  skills: { field: "source", found: { kind: "folder", source: "/src", candidates: [{ name: "alpha", path: "alpha", description: "" }] } },
  plugins: { field: "plsource", found: { source: "/src", candidates: [{ name: "alpha", description: "" }] } },
};

function serve(lang, st) {
  return async (route) => {
    const req = route.request(), url = new URL(req.url()), at = url.pathname;
    const json = (data) => route.fulfill({ json: data });
    if (at === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:${JSON.stringify(lang)},theme:"light"};` });
    if (at === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (at === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [] });
    if (at === "/api/groups") return json({ groups: [], models: [] });
    if (at === "/api/usage/quotas") return json([]);
    if (at === "/api/library") return json(view);
    const probe = /^\/api\/library\/(skills|plugins)\/probe$/.exec(at);
    if (probe) { await st.hold; return json(tabs[probe[1]].found).catch(() => {}); }
    if (/^\/api\/library\/(skills|plugins)\/install$/.test(at)) { st.installs.push(req.postDataJSON().source); return json(view); }
    if (at.startsWith("/api/")) return json({});
    if (url.host !== "magpie.test") return route.fulfill({ status: 404, body: "" });
    const file = path.join(assets, at === "/" ? "index.html" : at);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    const body = await fs.readFile(file).catch(() => null);
    await (body ? route.fulfill({ body, contentType }) : route.fulfill({ status: 404, body: "" }));
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(words)) for (const [tab, { field }] of Object.entries(tabs)) {
    test(`${engine} ${lang}: ${tab} are installed from an address asked for by a button`, async (t) => {
      const browser = await (engine === "webkit" ? webkit : chromium).launch();
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 1100, height: 760 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      const errors = [], st = { installs: [], hold: null };
      page.on("pageerror", (e) => errors.push(e.message));
      await page.addInitScript((tab) => localStorage.setItem("magpie.libTab", tab), tab);
      await page.route("**/*", serve(lang, st));
      await page.goto("http://magpie.test/?view=library");
      if (tab === "skills") await page.locator('.lib-skillparts .opt[data-seg="library"]').click();
      const v = page.locator("#view-library"), open = v.locator('[data-lib="install-from"]'), inp = v.locator(`[data-lib="${field}"]`), none = v.locator(".lib-empty");
      const focused = (l) => l.evaluate((e) => e === document.activeElement);

      await open.waitFor();
      assert.equal(await open.textContent(), words[lang].open);
      assert.match(await none.textContent(), new RegExp("^" + words[lang][tab]));
      assert.equal(await inp.count(), 0, "a field before it is asked for");

      // opened, it is typed in at once; Escape puts it away
      await open.click();
      assert.ok(await focused(inp), "the field isn't focused");
      assert.equal(await none.count(), 0, "the empty list says it over again");
      await page.keyboard.press("Escape");
      assert.equal(await inp.count(), 0);
      assert.ok(await focused(open), "the focus isn't back on the button");

      // put away while it looks: what it finds doesn't open it again, and
      // it can be asked again
      const held = Promise.withResolvers();
      st.hold = held.promise;
      await open.click();
      await inp.fill("/src");
      const asked = page.waitForRequest((r) => r.url().endsWith("/probe"));
      await inp.press("Enter");
      const answered = (await asked).response();
      await inp.press("Escape");
      st.hold = null;
      held.resolve();
      await answered.catch(() => {});
      await open.click();
      assert.equal(await inp.inputValue(), "");
      assert.equal(await v.locator(".lib-probe").count(), 0, "what the one put away found");

      await inp.fill("/src");
      await inp.press("Enter");
      const go = v.locator(".lib-probefoot button.primary");
      await go.click();
      await inp.waitFor({ state: "detached" });
      assert.deepEqual(st.installs, ["/src"]);
      assert.deepEqual(errors, []);
    });
  }
}
