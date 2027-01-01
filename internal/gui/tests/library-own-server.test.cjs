// Run with Node's test runner and Playwright on the module path; see README.md.
// A server given to an agent that has one of its own by the same name takes
// its place, which went with nothing said. The page now says whose, and how
// to have it back, wherever it gives an agent a server: a chip, All, several
// pasted, several brought in, an app connected to the router. What else came
// of the change (an agent that couldn't be written) is still said, and a
// change that replaced none says what it did. In English and Chinese. No
// backend: the API is faked.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const HOME = "/Users/summit";
const agent = (st, id, name) => ({ id, name, icon: "", mcp: `${HOME}/.${id}/mcp.json`, hub: st.router && st.servers.some((s) => s.agents.includes(id)) ? "on" : undefined });
const sv = (name, agents) => ({ name, transport: "stdio", command: name + "-mcp", agents });
const lib = (st) => ({
  dir: `${HOME}/.config/megapie/library`, backups: `${HOME}/.config/megapie/backups`, home: HOME,
  agents: [agent(st, "claude", "Claude Code"), agent(st, "codex", "Codex")], mcpHub: st.router, hubPath: "/mcp/magpie/hub/",
  instructions: { agents: [] }, servers: st.servers, skills: [], foundServers: st.found, projects: [], foundSkills: [], problems: [], plugins: [],
});
const REFUSED = "config.toml: permission denied";
const SAYS = {
  en: {
    one: "The library's github replaced Claude Code's own server of the same name — turn it off there to get that one back",
    both: "The library's github replaced Claude Code, Codex's own server of the same name — turn it off there to get that one back",
    two: "The library's github, linear replaced Codex's own server of the same name — turn it off there to get that one back",
    failed: "Codex: " + REFUSED,
    removed: "Removed from Claude Code",
    connected: "Claude Code is connected — restart it to use MegaPie's tools",
    brought: "linear is in the library now, for Claude Code, Codex",
    stuck: "stuck wasn't brought in: " + REFUSED,
    bringIn: "Bring in",
  },
  zh: {
    one: "资源库的 github 已替换 Claude Code 里原有的同名服务器，在那里关掉就会恢复",
    both: "资源库的 github 已替换 Claude Code, Codex 里原有的同名服务器，在那里关掉就会恢复",
    two: "资源库的 github, linear 已替换 Codex 里原有的同名服务器，在那里关掉就会恢复",
    failed: "Codex：" + REFUSED,
    removed: "已从 Claude Code 中移除",
    connected: "Claude Code 已连接——重启它即可使用 MegaPie 的工具",
    brought: "linear 已加入资源库，给 Claude Code, Codex",
    stuck: "stuck 未能导入：" + REFUSED,
    bringIn: "导入",
  },
};

