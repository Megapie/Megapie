// Run with Node's test runner and Playwright on the module path; see README.md.
// Each request's first token in a column of its own on the Usage page's
// Requests (tianxia3111, #2522): the duration holds the wait for it and the
// writing after it, so a list of durations can't tell a vendor slow to
// start from one slow to write. The column says the row details' "First
// token", "≈" for one told from a session file's times, and a dash for one
// with none (failed, or not streamed). A narrow window leaves Sent, Effort
// and the cache out, then cuts names and wraps headers, and only then the
// column too, which then reads small under each duration instead
// (unscientific9 on Discord), a row with none adding nothing; the
// hint names only what is in the details alone. Every language, both
// engines, from wide to narrow; no backend, the API is faked.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const reader = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const now = Date.now();
const base = { agent: "claude", agentName: "Claude Code", icon: "claudecode-color", provider: "relay", providerName: "Relay", host: "team", req: "sol", model: "gpt-6-sol", in: 1200, out: 300, cost: 0.01, priced: true };
// the reporter's own sample (ttft_ms 5504 of 8502), a Codex turn read from
// its session file, a failure before any token, and a reply not streamed
const ROWS = [
  { ...base, t: new Date(now - 60e3).toISOString(), ms: 8502, ttft_ms: 5504, sent_ms: 119, flow_ms: 2658, status: 200, rid: "req_a", ep: "/v1/messages" },
  { ...base, t: new Date(now - 120e3).toISOString(), source: "log", agent: "codex", agentName: "Codex", icon: "codex-color", session: "s1", ms: 4200, ttft_ms: 2100 },
  { ...base, t: new Date(now - 180e3).toISOString(), in: 0, out: 0, ms: 610, status: 429, err: "rate limited", priced: false },
  { ...base, t: new Date(now - 240e3).toISOString(), ms: 3000, status: 200 },
];

