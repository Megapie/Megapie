// Run with Node's test runner and Playwright on the module path; see README.md.
// A Remote MegaPie reached more than one way (evjohnicu on X: the home
// network's address, Tailscale's and EasyTier's): its editor has Other
// addresses under Advanced, one per row, shown as the backend has them
// and saved as typed; a new one's too. A provider of the user's own has
// the same row for its backup base URLs (acezan on Discord), with a hint
// of its own, saved and added the same way. A preset's editor has no such
// row. Every language, both engines, at a narrow width with no sideways
// scroll; no backend, the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

const presets = [
  { id: "openrouter", name: "OpenRouter", icon: "openai", kind: "relay", chat: "https://openrouter.ai/api/v1", added: true },
  { id: "remote-magpie", name: "Remote MegaPie", icon: "magpie", kind: "remote", added: false, endpoint: "http://192.168.1.20:3425" },
];
const providers = () => [
  { id: "openrouter", name: "OpenRouter", icon: "openai", preset: "openrouter", models: [], agents: [], key: { set: true, masked: "sk-…ab12" } },
  { id: "office", name: "Office", icon: "magpie", preset: "remote-magpie", chat: "http://192.168.1.20:3425/v1", responses: "http://192.168.1.20:3425/v1", anthropic: "http://192.168.1.20:3425", decide: "http://192.168.1.20:3425/v1",
    takesResolve: true, takesAddresses: true, addresses: ["http://100.101.2.3:3425"], models: [{ id: "lib/m1", name: "Chat", on: true }], agents: [], key: { set: true, masked: "sk-…ab12" } },
  { id: "relay", name: "My Relay", icon: "generic", chat: "https://relay.example.com/v1", responses: "", anthropic: "", catalog: "",
    takesResolve: true, takesAddresses: true, addresses: ["https://backup.example.com/v1"], models: [{ id: "m", name: "m", on: true }], agents: [], key: { set: true, masked: "sk-…cd34" } },
];

