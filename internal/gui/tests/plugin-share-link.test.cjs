// Run with Node's test runner and Playwright on the module path; see README.md.
// A plugin's detail dialog has a Share button that copies a usemagpie.ai/p/…
// link for npm packages and GitHub plugins (normalizing pinned GitHub refs
// and omitting Share for local folder plugins).
// In Chromium and WebKit, in every language, wide and narrow.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));

const ZED = "@magpie-community/opencode-zed-auth";
const GH_TAGGED = "github:miaocell/magpie-doubao-work-auth";
const GH_PINNED = "github:miaocell/magpie-doubao-work-auth#v0.6.0-rc.1";
const LOCAL = "/tmp/my-local-plugin";

const listings = [
  {
    package: ZED,
    name: "Zed",
    icon: "zed",
    providers: ["zed"],
    community: true,
    summary: { en: "Claude, GPT, Gemini and Grok hosted by Zed.", zh: "用 Zed 订阅使用 Zed 托管的模型。" },
    npm: { version: "0.1.9", weekly: 120, license: "MIT", repository: "https://github.com/magpie-community/plugins" },
  },
];
const repos = [
  {
    spec: GH_TAGGED,
    repo: "miaocell/magpie-doubao-work-auth",
    url: "https://github.com/miaocell/magpie-doubao-work-auth",
    owner: "miaocell",
    name: "magpie-doubao-work-auth",
    package: "magpie-doubao-work-auth",
    version: "0.5.7",
    stars: 66,
    license: "MIT",
    description: "Use Doubao Work models in MegaPie.",
    summary: { zh: "无需登录豆包客户端，把豆包工作订阅变成 MegaPie 上的 9 个模型。" },
  },
];

const WORDS = {
  en: { share: "Share", copied: "Copied", toast: "Plugin link copied" },
  zh: { share: "分享", copied: "已复制", toast: "插件链接已复制" },
};

