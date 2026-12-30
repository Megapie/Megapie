const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const playwright = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));

const now = Date.now(), H = 3600e3;
const iso = (n) => new Date(n).toISOString();
const seat = { id: "relay:team", provider: "relay", name: "Relay", kind: "key", who: "team", model: "gpt-6-sol" };
const route = (i) => ({ id: i, seq: i, time: iso(now - i * 60e3), agent: "codex", session: "s" + i, model: "relay/gpt-6-sol", provider: "relay", order: [seat], routing: "order", reason: "first",
  tries: [{ id: seat.id, model: "gpt-6-sol", start: iso(now - i * 60e3), done: true, status: 200, ms: 300 }], done: true, status: 200, ms: 300, tokens: 1000 });
const group = { id: "team", name: "Team", routing: "order", affinity: "", members: ["relay/gpt-6-sol"] };
const quotas = [{ provider: "claude", name: "Claude Code", icon: "claude-color", user: "ada@example.com", plan: "Pro", readAt: iso(now), windows: [
  { name: "5 hours", used: 28, period: 5 * 3600, startsAt: iso(now - 3 * H), resetsAt: iso(now + 2 * H) }] }];
const answers = {
  "/api/state": { agents: [], settings: { lang: "en", theme: "light", guideHidden: true } },
  "/api/gateway/trace": { mine: true, now: iso(now), seq: 3, totals: { requests: 3, rerouted: 0, errors: 0 }, routes: [1, 2, 3].map(route) },
  "/api/gateway/history": { cut: false, days: [], routes: [] },
  "/api/gateway/session-titles": { titles: {} },
  "/api/groups": { groups: [group], models: [{ id: "relay/gpt-6-sol", name: "gpt-6-sol", provider: "relay", providerName: "Relay", icon: "generic" }] },
  "/api/providers": { providers: [{ id: "relay", name: "Relay", icon: "generic", kind: "key", on: true, models: [{ id: "gpt-6-sol", name: "gpt-6-sol" }], apis: [] }], presets: [], subs: [] },
  "/api/usage/quotas": quotas,
  "/api/plugins": { plugins: [] },
  "/api/library": {
    dir: "/test/library", backups: "/test/backups", home: "/test", agents: [{ id: "codex", name: "Codex", icon: "generic", instructions: "/test/AGENTS.md" }],
    instructions: { shared: "Be brief.", sets: [{ id: "default", name: "", on: true, text: "Be brief." }], agents: [{ agent: "codex", name: "Codex", icon: "generic", path: "/test/AGENTS.md", on: true, extra: "", own: 0 }] },
    foundServers: [], projects: [], foundSkills: [], skills: [], servers: [],
  },
};


const routing = ["routing/client.js", "routing/i18n.js"];
const library = ["plugins/library/client.js", "plugins/library/i18n.js"];
const nav = (p, v) => p.locator('#nav button[data-view="' + v + '"]').first();
const pageUp = (p, v) => p.locator("#view-" + v).waitFor({ state: "visible" });
const ready = (p, v) => p.locator("#view-" + v).getByText({ routing: "gpt-6-sol", groups: "Team", library: "Codex" }[v]).first().waitFor();

