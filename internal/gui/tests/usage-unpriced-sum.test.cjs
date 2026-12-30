// Run with Node's test runner and Playwright on the module path; see README.md.
// #1856: every total shows how many calls were left out of its price.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.resolve(__dirname, "../assets"));
const at = (min) => new Date(Date.now() - min * 60e3).toISOString();

const want = {
  en: { calls: "2 calls unpriced", local: "1 call unpriced" },
  zh: { calls: "2 次调用未计价", local: "1 次调用未计价" },
};

// some: one call priced, two of Kimi K3 Auto not; none: only those two
function overview(p, some) {
  const cost = some ? 0.0012 : 0;
  return {
    period: p, calls: some ? 3 : 2, errors: 0, input: 8600, output: 49, cacheRead: 0, reasoning: 0, unpriced: 2, cost, bucket: "hour",
    series: [{ t: new Date().toISOString(), input: 8600, output: 49, calls: 3 }],
    agents: [{ id: "codex", name: "Codex", calls: 3, errors: 0, input: 8600, output: 49, cost }],
    models: [{ id: "relay/kimi-k3-auto", calls: 2, errors: 0, input: 6000, output: 30, cost: 0 }], path: "",
  };
}
const row = (i, model, cost, priced) => ({ route_id: 900 + i, t: at(i + 1), agent: "codex", agentName: "Codex", icon: "codex-color", provider: "relay", providerName: "relay",
  host: "relay.test", ep: "/v1/responses", req: model, model, served: model, in: 3000, out: 15, cache_read: 0, cache_write: 0, ms: 900, status: 200, rid: "r" + i, cost, priced });
function requests(p, some) {
  const rows = [row(0, "kimi-k3-auto", 0, false), row(1, "kimi-k3-auto", 0, false), ...(some ? [row(2, "gpt-5", 0.0012, true)] : [])];
  return { period: p, rows, offset: 0, total: rows.length, calls: rows.length, errors: 0, input: 9000, output: 45, cache_read: 0, cache_write: 0, cost: some ? 0.0012 : 0, unpriced: 2, by: {}, bucket: "hour", series: [], agents: [] };
}
function localRequests(period) {
  const rows = [row(0, "gpt-5", 0.02, true), row(1, "kimi-k3-auto", 0, false)]
    .map((r) => ({ ...r, source: "log", session: "c-1" }));
  return { ...requests(period, false), rows, cost: 0.02, unpriced: 1 };
}

function serve(lang, some) {
  const settings = { theme: "light", lang, quotaLeft: false, currency: "usd" };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/usage") return json(overview(url.searchParams.get("period"), some));
    if (url.pathname === "/api/usage/requests") return json(some === "local" ? localRequests(url.searchParams.get("period")) : requests(url.searchParams.get("period"), some));
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

// the head at one width: the sum (when there is one) and the count both
// whole and in the window, and the page not sideways; "" when so
const look = (sum) => {
  const cost = document.querySelector("#usageCost"), b = cost.querySelector("b"), note = cost.querySelector("span");
  const box = cost.getBoundingClientRect(), n = note?.getBoundingClientRect();
  const got = { text: note?.textContent, sum: b?.textContent, shown: !!n?.width, cutNote: note && note.scrollWidth > note.clientWidth + 1, wide: document.documentElement.scrollWidth, inner: innerWidth };
  const whole = got.shown && !got.cutNote && n.right <= innerWidth + 0.5 && got.wide <= got.inner &&
    (sum ? got.sum === sum && b.getBoundingClientRect().right <= box.right + 0.5 && b.getBoundingClientRect().left >= box.left - 0.5 : !b);
  return whole ? "" : JSON.stringify(got);
};

const widths = [360, 420, 520, 640, 651, 760, 900, 1100, 1240];
async function sweep(page, sum, text) {
  const cut = [];
  for (const w of widths) {
    await page.setViewportSize({ width: w, height: 700 });
    // the head is fitted a frame or two after a resize
    const ok = await page.waitForFunction(`!(${look})(${JSON.stringify(sum)})`, null, { polling: "raf", timeout: 3000 }).then(() => true, () => false);
    if (!ok) cut.push(`${w}px: ${await page.evaluate(`(${look})(${JSON.stringify(sum)})`)}`);
    assert.equal((await page.locator("#usageCost span").textContent()).trim(), text, `at ${w}px`);
  }
  assert.deepEqual(cut, [], "the count or the sum is cut, hidden, or the page scrolls sideways");
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: Usage's sum says how many it couldn't price`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const errors = [];
      const open = async (tab, some) => {
        const page = await (await browser.newContext({ viewport: { width: 1100, height: 700 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(8000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang, some));
        await page.addInitScript((tab) => localStorage.setItem("magpie.usageTab", tab), tab);
        await page.goto("http://magpie.test/?view=usage");
        await page.locator(tab === "usage" ? "#usageCost .unpriced" : "#ledKpi .blk .sub").first().waitFor();
        return page;
      };
      t.after(async () => {
        if (process.env.ARTIFACT_DIR) await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
        await browser.close();
      });
      const w = want[lang];

      let page = await open("usage", true);
      await page.waitForFunction(() => document.querySelector("#usageCost b")?.textContent.includes("0.001"));
      assert.match(await page.locator("#usageCost").getAttribute("title"), /2/, "the tooltip says how many");
      assert.equal(await page.locator("#usageCost .unpriced").textContent(), w.calls);
      await sweep(page, "$0.001+", w.calls);
      if (process.env.ARTIFACT_DIR) await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-unpriced-overview.png`) });

      // nothing priced: no sum, and the count alone rather than nothing
      page = await open("usage", false);
      await sweep(page, null, w.calls);

      for (const [some, total, text] of [[true, "$0.001+", w.calls], [false, "—", w.calls], ["local", "$0.020+", w.local]]) {
        page = await open("requests", some);
        const cost = page.locator("#ledKpi .blk").filter({ hasText: text });
        await cost.waitFor();
        assert.match(await cost.getAttribute("title"), some === "local" ? /1/ : /2/);
        assert.equal(await page.locator("#ledWrap .led td.cost.faint").count(), some === "local" ? 1 : 2);
        for (const width of widths) {
          await page.setViewportSize({ width, height: 700 });
          assert.equal(await cost.locator(".v").innerText(), total);
          assert.equal(await cost.locator(".sub").innerText(), text);
          assert.ok(await cost.evaluate((box) => {
            const r = box.getBoundingClientRect();
            return r.width && r.left >= 0 && r.right <= innerWidth + 0.5 &&
              [...box.querySelectorAll(".sub,.v")].every((s) => s.scrollWidth <= s.clientWidth + 1);
          }), "whole request cost and unpriced count at " + width);
        }
      }
      assert.deepEqual(errors, []);
    });
  }
}
