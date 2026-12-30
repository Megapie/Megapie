// Run with Node's test runner and Playwright on the module path; see README.md.
// Neo on Discord read a Requests row, "chatflowsai/claude-opus-5-5 →
// AgentRouter · gpt-6.1-sol", as Claude Desktop asking for another
// provider's model, with nothing saying why. A route magpie put on another
// model than the agent named (Route.Moved) is tagged in the list by request
// and by session, in the replay and the tray panel, and says why under the
// pointer, in the row's title and once in the story. A kind's tag wins, and
// its story says the move too, but for Desktop's connection check, whose
// own story says where it went; a route served as asked has no tag. All
// APIs are faked.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const now = Date.now();
const at = (min) => new Date(now - min * 60e3).toISOString();
const seat = (provider, model) => ({ id: provider, provider, name: provider, who: "Test key", kind: "key", model });
const req = (id, agent, session, model, provider, sent, extra = {}) => ({ id, seq: id, time: at(9 - id), agent, session, model, provider,
  order: [seat(provider, sent)], tries: [{ id: provider, model: sent, start: at(9 - id), done: true, status: 200, ms: 900 }],
  done: true, status: 200, ms: 900, tokens: 1200, ...extra });
const opus = "chatflowsai/claude-opus-5-5", gpt = "agentrouter/gpt-6.1-sol";
// Newest first, as the list shows them. The oldest replays first.
const routes = [
  req(8, "claude", "term", "claude-sonnet-4-5", "fake", "m2", { kind: "auto_mode_check_inferred", moved: { to: "fake/m2", why: "classifier" } }),
  req(7, "dsh", "ds", "fake/m1", "fake", "m2", { kind: "compact", moved: { to: "fake/m2", why: "dsh-compact" } }),
  req(6, "codex", "cx", "fake/m1", "fake", "m1", { kind: "memory_consolidation" }),
  req(5, "claude-desktop", "desk", gpt, "agentrouter", "gpt-6.1-sol"),
  req(4, "claude-desktop", "", opus, "agentrouter", "gpt-6.1-sol", { kind: "connection_check", moved: { to: gpt, why: "desktop-check" } }),
  req(3, "claude", "term", "claude-haiku-4-5", "fake", "m2", { moved: { to: "fake/m2", why: "claude-tier" } }),
  req(2, "codex", "cx", "fake/m1", "fake", "m1", { kind: "review" }),
  req(1, "claude-desktop", "", opus, "agentrouter", "gpt-6.1-sol", { moved: { to: gpt, why: "desktop-title" } }),
];

