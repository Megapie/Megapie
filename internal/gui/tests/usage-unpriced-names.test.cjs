// Run with Node's test runner and Playwright on the module path; see README.md.
// Unnamed local requests must not appear as a blank model or a known zero price.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const rows = ["gpt-5", ""].map((model, i) => ({
  route_id: 700 + i, agent: "codex", agentName: "Codex", icon: "openai", source: "log",
  t: new Date(Date.now() - (i + 1) * 60e3).toISOString(), model, req: model, served: model,
  in: i ? 1000 : 4000, out: i ? 100 : 400, cost: i ? 0 : 0.02, priced: !i, status: 200,
}));

function serve(lang) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/usage/requests") return json({
      period: "all", rows, offset: 0, total: 2, calls: 2, errors: 0, input: 5000, output: 500, cost: 0.02, unpriced: 1, agents: [],
    });
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    const body = await fs.readFile(file).catch(() => null);
    return body ? route.fulfill({ body, contentType }) : route.fulfill({ status: 404, body: "" });
  };
}

const want = {
  en: { note: "1 call had no known price and is not counted", reason: "No known price for this model", count: "1 call unpriced" },
  zh: { note: "1 次调用没有已知价格，未计入", reason: "此模型没有已知价格", count: "1 次调用未计价" },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: a request without a model name has no fabricated price`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 900, height: 700 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(8000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang));
      await page.addInitScript(() => localStorage.setItem("magpie.usageTab", "requests"));
      await page.goto("http://magpie.test/?view=usage");
      const table = page.locator("#ledWrap .led tbody tr");
      await table.nth(1).waitFor();
      const tile = page.locator("#ledKpi .blk").filter({ hasText: want[lang].count });
      assert.equal(await tile.getAttribute("title"), want[lang].note);
      assert.equal(await tile.locator(".v").innerText(), "$0.020+");
      assert.deepEqual(await table.locator("td.model").allInnerTexts(), ["gpt-5", "gpt-5", "gpt-5", "—", "—", "—"]);
      const unknown = table.nth(1).locator("td.cost");
      assert.equal(await unknown.innerText(), "—");
      assert.equal(await unknown.getAttribute("title"), want[lang].reason);
      assert.equal(await table.first().locator("td.cost").innerText(), "$0.020");
      assert.doesNotMatch(await tile.innerText(), /[:：]\s*[,，]|,\s*$|,\s*,|^\s*,/);
      assert.deepEqual(errors, []);
    });
  }
}
