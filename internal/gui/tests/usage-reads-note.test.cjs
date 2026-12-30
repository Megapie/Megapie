// Run with Node's test runner and Playwright on the module path; see README.md.
// Empty usage and request filters must explain their scope without
// asking to read a transcript or changing recording preferences.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const { ledger } = require("./app-pages.cjs");
const empty = { calls: 0, errors: 0, input: 0, output: 0, cache_read: 0, cache_write: 0, reasoning: 0, cost: 0, unpriced: 0, path: "/test/usage.jsonl", bucket: "day", series: [], agents: [], models: [] };

function serve(lang, log, populated) {
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/groups") return json({ groups: [], pools: [], models: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, calls: [], groups: [] } });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/settings") {
      if (req.method() === "POST") {
        const settings = req.postDataJSON();
        log.posts.push(settings);
        Object.assign(log.settings, settings);
      }
      return json(log.settings);
    }
    if (url.pathname === "/api/usage/requests") {
      const via = url.searchParams.get("via");
      log.requests.push(via);
      if (!populated) return json({ ...empty, rows: [], offset: 0, total: 0, by: {} });
      const data = ledger(url.searchParams.get("period"));
      const local = { ...data.rows[0], model: "local-model", req: "local-model", served: "local-model", route_id: 0, rid: "local", direct: true };
      const rows = via === "direct" ? [local] : via === "through" ? data.rows : [...data.rows, local];
      const count = { calls: 1, input: 1000, output: 135, cost: 0.01 };
      return json({ ...data, rows, total: rows.length, calls: rows.length, through: count, direct: count,
        timed: 0, ttft_ms: 0, decode_ms: 0, decode_out: 0, speeds: [], provider_speeds: [] });
    }
    if (url.pathname === "/api/usage") {
      log.overview.push(url.searchParams.get("via"));
      return json(empty);
    }
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname.startsWith("/api/window/")) return route.fulfill({ status: 204 });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404 }); }
  };
}


const BOTH = "Calls through MegaPie and agents' own session files are counted here.";
const OWN = "Calls through MegaPie are counted here. Agents' own calls are under Requests › not through MegaPie.";
const LANGS = [["en", 900], ["zh", 420], ["en", 390]];

async function openUsage(t, engine, lang, width, { through, requests } = {}) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width, height: 800 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(8000);
  page.setDefaultNavigationTimeout(60000);
  const log = { settings: { lang, theme: "light", directContext: false }, errors: [], posts: [], overview: [], requests: [] };
  page.on("pageerror", e => log.errors.push(e.message));
  await page.route("**/*", serve(lang, log, requests));
  if (through) await page.addInitScript(() => localStorage.setItem("magpie.usageVia", "through"));
  if (requests) await page.addInitScript(() => localStorage.setItem("magpie.usageTab", "requests"));
  await page.goto("http://magpie.test/?view=usage");
  return { page, log };
}