function server(lang, saves, checks = []) {
  const list = providers();
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers: list, presets, excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/provider/check-address") {
      checks.push(route.request().postDataJSON());
      return json({ status: 401, ms: 37 });
    }
    if (url.pathname === "/api/provider/save") {
      saves.push(route.request().postDataJSON());
      return json({ providers: list, presets, excluded: [], gateway: { running: true, window: true } });
    }
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], pools: [] });
    if (url.pathname === "/api/gateway/trace") return json({ routes: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const L = {
  en: { label: "Other addresses", hint: /Tailscale or EasyTier/, own: /^Backup base URLs/ },
  zh: { label: "其他地址", hint: /Tailscale、EasyTier/, own: /^备用 API 地址/ },
};

// the row's label and hint, and whether it sits in Advanced
const rowOf = (ed) => ed.evaluate((e) => {
  const box = e.querySelector(".other-addresses");
  if (!box) return null;
  return { value: box.querySelector("input")?.value || "", label: box.parentElement.previousElementSibling?.textContent || "", hint: box.parentElement.querySelector(".hint.expl")?.textContent || "", advanced: !!box.closest("section.advanced") };
});

const openAdvanced = async (ed) => {
  const adv = ed.locator("section.advanced");
  await adv.locator(".other-addresses").waitFor();
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": a Remote MegaPie's other addresses, and a provider of the user's own's backups", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of Object.keys(L)) {
      await t.test(lang, async () => {
        const w = L[lang];
        const saves = [];
        const page = await (await browser.newContext({ viewport: { width: 420, height: 900 } })).newPage();
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        await page.route("**/*", server(lang, saves));
        await page.goto("http://magpie.test/?view=providers");

        // a saved one: the address it has, under Advanced, saved as typed
        await page.locator('#providers .row[data-id="office"]').click();
        const ed = page.locator(".editor");
        await ed.locator(".ehead b", { hasText: "Office" }).waitFor();
        await openAdvanced(ed);
        const row = await rowOf(ed);
        assert.equal(row.value, "http://100.101.2.3:3425");
        assert.equal(row.advanced, true, "under Advanced");
        assert.equal(row.label, w.label);
        assert.match(row.hint, w.hint);
        assert.equal(await page.evaluate(() => document.scrollingElement.scrollWidth <= innerWidth), true, "no sideways scroll");
        assert.ok(await ed.locator(".other-addresses").evaluate(list =>
          [...list.querySelectorAll("button")].every(b => b.scrollWidth <= b.clientWidth + 1 &&
            b.getBoundingClientRect().right <= list.getBoundingClientRect().right + 1)), "address actions fit their row");
        await ed.locator(".address-add").click();
        await ed.locator(".other-addresses input").last().fill("10.144.0.2:3425");
        await Promise.all([page.waitForResponse((r) => r.url().endsWith("/api/provider/save")), ed.locator(".bar button.primary").first().click()]);
        assert.equal(saves.length, 1);
        assert.deepEqual([saves[0].from, saves[0].addresses], ["office", ["http://100.101.2.3:3425", "10.144.0.2:3425"]]);
        await page.waitForFunction(() => !document.querySelector(".editor"));

        // emptied: sent empty, so the backend clears them
        await page.locator('#providers .row[data-id="office"]').click();
        await ed.locator(".ehead b", { hasText: "Office" }).waitFor();
        await openAdvanced(ed);
        await ed.locator(".address-remove").click();
        await Promise.all([page.waitForResponse((r) => r.url().endsWith("/api/provider/save")), ed.locator(".bar button.primary").first().click()]);
        assert.deepEqual(saves[1].addresses, []);
        await page.waitForFunction(() => !document.querySelector(".editor"));

        // a provider of the user's own: its backups, with their own hint
        await page.locator('#providers .row[data-id="relay"]').click();
        await ed.locator(".ehead b", { hasText: "My Relay" }).waitFor();
        await openAdvanced(ed);
        const own = await rowOf(ed);
        assert.equal(own.value, "https://backup.example.com/v1");
        assert.equal(own.advanced, true, "under Advanced");
        assert.equal(own.label, w.label);
        assert.match(own.hint, w.own);
        assert.equal(await ed.locator(".other-addresses input").getAttribute("placeholder"), "https://backup.example.com/v1");
        assert.equal(await page.evaluate(() => document.scrollingElement.scrollWidth <= innerWidth), true, "no sideways scroll");
        await ed.locator(".address-add").click();
        await ed.locator(".other-addresses input").last().fill("http://10.0.0.5:8080/v1");
        await Promise.all([page.waitForResponse((r) => r.url().endsWith("/api/provider/save")), ed.locator(".bar button.primary").first().click()]);
        assert.deepEqual([saves.at(-1).from, saves.at(-1).addresses], ["relay", ["https://backup.example.com/v1", "http://10.0.0.5:8080/v1"]]);
        await page.waitForFunction(() => !document.querySelector(".editor"));

        // a preset's editor has none
        await page.locator('#providers .row[data-id="openrouter"]').click();
        await ed.locator(".ehead b", { hasText: "OpenRouter" }).waitFor();
        await ed.locator("section.advanced").waitFor();
        assert.equal(await ed.locator(".other-addresses").count(), 0, "a preset has no other addresses");
        await page.keyboard.press("Escape");
        await ed.waitFor({ state: "detached" });

        // a new provider of the user's own: empty, and sent with its backup
        await page.locator("#addProvider").click();
        await page.locator("#addSheet .row-head .custom").click();
        const fresh = page.locator(".editor.new");
        await fresh.locator('input[type="url"][placeholder="https://…/v1"]').first().fill("https://relay2.example.com/v1");
        await fresh.locator('input[type="password"]').first().fill("sk-typed");
        await openAdvanced(fresh);
        assert.equal((await rowOf(fresh)).value, "");
        assert.match((await rowOf(fresh)).hint, w.own);
        await fresh.locator(".address-add").click();
        await fresh.locator(".other-addresses input").fill("backup2.example.com/v1");
        await fresh.locator(".add-models .detect-row input").fill("m");
        const relay = await page.evaluate((lang) => (I18N[lang] || {})["e.g. My Relay"] || "e.g. My Relay", lang);
        await fresh.locator(`input[placeholder="${relay}"]`).first().fill("Relay 2");
        const n = saves.length;
        await fresh.locator(".bar button.primary").first().click();
        for (let i = 0; i < 100 && saves.length === n; i++) await page.waitForTimeout(50);
        assert.equal(saves.length, n + 1, "Add posts provider/save");
        assert.deepEqual([saves.at(-1).preset || "", saves.at(-1).chat, saves.at(-1).addresses], ["", "https://relay2.example.com/v1", ["backup2.example.com/v1"]]);
        await page.waitForFunction(() => !document.querySelector(".editor.new"));

        // a new one: empty, and sent with the address
        await page.locator("#addProvider").click();
        // found by name, so the tile is in view (a scroll from code is put
        // back by the page's scroll guard)
        await page.locator("#addSheet input").first().fill("Remote MegaPie");
        await page.waitForFunction(() => document.querySelectorAll("#addSheet .tile").length === 1);
        await page.locator("#addSheet .tile .n", { hasText: /^Remote MegaPie$/ }).click();
        const add = page.locator(".editor.new");
        await add.locator(".ehead b", { hasText: "Remote MegaPie" }).waitFor();
        await add.locator("input.endpoint").fill("192.168.1.20:3425");
        await add.locator("input[type=password]").first().fill("sk-magpie-x");
        await openAdvanced(add);
        assert.equal((await rowOf(add)).value, "");
        await add.locator(".address-add").click();
        await add.locator(".other-addresses input").fill("http://office.tail1234.ts.net:3425");
        await add.locator(".bar button.primary").first().click();
        await page.waitForFunction(() => !document.querySelector(".editor.new"));
        const s = saves.at(-1);
        assert.deepEqual([s.preset, s.chat, s.addresses], ["remote-magpie", "192.168.1.20:3425", ["http://office.tail1234.ts.net:3425"]]);
        assert.deepEqual(errors, []);
        await page.context().close();
      });
    }
  });

  test(engine + ": test a single address without keys, then promote it in the draft", async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const page = await browser.newPage({ viewport: { width: 980, height: 890 } });
    page.setDefaultTimeout(5000);
    page.setDefaultNavigationTimeout(60000);
    const saves = [], checks = [], errors = [];
    page.on("pageerror", e => errors.push(e.message));
    await page.route("**/*", server("en", saves, checks));
    await page.goto("http://magpie.test/?view=providers");
    const ed = page.locator(".editor");
    for (const [id, src, dest] of [["office","http://192.168.1.20:3425/v1","http://100.101.2.3:3425"], ["relay","https://relay.example.com/v1","https://backup.example.com/v1"]]) {
      await page.locator('#providers .row[data-id="' + id + '"]').click();
      await openAdvanced(ed);
      const other = ed.locator(".other-addresses"), url = other.locator("input").first();
      const primary = ed.locator(id === "office" ? "input.endpoint" : "input.base-url");
      const before = saves.length;
      await other.locator(".address-test").first().click();
      await other.getByText(/401.*37 ms/).waitFor();
      assert.equal(checks.at(-1).base, dest);
      assert.equal(checks.at(-1).remote, id === "office");
      assert.equal("key" in checks.at(-1) || "headers" in checks.at(-1) || "addresses" in checks.at(-1), false);
      await url.fill(dest + "/edited");
      assert.equal(await other.getByText(/401/).count(), 0);
      await url.fill(dest);
      await other.locator(".address-promote").first().click();
      assert.equal(await primary.inputValue(), dest);
      assert.equal(await url.inputValue(), src);
      assert.equal(saves.length, before);
      await ed.locator(".address-main .address-test").click();
      await ed.locator(".address-main").getByText(/401.*37 ms/).waitFor();
      assert.equal(checks.at(-1).base, dest);
      await ed.locator(".bar button.primary").first().click();
      await ed.waitFor({state:"detached"});
      assert.equal(saves.at(-1).chat, dest);
      assert.deepEqual(saves.at(-1).addresses, [src]);
    }
    assert.deepEqual(errors, []);
  });

  test(engine + ": paste multiple addresses, enforce the limit and inherit the base path", async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const page = await browser.newPage({ viewport: { width: 420, height: 850 } });
    page.setDefaultTimeout(5000);
    page.setDefaultNavigationTimeout(60000);
    const saves = [];
    await page.route("**/*", server("en", saves));
    await page.goto("http://magpie.test/?view=providers");
    await page.locator('#providers .row[data-id="relay"]').click();
    const ed = page.locator(".editor");
    await openAdvanced(ed);
    const add = ed.locator(".address-add"), other = ed.locator(".other-addresses");
    await add.click();
    assert.equal(await other.locator(".address-test").last().isDisabled(), true);
    assert.equal(await other.locator(".address-promote").last().isDisabled(), true);
    const paste = (text) => other.locator("input").last().evaluate((box, text) => {
      const event = new Event("paste", { bubbles: true, cancelable: true });
      Object.defineProperty(event, "clipboardData", { value: { getData: () => text } });
      box.dispatchEvent(event);
    }, text);
    await paste("a.example,b.example\nc.example d.example e.example f.example g.example h.example");
    assert.equal(await other.locator("input").count(), 2, "reject the whole paste if it exceeds the limit");
    await paste("a.example,b.example\nc.example d.example e.example f.example g.example");
    assert.equal(await other.locator("input").count(), 8);
    assert.equal(await add.isDisabled(), true);
    await other.locator(".address-remove").last().click();
    assert.equal(await add.isEnabled(), true);
    await other.locator(".address-promote").nth(1).click();
    assert.equal(await ed.locator("input.base-url").inputValue(), "a.example/v1");
    await ed.locator(".bar button.primary").first().click();
    await ed.waitFor({ state: "detached" });
    assert.deepEqual(saves.at(-1).addresses, ["https://backup.example.com/v1", "https://relay.example.com/v1", "b.example", "c.example", "d.example", "e.example", "f.example"]);
  });
}