async function open(t, engine, { url = "/?view=usage", kept, before, lang = "en", disabled = "", gateway = false } = {}) {
  const browser = await playwright[engine].launch();
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1100, height: 760 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(6500);
  page.setDefaultNavigationTimeout(60000);
  const errors = [], asked = [], sections = [], reads = [], styles = [];
  page.on("pageerror", e => errors.push(e.message));
  if (kept) await page.addInitScript(v => localStorage.setItem("magpie.lastView", v), kept);
  const prefs = { lang, theme: "light", web: true, gateway, pluginConfig: { library: { disabled } } };
  const state = { ...answers["/api/state"], settings: { ...answers["/api/state"].settings, lang } };
  await page.route("**/*", async route => {
    const url = new URL(route.request().url()), name = url.pathname.slice(1);
    if (name.startsWith("plugins/library/") && name.endsWith(".css")) styles.push(name);
    if (/^plugins\/library\/[^/]+\/client\.js$/.test(name)) sections.push(name.split("/")[2]);
    if (/^api\/library(\/|$)/.test(name)) reads.push(name);
    if (name === "boot.js") return route.fulfill({ contentType: "text/javascript", body: "window.bootPrefs = " + JSON.stringify(prefs) + ";" });
    if (name === "api/gateway/trace" && url.searchParams.has("wait")) return new Promise(() => {});
    if (name.startsWith("api/")) return route.fulfill({ json: name === "api/state" ? state : answers[url.pathname] || {} });
    if (routing.includes(name) || library.includes(name) || name.startsWith("plugins/library/") && name.endsWith("/client.js")) {
      if (routing.includes(name) || library.includes(name)) asked.push(name);
      if (await before?.(name)) return route.fulfill({ status: 503, body: "" });
    }
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    if (!fs.existsSync(file)) return route.fulfill({ status: 404, body: "" });
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    return route.fulfill({ contentType, body: fs.readFileSync(file) });
  });
  await page.goto("http://magpie.test" + url, { waitUntil: "domcontentloaded" });
  return { page, errors, asked, sections, reads, styles };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": each Library section loads only on its first visit", async t => {
    const { page, errors, sections } = await open(t, engine, { url: "/?view=library", disabled: "skills" });
    await ready(page, "library");
    assert.deepEqual(sections, ["instructions"]);
    for (const [section, name] of [["mcp", "MCP servers"], ["plugins", "Claude plugins"], ["instructions", "Instructions"]]) {
      await page.locator('#nav .nav-sub[data-view="library"]').getByRole("tab", { name }).click();
      await page.waitForFunction(id => document.querySelector("#view-library .lib-tabs .opt.on")?.dataset.seg === id &&
        document.querySelector("#view-library .lib-body")?.innerText.trim(), section);
    }
    assert.deepEqual(sections, ["instructions", "mcp", "plugins"]);
    assert.deepEqual(errors, []);
  });

  test(engine + ": Library with every section off loads no page code or data", async t => {
    const { page, errors, asked, sections, reads, styles } = await open(t, engine, {
      url: "/?view=library", disabled: "instructions,mcp,skills,plugins",
    });
    await page.locator("#view-library .pm-empty").waitFor();
    assert.deepEqual({ asked, sections, reads, errors, styles }, { asked: [], sections: [], reads: [], errors: [], styles: [] });
  });

  test(engine + ": Library needs a single read without Skills", async t => {
    const { page, errors, reads } = await open(t, engine, {
      url: "/?view=library", disabled: "mcp,skills,plugins",
    });
    await ready(page, "library");
    assert.equal(reads.filter(name => name === "api/library").length, 1);
    assert.ok(!reads.includes("api/library/native"));
    assert.deepEqual(errors, []);
  });

  test(engine + ": Library reports a failed first read and waits for the user to retry", async t => {
    const { page, errors } = await open(t, engine, {});
    const reads = [];
    await page.route("**/api/library*", async route => {
      const path = new URL(route.request().url());
      reads.push(path.search);
      if (reads.length === 1) return route.fulfill({ status: 500, contentType: "text/plain", body: "Cannot read test library" });
      return route.fallback();
    });
    await nav(page, "library").click();
    const panel = page.locator("#view-library");
    await panel.locator(".slot-again").waitFor();
    assert.match(await panel.innerText(), /Cannot read test library/);
    assert.deepEqual(reads, ["?glance=1"]);
    await panel.locator(".slot-again").click();
    await ready(page, "library");
    assert.deepEqual(errors, []);
  });

  test(engine + ": disabling Library sections during the first read stops the full scan", async t => {
    const { page, errors, sections } = await open(t, engine);
    await pageUp(page, "usage");
    let release;
    const held = new Promise(resolve => { release = resolve; });
    const reads = [];
    await page.route("**/api/library*", async route => {
      const query = new URL(route.request().url()).search;
      reads.push(query);
      if (query) await held;
      await route.fulfill({ json: answers["/api/library"] });
    });
    const requested = page.waitForRequest("**/api/library?glance=1");
    await nav(page, "library").click();
    const first = await requested;
    await page.evaluate(() => magpie.configure("library", { disabled: "instructions,mcp,skills,plugins" }));
    await page.locator("#view-library .pm-empty").waitFor();
    release();
    await (await first.response())?.finished();
    await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
    assert.deepEqual(reads, ["?glance=1"]);
    assert.deepEqual(sections, []);
    assert.deepEqual(errors, []);
  });

  test(engine + ": Library replaces the active panel when its switch changes", async t => {
    const { page, errors, sections } = await open(t, engine, { url: "/?view=library" });
    await ready(page, "library");
    const set = disabled => page.evaluate(disabled => magpie.configure("library", { disabled }), disabled);
    await set("instructions,skills,plugins");
    await page.locator('#view-library .lib-tabs .opt.on[data-seg="mcp"]').waitFor({ state: "attached" });
    await page.locator("#view-library .lib-body:not(.lib-skel)").waitFor();
    await set("instructions,mcp,skills,plugins");
    await page.locator("#view-library .pm-empty").waitFor();
    assert.equal(await page.locator("#view-library .lib-body").count(), 0);
    await set("mcp,skills,plugins");
    await ready(page, "library");
    assert.deepEqual(sections, ["instructions", "mcp"]);
    assert.deepEqual(errors, []);
  });

  test(engine + ": Library opening from an empty selection starts the newly enabled section", async t => {
    const { page, errors, sections } = await open(t, engine, {
      url: "/?view=library", disabled: "instructions,mcp,skills,plugins",
    });
    await page.locator("#view-library .pm-empty").waitFor();
    await page.evaluate(() => magpie.configure("library", { disabled: "mcp,skills,plugins" }));
    await ready(page, "library");
    assert.deepEqual(sections, ["instructions"]);
    assert.deepEqual(errors, []);
  });

  test(engine + ": Library ignores a late MCP script after selecting Instructions", async t => {
    let release;
    const held = new Promise(resolve => release = resolve);
    t.after(() => release(false));
    const { page, errors, sections } = await open(t, engine, {
      url: "/?view=library",
      before: name => name.endsWith("/mcp/client.js") && held,
    });
    await ready(page, "library");
    const tab = name => page.locator('#nav .nav-sub[data-view="library"]').getByRole("tab", { name }).click();
    const mcp = page.waitForRequest(r => r.url().endsWith("/mcp/client.js"));
    await tab("MCP servers");
    await mcp;
    await tab("Instructions");
    await ready(page, "library");
    release(false);
    await page.waitForFunction(() => typeof libraryMCP === "function");
    assert.equal(await page.locator("#view-library .lib-tabs .opt.on").getAttribute("data-seg"), "instructions");
    await tab("MCP servers");
    await page.locator('#view-library .lib-tabs .opt.on[data-seg="mcp"]').waitFor({ state: "attached" });
    assert.deepEqual(sections, ["instructions", "mcp"]);
    assert.deepEqual(errors, []);
  });

  test(engine + ": More opens only the requested Library section", async t => {
    const { page, errors, sections } = await open(t, engine);
    await pageUp(page, "usage");
    await page.setViewportSize({ width: 560, height: 700 });
    await page.locator("#nav .nav-more").click();
    await page.locator('.nav-more-menu .nm-sub[data-v="library:mcp"]').click();
    await page.locator("#view-library .lib-mcpparts").waitFor();
    assert.deepEqual(sections, ["mcp"]);
    assert.deepEqual(errors, []);
  });

  test(engine + ": a late Plugins response leaves the Skills catalog search in place", async t => {
    const { page, errors } = await open(t, engine);
    await pageUp(page, "usage");
    let release;
    const held = new Promise(resolve => { release = resolve; });
    await page.route("**/api/plugins", async route => {
      await held;
      await route.fulfill({ json: { plugins: [] } });
    });
    const requested = page.waitForRequest("**/api/plugins");
    await nav(page, "discover").click();
    await requested;
    await page.locator('#nav .nav-sub[data-view="discover"]').getByRole("tab", { name: "Skills" }).click();
    const search = page.locator('#view-discover .mk[data-market="skills"] .mk-find input[type="search"]');
    await search.focus();
    const input = await search.elementHandle();
    const response = page.waitForResponse("**/api/plugins");
    release();
    await (await response).finished();
    await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
    assert.ok(await input.evaluate(el => el === document.activeElement), "the original search still has focus");
    assert.deepEqual(errors, []);
  });

  test(engine + ": Discover loads just the catalog's section", async t => {
    const { page, errors, sections, reads } = await open(t, engine, { disabled: "mcp" });
    await pageUp(page, "usage");
    assert.equal(await page.evaluate(() => window.openDiscover("mcp")), false);
    await page.evaluate(() => window.openDiscover("skills"));
    await page.locator('#view-discover .mk[data-market="skills"]').waitFor();
    assert.deepEqual(sections, ["skills"]);
    assert.ok(!reads.includes("api/library/native"));
    assert.deepEqual(errors, []);
  });

  test(engine + ": opening Usage leaves Routing and Library unread until first use", async t => {
    const { page, errors, asked } = await open(t, engine, { lang: "zh", disabled: "skills" });
    await pageUp(page, "usage");
    await page.locator("#subscriptionUsage").getByText("Claude Code").first().waitFor();
    assert.deepEqual(asked, []);
    await nav(page, "groups").click();
    await ready(page, "groups");
    await nav(page, "routing").click();
    await ready(page, "routing");
    assert.equal(await page.locator("#rtFold .rt-live").textContent(), "实时 · 网关正在做的决定");
    assert.deepEqual(asked.slice().sort(), routing);
    await nav(page, "groups").click();
    await ready(page, "groups");
    await nav(page, "library").click();
    await ready(page, "library");
    await page.locator("#toDiscover").waitFor();
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    const folder = await page.locator("#view-library .lib-headacts button").boundingBox();
    const discover = await page.locator("#toDiscover").boundingBox();
    assert.ok(folder.x + folder.width <= discover.x, "the Library folder button stays clear of Discover");
    assert.equal(await page.locator('#view-library .lib-tabs [data-seg="instructions"]').textContent(), "指令");
    assert.equal(await page.locator('#view-library .lib-tabs [data-seg="skills"]').count(), 0);
    await nav(page, "groups").click();
    await ready(page, "groups");
    await nav(page, "library").click();
    await ready(page, "library");
    assert.deepEqual(asked.slice().sort(), [...library, ...routing]);
    assert.deepEqual(errors, []);
  });

  test(engine + ": direct and remembered pages load just their own code", async t => {
    for (const [v, opts, names] of [["routing", { url: "/?view=routing" }, routing], ["library", { url: "/", kept: "library" }, library]]) {
      const { page, asked, errors } = await open(t, engine, opts);
      await ready(page, v);
      assert.deepEqual(asked.slice().sort(), names);
      assert.deepEqual(errors, []);
    }
  });

  test(engine + ": a direct Routing link on a gateway opens without showing Agents", async t => {
    let release;
    const held = new Promise(r => release = r);
    const { page, asked, errors } = await open(t, engine, {
      gateway: true, url: "/?view=routing",
      before: async name => { if (name === routing[0]) await held; },
    });
    const agentsVisible = await page.locator("#view-agents").isVisible();
    release();
    await ready(page, "routing");
    assert.equal(agentsVisible, false);
    assert.deepEqual(asked.slice().sort(), routing);
    assert.deepEqual(errors, []);
  });

  test(engine + ": a new group from the tray opens with its chosen model", async t => {
    const { page, asked, errors } = await open(t, engine, { url: "/?view=groups&newgroup=relay%2Fgpt-6-sol" });
    await page.locator("#view-groups .rt-gedit").getByText("gpt-6-sol", { exact: false }).first().waitFor();
    assert.deepEqual(asked.slice().sort(), routing);
    assert.deepEqual(errors, []);
  });

  test(engine + ": a slow page cannot take over after a second choice", async t => {
    let release;
    const held = new Promise(r => release = r);
    const { page, asked, errors } = await open(t, engine, { before: async name => { if (name === routing[0]) await held; } });
    await pageUp(page, "usage");
    assert.deepEqual(asked, []);
    const read = page.waitForRequest(req => new URL(req.url()).pathname === "/routing/client.js");
    await nav(page, "groups").click();
    await read;
    await nav(page, "routing").click();
    await pageUp(page, "usage");
    await nav(page, "providers").click();
    await pageUp(page, "providers");
    const done = page.waitForResponse(r => new URL(r.url()).pathname === "/routing/client.js");
    release();
    await (await done).finished();
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    await pageUp(page, "providers");
    await nav(page, "routing").click();
    await ready(page, "routing");
    assert.deepEqual(asked.slice().sort(), routing);
    assert.deepEqual(errors, []);
  });

  test(engine + ": a failed page load is visible and the next click can open it", async t => {
    let offline = true;
    const { page, asked, errors } = await open(t, engine, { before: name => offline && name === library[0] });
    await pageUp(page, "usage");
    assert.deepEqual(asked, []);
    await nav(page, "library").click();
    await page.locator("#status").getByText("This page stopped working", { exact: false }).waitFor();
    await pageUp(page, "usage");
    offline = false;
    await nav(page, "library").click();
    await ready(page, "library");
    assert.deepEqual(asked.slice().sort(), [library[0], ...library]);
    assert.deepEqual(errors, []);
  });

  test(engine + ": a failed direct link keeps the gateway usable and lets the reader try again", async t => {
    let offline = true;
    const { page, asked, errors } = await open(t, engine, {
      gateway: true, url: "/?view=routing", before: name => offline && name === routing[1],
    });
    await page.locator("#status").getByText("This page stopped working", { exact: false }).waitFor();
    await pageUp(page, "providers");
    assert.equal(await page.locator("#view-agents").isVisible(), false);
    offline = false;
    await nav(page, "routing").click();
    await ready(page, "routing");
    assert.deepEqual(asked.slice().sort(), [...routing, routing[1]]);
    assert.deepEqual(errors, []);
  });

  test(engine + ": settings search finds groups without visiting Routing", async t => {
    const { page, asked, errors } = await open(t, engine, { url: "/?view=settings" });
    await pageUp(page, "settings");
    assert.deepEqual(asked, []);
    await page.locator("#setQ").fill("Team");
    await page.locator('#setElse .find-page[data-page="groups"]').getByText("Team").first().waitFor();
    assert.deepEqual(asked.slice().sort(), routing);
    assert.deepEqual(errors, []);
  });
}
