// Run with Node's test runner and Playwright on the module path; see README.md.
// #1348: even with a long Library list, Discover opens at its search box.
// Use the title button, or the matching entry in More on a phone.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { openLibTab, openPage, scrollStill } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const HOME = "/Users/tester";
const agent = (id, name, icon) => ({ id, name, icon, skills: `${HOME}/.${id}/skills`, mcp: `${HOME}/.${id}/mcp.json` });
const skills = Array.from({ length: 60 }, (_, i) => ({ name: `skill-${String(i).padStart(2, "0")}`, kind: "folder", description: `Skill number ${i}`, agents: ["claude"], source: `${HOME}/skills/skill-${i}` }));
const servers = Array.from({ length: 40 }, (_, i) => ({ name: `server-${String(i).padStart(2, "0")}`, transport: "stdio", command: "npx", args: ["-y", `server-${i}`], agents: ["claude"] }));

function serve(lang, web) {
  const view = {
    dir: `${HOME}/.magpie/library`, backups: `${HOME}/.magpie/backups`, home: HOME,
    agents: [agent("claude", "Claude Code", "claudecode-color")],
    instructions: { agents: [], sets: [] }, servers, foundServers: [], projects: [], foundSkills: [], skills, plugins: [], problems: [],
  };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:${web}};` });
    if (url.pathname === "/api/state") return json({ agents: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/library") return json(view);
    if (url.pathname === "/api/library/share/list") return json({ items: [], more: false });
    if (url.pathname === "/api/library/market/servers") return json({ items: [{ id: "fetch", name: "fetch", title: "Fetch", description: "Read the web.", transport: "stdio", runs: "uvx", featured: true }] });
    if (url.pathname === "/api/library/market/skills") return json({ items: [{ id: "acme/skills/pdf", name: "pdf", source: "acme/skills", skillId: "pdf", installs: 1200, description: "PDFs" }] });
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], gateway: { running: true } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    const body = await fs.readFile(file).catch(() => null);
    await (body ? route.fulfill({ body, contentType }) : route.fulfill({ status: 404, body: "" }));
  };
}

const words = { en: { discover: "Discover", tabs: ["Instructions", "MCP servers", "Skills"] }, zh: { discover: "发现", tabs: ["指令", "MCP 服务器", "技能"] } };

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    for (const [web, width] of [[true, 1000], [true, 560], [false, 1000], [false, 560]]) {
      test(`${engine} ${lang} ${web ? "browser" : "window"} ${width}px: Discover from a long Library list`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        const context = await browser.newContext({ viewport: { width, height: 700 }, reducedMotion: "reduce" });
        const page = await context.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        page.on("console", (m) => { if (/scroll not asked for/.test(m.text())) errors.push(m.text()); });
        await page.route("**/*", serve(lang, web));
        t.after(() => browser.close());
        await page.goto("http://magpie.test/?view=library");
        const view = page.locator("#view-library");
        const discover = page.locator("#view-discover");
        const phone = web && width === 560;
        const pluginListings = [];
        page.on("request", req => {
          if (new URL(req.url()).pathname === "/api/plugins/listings") pluginListings.push(req.url());
        });
        const { tabs } = words[lang];

        for (const [kind, title, list] of [
          ["skills", tabs[2], ".lib-skillshead"],
          ["mcp", tabs[1], ".lib-serverhead"],
          ["instructions", tabs[0], ".lib-body"],
        ]) {
          await t.test(`${title} opens its own catalog`, async () => {
            await openLibTab(page, title);
            if (kind === "skills") await view.locator('.lib-skillparts [data-seg="library"]').click();
            if (kind === "mcp") await view.locator('.lib-mcpparts [data-seg="servers"]').click();
            await view.locator(list).first().waitFor();
            await scrollStill(view);
            const size = await view.evaluate((v) => ({ long: v.scrollHeight - v.clientHeight, side: v.scrollWidth - v.clientWidth }));
            if (kind !== "instructions") {
              assert(size.long > 700, `only ${size.long}px to scroll`);
              const b = await view.boundingBox();
              await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
              await page.mouse.wheel(0, 760);
              await page.waitForFunction(() => document.querySelector("#view-library").scrollTop > 300);
              await scrollStill(view);
            }
            assert.equal(size.side, 0, "the list fits the window");
            assert.equal(await view.locator(".mk, .lib-discover").count(), 0, "no second market under the list or in its header");

            const button = page.locator("#toDiscover");
            if (phone) {
              assert.equal(await button.isVisible(), false);
              await page.locator("#nav .nav-more").click();
              const item = page.locator(`.nav-more-menu .nm-sub[data-v="discover:${kind}"]`);
              assert.equal((await item.textContent()).trim(), title);
              await item.click();
            } else {
              await button.waitFor();
              assert.equal((await button.evaluate((e) => e.getAttribute("aria-label") || e.textContent)).trim(), words[lang].discover);
              const fits = await button.evaluate((e) => {
                const b = e.getBoundingClientRect();
                return b.left >= 0 && b.right <= innerWidth && b.top >= 0 && b.bottom <= document.querySelector("#view-library").getBoundingClientRect().top + 1
                  && e.scrollWidth <= e.clientWidth + 1 && e.contains(document.elementFromPoint(b.x + b.width / 2, b.y + b.height / 2));
              });
              assert(fits, "Discover is in sight above the list and clickable");
              await button.click();
            }

            await discover.locator(`.lib-tabs .on[data-seg="${kind}"]`).waitFor({ state: "attached" });
            const market = discover.locator(kind === "instructions" ? '.lib-mkt[data-libmkt="instructions"]' : `.mk[data-market="${kind}"]`);
            if (kind !== "instructions") await market.locator(".mk-card").first().waitFor();
            const search = market.locator('.mk-find input[type="search"]');
            await search.waitFor();
            assert.deepEqual(pluginListings, [], "opening a Library catalog skips the Plugins listing");
            assert.equal(await view.isVisible(), false, "the Library list is out of sight");
            assert.equal(await discover.locator(".mk:visible").count(), 1);
            const inSight = () => search.evaluate((e) => {
              const r = e.getBoundingClientRect(), v = e.closest(".view").getBoundingClientRect();
              return r.top >= v.top && r.bottom <= v.bottom && r.left >= v.left && r.right <= v.right
                && document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2) === e;
            });
            assert(await inSight(), "the search box is in sight");
            await scrollStill(discover);
            assert(await inSight(), "the search box stayed in sight");
            assert.equal(await discover.evaluate((v) => v.scrollWidth - v.clientWidth), 0, "Discover fits the window");
            await openPage(page, "library");
            await view.locator(list).first().waitFor();
          });
        }
        assert.deepEqual(errors, []);
      });
    }
  }
}
