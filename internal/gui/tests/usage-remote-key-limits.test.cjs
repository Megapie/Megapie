// Run with Node's test runner and Playwright on the module path; see README.md.
// A remote magpie's gateway keys (#1547, PennyVibe): a computer whose
// provider is another's magpie, through gateway keys that magpie gave it,
// shows each key's own limit on one card named for the keys ("Gateway
// keys · Office"), a section per key: its tokens and spend against its
// caps, named for the period, when they reset, a cycle of days, its calls
// and that it is used up; a key with no limit says "Unlimited", and a
// magpie too old to tell says so, in the reader's language. One that runs
// a release serving the read, behind a tunnel that answered 404 for it
// (yunma1688 on X), says the release and the status, not "too old"; an
// address where no magpie answers says that. English and Chinese, wide and at
// a phone's width; no backend, the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const H = 3600e3, M = 60e3;
const iso = (ms) => new Date(ms).toISOString();
const UNPASSED = "remote MegaPie runs 0.1.5452, which serves this read, but https://magpie.example.com/v1/magpie/limit answered 404 Not Found: a proxy or tunnel in front of it may not pass this path, or the address may not be MegaPie's own";
const NOT_MAGPIE = "remote MegaPie's address answered 405 Method Not Allowed for https://far.example.com/v1/magpie/limit, and 404 Not Found for GET /v1 and 404 Not Found for GET /, not as a MegaPie would: check the address, and any proxy or tunnel in front of it";

function fixtures(now) {
  const card = { provider: "office/~keys", name: "Office", icon: "magpie", from: "Office", kind: "plan" };
  return [
    { ...card, user: "laptop", readAt: iso(now - 2 * M), lastServedAt: iso(now - M),
      gatewayKey: { limited: true, period: "day", start: iso(now - 10 * H), reset: iso(now + 5 * H), calls: 3, tokensLeft: 8950, costLeft: 1.54 },
      windows: [
        { name: "Tokens today", used: 10.5, amount: 1050, limit: 10000, unit: "tokens", resetsAt: iso(now + 5 * H) },
        { name: "Spend today", used: 23, amount: 0.46, limit: 2, unit: "USD", resetsAt: iso(now + 5 * H) },
      ] },
    { ...card, user: "desk", readAt: iso(now - 2 * M), gatewayKey: { limited: false }, windows: [{ name: "Limit", used: 0, unlimited: true }] },
    { ...card, user: "build-box-with-a-rather-long-key-name", readAt: iso(now - 2 * M),
      gatewayKey: { limited: true, period: "days", days: 7, reset: iso(now + 50 * H), calls: 2, tokensLeft: 0, spent: true },
      windows: [{ name: "Tokens this cycle", used: 100, amount: 5000, limit: 5000, unit: "tokens", resetsAt: iso(now + 50 * H) }] },
    { ...card, user: "spare", windows: [], error: "remote MegaPie is too old to tell this key's limit; update MegaPie on that computer" },
    { provider: "tun/~keys", name: "Tunnel", icon: "magpie", from: "Tunnel", kind: "plan", user: "Cloudflare Share", windows: [], error: UNPASSED },
    { provider: "far/~keys", name: "Far", icon: "magpie", from: "Far", kind: "plan", user: "laptop", windows: [], error: NOT_MAGPIE },
  ];
}