const fits = page => page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth);
const word = (page, key) => page.evaluate(s => t(s), key);
for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const [lang, width, through] of [...LANGS, ["en", 420, true], ["zh", 390, true]]) {
    test(`${engine} ${lang} ${width}px: empty usage ${through ? "through MegaPie" : "all"}`, async (t) => {
      const { page, log } = await openUsage(t, engine, lang, width, { through });
      const line = page.locator("#stats.empty .none");
      await line.waitFor();
      const scope = through ? OWN : BOTH;
      const expected = await word(page, scope);
      if (lang === "zh") assert.notEqual(expected, scope);
      assert.ok((await line.innerText()).endsWith(expected));
      assert.equal(log.overview.at(-1), through ? null : "all");
      assert.equal(await page.locator("#usageScopeBar").isVisible(), !!through);
      assert.equal(await page.locator("#usageClear").isVisible(), false);
      assert.equal(await page.locator("#stats button").count(), 0);
      assert.ok(await fits(page));
      const box = await line.boundingBox(), card = await page.locator("#stats").boundingBox();
      assert.ok(box.x >= card.x - 0.5);
      assert.ok(box.x + box.width <= card.x + card.width + 0.5);
      assert.ok(box.y + box.height <= card.y + card.height + 0.5);
      assert.ok(await line.evaluate(e => e.scrollWidth <= e.clientWidth + 1));
      if (through) {
        await page.locator('#usageVia [data-seg="all"]').click();
        await page.locator("#usageScopeBar").waitFor({ state: "hidden" });
        assert.equal(log.overview.at(-1), "all");
        assert.ok((await line.innerText()).endsWith(await word(page, BOTH)));
      }
      await page.locator(":is(#usageTab .opt, .nav-s):visible").nth(1).click();
      const none = page.locator("#ledWrap .led-none");
      await none.waitFor();
      assert.ok((await none.innerText()).length > 0);
      assert.ok(await fits(page));
      assert.deepEqual(log.posts, []);
      await page.goto("http://magpie.test/?view=settings&tab=privacy");
      const direct = page.locator("#directContext [role=switch]");
      await direct.waitFor();
      assert.equal(await direct.getAttribute("aria-label"), await word(page, "Analyze direct requests on this computer"));
      const note = await word(page, "Use token counts from requests that bypass the MegaPie gateway to measure context window usage, growth and cache hits. Conversation text is never analyzed.");
      assert.equal(await page.locator("#directContext .sub").textContent(), note);
      assert.equal(await direct.getAttribute("aria-checked"), "false");
      assert.deepEqual(log.posts, []);
      await direct.click();
      await page.locator('#directContext [aria-checked="true"]').waitFor();
      assert.equal(log.posts.length, 1);
      assert.equal(log.posts[0].directContext, true);
      assert.equal(Object.hasOwn(log.posts[0], "sessionReads"), false);
      await direct.click();
      await page.locator('#directContext [aria-checked="false"]').waitFor();
      assert.equal(log.posts.length, 2);
      assert.equal(log.posts[1].directContext, false);
      assert.deepEqual(log.errors, []);
    });
  }

  for (const [lang, width] of LANGS) {
    for (const via of ["through", "direct"]) {
      test(`${engine} ${lang} ${width}px: filter requests by ${via} without changing access`, async (t) => {
        const { page, log } = await openUsage(t, engine, lang, width, { requests: true });
        const rows = page.locator("#ledWrap .led tbody tr");
        await rows.nth(1).waitFor();
        const buttons = page.locator("#ledVia .opt");
        assert.equal(await buttons.count(), 3);
        assert.equal(await page.locator("#ledVia .opt.on").getAttribute("data-seg"), "all");
        assert.equal(await page.locator("#ledScope").innerText(), await word(page, "Calls through MegaPie or not; local rejections excluded from totals."));
        assert.equal(log.settings.directContext, false);
        assert.deepEqual(log.posts, []);
        const pick = page.locator(`#ledVia [data-seg="${via}"]`);
        await pick.click();
        await rows.nth(1).waitFor({ state: "detached" });
        assert.equal(await pick.getAttribute("aria-pressed"), "true");
        assert.equal(log.requests.at(-1), via);
        assert.equal(await rows.count(), 1);
        assert.equal(await rows.locator("td.model").first().innerText(), via === "direct" ? "local-model" : "glm-fast");
        assert.ok(await fits(page));
        await page.locator('#ledVia [data-seg="all"]').click();
        await rows.nth(1).waitFor();
        assert.equal(log.requests.at(-1), null);
        assert.deepEqual(log.posts, []);
        assert.deepEqual(log.errors, []);
      });
    }

    test(`${engine} ${lang} ${width}px: no speed shown for untimed requests`, async (t) => {
      const { page, log } = await openUsage(t, engine, lang, width, { requests: true });
      const speed = page.locator("#ledKpi .blk").filter({ has: page.locator(".sub.ttft") });
      await speed.waitFor();
      assert.equal(await speed.locator(".k").innerText(), await word(page, "Output speed"));
      assert.equal(await speed.locator(".v").innerText(), "—");
      assert.equal(await speed.locator(".sub.ttft").innerText(), await word(page, "no streamed replies timed"));
      assert.equal(await page.locator("#ledSpeed").isVisible(), false);
      assert.ok(await fits(page));
      assert.deepEqual(log.posts, []);
      assert.deepEqual(log.errors, []);
    });
  }
}
