// Run with Node's test runner and Playwright on the module path; see README.md.
// - Export: the tick, off; ticked, Export posts agentFiles true.
// - Import: the tick, on; the result names each agent whose file changed
//   and where the files were copied first, and one that couldn't be put in.
// In both languages, at 1100 and 420px, Chromium and WebKit, nothing wider
// than the window. The API is faked; nothing is synced or written.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { reach, openPart } = require("./reader.cjs");
const { strings } = require("./strings.cjs");

const assets = path.resolve(__dirname, "../assets");
const { I18N } = strings();
const tr = (lang, k, vars = {}) => {
  const s = lang === "en" ? k : I18N[lang][k];
  assert.equal(typeof s, "string", `${lang} has ${JSON.stringify(k)}`);
  return s.replace(/\{(\w+)\}/g, (_, v) => vars[v]);
};

const backupDir = "/home/me/.config/magpie/backups/20261129-101500";
const agentFilesResult = { written: ["claude", "codex"], backup: backupDir, problems: [{ agent: "pi", what: "settings", error: "settings.json: unexpected end of JSON input" }] };

function serve(lang, posts) {
  const settings = {
    theme: "light", lang, tray: "panel", version: "test", dir: "/tmp/magpie",
    gateway: "http://127.0.0.1:3425", visionModels: [], imageGenModels: [],
    fx: { rate: 7.2, stale: false },
  };
  return async (route) => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    const json = (data) => route.fulfill({ json: data });
    const post = () => { const body = request.postDataJSON(); posts.push({ path: pathname, body }); return body; };
    if (pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (pathname === "/api/settings") return json(settings);
    if (pathname === "/api/usage/quotas") return json([]);
    if (pathname === "/api/groups") return json({ groups: [], models: [] });
    if (pathname === "/api/plugins") return json({ plugins: [] });
    if (pathname === "/api/backup/export") { post(); return json({ path: "/home/me/magpie.magpie-backup" }); }
    if (pathname === "/api/backup/import") { post(); return json({ Added: 1, Replaced: 0, Profiles: 0, Agents: 0, AgentFiles: agentFilesResult }); }
    if (pathname === "/api/autobackup") return json({ on: false, hours: 24, keep: 7, dir: "/home/me/auto-backups", custom: false, backups: [] });
    if (pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, pathname === "/" ? "index.html" : pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    return route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

async function noneWider(page) {
  const wide = await page.evaluate(() => {
    const out = [];
    if (document.scrollingElement.scrollWidth > innerWidth) out.push("page " + document.scrollingElement.scrollWidth);
    for (const r of document.querySelectorAll("#syncList .row.pref, #syncList .sync-form, #syncList .sync-form .tick, #syncList .sync-form .hint")) {
      const b = r.getBoundingClientRect();
      if (b.right > innerWidth + 0.5) out.push((r.querySelector(".name")?.textContent || r.textContent.slice(0, 40)) + " " + b.right);
    }
    return out;
  });
  assert.deepEqual(wide, [], "wider than the window");
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const width of [1100, 420]) {
    for (const lang of ["en", "zh"]) {
      const w = (k, vars) => tr(lang, k, vars);
      test(`${engine} ${width}px ${lang}: the agents' own settings go only when picked, and an import says what it did`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        const page = await (await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" })).newPage();
        const errors = [], posts = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang, posts));
        t.after(async () => {
          if (process.env.ARTIFACT_DIR) {
            await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
            await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${width}-${lang}-sync-agentfiles.png`), fullPage: true });
          }
          await browser.close();
        });
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const posted = (p) => posts.filter((x) => x.path === p).at(-1)?.body;
        const waitPost = async (p) => {
          for (let i = 0; i < 250 && !posted(p); i++) await page.waitForTimeout(20);
          return posted(p);
        };
        const click = async (loc) => { await reach(page, loc); await loc.click(); };

        await page.goto("http://magpie.test/");
        await page.locator("#prefs").click();
        await openPart(page, "sync");
        const list = page.locator("#syncList");
        const exact = (s) => new RegExp("^" + s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "$");
        const rowNamed = (name) => list.locator(".row.pref").filter({ has: page.locator(".name", { hasText: exact(name) }) });
        const first = list.locator(".row.pref").first();
        await first.waitFor({ state: "visible" });

        // Export: off until ticked
        const exportRow = rowNamed(w("Export"));
        await click(exportRow.locator("button"));
        let form = list.locator(".sync-form");
        const exTick = form.locator("label.tick", { hasText: w("With the agents' own settings: Claude Code, Codex, Pi and omp") }).locator("input");
        assert.equal(await exTick.isChecked(), false, "export's agents' settings on before picked");
        await click(exTick);
        await form.locator("input[type=password]").nth(0).fill("correct horse");
        await form.locator("input[type=password]").nth(1).fill("correct horse");
        await noneWider(page);
        await click(form.locator("button.primary"));
        const exported = await waitPost("/api/backup/export");
        assert.equal(exported?.agentFiles, true);
        assert.equal(exported?.signIns, false);
        await form.locator(".done").waitFor();
        await click(exportRow.locator("button"));

        // Import: on, and the result says what changed and where the old files are
        await click(rowNamed(w("Import")).locator("button"));
        form = list.locator(".sync-form");
        const imTick = form.locator("label.tick", { hasText: w("Bring in the agents' own settings too, when the file has them") }).locator("input");
        assert.equal(await imTick.isChecked(), true);
        await form.locator("input[type=file]").setInputFiles({ name: "magpie.magpie-backup", mimeType: "application/octet-stream", buffer: Buffer.from("sealed") });
        await form.locator(".fname", { hasText: "magpie.magpie-backup" }).waitFor();
        await form.locator("input[type=password]").fill("correct horse");
        await click(form.locator("button.primary"));
        assert.equal((await waitPost("/api/backup/import"))?.agentFiles, true);
        const done = form.locator(".done");
        await done.first().waitFor();
        const lines = await done.allTextContents();
        for (const l of [w("Agents' settings put in: {names}. The files as they were are in {path}", { names: ["Claude Code", "Codex"].join(w(", ")), path: backupDir }),
          w("{agent}'s settings couldn't be put in: {error}", { agent: "Pi", error: "settings.json: unexpected end of JSON input" })]) assert.ok(lines.includes(l), `${l} in ${lines.join(" | ")}`);
        await noneWider(page);
        assert.deepEqual(errors, []);
      });
    }
  }
}
