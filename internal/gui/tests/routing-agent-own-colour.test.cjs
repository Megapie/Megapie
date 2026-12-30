const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ROUTING_ASSETS || path.join(__dirname, "../assets"));

const AGENTS = [["qwenpaw", "QwenPaw"], ["zcode", "ZCode"], ["gemini", "Gemini CLI"], ["deveco", "DevEco"]];
const ago = (s) => new Date(Date.now() - s * 1e3).toISOString();
const route = (id, agent) => {
  const seat = { id: `p${id}#k`, provider: `p${id}`, name: `Provider ${id}`, who: `key-${id}`, kind: "key", model: "glm-5.1" };
  return { id, seq: id, time: ago(5 - id), agent, model: "glm-5.1", provider: seat.provider, done: false, order: [seat],
    tries: [{ id: seat.id, model: seat.model, start: ago(4), done: false }] };
};

function serve(lang, theme, live) {
  return async (request) => {
    const url = new URL(request.request().url());
    const json = (data) => request.fulfill({ json: data });
    if (url.pathname === "/boot.js") return request.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"${theme}",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: AGENTS.map(([id, name]) => ({ id, name, path: "", fields: [] })), profiles: [], settings: { lang, theme } });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) {
        if (live.queued.length) return json(live.queued.shift());
        live.pending.push(request);
        return;
      }
      return json({ mine: true, now: new Date().toISOString(), seq: 1, totals: { requests: 4, rerouted: 0, errors: 0 }, routes: AGENTS.map(([id], i) => route(i + 1, id)) });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], pools: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await request.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    for (const [width, theme] of [[1100, "light"], [420, "dark"]]) {
      test(`${engine} ${lang} ${width}px ${theme}: agent colours are automatic`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await browser.newPage({ viewport: { width, height: 900 }, reducedMotion: "reduce", colorScheme: theme });
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (error) => errors.push(error.message));
        const live = { pending: [], queued: [], seq: 1 };
        await page.route("**/*", serve(lang, theme, live));
        // each agent's colour, by its id: its node's, its wire's, and its rows' swatches
        const colours = () => page.evaluate(() => Object.fromEntries([...document.querySelectorAll(".rt-src[data-agent]")]
          .map((n) => [n.dataset.agent, n.style.getPropertyValue("--agent").trim()])));
        const menu = page.locator(".pop.row-menu");
        const node = page.locator('.rt-src[data-agent="qwenpaw"]');
        await page.addInitScript(() => localStorage.setItem("magpie.routingAgentHues", '{"qwenpaw":"#123456"}'));
        await page.goto("http://magpie.test/?view=routing");
        await page.waitForFunction(() => document.querySelectorAll(".rt-src").length === 4);
        await page.waitForFunction(() => document.querySelectorAll(".rt-req").length >= 4);
        const before = await colours();
        assert.equal(new Set(Object.values(before)).size, 4, "agents' colours: " + JSON.stringify(before));

        await node.click({ button: "right" });
        assert.equal(await menu.count(), 0);
        assert.notEqual(before.qwenpaw, "#123456");
        assert.deepEqual(errors, []);
      });
    }
  }
}
