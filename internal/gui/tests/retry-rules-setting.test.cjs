const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { watchSettingsReads, settingsDrawn } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const base = {
  icon: "generic", chat: "", responses: "", anthropic: "", catalog: "",
  models: [{ id: "glm-5", name: "glm-5", on: true }], agents: [], fallback: [], headers: {},
  key: { set: true, masked: "sk-…agg" }, keyList: [], balanceToken: { takes: false, set: false }, proxy: "", searches: false,
};
const relay = { ...base, id: "relay", name: "Some Relay", chat: "http://127.0.0.1:8317/v1" };
const ruled = { ...base, id: "ruled", passErrors: true, takesPassErrors: true, fallback: ["relay/glm-5"], name: "Ruled Relay", chat: "http://127.0.0.1:8318/v1", retryCount: 1, retryCodes: "500-599", passCodes: "429" };

function serve(lang, saved, posts, set) {
  const settings = { lang, theme: "light", signInLinkOnly: true, ...set };
  const state = { agents: [], profiles: [], settings };
  const providers = { providers: [relay, ruled], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/settings") {
      if (r.request().method() === "POST") {
        saved.push(JSON.parse(r.request().postData()));
        Object.assign(settings, saved.at(-1));
      }
      return json(settings);
    }
    if (url.pathname === "/api/groups") return json({ models: [], groups: [], pools: [] });
    if (url.pathname === "/api/providers") return json(providers);
    if (url.pathname.startsWith("/api/provider/") && r.request().method() === "POST") {
      posts.push({ action: url.pathname.slice("/api/provider/".length), body: r.request().postDataJSON() });
      return json(providers);
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) for (const width of [1100, 420]) {
    const launch = async (t, name, set, at) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      let page;
      t.after(async () => {
        if (process.env.ARTIFACT_DIR && page) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-${name}-retry-rules.png`), fullPage: true });
        }
        await browser.close();
      });
      page = await (await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      const saved = [], posts = [];
      await page.route("**/*", serve(lang, saved, posts, set));
      if (at === "settings") await watchSettingsReads(page);
      await page.goto(at === "settings" ? "http://magpie.test/?view=settings&tab=models" : "http://magpie.test/?view=providers");
      if (at === "settings") await settingsDrawn(page);
      const w = await page.evaluate(() => ({ Save: t("Save") }));
      return { page, errors, saved, posts, w };
    };
    const obsolete = ["memberModel", "replyModel", "conciseOutput", "noLoopGuard", "busyLoad", "contextCap", "contextCapAll", "keepHeldAfter", "retryCount", "retryCodes", "passCodes", "retryAfterCap", "refusalRetries", "passErrors", "retryInPlaceOff", "fallback"];
    test(`${engine} ${lang} ${width}: retired model and retry settings stay out of saved preferences`, async (t) => {
      const { page, errors, saved } = await launch(t, "legacy", { memberModel: true, replyModel: "member", conciseOutput: true, noLoopGuard: true, busyLoad: 80, contextCap: 10000, contextCapAll: true, keepHeldAfter: 3, retryCount: 7, retryCodes: "401", passCodes: "400", refusalRetries: 3, retryAfterCap: 60 }, "settings");
      assert.equal(await page.locator("#setTab-models, #setPage-models, #replyModelRow, #conciseOutputRow, #loopGuardRow, #busyLoadRow, #contextCapRow").count(), 0);
      assert.ok(await page.locator("#setPage-general").isVisible());
      assert.equal(await page.locator("#modelsMore, #keepHeldAfterRow, #retryCountRow, #retryCodesRow, #passCodesRow, #refusalRetriesRow, #retryAfterCapRow").count(), 0);
      const post = page.waitForRequest((r) => r.url().endsWith("/api/settings") && r.method() === "POST");
      await page.locator("#themeSegs button").last().click();
      const body = (await post).postDataJSON();
      assert.equal(body.theme, "dark");
      assert.equal(body.signInLinkOnly, true);
      for (const k of obsolete) assert.equal(k in body, false, k);
      assert.deepEqual(errors, []);
    });

    test(`${engine} ${lang} ${width}: no retry or fallback controls for a provider`, async (t) => {
      const { page, errors, w } = await launch(t, "provider", {}, "providers");
      await page.locator(".row.provider", { hasText: "Ruled Relay" }).click();
      await page.locator(".editor .advanced").waitFor();
      await page.locator(".editor input.max-rpm, .editor .bar").first().waitFor();
      assert.equal(await page.locator(".editor .retry-count, .editor .retryCodes, .editor .passCodes, .editor .retry-in-place, .editor .fallback:not(.rt-pats), .editor .pass-errors").count(), 0);
      const post = page.waitForRequest((r) => r.url().includes("/api/provider/") && r.method() === "POST");
      await page.locator(".editor .bar").getByRole("button", { name: w.Save, exact: true }).click();
      const body = (await post).postDataJSON();
      assert.equal(body.id, "ruled");
      for (const k of obsolete) assert.equal(k in body, false, k);
      assert.deepEqual(errors, []);
    });
  }
}
