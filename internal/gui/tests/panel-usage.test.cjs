// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));
const midnight = new Date();
midnight.setHours(0, 0, 0, 0);

const MODELS = { relay: ["gpt-6-sol"], anthropic: ["claude-sonnet-5", "claude-opus-5"] };
const WHO = [
  { id: "anthropic", name: "Claude", icon: "claudecode-color", hours: [8, 20], tokens: 900000, calls: 2, cost: 0.9 },
  { id: "relay", name: "Relay", icon: "generic", hours: [10, 14], tokens: 400000, calls: 3, cost: 0.4 },
];
const shareOf = (id, name, icon, calls, tokens, cost, errors = 0) => ({ id, name, icon, calls, errors, input: tokens * 0.01, output: tokens * 0.005, cache_write: tokens * 0.05, cache_read: tokens * 0.935, cost });

function page(q) {
  if (q.has("day")) {
    const whole = new URLSearchParams(q);
    whole.delete("day");
    const l = page(whole), point = l.series.find((p) => p.time.slice(0, 10) === q.get("day"));
    const by = Object.fromEntries(Object.entries(l.by).map(([dim, shares]) => [dim, shares.flatMap((s) => {
      const part = point?.by[dim][s.id];
      return part ? [shareOf(s.id, s.name, s.icon, part.calls, part.tokens, part.cost)] : [];
    })]));
    return { ...l, calls: 0, errors: 0, input: 0, output: 0, cache_read: 0, cache_write: 0, cost: 0,
      ...point, series: l.series, day: q.get("day"), chartBy: l.by, by, total: point?.calls ? 1 : 0 };
  }
  const only = q.get("provider");
  const who = WHO.filter((w) => !only || w.id === only);
  const days = q.get("period") === "today" ? 1 : q.get("period") === "7d" ? 7 : 30;
  const hourly = days === 1;
  const n = hourly ? 24 : days;
  const series = Array.from({ length: n }, (_, i) => {
    const time = new Date(hourly ? midnight.getTime() + i * 3600e3 : midnight.getTime() - (n - 1 - i) * 864e5);
    const on = (w) => (hourly ? i >= w.hours[0] && i <= w.hours[1] : i % 2 === 0) ? 1 : 0;
    const by = { provider: {}, agent: {}, model: {} };
    let calls = 0, tokens = 0, cost = 0;
    for (const w of who) {
      if (!on(w)) continue;
      const models = MODELS[w.id];
      for (const m of models) {
        const part = { calls: w.calls / models.length, tokens: w.tokens / models.length, cost: w.cost / models.length };
        by.model[m] = part;
      }
      by.provider[w.id] = { calls: w.calls, tokens: w.tokens, cost: w.cost };
      calls += w.calls; tokens += w.tokens; cost += w.cost;
    }
    return { label: String(i), time: time.toISOString(), calls, errors: 0, input: tokens * 0.01, output: tokens * 0.005, cache_write: tokens * 0.05, cache_read: tokens * 0.935, cost, by };
  });
  const sum = (k) => series.reduce((a, p) => a + p[k], 0);
  const tot = (pick) => { const m = {}; for (const p of series) for (const [k, v] of Object.entries(pick(p))) { m[k] = m[k] || { calls: 0, tokens: 0, cost: 0 }; m[k].calls += v.calls; m[k].tokens += v.tokens; m[k].cost += v.cost; } return m; };
  const facet = (w) => {
    const hours = hourly ? w.hours[1] - w.hours[0] + 1 : Math.ceil(n / 2);
    return shareOf(w.id, w.name, w.icon, w.calls * hours, w.tokens * hours, w.cost * hours, w.id === "relay" ? 3 : 0);
  };
  const models = Object.entries(tot((p) => p.by.model)).map(([id, x]) => shareOf(id, id, "", x.calls, x.tokens, x.cost));
  models.sort((a, b) => b.cache_read - a.cache_read);
  return {
    period: q.get("period"), rows: [], offset: 0, total: sum("calls") ? 1 : 0, calls: sum("calls"), errors: only === "relay" || !only ? 3 : 0,
    input: sum("input"), output: sum("output"), cache_write: sum("cache_write"), cache_read: sum("cache_read"), reasoning: 0, cost: sum("cost"), unpriced: 0,
    bucket: hourly ? "hour" : "day", series,
    by: { provider: WHO.map(facet).sort((a, b) => b.cache_read - a.cache_read), agent: [], model: models },
    agents: [{ id: "codex", name: "Codex", icon: "codex-color" }], providers: WHO.map((w) => ({ id: w.id, name: w.name, icon: w.icon })),
  };
}

