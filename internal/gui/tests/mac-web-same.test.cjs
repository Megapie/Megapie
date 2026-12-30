// Run with Node's test runner and Playwright on the module path; see README.md.
// The Mac tray's browser tab, a browser on magpie web and gateway mode (a server whose
// page this is) are one set of pages, and each leaves out or adds only what
// is written down here (the owner, 12-28: webui 界面和 mac 不一样少一些东西,
// 看看能不能定下来统一或者加上防偏移). The same data is drawn as each of the
// three; every page and tab is read as it is seen, and what one says that
// the one before it doesn't has to be this list, neither more nor less: a
// row added for one alone, or lost in one, is red until its reason is here.
// Every page's order in the sidebar is the same in all three. English, as
// only what differs is kept. `MAGPIE_ASSETS` selects other assets.
const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { server } = require("./app-pages.cjs");

const FORMS = {
  mac: { web: true, desktop: true, desktopOS: "darwin" },
  browser: { web: true },
  gateway: { web: true, gateway: true, gatewayWhy: "container" },
};
// by page and tab: [what is gone, what is there instead]
const BROWSER = {
  // no tray, Dock, login item or window of its own to set
  "settings/general": [
    ["Click the tray icon to", "Open the quick panel", "Open in browser", "Tray icon shows requests in progress", "Open at login", "Ask before quitting", "Open browser on startup"],
    ["Gateway mode", "Automatic"]],
  "settings/usage": [["Menu bar", "Display content", "Show cost"], []],
  // the tray can manage shared links, shared sessions can set up passkeys
  "settings/network": [["Share this page", "This computer", "Local network"], ["Passkeys"]],
  // uninstalled where it is installed
  "settings/about": [["Uninstall MegaPie", "Uninstall…"], []],
};
const GATEWAY = {
  // this computer's agents: their page, Claude Code's plugins, and what is
  // written into the agents' own files and folders
  "agents/here": "no such page",
  "agents/others": "no such page",
  "library/plugins": "no such page",
  "discover/claude": "no such page",
  "plugins/builtin": [["Claude plugins", "[Claude plugins]"], []],
  "library/instructions": [["Agents", "None of your agents reads a user-wide instructions file MegaPie knows.", "Project instructions", "Add a project"], []],
  "library/mcp": [["In your agents · 1"], []],
  "library/skills": [["In your agents · 1", "Give skills as", "Links", "Copies", "By agent", "Put skills in", "Each agent's own folder", "~/.agents/skills", "When an agent has its own by the same name", "Ask each time", "Look for skills in", "All agents"], []],
  // requests that don't come through the gateway are this computer's
  "settings/privacy": [["Analyze direct requests on this computer", "[Analyze direct requests on this computer]"], []],
  // with no Agents page, what it holds for other computers' agents too is
  // in Settings, and those computers are on the Gateway page
  "settings/general": [["Model name format", "Name with provider"], ["Long conversations", "Compact at 272K", "Default window", "Full window", "[Compact at]"]],
  gateway: [[], ["Other computers", "192.168.1.11", "python-httpx", "studio", "Claude Code"]],
};

