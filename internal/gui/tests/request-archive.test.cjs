const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const reader = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const now = Date.now();
const DATE = new Date(now).toISOString().slice(0, 10);
const KEPT = `${DATE}/101500-0123456789abcdef`;
const call = (i, model, archive) => ({
  time: new Date(now - (i + 1) * 60e3).toISOString(), agent: "claude", model, from: "anthropic", to: "anthropic", status: 200, ms: 900,
  requestBody: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }), responseBody: JSON.stringify({ id: "msg_1", content: [{ type: "text", text: "hello" }] }),
  ...(archive ? { archive } : {}),
});
const row = (i, model, archive) => ({
  t: new Date(now - (i + 1) * 3600e3).toISOString(), agent: "claude", agentName: "Claude Code", icon: "claudecode-color", provider: "relay", providerName: "Relay",
  req: model, model, served: model, in: 300, out: 40, ms: 2000, status: 200, rid: "req_" + i, ep: "/v1/messages", cost: 0.01, priced: true, ...(archive ? { archive } : {}),
});
const ROWS = [row(0, "kept", KEPT), row(1, "plain")];

function serve(lang, seen) {
  const here = { folder: "~/.config/magpie/request-archive", cap: 1 << 30 };
  const gateway = { running: true, window: true, mine: true, url: "http://127.0.0.1:3999", groups: [], archive: { on: false, ...here },
    calls: [call(0, "fixture/kept", KEPT), call(1, "fixture/plain")] };
  const providers = { providers: [{ id: "fixture", name: "Fixture", icon: "generic", models: [{ id: "kept", name: "Kept", on: true }], agents: [] }], gateway };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data, status = 200) => route.fulfill({ status, json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/settings") return json({ lang, theme: "light", archive: gateway.archive });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    // the list leaves the bodies out, and an opened row asks for its own by id (#1521)
    if (url.pathname === "/api/providers") return json({ ...providers, gateway: { ...providers.gateway, calls: providers.gateway.calls.map(({ requestBody, responseBody, ...c }, i) => ({ id: i + 1, ...c })) } });
    if (url.pathname === "/api/gateway/call") return json(providers.gateway.calls[Number(url.searchParams.get("id")) - 1]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) await new Promise((r) => setTimeout(r, 20e3));
      return json({ mine: true, now: new Date(now).toISOString(), seq: 1, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/settings/archive/clear") {
      seen.push(["clear", route.request().postDataJSON()]);
      return json(gateway.archive);
    }
    if (url.pathname === "/api/settings/archive") {
      const body = route.request().postDataJSON();
      seen.push(["switch", body]);
      await new Promise((r) => setTimeout(r, 80));
      gateway.archive = { on: body.on, ...here, ...(body.on && seen.failing ? { error: "disk full" } : {}) };
      return json(gateway.archive);
    }
    if (url.pathname === "/api/archive") {
      seen.push(["fetch", `${url.searchParams.get("date")}/${url.searchParams.get("id")}`]);
      return json({ error: "not asked for here" }, 400);
    }
    if (url.pathname === "/api/usage/requests") return json({ period: url.searchParams.get("period"), rows: ROWS, offset: 0, total: 2, calls: 2, errors: 0, input: 600, output: 80, cache_read: 0, cache_write: 0, reasoning: 0, cost: 0.02, unpriced: 0, agents: [{ id: "claude", name: "Claude Code", icon: "claudecode-color" }] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/usage") return json({ calls: 2, errors: 0, input: 600, output: 80, cache_read: 0, cache_write: 0, reasoning: 0, unpriced: 0, cost: 0.02, bucket: "day", series: [], agents: [], models: [], path: "~/.config/magpie/usage.jsonl" });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const words = {
  en: {
    name: "Request archive", fetch: "Fetch from archive",
    notSaved: "Not saved", notSavedWhy: "Last save failed: disk full",
    local: "Save request and response headers and bodies in ~/.config/magpie/request-archive for review. Secrets are redacted. Oldest entries are removed past 1.1 GB. Turning this off stops recording and hides saved content.",
  },
  zh: {
    name: "请求存档", fetch: "从存档取回",
    notSaved: "未保存", notSavedWhy: "上次保存失败：disk full",
    local: "保存请求和回复的头部与正文，供回看。密钥会被遮盖。存放在 ~/.config/magpie/request-archive，超过 1.1 GB 时先删除最早的存档。关闭后停止保存并隐藏已有内容。",
  },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: the request archive's switch in Privacy & Security`, async (t) => {
      const w = words[lang];
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const page = await (await browser.newContext({ viewport: { width: 1000, height: 760 }, reducedMotion: "reduce" })).newPage();
      t.after(() => browser.close());
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      const seen = [];
      await page.route("**/*", serve(lang, seen));
      // brought into view by the wheel, as the reader would; the click itself
      // must not move the page
      const press = async (loc, view) => {
        await reader.inView(page, loc);
        const at = await page.locator(view).evaluate((v) => v.scrollTop);
        await loc.click();
        await page.waitForTimeout(250);
        assert.equal(await page.locator(view).evaluate((v) => v.scrollTop), at, "a click moved the page");
      };
      const wait = async (n) => { for (let i = 0; i < 60 && seen.length < n; i++) await page.waitForTimeout(50); };

      await page.goto("http://magpie.test/?view=settings&tab=privacy");
      const sw = page.locator("#setPage-privacy #requestArchive [role=switch]");
      await sw.waitFor();
      assert.equal(await sw.getAttribute("role"), "switch");
      assert.equal(await sw.getAttribute("aria-label"), w.name);
      assert.equal(await sw.getAttribute("aria-checked"), "false", "off unless turned on");
      assert.equal(await sw.getAttribute("title"), w.local, "kept on this computer");
      assert.equal(await page.locator("#requestArchive .sub").innerText(), w.local);
      await press(sw, "#view-settings");
      await wait(1);
      assert.deepEqual(seen[0], ["switch", { on: true }]);
      const onHere = page.locator('#requestArchive [role=switch][aria-checked="true"]:not([disabled])');
      await onHere.waitFor();
      assert.equal(await onHere.getAttribute("title"), w.local);
      assert.equal(await page.locator("#requestArchive .archive-error").count(), 0);
      await press(onHere, "#view-settings");
      await wait(2);
      assert.deepEqual(seen[1], ["switch", { on: false }]);
      await page.locator('#requestArchive [role=switch][aria-checked="false"]:not([disabled])').waitFor();
      seen.failing = true;
      await press(page.locator("#requestArchive [role=switch]"), "#view-settings");
      await wait(3);
      assert.deepEqual(seen[2], ["switch", { on: true }]);
      await page.waitForFunction((s) => document.querySelector("#requestArchive .archive-error")?.textContent === s, w.notSaved);
      assert.equal(await page.locator("#requestArchive .archive-error").getAttribute("title"), w.notSavedWhy);
      assert.equal(await page.locator("#hideRequestTextRow").count(), 0);
      const clear = page.locator("#requestArchive .archive-clear");
      await clear.click();
      await page.locator("dialog.action-confirm[open]").waitFor();
      await page.keyboard.press("Escape");
      await page.locator("dialog.action-confirm").waitFor({ state: "detached" });
      assert.equal(seen.length, 3);
      await clear.click();
      await page.locator("dialog.action-confirm .danger-fill").click();
      await wait(4);
      assert.deepEqual(seen[3], ["clear", { confirm: true }]);
      await onHere.waitFor();
      await page.goto("http://magpie.test/?view=usage&tab=requests");
      const row = page.locator("#ledWrap .led-row").first();
      await row.waitFor();
      assert.equal(await page.locator("#view-usage [role=switch]").filter({hasText:w.name}).count(), 0);
      await row.click();
      await page.keyboard.press("Enter");
      assert.equal(await row.getAttribute("tabindex"), null);
      assert.equal(await row.evaluate((e) => getComputedStyle(e).cursor === "pointer"), false);
      assert(await row.isVisible());
      assert.equal(await page.locator("#ledReqPane").count(),0);
      assert.equal(seen.filter(([k]) => k === "fetch").length, 0, "nothing was read from the archive");

      const border = await page.evaluate(() => [...document.querySelectorAll(".led-head, .led-head *")].map((e) => getComputedStyle(e).borderLeftWidth).filter((b) => parseFloat(b) > 1));
      assert.deepEqual(border, [], "no left-border accent");
      const missing = await page.evaluate(() => [
        "Request archive", "Not saved", "Last save failed: {e}",
        "Save request and response headers and bodies in {where} for review. Secrets are redacted. Oldest entries are removed past {size}. Turning this off stops recording and hides saved content.",
        "Not in the archive on this computer: it is saved just after the call, the oldest are removed past the archive's size, or the save failed (MegaPie's log says why)",
        "Not saved yet: the calls before it are being saved. Try again in a moment.",
        "Not in the archive: too many calls were waiting to be saved at once.",
        "Not in the archive: saving it failed (MegaPie's log says why).",
      ].flatMap((k) => ["zh"].filter((l) => !I18N[l][k]).map((l) => l + " " + k)));
      assert.deepEqual(missing, [], "every string is in both languages");
      assert.deepEqual(errors, []);
    });
  }
}
