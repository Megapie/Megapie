// Run with Node's test runner and Playwright on the module path; see README.md.
// MegaPie gives agents a Claude plugin's skills and MCP servers. What else a
// plugin brings, its commands, subagents and hooks, went with nothing said.
// Now it is named under the plugin before it is installed, in what the page
// says as it is installed or updated, and in its dialog with why; an update
// that found nothing new and a plugin that goes with all it has say nothing
// of it. In English and Chinese. No backend: the API is faked.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const HOME = "/Users/summit";
const agent = (id, name) => ({ id, name, icon: "", skills: `${HOME}/.${id}/skills`, mcp: `${HOME}/.${id}/mcp.json` });
const GIVEN = "MegaPie gives agents only a plugin's skills and MCP servers", WHOLE = "Claude Code runs it only with the plugin whole";
const left = (...whats) => whats.map((what) => ({ what, why: GIVEN }));
const LEFT = {
  mixed: [...left("commands", "subagents", "hooks"), { what: "monitor watch", why: WHOLE }],
  shipper: left("commands"),
};
const notices = (name) => LEFT[name].map((x) => ({ agent: "", what: "plugin:" + name, error: x.what + ": " + x.why }));
const plugin = (name) => ({ name, version: "1.0.0", agents: ["claude"], skills: [name + "-tdd"], left: LEFT[name], source: "https://github.com/acme/" + name, installed: "2026-12-30" });
const lib = (names) => ({
  dir: `${HOME}/.config/megapie/library`, backups: `${HOME}/.config/megapie/backups`, home: HOME, agents: [agent("claude", "Claude Code")],
  instructions: { agents: [] }, servers: [], skills: [], foundServers: [], projects: [], foundSkills: [], problems: [], plugins: [...names].sort().map(plugin),
});
const FOUND = { source: "acme/market", candidates: [{ name: "mixed", skills: 1, mcp: 0, left: LEFT.mixed }, { name: "plain", skills: 2, mcp: 1 }] };

const SAYS = {
  en: {
    pick: "Not carried: commands, subagents, hooks, Background monitor watch",
    installed: "1 plugin installed · Not carried: commands, subagents, hooks, Background monitor watch",
    updated: "mixed is updated · Not carried: commands, subagents, hooks, Background monitor watch",
    current: "mixed is already up to date",
    all: "2 Claude plugins up to date · Not carried: mixed (commands, subagents, hooks, Background monitor watch), shipper (commands)",
    dialog: ["commands, subagents, hooks — " + GIVEN, "Background monitor watch — " + WHOLE],
  },
  zh: {
    pick: "未带上：命令, 子代理, Hooks, 后台监视器 watch",
    installed: "已安装 1 个插件 · 未带上：命令, 子代理, Hooks, 后台监视器 watch",
    updated: "mixed 已更新 · 未带上：命令, 子代理, Hooks, 后台监视器 watch",
    current: "mixed 已是最新",
    all: "2 个 Claude 插件已是最新 · 未带上：mixed (命令, 子代理, Hooks, 后台监视器 watch), shipper (命令)",
    dialog: ["命令, 子代理, Hooks — MegaPie 只把插件的技能和 MCP 服务器给 Agent", "后台监视器 watch — 插件整个装进 Claude Code 时才会运行"],
  },
};

function server(lang, st) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/library") return json(lib(st.names));
    if (url.pathname === "/api/library/plugins/probe") return json(FOUND);
    if (url.pathname.startsWith("/api/library/plugins/")) {
      const result = { changed: ["claude"], problems: [], ...st.next };
      if (result.installed) st.names = [...new Set([...st.names, ...result.installed])];
      return json({ ...lib(st.names), result });
    }
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], gateway: { running: true } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": what of a Claude plugin isn't carried is said", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const [lang, says] of Object.entries(SAYS)) {
      await t.test(lang, async () => {
        const st = { names: ["shipper"], next: null }, errors = [];
        const ctx = await browser.newContext({ viewport: { width: 440, height: 900 }, reducedMotion: "reduce" });
        await ctx.addInitScript(() => { try { localStorage.setItem("magpie.libTab", "plugins"); } catch {} });
        const page = await ctx.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", server(lang, st));
        await page.goto("http://magpie.test/");
        await page.locator('button[data-view="library"]').click();
        const v = page.locator("#view-library");
        const row = (name) => v.locator(".lib-plugin").filter({ has: page.locator(".name", { hasText: name }) });
        // what the page says once a change is through, and in which tone
        const told = async (press) => {
          await page.evaluate(() => (document.querySelector("#status").className = "status"));
          await press();
          await page.waitForFunction(() => /\b(ok|warn|err)\b/.test(document.querySelector("#status").className));
          return page.evaluate(() => [document.querySelector("#status").textContent.trim(), document.querySelector("#status").className.match(/ok|warn|err/)[0]]);
        };

        // before it is installed
        await v.locator('[data-lib="install-from"]').first().click();
        await v.locator('input[data-lib="plsource"]').fill("acme/market");
        await v.locator(".lib-plfind .lib-find button.action").click();
        const pick = (name) => v.locator(".lib-plpick").filter({ has: page.locator(".name", { hasText: name }) });
        await pick("mixed").waitFor();
        assert.deepEqual(await pick("mixed").locator(".lib-plleft").allTextContents(), [says.pick]);
        assert.equal(await pick("plain").locator(".lib-plleft").count(), 0, "one that goes with all it has");
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth), false, "wider than the window");

        // as it is installed, and as an update brings it again
        await pick("mixed").locator("input").check();
        st.next = { installed: ["mixed"], skipped: notices("mixed") };
        assert.deepEqual(await told(() => v.locator(".lib-probefoot button.primary").click()), [says.installed, "warn"]);
        await row("mixed").waitFor();
        const update = async () => { await row("mixed").hover(); await row("mixed").locator(".lib-plupdate").click(); };
        st.next = { skipped: notices("mixed") };
        assert.deepEqual(await told(update), [says.updated, "warn"]);
        st.next = { current: ["mixed"] };
        assert.deepEqual(await told(update), [says.current, "ok"]);
        st.next = { updated: ["mixed", "shipper"], skipped: [...notices("mixed"), ...notices("shipper")] };
        await v.locator(".lib-pluginshead .lib-barmore").click();
        assert.deepEqual(await told(() => page.locator(".rm-item.lib-updallnow").click()), [says.all, "warn"]);

        // and in its dialog, why
        await row("mixed").locator(".name").click();
        const lines = page.locator("#modal .lib-plleft .hint");
        await lines.first().waitFor();
        assert.deepEqual(await lines.allTextContents(), says.dialog);
        assert.deepEqual(errors, []);
        await ctx.close();
      });
    }
  });
}
