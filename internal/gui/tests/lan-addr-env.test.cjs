// The shared address picker works without issuing keys or changing sharing settings.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { watchSettingsReads, settingsDrawn, reach } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

function settingsPayload(over) {
  return {
    theme: "light", lang: "en", tray: "panel", quotaLeft: false, currency: "usd",
    dock: false, dockWindow: false, proxy: "", redact: false, redactPersonal: false, redactWords: [],
    codexWarmup: "", claudeWarmup: "", codexWarmAt: "", claudeWarmAt: "", noStats: false,
    trayUsage: "", trayUsageEvery: 3, vision: "", imageGen: "",
    version: "0.1.400", dir: "/config/magpie", gateway: "http://0.0.0.0:3425",
    proxyNow: "none", proxySource: "none", login: false,
    visionModels: [], imageGenModels: [],
    lan: false, lanURLs: [],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
    ...over,
  };
}

function server(lang, over, posts) {
  const s = settingsPayload({ lang, ...over });
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" }, fx: s.fx });
    if (url.pathname === "/api/settings/lan" || url.pathname === "/api/settings/join") { posts.push(route.request().postDataJSON()); return json(s); }
    if (url.pathname === "/api/settings") return json(s);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": MAGPIE_ADDR on the network: shared address selection", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const open = async (lang, over, width = 900, at = "http://127.0.0.1:3430") => {
      const page = await (await browser.newContext({ viewport: { width, height: 600 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [], posts = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", server(lang, over, posts));
      await watchSettingsReads(page);
      await page.goto(at + "/?view=settings&tab=network");
      await settingsDrawn(page);
      const row = page.locator("#lanList .row.pref").first();
      await row.waitFor();
      return { page, errors, posts, row };
    };
    for (const lang of ["en", "zh"]) {
      const docker = { addrEnv: "0.0.0.0:3425", onNetwork: true, inContainer: true, lanURLs: ["http://172.17.0.2:3425"], lanContainer: true, lanContainerHost: "http://172.17.0.1:3425" };
      const named = { ...docker, lanURLs: ["https://magpie.example.com"], publicURL: "https://magpie.example.com", publicKind: "", lanContainer: false };
      await t.test(lang + ": shared addresses work without password enrollment", async () => {
        for (const [kind, over, at, base, offered] of [
          ["container", docker, "http://192.0.2.20:3425", "http://192.0.2.20:3425", ["http://192.0.2.20:3425/v1", "http://172.17.0.1:3425/v1"]],
          ["container-localhost", docker, "http://localhost:3425", "http://172.17.0.1:3425"],
          ["container-no-bridge", { ...docker, lanContainerHost: "" }, "http://127.0.0.1:3425", "http://172.17.0.2:3425"],
          ["public", named, "http://192.0.2.20:3425", "https://magpie.example.com"],
          ["public-localhost", named, "http://localhost:3425", "https://magpie.example.com"],
          ["service", { addrEnv: "0.0.0.0:3999", onNetwork: true, port: 3999, gateway: "http://127.0.0.1:3999", lanURLs: ["http://192.0.2.5:3999", "http://192.0.2.6:3999"] }, "http://127.0.0.1:3430", "http://192.0.2.5:3999", ["http://192.0.2.5:3999/v1", "http://192.0.2.6:3999/v1"]],
        ]) {
          for (const width of [980, 390]) {
            const { page, errors, posts, row } = await open(lang, over, width, at);
            assert.ok(await row.evaluate((r) => r.classList.contains("lan-address-row")));
            assert.deepEqual(await row.locator(".segs .opt").evaluateAll((buttons) => buttons.map((b) => [b.dataset.seg, b.getAttribute("aria-pressed"), b.disabled])),
              [["openai", "true", false], ["anthropic", "false", false]]);
            const address = page.locator("#lanList .lan-address-text, #lanList .lan-interface .lan-url");
            assert.equal((await address.textContent()).trim(), base + "/v1");
            assert.equal(await page.locator("#lanList .lan-container").count(), over.lanContainer ? 1 : 0);
            if (offered) {
              await page.locator("#lanList .lan-interface").click();
              const names = page.locator(".proto-menu .pm-item .pm-name");
              await names.first().waitFor();
              assert.deepEqual((await names.allTextContents()).map((x) => x.trim()), offered);
              await page.keyboard.press("Escape");
            }
            assert.equal(await page.locator("#lanList .join-row, #lanList .join-link-row").count(), 0);
            assert.deepEqual(posts, []);
            const bad = await page.evaluate(() => {
              const right = document.querySelector("#lanList").getBoundingClientRect().right + 0.5;
              return [...document.querySelectorAll("#lanList .row *")]
                .filter((e) => e.getBoundingClientRect().right > right && !e.closest("code")).map((e) => e.className)
                .concat(document.documentElement.scrollWidth > innerWidth ? ["page scrolls sideways"] : []);
            });
            assert.deepEqual(bad, [], `${kind} ${width}`);
            assert.deepEqual(errors, []);
            await page.setViewportSize({ width, height: 900 });
            if (offered) {
              for (const n of [1, 0]) {
                const pick = page.locator("#lanList .lan-interface");
                await reach(page, pick);
                await pick.click();
                await page.locator(".proto-menu .pm-item").nth(n).click();
                assert.equal((await address.textContent()).trim(), offered[n]);
              }
            }
            assert.deepEqual(errors, []);
            await page.context().close();
          }
        }
      });
    }
  });
}
