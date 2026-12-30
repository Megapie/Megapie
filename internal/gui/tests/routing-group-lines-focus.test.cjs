// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ROUTING_ASSETS || path.join(__dirname, "../assets"));
const models = [
  { id: "a/cheap", name: "cheap", providerName: "A", icon: "generic" },
  { id: "b/dear", name: "dear", providerName: "B", icon: "generic" },
];
const info = (ids) => ids.map((id) => ({ id, ready: true, provider: id.split("/")[0], name: id.split("/")[0].toUpperCase() }));
const groups = ["mix", "even", "idle", "other"].map((id) => ({ id, name: id[0].toUpperCase() + id.slice(1), members: ["a/cheap", "b/dear"], ready: true, memberInfo: info(["a/cheap", "b/dear"]) }));
const day = (k) => { const d = new Date(); d.setDate(d.getDate() - 13 + k); return d.toISOString().slice(0, 10); };
const tokens = { days: [...Array(14)].map((_, k) => day(k)), groups: { mix: [...Array(14)].map(() => 1_000_000) } };
function serve(lang, web, o) {
  const state = { agents: [{ id: "claude", name: "Claude Code", path: "/test/claude", fields: [] }], profiles: [], settings: { lang, theme: "light" } };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:${web}};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {});
      return json({ mine: true, now: new Date().toISOString(), seq: 0, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json({ models, pools: [], deciders: [], found: true, groups, templates: [] });
    if (url.pathname === "/api/usage/groups") {
      o.asked.push(Date.now());
      if (o.held) await o.held;
      return json(tokens);
    }
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file), contentType });
  };
}

// the page's boot under the whole suite's load (#3478)
const boot = 15000;

async function open(t, engine, lang, width, web, o) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  const page = await (await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "reduce" })).newPage();
  t.after(async () => {
    if (process.env.ARTIFACT_DIR) {
      await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
      await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-routing-group-lines-focus.png`) });
    }
    await browser.close();
  });
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  o.asked = [];
  await page.route("**/*", serve(lang, web, o));
  await page.goto("http://magpie.test/?view=groups");
  await page.locator('#view-groups .rt-group[data-id="other"]').waitFor({ timeout: boot });
  return { page, errors };
}
const asked = async (page, o, n = 1) => {
  for (let i = 0; i < 150 && o.asked.length < n; i++) await page.waitForTimeout(100);
  assert(o.asked.length >= n, `asked ${n}×`);
};
const isFocused = (loc) => loc.evaluate((e) => e === document.activeElement);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    for (const { width, web } of [{ width: 1280, web: false }, { width: 390, web: true }]) {
      test(`${engine} ${lang} ${width}px: the tokens read while the filter is in use are on the cards at once`, async (t) => {
        let release;
        const o = { held: new Promise((ok) => { release = ok; }) };
        const { page, errors } = await open(t, engine, lang, width, web, o);
        const view = page.locator("#view-groups");
        await asked(page, o);
        const filter = view.locator(".rt-gsec input.rt-gfilter");
        await filter.focus();
        const top = (await filter.boundingBox()).y, scrolled = await view.evaluate((v) => v.scrollTop);
        const answered = page.waitForResponse((r) => new URL(r.url()).pathname === "/api/usage/groups");
        release();
        await answered;
        await view.locator('.rt-group[data-id="mix"] .rt-gtok').waitFor({ timeout: 5000 });
        assert.equal(await isFocused(filter), true, "the filter kept its focus");
        assert(Math.abs((await filter.boundingBox()).y - top) < 1, "the filter stayed where it was");
        assert.equal(await view.evaluate((v) => v.scrollTop), scrolled, "the view didn't scroll");
        // typed into, the filter narrows the cards as ever, the lines kept
        await filter.type("mix");
        await page.waitForFunction(() => document.querySelectorAll("#view-groups .rt-group[data-id]").length === 1);
        await filter.fill("");
        await page.waitForFunction(() => document.querySelectorAll("#view-groups .rt-group[data-id]").length === 4);
        // focus gone: the cards drawn whole, each line on it once
        const drawn = await view.locator('.rt-group[data-id="mix"]').elementHandle();
        await filter.evaluate((e) => e.blur());
        await page.waitForFunction((d) => !d.isConnected, drawn);
        assert.equal(await view.locator('.rt-group[data-id="mix"] .rt-gtok').count(), 1);
        assert.deepEqual(errors, []);
      });
    }
  }
}