function server(lang, st) {
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light", gateway: "http://127.0.0.1:3425" } });
    if (url.pathname === "/api/library") return json(lib(st));
    if (url.pathname === "/api/library/mcp/check") return json({ servers: Object.fromEntries(req.postDataJSON().names.map((n) => [n, { state: "ok", tools: 2 }])) });
    if (url.pathname.startsWith("/api/library/servers/") && req.method() === "POST") {
      const body = req.postDataJSON(), what = url.pathname.split("/").at(-1);
      let result = { changed: ["claude"], problems: [], ...st.next };
      if (what === "agents") st.servers = st.servers.map((s) => (s.name === body.name ? { ...s, agents: body.agents } : s));
      if (what === "agents-all") st.servers = st.servers.map((s) => ({ ...s, agents: body.agents }));
      if (what === "save") {
        st.servers = [...st.servers, body.server];
        result = { changed: ["codex"], problems: [], replaced: st.own.includes(body.server.name) ? { [body.server.name]: ["codex"] } : undefined };
      }
      if (what === "import-some") {
        st.found = st.found.filter((f) => f.server.name === "stuck");
        st.servers = [...st.servers, sv("linear", ["claude"])];
        result = { changed: ["claude"], problems: [], unimported: [{ what: "mcp:stuck", error: REFUSED }] };
      }
      return json({ ...lib(st), result });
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
  test(engine + ": an agent's own server that the library's replaced is said", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const [lang, says] of Object.entries(SAYS)) {
      // the page on one part of the MCP tab
      const open = async (part, st) => {
        const errors = [];
        const ctx = await browser.newContext({ viewport: { width: 1100, height: 900 }, reducedMotion: "reduce" });
        await ctx.addInitScript((part) => { try { localStorage.setItem("magpie.libTab", "mcp"); localStorage.setItem("magpie.mcpPart", part); } catch {} }, part);
        const page = await ctx.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", server(lang, st));
        await page.goto("http://magpie.test/");
        await page.locator('button[data-view="library"]').click();
        // what the page says once a change is through, and in which tone
        const told = async (press) => {
          await page.evaluate(() => (document.querySelector("#status").className = "status"));
          await press();
          await page.waitForFunction(() => /\b(ok|warn|err)\b/.test(document.querySelector("#status").className));
          return page.evaluate(() => [document.querySelector("#status").textContent.trim(), document.querySelector("#status").className.match(/ok|warn|err/)[0]]);
        };
        return { page, told, close: async () => { await ctx.close(); assert.deepEqual(errors, []); } };
      };
      const state = (more) => ({ servers: [sv("github", [])], found: [], own: [], router: false, next: null, ...more });

      await t.test(lang + ": a chip, and All", async () => {
        const st = state(), { page, told, close } = await open("servers", st);
        const chip = (sel) => page.locator("#view-library .lib-server .lib-agents " + sel);
        st.next = { replaced: { github: ["claude"] } };
        assert.deepEqual(await told(() => chip('[data-agent="claude"]').click()), [says.one, "warn"]);
        st.next = null;
        assert.deepEqual(await told(() => chip('[data-agent="claude"]').click()), [says.removed, "ok"]);
        st.next = { replaced: { github: ["claude"] }, problems: [{ agent: "codex", what: "mcp:github", error: REFUSED }] };
        assert.deepEqual(await told(() => chip('[data-agent="claude"]').click()), [says.failed + " · " + says.one, "warn"]);
        st.next = { replaced: { github: ["claude", "codex"] } };
        assert.deepEqual(await told(() => chip(".all").click()), [says.both, "warn"]);
        await close();
      });

      await t.test(lang + ": several pasted", async () => {
        const st = state({ servers: [sv("docs", ["codex"])], own: ["github", "linear"] }), { page, told, close } = await open("servers", st);
        await page.locator("#view-library .lib-server .name").first().click();
        await page.locator("#modal .lib-serverhead").waitFor();
        await page.locator("#modal .lib-editor").evaluate((ed) => {
          const data = new DataTransfer();
          data.setData("text", JSON.stringify({ mcpServers: { github: { command: "a" }, linear: { command: "b" }, plain: { command: "c" } } }));
          ed.dispatchEvent(new ClipboardEvent("paste", { bubbles: true, cancelable: true, clipboardData: data }));
        });
        await page.locator("#modal .lib-picks").waitFor();
        assert.deepEqual(await told(() => page.locator("#modal .bar button.primary").click()), [says.two, "warn"]);
        await close();
      });

      await t.test(lang + ": several brought in, one of them refused", async () => {
        const st = state({ servers: [], found: ["linear", "stuck"].map((n) => ({ server: sv(n, ["claude"]) })) }), { page, told, close } = await open("found", st);
        const row = (name) => page.locator("#view-library .lib-foundserver").filter({ has: page.locator(".name", { hasText: name }) });
        await row("linear").locator(".name").click({ modifiers: ["ControlOrMeta"] });
        await row("stuck").locator(".name").click();
        await page.locator(".lib-foundbar .lib-pickimport").click();
        const item = (name) => page.locator(".proto-menu .pm-item").filter({ hasText: name });
        await item("Codex").click();
        st.next = { replaced: { linear: ["codex"] } };
        const own = says.one.replace("github", "linear").replace("Claude Code", "Codex");
        assert.deepEqual(await told(() => item(says.bringIn).click()), [[says.brought, own, says.stuck].join(" · "), "warn"]);
        await close();
      });

      await t.test(lang + ": an app connected to the router", async () => {
        const st = state({ router: true }), { page, told, close } = await open("router", st);
        await page.locator(".lib-hubconnect").click();
        st.next = { replaced: { github: ["claude"] } };
        assert.deepEqual(await told(() => page.locator('.lib-hubagent[data-agent="claude"] .lib-switch').click()), [says.connected + " · " + says.one, "warn"]);
        await close();
      });
    }
  });
}