function server(lang, state) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/api/plugins/builtin") return json([]);
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], pools: [] });
    if (url.pathname === "/api/plugins") {
      return json({
        bun: true,
        bunVersion: "1.4.2",
        plugins: [
          { spec: GH_PINNED, package: "magpie-doubao-work-auth", version: "0.6.0-rc.1", pin: "v0.6.0-rc.1", providers: [] },
          { spec: LOCAL, version: "0.1.0", providers: [] },
        ],
      });
    }
    if (url.pathname === "/api/plugins/listings") return json({ listings });
    if (url.pathname === "/api/plugins/github") return json({ repos });
    if (url.pathname === "/api/plugins/page") return json({ readme: "# " + url.searchParams.get("name") + "\n\nReadme body.", updated: "2026-12-08T00:00:00Z" });
    if (url.pathname === "/api/copy") {
      if (state.failCopy) return route.fulfill({ status: 501, body: "nope" });
      const b = route.request().postDataJSON();
      state.copied.push(b.text);
      return json({ ok: true });
    }
    if (url.pathname.startsWith("/api/")) return json({});
    if (url.host !== "magpie.test" || !/^\/[\w./-]*$/.test(url.pathname)) return route.fulfill({ status: 404, body: "" });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: Share button copies plugin link across languages`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());

    for (const lang of Object.keys(WORDS)) {
      for (const width of [1100, 480]) {
        const label = `${engine} ${lang} ${width}px`;
        const w = WORDS[lang];
        const st = { copied: [], failCopy: false };
        const ctx = await browser.newContext({ viewport: { width, height: 780 }, reducedMotion: "reduce" });
        const page = await ctx.newPage();
        page.setDefaultTimeout(10000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", server(lang, st));

        await page.goto("http://magpie.test/?view=discover");

        // 1) GitHub-tagged plugin detail: Share copies https://usemagpie.ai/p/github/miaocell/magpie-doubao-work-auth
        const ghCard = page.locator(`.pm-card[data-pkg="${GH_TAGGED}"]`);
        await ghCard.locator(".pm-sum").click();
        const dlg = page.locator("#modal .pm-detail");
        await dlg.locator(".pm-md").waitFor();
        const shareBtn = dlg.locator(".pm-share");
        await shareBtn.waitFor();
        assert.equal((await shareBtn.textContent()).trim(), w.share, `${label}: share button text`);
        const box = await shareBtn.boundingBox();
        const dbox = await dlg.boundingBox();
        assert.ok(box && dbox && box.x >= dbox.x - 1 && box.x + box.width <= dbox.x + dbox.width + 1, `${label}: share button fits inside detail sheet`);
        await shareBtn.click();
        await dlg.locator(".pm-share.done").waitFor();
        assert.equal(st.copied.at(-1), "https://usemagpie.ai/p/github/miaocell/magpie-doubao-work-auth", `${label}: copied GitHub share URL`);
        assert.equal((await shareBtn.textContent()).trim(), w.copied, `${label}: button flashes Copied`);
        assert.ok((await page.locator("#status").textContent()).includes(w.toast), `${label}: status toast says copied`);
        await dlg.locator(".bar button.text").last().click();
        await dlg.waitFor({ state: "detached" });

        // 2) Curated npm plugin detail: Share copies https://usemagpie.ai/p/@magpie-community/opencode-zed-auth
        if (width === 1100) {
          const zedCard = page.locator(`.pm-card[data-pkg="${ZED}"]`);
          await zedCard.locator(".pm-sum").click();
          await dlg.locator(".pm-md").waitFor();
          await dlg.locator(".pm-share").click();
          await dlg.locator(".pm-share.done").waitFor();
          assert.equal(st.copied.at(-1), "https://usemagpie.ai/p/@magpie-community/opencode-zed-auth", `${label}: copied npm share URL`);
          await dlg.locator(".bar button.text").last().click();
          await dlg.waitFor({ state: "detached" });
        }

        // 3) Installed plugins (pinned GitHub ref normalized; local folder has no Share button)
        if (lang === "en" && width === 1100) {
          await page.evaluate(() => localStorage.setItem("magpie.pluginTab", "installed"));
          await page.goto("http://magpie.test/?view=plugins");
          await page.locator(".pm-row").first().waitFor();
          // Pinned GitHub plugin row -> canonical share URL without #ref
          await page.locator(".pm-row").filter({ hasText: "magpie-doubao-work-auth" }).click();
          await dlg.locator(".pm-md").waitFor();
          await dlg.locator(".pm-share").click();
          await dlg.locator(".pm-share.done").waitFor();
          assert.equal(st.copied.at(-1), "https://usemagpie.ai/p/github/miaocell/magpie-doubao-work-auth", `${label}: pinned GitHub ref stripped in share URL`);
          await dlg.locator(".bar button.text").last().click();
          await dlg.waitFor({ state: "detached" });

          // Local folder plugin -> NO share button
          await page.locator(".pm-row").filter({ hasText: "my-local-plugin" }).click();
          await dlg.locator(".pm-md").waitFor();
          assert.equal(await dlg.locator(".pm-share").count(), 0, `${label}: local folder plugin has no Share button`);
          await dlg.locator(".bar button.text").last().click();
          await dlg.waitFor({ state: "detached" });

          // Clipboard failure fallback shows the URL in status
          st.failCopy = true;
          await page.evaluate(() => {
            Object.defineProperty(navigator, "clipboard", { value: { writeText: () => Promise.reject(new Error("blocked")) }, configurable: true });
            document.execCommand = () => false;
          });
          await page.locator(".pm-row").filter({ hasText: "magpie-doubao-work-auth" }).click();
          await dlg.locator(".pm-md").waitFor();
          await dlg.locator(".pm-share").click();
          await page.waitForFunction(() => document.getElementById("status")?.textContent.includes("https://usemagpie.ai/p/github/miaocell/magpie-doubao-work-auth"));
          await dlg.locator(".bar button.text").last().click();
          await dlg.waitFor({ state: "detached" });
        }

        assert.deepEqual(errors, [], `${label}: no page errors`);
        await ctx.close();
      }
    }
  });
}
