// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { recordNavigationErrors } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const own = "sk-ant-api03-Qx7vT2mK9pLw4RzN8bYc";

const forms = {
  export: `export ANTHROPIC_BASE_URL="https://api.moonshot.cn/anthropic"\nexport ANTHROPIC_AUTH_TOKEN="${own}"\n`,
  tweet: `export ANTHROPIC_BASE_URL="example-xxx"\nexport ANTHROPIC_AUTH_TOKEN="sk-xxxxxxxxxxxxxxx"`,
  cmd: `set ANTHROPIC_BASE_URL=https://api.moonshot.cn/anthropic\r\nset ANTHROPIC_AUTH_TOKEN=${own}`,
  ps: `$env:ANTHROPIC_BASE_URL = "https://api.moonshot.cn/anthropic"\n$env:ANTHROPIC_AUTH_TOKEN = '${own}'`,
  json: JSON.stringify({ env: { ANTHROPIC_BASE_URL: "https://api.moonshot.cn/anthropic", ANTHROPIC_AUTH_TOKEN: own, ANTHROPIC_MODEL: "kimi-k3" } }),
  dotenv: `# my relay\nANTHROPIC_BASE_URL=https://api.moonshot.cn/anthropic # note\nANTHROPIC_API_KEY=${own}\n`,
};

function serve(lang, posts) {
  const state = { agents: [], profiles: [], settings: { lang, theme: "light" } };
  const plain = { id: "plain", name: "Plain", icon: "generic", chat: "https://relay.example.com/v1", responses: "", anthropic: "", models: [{ id: "m", name: "m", on: true }], agents: [], fallback: [], headers: {}, key: { set: true, masked: "sk-…1234" }, keyList: [], ready: true };
  const providers = { providers: [plain], presets: [], excluded: [], gateway: { running: true, window: true } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:${JSON.stringify(lang)},theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/providers") return json(providers);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname.startsWith("/api/icons/favicon")) { posts.push({ path: url.pathname, body: route.request().postDataJSON() }); return json({ icon: "generic" }); }
    if (url.pathname.startsWith("/api/provider/")) { posts.push({ path: url.pathname, body: route.request().postDataJSON() }); return json(providers); }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    await route.fulfill({ body: await fs.readFile(file), contentType: { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)] });
  };
}

