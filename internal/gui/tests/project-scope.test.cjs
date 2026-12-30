// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const HOME = "/Users/emo";
const DIR = HOME + "/code/design";
const agent = (id, name, more = {}) => ({ id, name, icon: "", skills: `${HOME}/.${id}/skills`, mcp: `${HOME}/.${id}/mcp.json`, ...more });
const sv = (name, agents) => ({ name, transport: "stdio", command: name, url: "", agents });
const sk = (name, agents, more = {}) => ({ name, description: name + " things", agents, ...more });

function server(lang, posts) {
  const st = { skillsOff: {}, skills: { pdf: ["codex"] } };
  const erp = sv("erp", []);
  const novel = sk("novel", ["claude"], { router: "direct" });
  const lib = () => ({
    dir: `${HOME}/.magpie/library`, backups: `${HOME}/.magpie/backups`, home: HOME, skillRouter: true,
    agents: [
      agent("claude", "Claude Code", { projectSkills: ".claude/skills", projectMCP: ".mcp.json", projectSkillOff: true }),
      agent("codex", "Codex", { projectSkills: ".agents/skills", projectMCP: ".codex/config.toml" }),
      agent("gemini", "Gemini CLI", { projectSkills: ".agents/skills", projectMCP: ".gemini/settings.json" }),
    ],
    instructions: { agents: [] }, servers: [sv("search", ["claude", "codex", "gemini"]), erp],
    skills: [novel, sk("pdf", ["claude"])], foundServers: [], foundSkills: [],
    projects: [{ dir: DIR, name: "design", copy: false, problems: st.problems, skills: { ...st.skills }, placed: [], skillsOff: { ...st.skillsOff } }],
  });
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return route.fulfill({ json: { agents: [], profiles: [], settings: { lang, theme: "light" } } });
    if (url.pathname === "/api/library") return route.fulfill({ json: lib() });
    if (url.pathname === "/api/library/skills/agents") {
      const b = req.postDataJSON();
      assert.equal(b.name, "novel");
      novel.agents = b.agents;
      delete st.skillsOff.novel;
      return route.fulfill({ json: { ...lib(), result: { changed: [], problems: [] } } });
    }
    if (url.pathname === "/api/library/projects/skill-off") {
      const b = req.postDataJSON();
      st.problems = b.name && !b.agents.length ? { novel: "project file conflict" } : {};
      posts.push({ path: url.pathname.slice("/api/library/".length), ...b });
      for (const n of b.names || [b.name]) {
        st.skillsOff = { ...st.skillsOff, [n]: b.agents };
        if (!b.agents.length) delete st.skillsOff[n];
      }
      return route.fulfill({ json: { ...lib(), result: { changed: [], problems: [] } } });
    }
    if (url.pathname === "/api/plugins") return route.fulfill({ json: { plugins: [] } });
    if (url.pathname === "/api/usage/quotas") return route.fulfill({ json: [] });
    if (url.pathname === "/api/groups") return route.fulfill({ json: { groups: [] } });
    if (url.pathname === "/api/providers") return route.fulfill({ json: { providers: [], gateway: { running: true } } });
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: {} });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

// a chip: the chips fan out under the pointer first, as a reader's hand
// does, and the chip is pressed where it is then
const chip = async (page, loc) => {
  const a = await loc.boundingBox();
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.waitForTimeout(350);
  const b = await loc.boundingBox();
  await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
};
const lit = (row) => row.locator(".lib-ag.on").evaluateAll((cs) => cs.map((c) => c.dataset.agent));
const said = (page, s) => page.waitForFunction((s) => document.querySelector("#status").textContent.trim() === s, s);

