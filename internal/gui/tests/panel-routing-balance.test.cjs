// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));
const now = new Date();
const at = (min) => new Date(now.getTime() - min * 60e3).toISOString();
const REMOTE = "Remote MegaPie (Mac mini)";
const ACCOUNT = "will.wang.longer.account.name@example-company.com";
const remote = { id: "studio@will", provider: "studio", name: REMOTE, kind: "account", who: ACCOUNT, model: "gpt-6-sol" };
const claude = { id: "claude:a", provider: "claude", name: "Claude", kind: "account", who: "ann@example.com", model: "claude-opus-5" };
const ok = (w, min, extra = {}) => ({ id: w.id, model: w.model, start: at(min), done: true, status: 200, ms: 1500, ...extra });
const routes = [
  { id: 101, seq: 101, time: at(6), agent: "codex", model: "studio/gpt-6-sol", provider: "studio", order: [remote],
    tries: [ok(remote, 6)], done: true, status: 200, ms: 1500, tokens: 900 },
  { id: 102, seq: 102, time: at(3), agent: "memory", model: "claude/claude-opus-5", provider: "claude", order: [claude],
    tries: [ok(claude, 3)], done: true, status: 200, ms: 1500, tokens: 3000 },
];

function serve(lang) {
  const state = { agents: [{ id: "codex", name: "Codex", path: "/test/config.toml", fields: [] }, { id: "memory", name: "Memory", path: "/test/memory.json", fields: [] }], profiles: [], settings: { lang, theme: "light" } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data }).catch(() => {});
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) await new Promise((r) => setTimeout(r, 20e3));
      return json({ mine: true, now: now.toISOString(), seq: 102, totals: { requests: 2, rerouted: 0, errors: 0 }, routes });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], gateway: { running: true, window: true } });
    if (url.pathname.startsWith("/api/window/")) return route.fulfill({ status: 204 });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType }).catch(() => {});
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of (process.env.LANGS ? process.env.LANGS.split(",") : ["en", "zh"])) {
    test(`${engine} ${lang}: Routing keeps its alignment with long provider names`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const errors = [], pages = [];
      t.after(async () => {
        if (process.env.ARTIFACT_DIR) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          for (const [name, p] of pages) await p.locator(".rt-stage").first().screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${name}.png`) }).catch(() => {});
        }
        await browser.close();
      });
      const open = async (url, viewport, name) => {
        const page = await (await browser.newContext({ viewport, reducedMotion: "reduce" })).newPage();
        pages.push([name, page]);
        page.setDefaultTimeout(10000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang));
        await page.goto(url);
        return page;
      };

      // the window's Routing page is as it was: its agent at its stage's
      // edge, and none of the panel's stage on it, wide and narrow
      for (const width of [1100, 420]) {
        const win = await open("http://magpie.test/?view=routing", { width, height: 760 }, `window-${width}`);
        await win.locator(".rt-stage .rt-src").first().waitFor();
        const w = await win.locator(".rt-stage").evaluate((s) => ({
          left: s.querySelector(".rt-src").getBoundingClientRect().left - s.getBoundingClientRect().left,
          cols: getComputedStyle(s).gridTemplateColumns,
          panel: s.querySelectorAll(".ps-node, .ps-of").length,
          // every box on the stage, to compare with older assets
          boxes: [...s.querySelectorAll("*")].map((e) => { const r = e.getBoundingClientRect(); return [Math.round(r.left), Math.round(r.top), Math.round(r.width), Math.round(r.height)].join(","); }).join(";"),
        }));
        if (process.env.MEASURE) console.log(`MEASURE ${engine} ${lang} window-${width} ${JSON.stringify(w)}`);
        // 2px in at 1100px, at the edge at 420px, before this as after
        assert(Math.abs(w.left - (width > 600 ? 2 : 0)) <= 1, `the window's agent starts ${w.left}px in at ${width}px`);
        assert.equal(w.panel, 0);
      }

      assert.deepEqual(errors, []);
    });
  }
}
