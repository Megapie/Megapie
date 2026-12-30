// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { reach, openPart } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

function serve(lang, imported) {
  const settings = {
    theme: "light", lang, tray: "panel", version: "test", dir: "/tmp/magpie",
    gateway: "http://127.0.0.1:3425", visionModels: [], imageGenModels: [],
    fx: { rate: 7.2, stale: false },
  };
  return async (route) => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    const json = (data) => route.fulfill({ json: data });
    if (pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (pathname === "/api/settings") return json(settings);
    if (pathname === "/api/usage/quotas") return json([]);
    if (pathname === "/api/groups") return json({ groups: [], models: [] });
    if (pathname === "/api/plugins") return json({ plugins: [] });
    if (pathname === "/api/backup/import") return json(imported);
    if (pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, pathname === "/" ? "index.html" : pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    return route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const words = {
  en: { backup: "This backup's settings use Claude, Cursor, which isn't signed in on this computer. A backup carries settings, not sign-ins", added: "Plugins added: ", failed: "Couldn't add the plugin github:x/y: " },
  zh: { backup: "这份备份的设置用到了 Claude, Cursor，但本机尚未登录。备份只带设置", added: "已添加插件：", failed: "无法添加插件 github:x/y：" },
};

const imported = { Added: 3, Replaced: 0, Profiles: 0, Agents: 0, NeedKey: ["Acme"], SignIn: ["claude", "cursor"], Plugins: ["@magpie-community/opencode-cursor-auth"], PluginErrors: { "github:x/y": "no such repository" } };

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(words)) {
    for (const width of [1100, 900, 440, 420]) {
      const w = words[lang];
      test(`${engine} ${lang} ${width}px: the subscriptions to sign in to here are named`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" })).newPage();
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang, imported));
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        await page.goto("http://magpie.test/");
        await page.locator("#prefs").click();
        await openPart(page, "sync");
        const open = page.locator("#syncList .row.pref:not(.auto-backup)").last().locator("button");
        await reach(page, open);
        await open.click();
        const form = page.locator("#syncList .sync-form");
        await form.locator("input[type=file]").setInputFiles({ name: "magpie.magpie-backup", mimeType: "application/octet-stream", buffer: Buffer.from("sealed") });
        await form.locator("input[type=password]").fill("correct horse");
        const go = form.locator("button.primary");
        await reach(page, go);
        await go.click();
        const done = form.locator(".done");
        await done.first().waitFor({ state: "visible" });
        const lines = await done.allTextContents();
        assert.ok(lines.some((l) => l.startsWith(w.backup)), `import names what to sign in to: ${lines.join(" | ")}`);
        assert.ok(lines.includes(w.added + "@magpie-community/opencode-cursor-auth"), lines.join(" | "));
        assert.ok(lines.includes(w.failed + "no such repository"), lines.join(" | "));
        assert.ok(!lines.some((l) => /: ,|：,|:\s*$/.test(l)), `no empty name: ${lines.join(" | ")}`);
        const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
        assert.ok(over <= 0, `no sideways scroll: ${over}`);
        if (process.env.ARTIFACT_DIR) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await page.locator("#syncList").screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-sync-sign-in.png`) });
        }
        assert.deepEqual(errors, []);
        await page.close();
      });
    }
  }
}
