// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const base = { icon: "generic", catalog: "", models: [{ id: "glm-5", name: "GLM-5", on: true }], agents: [], fallback: [], headers: {}, routing: "", affinity: "", ready: true };
const sub = {
  ...base, id: "workbuddy-ai", name: "WorkBuddy AI", chat: "", responses: "", anthropic: "", keyList: [],
  account: {
    agent: "workbuddy-ai", agentName: "WorkBuddy AI", user: "one@example.test", plan: "Pro",
    logins: ["one", "two", "three"].map((n, i) => ({ user: `${n}@example.test`, plan: "Pro", active: i === 0, on: true })),
  },
};
const relay = {
  ...base, id: "relay", name: "Relay", chat: "https://relay.example.invalid/v1", responses: "", anthropic: "", key: { set: true, masked: "sk-…1234" },
  keyList: [1, 2].map((i) => ({ id: `key-${i}`, name: `Key ${i}`, masked: `sk-…000${i}`, active: i === 1, on: true })),
};

function serve(lang, posts, off = []) {
  const state = { agents: [], profiles: [], settings: { lang, theme: "light" } };
  const providers = { providers: [sub, relay], presets: [], excluded: [], gateway: { running: true, window: true } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:${JSON.stringify(lang)},theme:"light",web:true,featuresOff:${JSON.stringify(off)}};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/providers") return json(providers);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (route.request().method() === "POST" && url.pathname.startsWith("/api/provider")) {
      posts.push({ path: url.pathname, body: route.request().postDataJSON() });
      return json(providers);
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    await route.fulfill({ body: await fs.readFile(file), contentType: { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)] });
  };
}

const ROUTINGS = [["", "Quota first", "额度优先"], ["order", "In order", "按顺序"], ["rotate", "In turn", "轮流"]];

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    const zh = lang === "zh";
    const L = { routing: zh ? "路由" : "Routing", stays: zh ? "会话保持" : "Stays", save: zh ? "保存" : "Save", cancel: zh ? "取消" : "Cancel" };
    for (const p of [sub, relay]) {
      test(`${engine} ${lang}: ${p.name}'s Routing changes with Save, not at each click`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL || "chromium" }));
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width: 900, height: 720 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [], posts = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang, posts));
        await page.goto("http://magpie.test/?view=providers");
        const open = async () => {
          await page.locator(".row.provider", { hasText: p.name }).first().click();
          await page.locator(".editor .accts").first().waitFor();
          // Routing and Stays are under Advanced, open already when one is set
          const adv = page.locator(".editor .advanced");
        };
        // the field under a label: the label's next sibling
        const fieldOf = (label) => page.locator(".editor label", { hasText: new RegExp(`^${label}$`) }).locator("xpath=following-sibling::div[1]");
        const opt = (label, name) => fieldOf(label).locator(".segs .opt", { hasText: new RegExp(`^${name}$`) });
        const hint = (label) => fieldOf(label).locator(":scope > .hint").first();
        const said = (s) => page.evaluate(([k, zh]) => zh ? I18N.zh[k] : k, [s, zh]);
        await open();
        assert.equal(await page.locator(".editor label").filter({hasText:new RegExp("^"+L.stays+"$")}).count(), 0);
        const editor = await page.locator(".editor").elementHandle();
        const accts = await page.locator(".editor .accts").first().elementHandle();
        const y = await page.evaluate(() => document.scrollingElement.scrollTop);
        // each option shows what it does: nothing sent, redrawn or scrolled
        for (const [id, en, cn] of [...ROUTINGS.slice(1), ROUTINGS[0]]) {
          await opt(L.routing, zh ? cn : en).click();
          assert.match(await opt(L.routing, zh ? cn : en).getAttribute("class"), /\bon\b/);
          const desc = await page.evaluate((id) => ROUTINGS.find((r) => r[0] === id)[2], id);
          assert.equal(await hint(L.routing).textContent(), await said(desc), `${en} says what it does`);
          assert.equal(await fieldOf(L.routing).locator(".segs .opt").count(),3);
        }
        await opt(L.routing, zh ? "轮流" : "In turn").click();
        await page.waitForTimeout(200);
        assert.deepEqual(posts, [], "nothing is sent before the Save");
        assert(await editor.evaluate((e) => e.isConnected) && await accts.evaluate((e) => e.isConnected), "the editor is not redrawn");
        assert.equal(await page.evaluate(() => document.scrollingElement.scrollTop), y, "a click never scrolls the page");
        // Cancel drops them; opened again, the editor is as saved
        await page.getByRole("button", { name: L.cancel, exact: true }).click();
        await page.getByRole("alertdialog").locator("button").last().click();
        await open();
        assert.match(await opt(L.routing, zh ? "额度优先" : "Quota first").getAttribute("class"), /\bon\b/);
        assert.deepEqual(posts, []);
        // picked again and saved: the Save carries them
        await opt(L.routing, zh ? "轮流" : "In turn").click();
        await page.getByRole("button", { name: L.save, exact: true }).click();
        await page.waitForFunction(() => !document.querySelector(".editor"));
        assert.deepEqual(posts.map((x) => x.path), ["/api/provider/save"]);
        assert.equal(posts[0].body.routing, "rotate");
        assert.equal(Object.hasOwn(posts[0].body,"affinity"),false);
        assert.deepEqual(errors, []);
      });
    }
    test(`${engine} ${lang}: with the routing strategies off, the editor offers Smart alone`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL || "chromium" }));
      t.after(() => browser.close());
      for (const width of [900, 420]) {
        for (const p of [sub, relay]) {
          const where = `${width}px ${p.name}`;
          const page = await (await browser.newContext({ viewport: { width, height: 720 }, reducedMotion: "reduce" })).newPage();
          page.setDefaultTimeout(5000);
          page.setDefaultNavigationTimeout(60000);
          const errors = [];
          page.on("pageerror", (e) => errors.push(e.message));
          await page.route("**/*", serve(lang, [], ["groups"]));
          await page.goto("http://magpie.test/?view=providers");
          await page.locator(".row.provider", { hasText: p.name }).first().click();
          await page.locator(".editor .accts").first().waitFor();
          const field = page.locator(".editor label", { hasText: new RegExp(`^${L.routing}$`) }).locator("xpath=following-sibling::div[1]");
          const shown = await field.locator(".segs").first().evaluate((box) => [...box.querySelectorAll(".opt")].filter((b) => getComputedStyle(b).display !== "none").map((b) => b.textContent));
          assert.deepEqual(shown, [zh ? "额度优先" : "Quota first"], `${where}: Smart alone`);
          assert.match(await field.locator(".segs .opt").first().getAttribute("class"), /\bon\b/, `${where}: Smart picked`);
          assert.ok(await page.evaluate(() => document.scrollingElement.scrollWidth <= innerWidth + 1), `${where}: fits`);
          // on again, every routing is back
          await page.evaluate(() => applyFeatures([{ id: "groups", on: true }]));
          const back = await field.locator(".segs").first().evaluate((box) => [...box.querySelectorAll(".opt")].filter((b) => getComputedStyle(b).display !== "none").map((b) => b.textContent));
          const all = await page.evaluate((zh) => ROUTINGS.map(([, en]) => zh ? I18N.zh[en] || en : en), zh);
          assert.deepEqual(back, all, `${where}: every routing back`);
          assert.deepEqual(errors, [], where);
          await page.context().close();
        }
      }
    });
  }
}