function serve(lang, shown = routes) {
  const state = { agents: [
    { id: "claude-desktop", name: "Claude Desktop", fields: [] },
    { id: "claude", name: "Claude Code", fields: [] },
    { id: "codex", name: "Codex", fields: [] },
    { id: "dsh", name: "DeepSeek Harness", fields: [] },
  ],
    profiles: [], settings: { lang, theme: "light" } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.has("wait")) return new Promise(() => {});
      return json({ mine: true, now: new Date().toISOString(), seq: Math.max(...shown.map((r) => r.seq)), totals: { requests: shown.length, rerouted: 0, errors: 0 }, routes: shown });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/gateway/session-titles") return json({ titles: {} });
    if (url.pathname === "/api/usage" && url.searchParams.get("period") === "today") return json({ calls: 5, input: 0, output: 0, cache_read: 0, cache_write: 0, reasoning: 0, cost: 0, series: [] });
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    return route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

// Expected reader-facing words, independent of the translation lookup.
const W = {
  en: { memory: "Memory", auto: "Auto mode check (inferred)", compact: "Compaction",
    title: "Title", check: "Connection check", stood: "Stand-in", review: "Review",
    titleWhy: "Claude Desktop picked chatflowsai/claude-opus-5-5 by itself for a short request without tools, such as a chat's title; MegaPie served it on agentrouter/gpt-6.1-sol, the model of its latest chat turn, so it stays with the provider the chat is on.",
    tier: "Claude Code asked for claude-haiku-4-5 by Claude's full id; MegaPie served it on fake/m2, the model set for that tier.",
    classifier: "Claude Code's auto mode classifier asked for claude-sonnet-4-5; MegaPie served it on fake/m2, the model /model moved its tier to.",
    compactWhy: "DeepSeek Harness asked for fake/m1 to compact its conversation; MegaPie served it on fake/m2, the model set for its compaction." },
  zh: { memory: "记忆", auto: "自动模式检查（推断）", compact: "压缩",
    title: "标题", check: "连接检查", stood: "替代", review: "审查",
    titleWhy: "Claude Desktop 为不带工具的短请求（如会话标题）选了 chatflowsai/claude-opus-5-5；MegaPie 改用 agentrouter/gpt-6.1-sol，即最近一轮会话所用的模型。",
    tier: "Claude Code 以完整的 Claude 模型 ID 请求了 claude-haiku-4-5；改用 fake/m2，即为该档位设置的模型。",
    classifier: "Claude Code 的自动模式分类器请求了 claude-sonnet-4-5；改用 fake/m2，即 /model 为该档位设置的模型。",
    compactWhy: "DeepSeek Harness 请求用 fake/m1 压缩会话；改用 fake/m2，即为压缩设置的模型。" },
};

const searchWhy = {
  en: "Claude Code in Claude Desktop asked for fake/m1 for WebSearch; MegaPie served it on fake/m2, the model picked for haiku.",
  zh: "Claude Desktop 中的 Claude Code 为 WebSearch 请求了 fake/m1；改用 fake/m2，即为 haiku 档位选择的模型。",
};

// A side call of a T3 Code thread (Claude Code's tiers, its small fast
// model, named "t3-thread" by magpie's instance) put on the thread's model
// (target_current_ on X).
const t3Why = {
  en: "Claude Code in T3 Code made a call of its own for a thread; MegaPie served it on fake/m2, the thread's model, so it stays with the provider the thread is on.",
  zh: "T3 Code 中的 Claude Code 为会话发出后台调用；改用 fake/m2，即会话所用的模型。",
};

const engines = process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"];
const langs = process.env.LANGS ? process.env.LANGS.split(",") : Object.keys(W);

for (const engine of engines) {
  for (const lang of langs) {
    for (const [name, one, said] of [
      ["Desktop's WebSearch move names the haiku pick", req(7, "claude-desktop", "search", "fake/m1", "fake", "m2", { moved: { to: "fake/m2", why: "desktop-search" } }), searchWhy[lang]],
      ["a T3 Code thread's side call names the thread's model", req(7, "claude", "t3", "t3-thread", "fake", "m2", { moved: { to: "fake/m2", why: "t3-thread" } }), t3Why[lang]],
    ]) test(`${engine} ${lang}: ${name}`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await browser.newPage({ viewport: { width: 1100, height: 760 }, reducedMotion: "reduce" });
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, [one]));
      await page.goto("http://magpie.test/?view=routing");
      const row = page.locator(".rt-req");
      await row.waitFor();
      assert.equal(await row.locator(".kind").getAttribute("title"), said);
      assert((await row.getAttribute("title")).includes(said));
      await row.evaluate((e) => e.click());
      await page.waitForFunction((why) => document.querySelector(".rt-steps")?.textContent.includes(why), said);
      const story = await page.locator(".rt-steps").textContent();
      assert.equal(story.split(said).length - 1, 1, story);
      assert.deepEqual(errors, []);
    });
    for (const width of [1100, 420]) {
      test(`${engine} ${lang} ${width}px: a request MegaPie put on another model says why`, async (t) => {
        const w = W[lang];
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        const errors = [], pages = [];
        t.after(async () => {
          if (process.env.ARTIFACT_DIR) {
            await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
            for (const [i, p] of pages.entries()) await p.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-moved-why-${i}.png`) });
          }
          await browser.close();
        });
        const open = async (url, viewport, bySession = false, shown = routes) => {
          const page = await browser.newPage({ viewport, reducedMotion: "reduce" });
          pages.push(page);
          page.setDefaultTimeout(5000);
          page.setDefaultNavigationTimeout(60000);
          page.on("pageerror", (e) => errors.push(e.message));
          await page.route("**/*", serve(lang, shown));
          await page.addInitScript((on) => localStorage.setItem("magpie.routingBySession", on ? "1" : "0"), bySession);
          await page.goto(url);
          return page;
        };
        const tags = (page, sel) => page.locator(sel).evaluateAll((rows) => rows.map((r) => {
          const k = r.querySelectorAll(".kind");
          return k.length > 1 ? "two tags" : k[0] ? [k[0].textContent, k[0].title] : ["", ""];
        }));
        const want = [[w.auto], [w.compact], [w.memory], ["", ""], [w.check], [w.stood, w.tier], [w.review], [w.title, w.titleWhy]];
        const same = (got, expected, msg) => assert.deepEqual(got.map((x, i) => expected[i].length === 1 ? [x[0]] : x), expected, msg);
        const said = [w.classifier, w.compactWhy, null, null, null, w.tier, null, w.titleWhy];

        // the list, by request: the tag beside the model, the reason under
        // the pointer and in the row's title, nothing pushed out of the row
        let page = await open("http://magpie.test/?view=routing", { width, height: 760 });
        await page.locator(".rt-req").nth(routes.length - 1).waitFor();
        same(await tags(page, ".rt-req"), want, "by request");
        const titles = await page.locator(".rt-req").evaluateAll((rows) => rows.map((r) => r.title));
        for (const [i, s] of said.entries()) {
          if (s) assert(titles[i].includes("\n" + s), `row ${i} title: ${titles[i]}`);
          else assert.doesNotMatch(titles[i], /MegaPie served|改用|的请求改由/, `row ${i} title: ${titles[i]}`);
        }
        const fits = await page.locator(".rt-req").evaluateAll((rows) => rows.map((r) => r.scrollWidth <= r.clientWidth + 1));
        assert.deepEqual(fits, routes.map(() => true), "a row overflows");

        // the story: the reason said once, with the tag when no kind has one
        for (const [i, s] of said.entries()) {
          if (i) {
            await page.close();
            page = await open("http://magpie.test/?view=routing", { width, height: 760 });
            await page.locator(".rt-req").nth(routes.length - 1).waitFor();
          }
          await page.locator(".rt-req").nth(i).evaluate((e) => e.click());
          await page.waitForFunction((i) => document.querySelectorAll(".rt-req")[i]?.getAttribute("aria-pressed") === "true", i);
          if (s) await page.locator(".rt-steps li").filter({ hasText: s }).first().waitFor({ state: "attached" });
          else await page.locator(".rt-steps li").first().waitFor({ state: "attached" });
          const story = await page.locator(".rt-steps").textContent();
          const stood = await page.locator(".rt-steps li.stood .kind").allTextContents();
          if (!s) {
            // served as asked, or Desktop's check, whose own story says it
            assert.deepEqual(stood, [], `row ${i} has a stand-in line`);
            continue;
          }
          assert.equal(story.split(s).length - 1, 1, `row ${i}: ${s}\nonce in\n${story}`);
          assert.deepEqual(stood, routes[i].kind ? [] : [want[i][0]], `story tag of row ${i}`);
        }

        // the replay: the oldest, Desktop's title, goes first with its tag
        await page.close();
        page = await open("http://magpie.test/?view=routing", { width, height: 760 });
        await page.locator(".rt-req").nth(routes.length - 1).waitFor();
        const replay = await page.evaluate(() => t("Replay them all"));
        await page.getByRole("button", { name: replay, exact: true }).evaluate((e) => e.click());
        const played = await page.waitForFunction(() => {
          const e = document.querySelector(".rp-what .rp-req");
          return e && e.querySelector(".mdl") && { tag: e.querySelector(".kind")?.textContent || "", title: e.querySelector(".kind")?.title || "" };
        }).then((h) => h.jsonValue());
        assert.deepEqual(played, { tag: w.title, title: w.titleWhy });
        await page.getByRole("button", { name: await page.evaluate(() => t("Stop replay")), exact: true }).evaluate((e) => e.click());
        await page.waitForFunction(() => document.querySelector(".rt-replay").hidden);

        // by session: the same tags and reasons
        await page.close();
        page = await open("http://magpie.test/?view=routing", { width, height: 760 }, true);
        await page.locator(".rt-req").nth(routes.length - 1).waitFor();
        const kinds = new Set(want.filter((x) => x.length === 1).map(([name]) => name));
        const sorted = (xs) => xs.map((x) => JSON.stringify(kinds.has(x[0]) ? [x[0]] : x)).sort();
        assert.deepEqual(sorted(await tags(page, ".rt-req")), sorted(want), "by session");

        assert.deepEqual(errors, []);
      });
    }
  }
}
