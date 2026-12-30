// Run with Node's test runner and Playwright on the module path; see README.md.
// #5395 (Musikrv77852 on X): DeepSeek Harness compacts on the session's
// latest model, so switching away from a model whose provider is out of its
// limit failed on the compaction. Its row has a square for the model its
// compactions go on, in the app's own picker; the Routing story says why a
// compaction went there. All APIs are faked.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { recordNavigationErrors } = require("./reader.cjs");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const models = [
  { value: "fake/m1", label: "M1", ref: "fake/m1", group: "Fake" },
  { value: "fake/m2", label: "M2", ref: "fake/m2", group: "Fake" },
];
const fresh = (wired = true) => ({
  agents: [{
    id: "dsh", name: "DeepSeek Harness", path: "/test/.dsh/profiles/web.json", icon: "deepseek-color", wired,
    fields: [
      { key: "model", label: "model", value: wired ? "magpie/fake/m1" : "", options: wired ? models.map((m) => ({ ...m, value: "magpie/" + m.value })) : [] },
      { key: "compact_model", label: "compaction model", value: "", options: wired ? models.map((m) => ({ ...m, value: "magpie/" + m.value })) : [] },
    ],
  }, { id: "codex", name: "Codex", path: "/test/.codex/config.toml", icon: "codex-color", wired, fields: [] }],
  profiles: [],
});

const now = new Date();
const at = (i) => new Date(now.getTime() - (i + 1) * 60e3).toISOString();
const seat = { id: "fake", provider: "fake", name: "Fake", who: "Test key", kind: "key", agent: "dsh", model: "m2" };
const routes = [
  { id: 1, seq: 1, time: at(0), agent: "dsh", model: "fake/m1", provider: "fake", kind: "compact", moved: { to: "fake/m2", why: "dsh-compact" },
    order: [seat], tries: [{ id: "fake", model: "m2", start: at(0), done: true, status: 200, ms: 900 }], done: true, status: 200, ms: 900, tokens: 1200 },
  { id: 4, seq: 4, time: at(3), agent: "codex", model: "fake/m1", provider: "fake", kind: "compact",
    order: [{ ...seat, agent: "codex", model: "m1" }], tries: [{ id: "fake", model: "m1", start: at(3), done: true, status: 200, ms: 900 }], done: true, status: 200, ms: 900, tokens: 1200 },
];

function server(lang, fixture) {
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ ...fixture.state, settings: { lang, theme: "light" } });
    if (url.pathname === "/api/set") {
      const body = req.postDataJSON();
      fixture.sets.push(body);
      fixture.state = JSON.parse(JSON.stringify(fixture.state));
      fixture.state.agents.find((a) => a.id === body.agent).fields.find((f) => f.key === body.field).value = body.value;
      return json({ ...fixture.state, settings: { lang, theme: "light" } });
    }
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.has("wait")) return new Promise(() => {});
      return json({ mine: true, now: now.toISOString(), seq: 4, totals: { requests: 4, rerouted: 0, errors: 0 }, routes });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/gateway/session-titles") return json({ titles: {} });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/agents/cli") return json({ agents: {}, pending: false });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

// Expected reader-facing words, independent of the translation lookup.
const W = {
  en: { unset: "compaction model: the session's model", def: "Default", note: "each compaction on the session's model", set: "compaction model: M2",
    moved: "DeepSeek Harness asked for fake/m1 to compact its conversation; MegaPie served it on fake/m2, the model set for its compaction." },
  zh: { unset: "压缩模型：会话所用的模型", def: "默认", note: "每次压缩都用会话所用的模型", set: "压缩模型：M2",
    moved: "DeepSeek Harness 请求用 fake/m1 压缩会话；改用 fake/m2，即为压缩设置的模型。" },
};

const row = '.row.agent[data-id="dsh"]';
const written = (page) => page.waitForResponse((r) => new URL(r.url()).pathname === "/api/set");
const engines = process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"];
const langs = process.env.LANGS ? process.env.LANGS.split(",") : Object.keys(W);