function server(lang) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light", web: true }, fx: { rate: 7.2, at: new Date().toISOString() } });
    if (url.pathname === "/api/usage/requests") {
      return json({ period: url.searchParams.get("period"), rows: ROWS, offset: 0, total: ROWS.length, calls: ROWS.length, errors: 1, input: 3600, output: 900, cache_read: 0, cache_write: 0, cost: 0.03, unpriced: 0, agents: [{ id: "claude", name: "Claude Code", icon: "claudecode-color" }, { id: "codex", name: "Codex", icon: "codex-color" }] });
    }
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/usage") return json({ calls: 0, errors: 0, input: 0, output: 0, reasoning: 0, unpriced: 0, cost: 0, bucket: "day", series: [], agents: [], models: [], path: "" });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], models: [], gateway: { running: false } });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const L = {
  en: { head: "TTFT", detail: "First token", duration: "Duration", under: "TTFT " },
  zh: { head: "首字耗时", detail: "首字耗时", duration: "耗时", under: "首字 " },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": each request's first token, a column of its own", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of Object.keys(L)) {
      const w = L[lang];
      await t.test(lang, async () => {
        const errors = [];
        const ctx = await browser.newContext({ viewport: { width: 1600, height: 800 }, reducedMotion: "reduce" });
        t.after(() => ctx.close());
        const p = await ctx.newPage();
        p.setDefaultTimeout(5000);
        p.setDefaultNavigationTimeout(60000);
        p.on("pageerror", (e) => errors.push(e.message));
        await p.route("**/*", server(lang));
        await p.goto("http://magpie.test/?view=usage&tab=requests");
        await p.locator("#ledWrap .led tbody tr").first().waitFor();
        await p.waitForTimeout(200);

        // the column, just before the duration it is part of
        const heads = await p.locator(".led thead th").allTextContents();
        assert.equal(heads.indexOf(w.head) + 1, heads.indexOf(w.duration), "first token before duration: " + heads.join(", "));
        assert((await p.locator(".led thead th.lc-opt2", { hasText: w.head }).getAttribute("title")).length > 0, "its header says what it is in full");
        const rows = p.locator(".led tbody tr.led-row");
        const cell = (i) => rows.nth(i).locator("td.ttft");
        assert(await cell(0).isVisible(), "a wide window shows it");
        const first = (await cell(0).textContent()).trim();
        assert.match(first, /5[.,]5/);
        assert((await cell(0).getAttribute("title")).length > 0, "its exact ms in the tooltip");
        const second = (await cell(1).textContent()).trim();
        assert.match(second, /^≈2[.,]1/);
        // a failure before any token, and a reply not streamed: a dash
        assert.equal((await cell(2).textContent()).trim(), "—");
        assert.equal((await cell(3).textContent()).trim(), "—");
        assert(await cell(3).evaluate((c) => c.classList.contains("faint")), "a dash reads faint, as the others' do");
        // numbers line up as the duration's do
        assert.deepEqual(await cell(0).evaluate((c) => getComputedStyle(c).textAlign), await rows.nth(0).locator("td.duration").evaluate((c) => getComputedStyle(c).textAlign));
        // what reads under each duration: nothing while the column is there
        const under = (i) => rows.nth(i).locator("td.duration").evaluate((c) => {
          const a = getComputedStyle(c, "::after");
          return a.content === "none" || a.content === "normal" || a.display === "none" ? "" : JSON.parse(a.content);
        });
        const durText = await rows.nth(0).locator("td.duration").textContent();
        for (let i = 0; i < 4; i++) assert.equal(await under(i), "", "a wide window adds nothing under the duration");

        // a narrowing window shortens names, wraps headers and drops the
        // price reference before it leaves the column out: a column is the
        // larger loss, and two Windows windows a little apart in width
        // showed it on one and not the other (unscientific9 on Discord)
        const fits = [];
        for (let vw = 1600; vw >= 600; vw -= 20) {
          await p.setViewportSize({ width: vw, height: 800 });
          await p.waitForTimeout(40);
          fits.push([vw, await p.locator("table.led").evaluate((tb) => [...tb.classList].filter((c) => c !== "led").join(" ")), await cell(0).isVisible()]);
        }
        const said = fits.map((f) => f.join(":")).join(", ");
        for (const [vw, cls, shown] of fits) {
          assert.equal(shown, !cls.includes("tight2"), "the column is out exactly while tight2 is on, at " + vw + ": " + said);
          if (cls.includes("tight2")) assert(cls.includes("tighter"), "the column goes only after the rest is made tighter, at " + vw + ": " + said);
        }
        assert(fits.some(([, cls, shown]) => cls.includes("tighter") && shown), "some width keeps the column with the rest made tighter: " + said);

        // a narrow window: the column goes, the details keep it, the hint says so
        await p.setViewportSize({ width: 600, height: 800 });
        await p.waitForTimeout(300);
        assert.equal(await cell(0).isVisible(), false, "a narrow window leaves it out");
        // and says it under the duration, small and faint; a row with none, nothing
        assert.equal(await under(0), w.under + first);
        assert.equal(await under(1), w.under + second, "about, from the session file's times");
        assert.equal(await under(2), "", "a failure before any token adds nothing");
        assert.equal(await under(3), "", "nor a reply not streamed");
        assert.equal(await rows.nth(0).locator("td.duration").textContent(), durText, "the cell's own text is the duration alone");
        const look = await rows.nth(0).locator("td.duration").evaluate((c) => {
          const a = getComputedStyle(c, "::after"), d = getComputedStyle(c);
          return { small: parseFloat(a.fontSize) < parseFloat(d.fontSize), block: a.display, color: a.color !== d.color };
        });
        assert.deepEqual(look, { small: true, block: "block", color: true }, "a small second line, muted");
        assert(await rows.nth(0).evaluate((r) => r.getBoundingClientRect().height) < 60, "the row stays a row");

        // a phone-narrow window: still under the duration, the page not sideways
        await p.setViewportSize({ width: 420, height: 800 });
        await p.waitForTimeout(300);
        if (await rows.nth(0).locator("td.duration").isVisible()) {
          assert.equal(await under(0), w.under + first, "still under the duration at 420");
          assert.equal(await under(3), "");
        }
        assert.equal(await p.locator("#view-usage").evaluate((v) => v.scrollWidth <= v.clientWidth + 1), true, "the page doesn't scroll sideways at 420");
        assert.deepEqual(errors, []);
      });
    }
  });
}
