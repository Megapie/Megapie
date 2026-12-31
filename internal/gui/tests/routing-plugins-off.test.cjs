// Run with Node's test runner and Playwright on the module path; see README.md.
// Routing with Gateway sharing and Usage off, as Gateway sharing is when
// MegaPie is installed: the server leaves their scripts out of the page, and
// Routing drew with functions of theirs. One refused request left the whole
// list blank, and Request and response opened nothing. It lists them, says
// which cap held one, and opens what a request and its reply said, the headers
// both ways, the archive's copy, and why there is nothing with the archive off.
// The app's Settings' Resume says what has the gateway's port, in words that
// were the same plugin's. Both languages, Chromium and WebKit; MAGPIE_ASSETS selects older assets to
// see it fail, BROWSER narrows a run. The API is faked.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));
const off = ["gateway", "usage", "groups", "library", "warmups"];
const now = Date.now(), iso = (ms) => new Date(ms).toISOString(), date = iso(now).slice(0, 10);
const seat = { id: "deepseek", provider: "deepseek", name: "DeepSeek", kind: "provider", model: "deepseek-chat" };
const asked = (id, extra) => ({ id, seq: id, time: iso(now - (10 - id) * 60e3), agent: "codex", kind: "chat", model: "deepseek/deepseek-chat", provider: "deepseek", done: true, ms: 900,
  order: [seat], tries: [{ id: seat.id, model: seat.model, start: iso(now), done: true, status: 200, ms: 900 }], status: 200, tokens: 300, served: seat.model, ...extra });
const refused = { order: [], tries: [], tokens: 0, served: "" };
const routes = [
  asked(5, { ...refused, model: "nope", provider: "", status: 404, error: "unknown model" }),
  asked(4, { ...refused, status: 429, error: "every account at its usage cap", capHeld: { ...seat, capped: 90, used: 92.4, capWindow: "5 hours" } }),
  asked(3), asked(2), asked(1, { archive: date + "/abc100" }),
];
const upstream = [{ method: "POST", url: "https://api.example.com/v1/chat/completions", request: { "X-Out": ["1"] }, ms: 812, status: 200, proto: "HTTP/2.0", response: { "X-Request-Id": ["req-UP-1"] } }];
const calls = {
  3: { requestBody: '{"question":"hello"}', responseBody: 'data: {"id":"x","choices":[{"index":0,"delta":{"content":"world"}}]}\n\ndata: [DONE]\n\n', headers: { request: { "User-Agent": ["codex/1"] }, upstream } },
  2: { hidden: true },
};
const kept = { request: { method: "POST", path: "/v1/chat/completions", headers: {}, body: '{"question":"kept"}', size: 19 }, response: { status: 200, headers: {}, body: '{"reply":"still here"}', size: 22 }, upstream };

const want = {
  en: { held: "429 5 hours at 92%, reached the 90% cap you set", headers: "HTTP headers", fetch: "Fetch from archive", none: "Request archive is off.", resume: "Resume", taken: "Port 3425 is in use by /opt/other (pid 77)" },
  zh: { held: "429 5 小时已用 92%，已到你设的上限 90%", headers: "HTTP 头", fetch: "从存档取回", none: "请求存档已关闭。", resume: "继续", taken: "端口 3425 被 /opt/other（pid 77）占用" },
};

function serve(lang, web) {
  const settings = { lang, theme: "light", gatewayPaused: true };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data, status = 200) => r.fulfill({ json: data, status });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify({ ...settings, web, featuresOff: off })};` });
    if (url.pathname === "/api/state") return json({ agents: [{ id: "codex", name: "Codex", path: "/test/config.toml", fields: [] }], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/gateway/pause") return json({ paused: true, fix: { reason: "taken", port: 3425, pid: 77, path: "/opt/other" } });
    if (url.pathname === "/api/providers") return json({ presets: [], excluded: [], providers: [{ id: "deepseek", name: "DeepSeek", icon: "generic", key: { set: true, masked: "sk-…" }, models: [], agents: [] }], gateway: { running: true, window: true, mine: true, url: "http://127.0.0.1:3999", calls: [], groups: [] } });
    if (url.pathname === "/api/gateway/call") {
      const call = calls[url.searchParams.get("route")];
      return call ? json(call) : json({ error: "This request is no longer in the recent calls." }, 404);
    }
    if (url.pathname === "/api/archive") return json(kept);
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {}); // nothing more comes
      return json({ mine: true, now: iso(now), seq: 5, totals: { requests: 5, rerouted: 0, errors: 2 }, routes });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    // a plugin that is off is out of the page (activeClients in api.go)
    if (off.some((id) => url.pathname.startsWith(`/plugins/${id}/`))) return r.fulfill({ status: 404, body: "" });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    let body = await fs.readFile(file);
    if (url.pathname === "/") body = off.reduce((page, id) => page.replace(new RegExp(`<script (data-)?src="plugins/${id}/[^"]*"></script>\n`, "g"), ""), String(body));
    return r.fulfill({ body, contentType: { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)] });
  };
}

async function open(engine, lang, t, at, web = true) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1280, height: 1000 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", serve(lang, web));
  await page.goto("http://magpie.test/?" + at);
  return { page, errors };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const [lang, w] of Object.entries(want)) {
    test(`${engine} ${lang}: Routing lists and opens requests with Gateway sharing and Usage off`, async (t) => {
      const { page, errors } = await open(engine, lang, t, "view=routing");
      const rows = page.locator(".rt-req"), box = page.locator(".rt-bodies"), show = page.locator(".rt-log-head .rt-bodies-b");
      await rows.nth(routes.length - 1).waitFor({ timeout: 15000 });
      const text = (await rows.allInnerTexts()).map((s) => s.replace(/\s+/g, " "));
      assert(text[0].includes("404 unknown model"), text[0]);
      assert(text[1].includes(w.held), text[1]);

      await rows.nth(2).click();
      await show.click();
      await box.locator(".call-body").nth(1).waitFor();
      assert.match(await box.innerText(), /"question": "hello"[^]*world/);
      await box.getByRole("button", { name: w.headers }).click();
      assert.match(await box.locator(".call-wire-grid").innerText(), /User-Agent: codex\/1[^]*HTTP\/2\.0 200[^]*X-Request-Id: req-UP-1/);

      await rows.nth(3).click();
      await show.click();
      await box.getByText(w.none).waitFor();

      await rows.nth(4).click();
      await show.click();
      await box.getByRole("button", { name: w.fetch }).click();
      await box.locator(".call-wire-grid").waitFor();
      assert.match(await box.innerText(), /"question": "kept"[^]*"reply": "still here"/);
      assert.deepEqual(errors, []);
    });

    test(`${engine} ${lang}: Settings says what has the gateway's port with Gateway sharing off`, async (t) => {
      const { page, errors } = await open(engine, lang, t, "view=settings&tab=general", false);
      await page.locator("#gatewayPauseRow").getByRole("button", { name: w.resume }).click();
      await page.locator("#status", { hasText: w.taken }).waitFor();
      assert.deepEqual(errors, []);
    });
  }
}