for (const engine of engines) {
  for (const lang of langs) {
    for (const width of [1100, 420]) {
      test(`${engine} ${lang} ${width}px: DeepSeek Harness's compaction square and routing story`, async (t) => {
        const w = W[lang];
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        const page = await browser.newPage({ viewport: { width, height: 760 } });
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [], fixture = { state: fresh(), sets: [] };
        recordNavigationErrors(page, engine, errors);
        await page.route("**/*", server(lang, fixture));
        t.after(async () => {
          if (process.env.ARTIFACT_DIR) {
            await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
            await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-dsh-compact-model.png`) });
          }
          await browser.close();
        });
        await page.goto("http://magpie.test/");
        await page.locator(row).waitFor();
        await page.locator(`${row} .ag-link`).click();
        await page.locator(`${row} .ag-exp`).waitFor();

        const square = page.locator(`${row} .ag-exp .field.extra[data-key="compact_model"]`);
        assert.equal(await square.count(), 1, "the opened row has one compaction square");
        assert.equal(await page.locator(`${row} .field:not(.extra)[data-key="compact_model"]`).count(), 0, "no plain picker");
        assert.equal(await square.getAttribute("title"), w.unset, "translated unset title");
        assert.equal(await square.getAttribute("aria-label"), w.unset);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, "no sideways scroll");
        const box = await square.boundingBox();
        assert(box && box.x >= 0 && box.x + box.width <= width, JSON.stringify(box));

        const y = await page.evaluate(() => scrollY);
        await square.click();
        await page.locator("#pop:not([hidden]) #list li").first().waitFor();
        assert.equal(await page.locator("#pop").evaluate((e) => e.classList.contains("model-picker")), true, "app's own model picker");
        assert.equal(await page.locator("select").count(), 0, "no native select");
        const first = await page.locator("#pop #list li").first().evaluate((e) => [e.querySelector(".v")?.textContent, e.querySelector(".n")?.textContent]);
        assert.deepEqual(first, [w.def, w.note], "translated Default first");
        const pop = await page.locator("#pop").boundingBox();
        assert(pop && pop.x >= 0 && pop.x + pop.width <= width, JSON.stringify(pop));

        let wrote = written(page);
        await page.locator("#pop #list li", { hasText: "M2" }).first().click();
        await wrote;
        await page.waitForFunction(() => document.querySelector('.row.agent[data-id="dsh"] .field.extra.set[data-key="compact_model"]'));
        assert.deepEqual(fixture.sets, [{ agent: "dsh", field: "compact_model", value: "magpie/fake/m2" }], "the pick posts the model as the model field spells it");
        assert.equal(await square.getAttribute("title"), w.set);
        assert.equal(await page.evaluate(() => scrollY), y, "picking does not scroll");

        await square.click();
        await page.locator("#pop:not([hidden]) #list li").first().waitFor();
        wrote = written(page);
        await page.locator("#pop #list li").first().click();
        await wrote;
        await page.waitForFunction(() => !document.querySelector('.row.agent[data-id="dsh"] .field.extra.set[data-key="compact_model"]'));
        assert.deepEqual(fixture.sets.at(-1), { agent: "dsh", field: "compact_model", value: "" }, "Default posts an empty value");
        assert.equal(await square.getAttribute("title"), w.unset);

        fixture.state = fresh(false);
        await page.goto("http://magpie.test/");
        await page.locator(row).waitFor();
        assert.equal(await page.locator(`${row} .field[data-key="compact_model"]`).count(), 0, "off MegaPie's route, no square");

        fixture.state = fresh();
        await page.goto("http://magpie.test/?view=routing");
        await page.locator(".rt-req").nth(1).waitFor();
        const titles = await page.locator(".rt-req").evaluateAll((es) => es.map((e) => e.getAttribute("title") || ""));
        const codex = titles.findIndex((title) => title.startsWith("Codex · fake/m1 → fake"));
        assert(codex >= 0, titles.join("\n"));
        await page.locator(".rt-req").nth(codex).click();
        const steps = await page.locator(".rt-steps").textContent();
        assert.match(steps, /fake\/m1/);
        assert.doesNotMatch(steps, /fake\/m2/);
        const why = w.moved;
        const i = titles.findIndex((x) => x.includes("\n" + why));
        assert(i >= 0, `no row's title says\n${why}\nin\n${titles.join("\n--\n")}`);
        await page.locator(".rt-req").nth(i).evaluate((e) => e.click());
        await page.waitForFunction((n) => document.querySelectorAll(".rt-req")[n]?.getAttribute("aria-pressed") === "true", i);
        const story = await page.locator(".rt-steps").textContent();
        assert.equal(story.split(why).length - 1, 1, `${why}\nonce in\n${story}`);
        assert.deepEqual(errors, []);
      });
    }
  }
}