function serve(lang, asked) {
  const state = { agents: [{ id: "codex", name: "Codex", path: "/test/config.toml", fields: [] }], profiles: [], settings: { lang, theme: "light" } };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/usage/requests") { asked.push(url.searchParams); return json(page(url.searchParams)); }
    if (url.pathname === "/api/gateway/trace") return json({ mine: true, now: new Date().toISOString(), seq: 0, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/usage") return json({ calls: 1, input: 1, output: 1, cache_read: 0, cache_write: 0, reasoning: 0, cost: 0, unpriced: 0, bucket: "day", series: [], agents: [], models: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], gateway: { running: true, window: true } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: a link filters Requests and every chart colour has a legend row`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const errors = [], pages = [];
      t.after(async () => {
        if (process.env.ARTIFACT_DIR) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          for (const [i, p] of pages.entries()) await p.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-panel-usage-${i}.png`) });
        }
        await browser.close();
      });
      const open = async (url, viewport, asked) => {
        const p = await (await browser.newContext({ viewport, reducedMotion: "reduce" })).newPage();
        pages.push(p);
        p.setDefaultTimeout(5000);
        p.setDefaultNavigationTimeout(60000);
        p.on("pageerror", (e) => errors.push(e.message));
        await p.route("**/*", serve(lang, asked));
        await p.goto(url);
        return p;
      };
      const settled = async (asked, ok) => {
        for (let i = 0; i < 60 && !(asked.length && ok(asked.at(-1))); i++) await new Promise((r) => setTimeout(r, 40));
        assert(asked.length && ok(asked.at(-1)), "asked: " + (asked.at(-1) || ""));
      };

      const asked = [];
      // the window opened from the panel: the Requests tab, on that provider and agent
      const w2 = await open("http://magpie.test/?view=usage&tab=requests&provider=relay&agent=codex", { width: 1100, height: 700 }, asked);
      await w2.locator("#ledWrap, #ledDash").first().waitFor({ state: "attached" });
      await settled(asked, (q) => q.get("provider") === "relay" && q.get("agent") === "codex");
      assert.equal(await w2.locator("#usageTab .opt.on").textContent(), lang === "zh" ? "请求" : "Requests");
      assert(!/provider=|tab=/.test(w2.url()), "the address is clean: " + w2.url());
      // Every distinct chart color has a named legend row, and the ones past
      // them a row each in the chart's grey (connor_yang on Discord).
      const ranked = await w2.evaluate(() => {
        const rows = Array.from({length:9}, (_,i) => ({id:"p"+i,name:"Provider "+i,calls:9-i,input:(9-i)*100,output:0,cache_read:0,cache_write:0,cost:0}));
        const rank = document.createElement("div");
        drawLedRank(rank,{by:{provider:rows}},"provider","tokens","",()=>{},true);
        return {names:[...rank.querySelectorAll(".rk-nm")].map(x=>x.textContent), colors:[...rank.querySelectorAll(".rk-sw")].map(x=>x.style.background)};
      });
      assert.deepEqual(ranked.names,Array.from({length:9},(_,i)=>"Provider "+i));
      assert.equal(new Set(ranked.colors.slice(0,7)).size,7);
      assert.deepEqual(ranked.colors.slice(7),["var(--faint)","var(--faint)"]);
      assert.deepEqual(errors, []);
    });
  }
}
