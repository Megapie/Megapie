const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const now = new Date();
const ago = (minutes) => new Date(now.getTime() - minutes * 60e3).toISOString();
const scenes = Object.fromEntries(["order", "rotate"].map(routing => [routing, {
    group: { id: "auto-m-1", name: "M1", routing }, media: true,
    order: ["a","b"].map(id=>({id,provider:id, name:"Relay "+id.toUpperCase(), kind:"key", model:"m-1", routing:"order"}))
}]));

function serve(lang, scene) {
  const s = scenes[scene];
  const route = {
    id: 1, seq: 1, time: ago(1), agent: "codex", model: "auto/m-1", provider: s.order[0].provider, done: true, status: 200, ms: 900,
    ...s,
    tries: [{ id: s.order[0].id, model: s.order[0].model, start: ago(1), done: true, status: 200, ms: 900 }],
  };
  return async (request) => {
    const url = new URL(request.request().url());
    const json = (data) => request.fulfill({ json: data });
    if (url.pathname === "/boot.js") return request.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json({ agents: [{ id: "codex", name: "Codex", path: "/test/config.toml", fields: [] }], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {}); // nothing more comes
      return json({ mine: true, now: now.toISOString(), seq: 1, totals: { requests: 1, rerouted: 0, errors: 0 }, routes: [route] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], pools: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await request.fulfill({ body: await fs.readFile(file), contentType });
  };
}

async function open(t, engine, lang, scene, width = 1100) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width, height: 900 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.route("**/*", serve(lang, scene));
  await page.goto("http://magpie.test/?view=routing");
  // the one request is opened already; below the fold at 440px, WebKit
  // never finds it still enough to click
  const req = page.locator(".rt-req").first();
  await req.waitFor();
  if (await req.getAttribute("aria-pressed") !== "true") await req.click();
  await page.locator(".rt-steps li.why").first().waitFor();
  // each row's state is filled on the next frame, after the story
  await page.waitForFunction(() => [...document.querySelectorAll("li")].filter((li) => li.querySelector(".who")).every((li) => li.querySelector("em")?.textContent.trim()));
  // what a string says in lang, its {names} filled in
  const say = (key, vars = {}) => page.evaluate(([lang, key, vars]) => {
    const s = (lang !== "en" && I18N[lang]?.[key]) || key;
    return s.replace(/\{(\w+)\}/g, (_, k) => vars[k] ?? `{${k}}`);
  }, [lang, key, vars]);
  return { page, errors, say, why: () => page.locator(".rt-steps li.why").first().textContent() };
}

const A = "Relay A";
const wants = {
  order: (say) => say("In order: {who} is first, and answers everything while it can.", {who:A}),
  rotate: (say) => say("In turn: this message goes to {who}, the next message to the one after.", {who:A})
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const scene of Object.keys(wants)) {
    test(`${engine}: ${scene} is told by what ordered it`, async (t) => {
      const { page, errors, say, why } = await open(t, engine, "en", scene);
      assert.equal((await why()).trim(), (await wants[scene](say)).trim());
      assert.deepEqual(errors, []);
    });
  }
  // every language has the new lines, and they fit a narrow window
  for (const lang of ["zh"]) {
    test(`${engine} ${lang} 440px: the new lines are translated`, async (t) => {
      for (const scene of Object.keys(wants)) {
        const { page, errors, say, why } = await open(t, engine, lang, scene, 440);
        const want = (await wants[scene](say)).trim();
        assert.equal((await why()).trim(), want);
        assert.notEqual(want, (await wants[scene](async (k, v = {}) => k.replace(/\{(\w+)\}/g, (_, x) => v[x] ?? `{${x}}`))).trim(), `${scene} isn't translated`);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), true, "the page scrolls sideways");
        assert.deepEqual(errors, []);
        await page.context().browser().close();
      }
    });
  }
}
