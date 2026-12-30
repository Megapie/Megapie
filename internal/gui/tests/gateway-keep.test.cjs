// Run with Node's test runner and Playwright on the module path; see README.md.
// The archive's location, size limit and switch are local to this gateway.
// Changing its state must not opt an agent in to any other recording.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { watchSettingsReads, settingsDrawn, recordNavigationErrors } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

function serve(lang, settings, saved) {
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false,textSize:100};` });
    if (url.pathname === "/api/state") return json({ agents: [], settings: { lang, theme: settings.theme } });
    if (url.pathname === "/api/settings") {
      if (req.method() === "POST") {
        const b = req.postDataJSON();
        saved.push(b);
        Object.assign(settings, b);
      }
      return json(settings);
    }
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [] });
    if (url.pathname === "/api/settings/archive") {
      saved.push(req.postDataJSON());
      return json(Object.assign(settings.archive, saved.at(-1)));
    }
    if (url.pathname === "/api/settings/archive/clear") {
      saved.push(req.postDataJSON());
      return json(settings.archive);
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}


const fits = (page) => page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    for (const width of [1100, 420]) {
      test(`${engine} ${lang} ${width}: local archive size, consent and clearing`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const open = async (settings, saved, view) => {
          const page = await (await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce" })).newPage();
          page.setDefaultTimeout(6000);
          page.setDefaultNavigationTimeout(60000);
          page.errors = [];
          recordNavigationErrors(page, engine, page.errors);
          await page.route("**/*", serve(lang, settings, saved));
          await watchSettingsReads(page);
          await page.goto("http://magpie.test/?view=" + view);
          return page;
        };
        const folder = "~/data/request-archive";
        const saved = [];
        const settings = { lang, theme: "light", archive: { on: false, folder, cap: 1 << 30 }, directContext: false };
        const page = await open(settings, saved, "settings&tab=privacy");
        await settingsDrawn(page);
        const archive = page.locator("#setPage-privacy #requestArchive");
        const label = archive.locator(".name"), note = archive.locator(".sub");
        const toggle = archive.locator('[role="switch"]');
        const checked = (on) => archive.locator(`[aria-checked="${on}"]:not([disabled])`).waitFor();
        await checked(false);
        const name = await label.innerText();
        assert.equal(name, await page.evaluate(() => t("Request archive")));
        if (lang === "zh") assert.notEqual(name, "Request archive");
        assert.equal(await toggle.getAttribute("aria-label"), name);
        assert.equal(await toggle.getAttribute("aria-checked"), "false");
        assert.equal(await toggle.getAttribute("title"), await note.innerText());
        assert.ok((await note.innerText()).includes(folder));
        assert.match(await note.innerText(), /1\.1 GB/);
        assert(await fits(page), "Privacy fits the viewport");
        assert.equal(await page.locator("#gatewayKeepDaysRow, #gatewayKeepMBRow").count(), 0);
        assert.equal(await page.locator('#nav [data-view="sessions"]').count(), 0);
        assert.deepEqual(saved, []);
        for (const control of [toggle, archive.locator(".archive-clear")]) {
          const rect = await control.boundingBox();
          assert(rect.width > 0 && rect.x >= 0 && rect.x + rect.width <= width + 1, "archive controls fit");
        }

        await toggle.click();
        await checked(true);
        assert.deepEqual(saved, [{ on: true }]);
        assert.equal(settings.directContext, false);
        assert.equal(settings.archive.on, true);
        await page.reload();
        await checked(true);
        assert.equal(await toggle.getAttribute("aria-checked"), "true");
        assert.deepEqual(saved, [{ on: true }]);
        const clear = archive.locator(".archive-clear");
        await clear.click();
        const dialog = page.locator("dialog.action-confirm[open]");
        await dialog.waitFor();
        assert.ok((await dialog.innerText()).includes(await page.evaluate(() => t("Clear the request archive?"))));
        await page.keyboard.press("Escape");
        await dialog.waitFor({ state: "detached" });
        assert.equal(saved.length, 1, "cancelling keeps the archive");
        await clear.click();
        await dialog.locator(".danger-fill").click();
        await checked(true);
        assert.deepEqual(saved, [{ on: true }, { confirm: true }]);
        assert.equal(settings.archive.on, true, "clearing preserves the recording choice");

        await toggle.click();
        await checked(false);
        assert.deepEqual(saved.at(-1), { on: false });
        assert.equal(saved.length, 3);
        assert.equal(settings.directContext, false);
        settings.archive.cap = 2 ** 31;
        await page.reload();
        await checked(false);
        assert.match(await note.innerText(), /2\.1 GB/);
        assert.equal(await toggle.getAttribute("title"), await note.innerText());
        assert.equal(await page.locator("#directContext [role=switch]").getAttribute("aria-checked"), "false");
        assert(await fits(page), "the new limit fits at the same width");
        assert.deepEqual(page.errors, []);
      });
    }
  }
}