const words = {
  en: { skill: "novel is off in design for Claude Code", back: "novel is back on in design", routed: "skill router", tab: "Skills" },
  zh: { skill: "novel 已在 design 中对 Claude Code 关闭", back: "novel 已在 design 中重新开启", tab: "技能" },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": a project is the global set, some of it turned off there", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    const errors = [];
    t.after(async () => {
      if (errors.length) console.log(errors);
      await browser.close();
    });
    for (const lang of ["en", "zh"]) {
      await t.test(lang, async () => {
        const w = words[lang], posts = [];
        const ctx = await browser.newContext({ viewport: { width: 860, height: 1100 } });
        await ctx.addInitScript(() => { try { localStorage.setItem("magpie.libTab", "mcp"); localStorage.setItem("magpie.mcpPart", "servers"); localStorage.setItem("magpie.skillPart", "library"); } catch {} });
        const page = await ctx.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", server(lang, posts));
        await page.goto("http://magpie.test/");
        await page.locator('button[data-view="library"]').click();
        const card = page.locator("#view-library .lib-project");
        await page.locator('.lib-server[data-server="erp"]').waitFor();
        assert.equal(await card.count(), 0);

        // skills: novel goes direct and can be turned off; pdf goes
        // through the skill router and can't
        posts.length = 0;
        await page.locator(":is(#view-library .lib-tabs .opt, .nav-s):visible", { hasText: w.tab }).click();
        await card.locator(".lib-projhead").click();
        const srow = (name) => card.locator(".lib-projskill").filter({ has: page.locator(".name", { hasText: new RegExp("^" + name) }) }).first();
        await srow("pdf").waitFor();
        const pdf = srow("pdf").locator('.lib-ag[data-agent="claude"]');
        assert.match(await pdf.getAttribute("class"), /\balways\b/);
        if (w.routed) assert.match(await pdf.getAttribute("title"), new RegExp(w.routed));
        // the Skills menu ticks a skill the project has from the Library;
        // unticking it turns it off there
        const menu = page.locator(".proto-menu");
        await card.locator(".lib-projpick").click();
        await menu.waitFor();
        assert.deepEqual(await menu.locator(".pm-item").evaluateAll((bs) => bs.map((b) => [b.textContent.trim(), b.getAttribute("aria-checked")])), [["novel", "true"], ["pdf", "true"]]);
        await menu.locator(".pm-item", { hasText: "novel" }).click();
        await page.keyboard.press("Escape");
        await said(page, w.skill);
        await srow("novel").waitFor();
        assert.deepEqual(await lit(srow("novel")), []);
        const original = await srow("novel").elementHandle();
        await chip(page, srow("novel").locator('.lib-ag[data-agent="claude"]'));
        await said(page, w.back);
        assert.deepEqual(await lit(srow("novel")), ["claude"]);
        assert.equal(await srow("novel").locator(".sub").textContent(), "project file conflict");
        assert(await original.evaluate((r) => r.isConnected), "the project row survives the write");
        assert.deepEqual(posts, [
          { path: "projects/skill-off", dir: DIR, names: ["novel"], agents: ["claude"] },
          { path: "projects/skill-off", dir: DIR, name: "novel", agents: [] },
        ]);
        await chip(page, srow("novel").locator('.lib-ag[data-agent="claude"]'));
        await said(page, w.skill);
        assert.equal(await srow("novel").locator(".sub").textContent(), "novel things");
        await chip(page, srow("novel").locator('.lib-ag[data-agent="claude"]'));
        await said(page, w.back);
        const menuNovel = menu.locator(".pm-item", { hasText: "novel" });
        const toggleNovel = async () => {
          await card.locator(".lib-projpick").click();
          await menuNovel.click();
          await page.keyboard.press("Escape");
        };
        await toggleNovel();
        await said(page, w.skill);
        await toggleNovel();
        await said(page, w.back);
        assert.equal(await srow("novel").count(), 0, "restoring inheritance in the menu removes the exception row");
        await toggleNovel();
        await said(page, w.skill);
        const global = page.locator(".lib-row.lib-skill", { has: page.locator(".name", { hasText: /^novel/ }) });
        await global.locator('.lib-ag[data-agent="claude"]').press("Enter");
        await srow("novel").waitFor({ state: "detached" });
        assert.deepEqual(await lit(srow("pdf")), ["claude", "codex"]);
        await card.locator(".lib-projhead").click();
        await card.locator(".lib-projhead").click();
        await card.locator(".lib-projpick").click();
        assert.equal(await menuNovel.getAttribute("aria-checked"), "false");
        assert.equal(await srow("novel").count(), 0);
        assert.deepEqual(errors, []);
        await ctx.close();
      });
    }
  });
}