const words = {
  en: { note: "Filled in from the pasted text: Base URL (Anthropic compatible) · API key." },
  zh: { note: "已从粘贴的文本填入：API 地址 (Anthropic 兼容) · API 密钥。" },
};
const launch = (engine) => engine === "webkit" ? webkit.launch() : chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL || "chromium" });

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: envOf reads each form`, async (t) => {
    const browser = await launch(engine);
    t.after(() => browser.close());
    const page = await (await browser.newContext()).newPage();
    await page.route("**/*", serve("en", []));
    await page.goto("http://magpie.test/?view=providers");
    await page.waitForFunction(() => typeof envOf === "function");
    for (const [name, text] of Object.entries(forms)) {
      const c = await page.evaluate((s) => envOf(s), text);
      if (name === "tweet") {
        // the page's own stand-in, "example-xxx", is no address
        assert.deepEqual([c.bases, c.key, c.placeholder], [[], "", "sk-xxxxxxxxxxxxxxx"], name);
        continue;
      }
      assert.deepEqual(c.bases, [["anthropic", "https://api.moonshot.cn"]].map(([a]) => [a, "https://api.moonshot.cn/anthropic"]), name);
      assert.equal(c.key, own, name);
      assert.equal(c.api, "anthropic", name);
      if (name === "json") assert.equal(c.model, "kimi-k3");
    }
    const both = await page.evaluate((s) => envOf(s), `export OPENAI_BASE_URL=https://openrouter.ai/api/v1\nexport OPENAI_API_KEY=sk-or-v1-abcdef0123\nexport ANTHROPIC_BASE_URL=https://openrouter.ai/api`);
    assert.deepEqual(both.bases, [["openai", "https://openrouter.ai/api/v1"], ["anthropic", "https://openrouter.ai/api"]]);
    assert.equal(both.api, "openai");
    for (const s of ["", "sk-a\nsk-b", "https://api.moonshot.cn/v1", "PATH=/usr/bin\nHOME=/root", "export FOO=bar"]) {
      assert.equal(await page.evaluate((x) => envOf(x), s), null, JSON.stringify(s));
    }
    // a vendor's own names, a bare BASE_URL, JSON's snake_case and plain
    // lines (WJaunita45604's XXX_BASE_URL): the URL says the API
    const more = {
      [`export XXX_BASE_URL="https://relay.foo.com/anthropic"\nexport XXX_AUTH_TOKEN="${own}"`]: ["anthropic", "https://relay.foo.com/anthropic"],
      [`export DEEPSEEK_BASE_URL=https://api.deepseek.com\nexport DEEPSEEK_API_KEY=${own}`]: ["openai", "https://api.deepseek.com/v1"],
      [`BASE_URL=https://api.relay.io/v1\nAPI_KEY=${own}`]: ["openai", "https://api.relay.io/v1"],
      [JSON.stringify({ base_url: "https://api.relay.io/v1", api_key: own })]: ["openai", "https://api.relay.io/v1"],
      [`Base URL: https://api.relay.io/v1\nAPI Key: ${own}`]: ["openai", "https://api.relay.io/v1"],
      [`地址：https://api.relay.cn/v1/chat/completions\n密钥：${own}`]: ["openai", "https://api.relay.cn/v1"],
      [`https://api.relay.io/claude ${own}`]: ["anthropic", "https://api.relay.io/claude"],
    };
    for (const [text, [api, base]] of Object.entries(more)) {
      const c = await page.evaluate((s) => envOf(s), text);
      assert.deepEqual([c?.api, c?.base, c?.key], [api, base, own], text);
    }
    // a URL whose name says no API is read only as a web address; another
    // service's token is no provider's key
    for (const s of ["DATABASE_URL=postgres://db/x\nGITHUB_TOKEN=ghp_0123456789abcdef", "HTTPS_PROXY=http://127.0.0.1:7890", "see https://example.com for docs"]) {
      assert.equal(await page.evaluate((x) => envOf(x), s), null, JSON.stringify(s));
    }
    // as people paste it (WJaunita45604 on X, v0.1.4044): two exports on
    // one line, a one-line box's run-together lines, Windows' forms, a
    // web page's no-break and zero-width spaces, full-width signs and curly
    // quotes, a piece of settings.json
    const pasted = {
      oneLine: `export XXX_BASE_URL="https://relay.foo.com/anthropic" export XXXAUTH_TOKEN="${own}"`,
      glued: `export ANTHROPIC_BASE_URL="https://relay.foo.com/anthropic"export ANTHROPIC_AUTH_TOKEN="${own}"`,
      command: `ANTHROPIC_BASE_URL=https://relay.foo.com/anthropic ANTHROPIC_API_KEY=${own} claude`,
      crlf: `export ANTHROPIC_BASE_URL='https://relay.foo.com/anthropic'\r\nexport ANTHROPIC_API_KEY='${own}'\r\n`,
      cmdQuoted: `set "ANTHROPIC_BASE_URL=https://relay.foo.com/anthropic"\r\nset "ANTHROPIC_AUTH_TOKEN=${own}"`,
      ps: `$env:ANTHROPIC_BASE_URL="https://relay.foo.com/anthropic"; $env:ANTHROPIC_AUTH_TOKEN="${own}"`,
      web: `export\u00a0ANTHROPIC_\u200bBASE_URL=“https://relay.foo.com/anthropic”\nexport\u00a0ANTHROPIC_AUTH_TOKEN\uff1d\u201c${own}\u201d\u200b`,
      envPiece: `"env": {\n  "ANTHROPIC_BASE_URL": "https://relay.foo.com/anthropic",\n  "ANTHROPIC_AUTH_TOKEN": "${own}",\n},`,
      envLines: `"ANTHROPIC_BASE_URL": "https://relay.foo.com/anthropic",\n"ANTHROPIC_AUTH_TOKEN": "${own}"`,
      envStringCommas: `{"env":{"ANTHROPIC_BASE_URL":"https://relay.foo.com/anthropic","ANTHROPIC_AUTH_TOKEN":"${own},]"}}`,
      // trailing commas besides: they go, the key's own stay (#8804)
      envStringCommasTrailing: `{"env":{"ANTHROPIC_BASE_URL":"https://relay.foo.com/anthropic","ANTHROPIC_AUTH_TOKEN":"${own},]",},}`,
    };
    for (const [name, text] of Object.entries(pasted)) {
      const c = await page.evaluate((s) => envOf(s), text);
      const key = name.startsWith("envStringCommas") ? own + ",]" : own;
      assert.deepEqual([c?.api, c?.base, c?.key], ["anthropic", "https://relay.foo.com/anthropic", key], name);
    }
    const openai = await page.evaluate((s) => envOf(s), `export OPENAI_BASE_URL=https://api.relay.io/v1 export OPENAI_API_KEY=${own}`);
    assert.deepEqual([openai.api, openai.base, openai.key], ["openai", "https://api.relay.io/v1", own]);
  });

  for (const [lang, width] of [["en", 900], ["zh", 900], ["en", 440], ["zh", 440]]) {
    test(`${engine} ${lang} ${width}px: pasting into either provider search only filters the list`, async (t) => {
      const browser = await launch(engine);
      t.after(() => browser.close());
      const page = await browser.newPage({ viewport: { width, height: 800 }, reducedMotion: "reduce" });
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [], posts = [];
      recordNavigationErrors(page, engine, errors);
      await page.route("**/*", serve(lang, posts));
      await page.goto("http://magpie.test/?view=providers");
      await page.locator(".row.provider").first().waitFor();
      for (const selector of ["#pvQ", "#addSheet .find"]) {
        if (selector === "#addSheet .find") await page.locator("#addProvider").click();
        const q = page.locator(selector);
        await q.waitFor();
        const text = forms.json;
        const accepted = await q.evaluate((input, text) => {
          const data = new DataTransfer();
          data.setData("text/plain", text);
          return input.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }));
        }, text);
        assert.ok(accepted, selector);
        for (const inputType of ["insertFromPaste", "insertFromDrop"]) {
          await q.evaluate((input, { text, inputType }) => {
            input.value = text;
            input.dispatchEvent(new InputEvent("input", { inputType, bubbles: true }));
          }, { text, inputType });
          assert.equal(await q.inputValue(), text);
          assert.equal(await page.locator(".editor").count(), 0);
        }
        if (selector === "#pvQ") assert.ok(await page.locator(".row.provider").first().isHidden());
        await q.fill("");
      }
      assert.deepEqual(posts, []);
      assert.deepEqual(errors, []);
    });

    test(`${engine} ${lang} ${width}px: env lines pasted into a custom provider's key fill it`, async (t) => {
      const browser = await launch(engine);
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [], posts = [];
      recordNavigationErrors(page, engine, errors);
      await page.route("**/*", serve(lang, posts));
      const w = words[lang];
      const ed = page.locator(".editor");
      const key = ed.locator(".pair input[type=password]").first();
      const note = ed.locator(".editor-error.note");
      const paste = (loc, text) => loc.evaluate((i, s) => {
        i.focus();
        const dt = new DataTransfer();
        dt.setData("text/plain", s);
        const e = new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true });
        i.dispatchEvent(e);
        return e.defaultPrevented;
      }, text);
      await page.goto("http://magpie.test/?view=providers");
      await page.locator("#addProvider").click();
      await page.locator("#addSheet .row-head .custom").click();
      await ed.locator(".base-url").waitFor();
      assert.equal(await paste(key, forms.export), true);
      assert.equal(await ed.locator(".base-url").inputValue(), "https://api.moonshot.cn/anthropic");
      assert.equal(await key.inputValue(), own);
      assert.equal((await note.textContent()).trim(), w.note);
      // a placeholder key is no key
      await key.fill("");
      assert.equal(await paste(key, forms.tweet), true);
      assert.equal(await key.inputValue(), "");
      assert.match(await note.textContent(), /sk-xxxxxxxxxxxxxxx/);
      assert.deepEqual(errors, []);
    });
  }
}