function serve(lang, state) {
  const settings = { theme: "light", lang, tray: "panel", quotaLeft: false, currency: "usd" };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (body) => route.fulfill({ json: body });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/usage/quotas") return json(state.quotas);
    if (url.pathname === "/api/usage/quotas/refresh") {
      state.refreshes.push(url.search);
      return json(state.quotas);
    }
    if (url.pathname === "/api/usage/quotas/history") return json([{ provider: "office/~keys", user: "laptop",
      lines: [{ name: "Spend today", points: [{ at: iso(Date.now() - H), left: 90 }, { at: iso(Date.now() - 2 * M), left: 77 }] }] }]);
    if (url.pathname === "/api/usage") {
      const summary = { days: [], agents: [], models: [], keys: [] };
      if (url.searchParams.get("period") !== "7d") return json({ ...summary, calls: 0, cost: 0 });
      return json({ ...summary, calls: 5, cost: 0.48, providers: [
        { id: "office", name: "Office", calls: 3, cost: 0.46, input: 900, output: 150 },
        { id: "google", name: "Google Gemini", calls: 2, cost: 0.02, input: 120, output: 30 },
      ] });
    }
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const words = {
  en: { head: "Gateway keys · Office", tokens: "Tokens today", spend: "Spend today", count: "1,050 / 10,000 tokens", cycle: "Tokens this cycle", unlimited: "Unlimited",
    line: "7-day cycle · 2 calls · Used up: that computer refuses this key until it resets", calls: "3 calls", old: "That computer's MegaPie is too old to tell this key's limit — update MegaPie there", unpassed: "That computer's MegaPie runs 0.1.5452 but answered HTTP 404 to this read — a proxy or tunnel in front of it may not pass it; hover for more", notMagpie: "That address answered HTTP 405 and didn't say it is a MegaPie — check the address and any proxy or tunnel in front of it; hover for more" },
  zh: { head: "网关密钥 · Office", tokens: "今日 Token", spend: "今日花费", count: "1,050 / 10,000 token", cycle: "本周期 Token", unlimited: "无限",
    line: "7 天周期 · 2 次调用 · 已用完：那台电脑在重置前会拒绝这个密钥", calls: "3 次调用", old: "那台电脑的 MegaPie 版本太旧，无法告知这个密钥的限额 — 请在那边更新 MegaPie", unpassed: "那台电脑的 MegaPie 是 0.1.5452，但这次读取得到 HTTP 404 — 它前面的代理或隧道可能没有放行；悬停查看详情", notMagpie: "那个地址返回 HTTP 405，也没表明自己是 MegaPie — 请检查地址，以及它前面的代理或隧道；悬停查看详情" },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    for (const width of [900, 400]) {
      const w = words[lang];
      test(`${engine} ${lang} ${width}px: a remote MegaPie's gateway keys`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const errors = [];
        const page = await (await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        const state = { quotas: fixtures(Date.now()), refreshes: [] };
        await page.route("**/*", serve(lang, state));
        await page.goto("http://magpie.test/?view=usage");

        const card = page.locator(".subscription-card", { hasText: w.head });
        await card.waitFor();
        assert.equal((await card.locator(".subscription-head b").textContent()).trim(), w.head);
        // every key in full
        const more = card.locator(".quota-more");
        if (await more.getAttribute("aria-expanded") === "false") await more.click();
        await page.waitForFunction(() => !document.querySelector('.subscription-card[data-provider="office/~keys"] .quota-windows.brief'));

        // the key used last: its caps, named for the day, with when they reset
        const labels = card.locator(".quota-windows").first().locator(".quota-labels");
        assert.equal((await labels.nth(0).locator("span").first().textContent()).trim(), w.tokens);
        const n0 = await labels.nth(0).locator(".quota-n").textContent();
        assert.ok(n0.startsWith(w.count + " · ") && n0.includes("10.5%"), n0);
        assert.equal((await labels.nth(1).locator("span").first().textContent()).trim(), w.spend);
        assert.match(await labels.nth(1).locator(".quota-n").textContent(), /0\.46 \/ 2 USD/);
        assert.equal(await card.locator(".quota-windows").first().locator(".quota-reset").count(), 2);
        const lines = card.locator(".quota-keyline");
        assert.equal(await lines.count(), 2);
        const left = {en: "$1.54 left", zh: "剩余 $1.54"};
        assert.equal((await lines.nth(0).textContent()).trim(), left[lang] + " · " + w.calls);
        assert.match(await card.locator(".quota-curve .qc-legend").textContent(), /77%/);
        // a key with no limit says so, and has no bar
        const desk = card.locator(".quota-windows").nth(1);
        assert.equal((await desk.locator(".quota-n").textContent()).trim(), w.unlimited);
        assert.equal(await desk.locator(".quota-track").count(), 0);
        // a cycle of days, used up
        assert.equal((await card.locator(".quota-windows").nth(2).locator(".quota-labels span").first().textContent()).trim(), w.cycle);
        assert.equal((await lines.nth(1).textContent()).trim(), w.line);
        assert.match(await lines.nth(1).getAttribute("class"), /spent/);
        // a magpie too old to tell
        assert.equal((await card.locator(".subscription-error").textContent()).trim(), w.old);
        // a current magpie a tunnel didn't pass the read to, and an address
        // that isn't a magpie: what answered, not "too old"; the whole
        // error on hover
        for (const [id, said, raw] of [["tun/~keys", w.unpassed, UNPASSED], ["far/~keys", w.notMagpie, NOT_MAGPIE]]) {
          const e = page.locator(`.subscription-card[data-provider="${id}"] .subscription-error`);
          assert.equal((await e.textContent()).trim(), said);
          assert.equal(await e.getAttribute("title"), raw);
        }

        // a key's refresh asks for the keys' card by that key's name
        // scrolled to by the reader (a click holds the page where it was)
        await page.mouse.move(width / 2, 400);
        await page.mouse.wheel(0, 3000);
        await page.waitForTimeout(300);
        await card.locator(".subscription-error").hover();
        await card.locator(".subscription-error button.quota-refresh").click();
        await page.waitForFunction(() => !document.querySelector(".quota-refresh.busy"));
        assert.deepEqual(state.refreshes, ["?provider=office%2F~keys&user=spare"]);
        // nothing wider than the page, at a phone's width too
        const over = await page.evaluate(() => document.scrollingElement.scrollWidth - innerWidth);
        assert.ok(over <= 0, `page scrolls sideways by ${over}px`);
        const box = await card.boundingBox();
        assert.ok(box.x >= 0 && box.x + box.width <= width + 0.5, `card at ${box.x}+${box.width} in ${width}`);

        await page.goto("http://magpie.test/?view=usage&period=7d");
        const cards = page.locator("#subscriptionUsage");
        await cards.locator('[data-provider="google"] .quota-spend').waitFor();
        assert.equal(await cards.locator('[data-provider="office/~keys"]').count(), 1);
        assert.equal(await cards.locator('[data-provider="office"]').count(), 0, "the remote already has its gateway keys card");

        await page.locator("#quotaView .opt").last().click();
        await cards.locator('tr[data-provider="google"]').waitFor();
        await cards.locator('tr[data-provider="office/~keys"] .qt-fold').click();
        assert.equal(await cards.locator('tr.qt-kid[data-provider="office/~keys"]').count(), 4);
        assert.equal(await cards.locator('tr[data-provider="office"]').count(), 0);
        assert.deepEqual(errors, []);
      });
    }
  }
}

