// Run with Node's test runner and Playwright on the module path; see README.md.
// The owner (11-02): Settings' lines that explain a setting are hidden, and
// shown on hover, so the page reads as its names and controls ("很简洁，很有
// 呼吸感"). In the window, in both engines, at 1100px and 420px, in every
// language, on Settings › Usage.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { watchSettingsReads, settingsDrawn, openPart, reach } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

function settings(lang) {
  return {
    theme: "light", lang, tray: "panel", currency: "usd", textSize: 100, proxy: "", proxyNow: "none", proxySource: "none",
    redact: true, redactPersonal: true, redactWords: [], version: "0.1.400", dir: "~/.config/magpie", gateway: "http://127.0.0.1:3425",
    lanURLs: [], searchVendors: [], searchAPIs: [],
  };
}

function serve(lang) {
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: settings(lang) });
    if (url.pathname === "/api/settings") return json(settings(lang));
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname === "/api/groups") return json({ models: [], groups: [], pools: [] });
    if (url.pathname === "/api/plugins/builtin") return json([]);
    if (url.pathname === "/api/plugins") return json({ bun: true, bunVersion: "1.4.2", plugins: [], picker: false, movable: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    const body = await fs.readFile(file).catch(() => null);
    await (body ? r.fulfill({ body, contentType }) : r.fulfill({ status: 404, body: "" }));
  };
}

// every row's box on the part shown, to tell that none moved
const boxes = () => [...document.querySelectorAll("#setPage-usage .row.pref")].map((r) => {
  const b = r.getBoundingClientRect();
  return [Math.round(b.top), Math.round(b.height)].join(",");
});
const inSight = (e) => { const b = e.getBoundingClientRect(); return b.height > 4 && b.width > 4; };

const engines = process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"];
for (const engine of engines) {
  test(`${engine}: Settings' explanations show on hover and focus`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL || "chromium" }));
    t.after(() => browser.close());
    for (const lang of ["en", "zh"]) for (const width of [1100, 420]) {
      await t.test(`${lang} at ${width}px`, async () => {
        const ctx = await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" });
        const page = await ctx.newPage();
        page.setDefaultTimeout(8000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.addInitScript(() => Object.defineProperty(navigator, "platform", { get: () => "MacIntel" }));
        await page.route("**/*", serve(lang));
        await watchSettingsReads(page);
        await page.goto("http://magpie.test/?view=settings&tab=usage");
        await settingsDrawn(page);
        await openPart(page, "usage");
        const row = page.locator("#quotaReadsRow");
        await row.waitFor();
        const hint = row.locator(":scope > .who > .sub").first();
        const text = (await hint.textContent()).trim();
        assert.ok(text.length > 20, "the allowance row has its explanation");

        // at rest: out of sight, but in the page
        assert.equal(await hint.evaluate(inSight), false, "the explanation shows at rest");
        assert.equal(await hint.evaluate((e) => e.isConnected && !e.hidden), true);
        // an error and a warning stay in sight
        await hint.evaluate((e) => e.classList.add("err"));
        assert.equal(await hint.evaluate(inSight), true, "errors are visible");
        await hint.evaluate((e) => {
          e.classList.remove("err");
          e.append(Object.assign(document.createElement("span"), { className: "warn", textContent: "Warning" }));
        });
        assert.equal(await hint.evaluate(inSight), true, "warnings are visible");
        await hint.evaluate((e) => e.querySelector(".warn").remove());
        await hint.evaluate((e) => e.append(Object.assign(document.createElement("a"), { href: "#", textContent: "Open" })));
        await page.waitForFunction((e) => { const b = e.getBoundingClientRect(); return b.height > 4 && b.width > 4; }, await hint.elementHandle());
        await hint.evaluate((e) => e.querySelector("a").remove());
        await page.waitForFunction((e) => e.getBoundingClientRect().height <= 4, await hint.elementHandle());

        // the pointer resting on the row: a card with the whole line, and
        // nothing moves
        // wheeled into sight, as a reader would: the app puts back a scroll
        // by code, so at 420px, where the row starts below the
        // window, the pointer landed on the row above (#6353)
        await reach(page, row.locator(":scope > .who > .name"));
        await page.mouse.move(1, 1);
        const before = await page.evaluate(boxes);
        await row.locator(":scope > .who > .name").hover();
        const card = page.locator(".set-hint.on");
        await card.waitFor();
        assert.equal((await card.textContent()).includes(text), true, "the card doesn't say the row's line");
        const name = await row.locator(":scope > .who > .name").boundingBox(), cb = await card.boundingBox();
        assert.ok(cb.y >= name.y + name.height || cb.y + cb.height <= name.y, "the card covers the row's name");
        assert.ok(cb.x >= 15 && cb.x + cb.width <= width - 15, `the card runs out of the window: ${JSON.stringify(cb)}`);
        // the card starts at the pointer (11-11, mmmg_btc on X: it stood at the far left of the row)
        const px = name.x + name.width / 2, want = Math.max(16, Math.min(px - 12, width - 16 - cb.width));
        assert.ok(Math.abs(cb.x - want) <= 1, `the card is at x=${cb.x}, the pointer at x=${px}`);
        assert.deepEqual(await page.evaluate(boxes), before, "a row moved when the card showed");
        assert.equal(await card.evaluate((e) => getComputedStyle(e).pointerEvents), "none");

        // the pointer gone: the card goes
        await page.mouse.move(1, 1);
        await page.locator(".set-hint").waitFor({ state: "hidden" });

        // a key reaching the row's control shows it
        const ctl = row.locator("#quotaReadsSegs button").first();
        await ctl.focus();
        // (WebKit's Tab passes buttons by, as Safari's does; Option-Tab doesn't)
        const tab = engine === "webkit" ? "Alt+Tab" : "Tab";
        await page.keyboard.press("Shift+" + tab);
        await page.keyboard.press(tab);
        assert.equal(await row.evaluate((r) => r.contains(document.activeElement)), true, "Tab didn't come back to the row's copy button");
        await card.waitFor();
        assert.equal((await card.textContent()).includes(text), true, "focus showed another row's card");
        const nameBox = await row.locator(":scope > .who > .name").boundingBox();
        const textBox = await card.locator("p").first().boundingBox();
        const box = await card.boundingBox();
        const inset = textBox.x - box.x;
        const left = Math.max(16, Math.min(nameBox.x - inset, width - 16 - box.width));
        assert.ok(Math.abs(left - box.x) <= 1, `card at ${box.x}, expected ${left}`);
        assert.ok(box.x + box.width <= width - 15, "the explanation fits in the window");
        await page.mouse.move(1, 1);

        // the search: explanations in place, and a row found by one
        const words = text.split(/\s+/).find((w) => w.length > 5 && !/[<>:]/.test(w)) || text.slice(0, 6);
        await page.locator("#setQ").fill(words.toLowerCase());
        await page.locator("#view-settings.set-searching").waitFor();
        await row.waitFor();
        assert.equal(await hint.evaluate(inSight), true, "a search keeps the explanation out of sight");
        assert.deepEqual(errors, []);
        await ctx.close();
      });
    }
  });
}