const settings = {
  theme: "light", lang: "en", tray: "panel", currency: "usd", textSize: 100, proxy: "", proxyNow: "none", proxySource: "none", login: false,
  trayUsage: "", trayUsageEvery: 3, version: "0.1.400", dir: "/u/.config/magpie", gateway: "http://127.0.0.1:3425", visionModels: [], lanURLs: [], builtins: [],
};
const as = (form) => {
  const base = server("en"), m = FORMS[form];
  return async (route) => {
    const at = new URL(route.request().url()).pathname, json = (data) => route.fulfill({ json: data });
    const own = { ...settings, web: m.web, gatewayOn: !!m.gateway, gatewayWhy: m.gatewayWhy || "" };
    if (at === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify({ lang: "en", theme: "light", version: settings.version, ...m })};` });
    if (at === "/api/settings") return json(own);
    if (at === "/api/plugins/builtin") return json(["library", "groups", "gateway", "usage"].map((id) => ({ id, name: id, sub: "", on: true, chosen: true })));
    if (["/api/plugin-pages", "/api/plugin-panels"].includes(at)) return json([]);
    if (at === "/api/gateway/trace") return setTimeout(() => json({ mine: true, routes: [], seq: 0, now: new Date().toISOString() }), new URL(route.request().url()).searchParams.has("wait") ? 3000 : 0);
    if (at === "/api/state") return json({ agents: [{ id: "claude", name: "Claude Code", icon: "claudecode-color", fields: [] }], profiles: [], settings: own, ...(m.web ? { gatewayMode: !!m.gateway, gatewayWhy: m.gatewayWhy } : {}) });
    return base(route);
  };
};

// what the page open offers: its names, buttons and choices, a control with
// no words by its name. What explains them (a row's sub, a note), a switch's
// On and Off and how long ago something was aren't kept
const read = (page) => page.evaluate(() => {
  const seen = (e) => e.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true }) && e.getBoundingClientRect().height > 0;
  const out = [];
  for (const root of [document.querySelector(".top"), [...document.querySelectorAll(".view")].find(seen)]) for (const e of root?.querySelectorAll("*") || []) {
    if (e.closest("#nav, svg, .sub, .note, p") || !seen(e)) continue;
    const own = [...e.childNodes].filter((n) => n.nodeType === 3).map((n) => n.data.trim()).filter(Boolean).join(" ");
    const bare = !e.textContent.trim() && e.matches("button, input, select, a, [role=switch]") && `[${e.getAttribute("aria-label") || e.title || e.placeholder || e.id}]`;
    if ((own || bare) && !/^(On|Off|.* ago)$/.test(own)) out.push((own || bare).replace(/\s+/g, " "));
  }
  return out;
});
// once it says the same twice
const settled = async (page) => {
  for (let was = "", n = 0; n < 60; n++) {
    const now = await read(page), s = JSON.stringify(now);
    if (now.length && s === was) return now;
    was = s;
    await page.waitForTimeout(80);
  }
  throw new Error("the page never came to rest");
};
const minus = (a, b) => { const left = [...b]; return a.filter((x) => { const i = left.indexOf(x); if (i >= 0) left.splice(i, 1); return i < 0; }); };

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: the Mac tray tab, a shared tab and gateway mode differ only as written here`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const walk = async (form) => {
      const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, reducedMotion: "reduce" });
      const page = await context.newPage();
      page.setDefaultTimeout(8000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", as(form));
      await page.goto("http://magpie.test/");
      await page.locator("#nav button.on").waitFor();
      const pages = await page.$$eval("#nav > button[data-view]", (bs) => bs.filter((b) => b.checkVisibility()).map((b) => b.dataset.view)), said = {};
      for (const v of [...pages, "settings"]) {
        await page.locator(v === "settings" ? "#prefs" : `#nav button[data-view="${v}"]`).click();
        await page.waitForFunction((v) => !document.getElementById("view-" + v).hidden, v);
        await settled(page);
        const tabs = await page.evaluate((v) => navSubItems(v).map((b) => b.dataset.seg || b.dataset.set || b.id), v);
        if (!tabs.length) { said[v] = await settled(page); continue; }
        for (let i = 0; i < tabs.length; i++) {
          await page.evaluate(([v, i]) => navSubItems(v)[i].click(), [v, i]);
          said[`${v}/${tabs[i]}`] = await settled(page);
        }
      }
      assert.deepEqual(errors, [], form);
      await context.close();
      return { pages, said };
    };
    const got = {};
    for (const form of Object.keys(FORMS)) got[form] = await walk(form);

    const compare = (a, b) => Object.fromEntries([...new Set([...Object.keys(a.said), ...Object.keys(b.said)])]
      .map((k) => [k, !b.said[k] ? "no such page" : !a.said[k] ? "only here" : [minus(a.said[k], b.said[k]), minus(b.said[k], a.said[k])]])
      .filter(([, d]) => typeof d === "string" || d[0].length || d[1].length));
    await t.test("a browser has the Mac's pages, but what is the desktop's", () => {
      assert.deepEqual(got.browser.pages, got.mac.pages);
      assert.deepEqual(compare(got.mac, got.browser), BROWSER);
    });
    await t.test("gateway mode leaves out this computer's agents", () => {
      assert.deepEqual(got.gateway.pages, got.mac.pages.filter((v) => v !== "agents"));
      assert.deepEqual(compare(got.browser, got.gateway), GATEWAY);
    });
  });
}