// #10969: Remote magpie key cards translate the " · issuer" suffix in every
// non-English GUI language, including before model-scoped patterns.
const issuerWords = {
  en: { head: "Gateway keys · Hub", day: "Tokens today · issuer", scoped: "Spend this week · issuer · codex/*" },
  zh: { head: "网关密钥 · Hub", day: "今日 Token · 签发密钥", scoped: "本周花费 · 签发密钥 · codex/*" },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const [lang, w] of Object.entries(issuerWords)) {
    test(`${engine} ${lang}: remote MegaPie issuer-limit suffix is translated (#10969)`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const errors = [];
      const page = await (await browser.newContext({ viewport: { width: 900, height: 800 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      page.on("pageerror", (e) => errors.push(e.message));
      const now = Date.now();
      const state = {
        quotas: [{
          provider: "hub/~keys", name: "Hub", icon: "magpie", from: "Hub", kind: "plan", user: "child",
          readAt: iso(now - 2 * M),
          gatewayKey: { limited: true, period: "day", start: iso(now - H), reset: iso(now + 5 * H), calls: 1, tokensLeft: 750 },
          windows: [
            { name: "Tokens today · issuer", used: 25, amount: 250, limit: 1000, unit: "tokens", resetsAt: iso(now + 5 * H) },
            { name: "Spend this week · issuer · codex/*", used: 40, amount: 4, limit: 10, unit: "USD", resetsAt: iso(now + 48 * H) },
          ],
        }],
        refreshes: [],
      };
      await page.route("**/*", serve(lang, state));
      await page.goto("http://magpie.test/?view=usage");

      const card = page.locator(".subscription-card", { hasText: w.head });
      await card.waitFor();
      const names = (await card.locator(".quota-name").allTextContents()).map((s) => s.trim());
      assert.deepEqual(names, [w.day, w.scoped]);
      if (lang !== "en") {
        for (const n of names) assert.ok(!/\bissuer\b/i.test(n), `${lang} left bare issuer in ${n}`);
      }
      // Tail segments that happen to collide with general UI words stay untouched.
      const keepModel = await page.evaluate(() => winWord("7 days · Fast"));
      assert.ok(keepModel.endsWith(" · Fast"), `${lang} altered model suffix: ${keepModel}`);
      assert.deepEqual(errors, []);
    });
  }
}
