const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { serve } = require("./skills-win-fixture.cjs");

const N = "chrome-devtools-and-performance-insights-server";
const server = (name, extra = {}) => ({ name, agents: ["claude"], url: "https://mcp.example.com/mcp", type: "http", ...extra });
const SERVERS = [
  server(N, { signIn: { dead: true } }),
  server(N + "-2", { signIn: { signedIn: true }, local: true }),
  server("notion", { signIn: { dead: true }, local: true }),
  server("plain"),
];

for (const [engineName, engine] of [["chromium", chromium], ["webkit", webkit]].filter(([name]) => !process.env.BROWSER || name === process.env.BROWSER)) {
  test(`${engineName}: a server's tags are whole beside a long name`, { timeout: 180000 }, async () => {
    const browser = await engine.launch();
    try {
      for (const hub of [false, true]) for (const lang of ["en", "zh"]) for (const width of [360, 420, 980]) {
        const ctx = await browser.newContext({ viewport: { width, height: 1200 }, reducedMotion: "reduce" });
        try {
          await ctx.addInitScript(() => { localStorage.setItem("magpie.libTab", "mcp"); localStorage.setItem("magpie.mcpPart", "servers"); });
          const page = await ctx.newPage(), s = serve(lang);
          await page.route("**/*", async (route) => {
            if (new URL(route.request().url()).pathname !== "/api/library") return s(route);
            let got;
            await s({ request: () => route.request(), fulfill: async (x) => { got = x; } });
            return route.fulfill({ json: { ...got.json, servers: SERVERS, mcpHub: hub } });
          });
          await page.goto("http://magpie.test/");
          await page.locator('button[data-view="library"]').click();
          await page.waitForFunction((n) => document.querySelectorAll("#view-library .lib-server").length === n, SERVERS.length);
          await page.evaluate(() => document.fonts.ready.then(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))));
          const rows = await page.evaluate(() => [...document.querySelectorAll("#view-library .lib-server")].map((row) => {
            const nm = row.querySelector(":scope > .who > .name"), b = nm.getBoundingClientRect(), r = row.getBoundingClientRect();
            const line = row.querySelector(".lib-srvline"), l = line.getBoundingClientRect();
            return {
              name: nm.firstChild.textContent, height: b.height, inRow: b.top >= r.top && b.bottom <= r.bottom && l.top >= b.bottom - 1 && l.bottom <= r.bottom,
              tags: [...line.querySelectorAll(".lib-tag")].map((e) => { const t = e.getBoundingClientRect(); return { says: e.textContent, over: t.right - l.right, under: t.bottom - l.bottom, whole: e.scrollWidth <= e.clientWidth }; }),
            };
          }));
          const at = `${lang} ${width}px${hub ? ", through the router" : ""}`;
          assert.deepEqual(rows.map((r) => r.tags.length), hub ? [2, 2, 2, 1] : [1, 1, 1, 0], `${at}: ${JSON.stringify(rows)}`);
          for (const r of rows) {
            for (const t of r.tags) assert.ok(t.over <= 0.5 && t.under <= 2 && t.whole, `${at}: "${t.says}" is cut beside "${r.name}": ${JSON.stringify(r)}`);
            assert.ok(r.inRow, `${at}: "${r.name}" is over what is around it: ${JSON.stringify(r)}`);
          }
          // the name's line is the name's: no tag makes it taller
          if (width === 980) for (const r of rows) assert.ok(r.height < 22, `${at}: "${r.name}" takes more than a line: ${JSON.stringify(r)}`);
        } finally {
          await ctx.close();
        }
      }
    } finally {
      await browser.close();
    }
  });
}
