// Run with Node's test runner and Playwright on the module path; see README.md.
// Checkboxes are magpie's own, not the system's (ARNO on Discord: 会话面板下的
// checkbox的样式和软件整体的设计风格有点割裂 — white native boxes in the dark
// multi-select list). Test the empty, partial and full states in the provider list.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
function serve(lang, theme) {
  const providers = ["alpha", "beta"].map((id) => ({
    id, name: id, host: id + ".example.com", icon: "generic", chat: "https://" + id + ".example.com/v1",
    models: [{ id: "m1", name: "m1", on: true }], agents: [], fallback: [], headers: {},
    key: { set: true, masked: "sk-…" + id }, keyList: [], balanceToken: { takes: false, set: false },
  }));
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"${theme}",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme } });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/providers") return json({ providers, presets: [], excluded: [], gateway: { running: false } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    for (const theme of ["light", "dark"]) {
      test(`${engine} ${lang} ${theme}: the provider list's checkboxes are drawn as MegaPie's own`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        const page = await (await browser.newContext({ viewport: { width: 900, height: 560 }, reducedMotion: "reduce", colorScheme: theme })).newPage();
        t.after(async () => {
          if (process.env.ARTIFACT_DIR) {
            await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
            await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${theme}-checkbox-look.png`) });
          }
          await browser.close();
        });
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang, theme));
        await page.goto("http://magpie.test/?view=providers");
        const view = page.locator("#view-providers");
        await view.locator("#pvSelect").click();
        await view.locator(".pv-pickall").waitFor();
        // read once the box's own transitions end: reduced motion makes every
        // transition .01ms, not none, and Chromium under load can still show
        // one at its start two frames after the click
        const look = (l) => l.evaluate(async (e) => {
          await new Promise((r) => requestAnimationFrame(r));
          await Promise.all(e.getAnimations().map((a) => a.finished));
          const s = getComputedStyle(e), card = getComputedStyle(document.documentElement).getPropertyValue("--card").trim();
          const accent = getComputedStyle(document.documentElement).getPropertyValue("--accent").trim();
          const probe = document.createElement("i");
          probe.style.transition = "none";
          document.body.append(probe);
          probe.style.color = card; const cardRGB = getComputedStyle(probe).color;
          probe.style.color = accent; const accentRGB = getComputedStyle(probe).color;
          probe.remove();
          return { appearance: s.appearance || s.webkitAppearance, bg: s.backgroundColor, radius: parseFloat(s.borderTopLeftRadius), width: e.getBoundingClientRect().width, cardRGB, accentRGB };
        });
        const box = view.locator('.pv-pick[data-id="alpha"] .pv-pickbox');
        let l = await look(box);
        assert.equal(l.appearance, "none");
        assert.equal(l.bg, l.cardRGB, "an unticked box is on the card's colour");
        assert.ok(l.radius >= 3 && l.width === 14, JSON.stringify(l));
        await box.click();
        assert.equal(await box.isChecked(), true);
        l = await look(box);
        assert.equal(l.bg, l.accentRGB, "a ticked box is filled with the accent");
        const all = view.locator(".pv-pickall");
        assert.equal(await all.evaluate((e) => e.indeterminate), true);
        l = await look(all);
        assert.equal(l.bg, l.accentRGB, "a partly ticked box is filled with the accent");
        await box.click();
        assert.equal(await box.isChecked(), false);
        assert.equal(await all.evaluate((e) => e.indeterminate), false);
        await all.check();
        assert.equal(await view.locator(".pv-pickbox:checked").count(), 2);
        assert.equal((await look(all)).bg, l.accentRGB);
        await all.uncheck();
        assert.equal(await view.locator(".pv-pickbox:checked").count(), 0);
        assert.deepEqual(errors, []);
      });
    }
  }
}
