// Settings › About › Config folder › Migrate…, there only while a folder is
// still named magpie: it names each folder and its new name, and what isn't
// migrated, Cancel posts nothing, Migrate posts it and says MegaPie restarts. With another MegaPie
// serving it says it waits, and a refusal is shown.
const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { fixture } = require("./fixtures/caller-keys.cjs");
const { openPart } = require("./reader.cjs");
const { strings } = require("./strings.cjs");

const { I18N } = strings();

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    for (const width of [1100, 420]) {
      const w = (k) => lang === "en" ? k : I18N[lang][k];
      test(`${engine} ${lang} ${width}: About migrates what is named magpie`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(6000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [], posts = [];
        page.on("pageerror", (e) => errors.push(e.message));
        const rename = { from: ["~/.config/magpie", "~/.cache/magpie"], to: ["~/.config/megapie", "~/.cache/megapie"], agents: true, recordings: true };
        const view = { config: rename.from[0], cache: rename.from[1], rename };
        let answer;
        const settings = { dir: "~/.config/magpie", oldFolder: true };
        await page.route("**/*", fixture(lang, "light", [], { settings }));
        await page.route("**/api/datafolder", (r) => r.fulfill({ json: view }));
        await page.route("**/api/datafolder/*", (r) => { posts.push(new URL(r.request().url()).pathname.split("/").pop()); return r.fulfill(answer); });
        await page.route("**/library.css*", (r) => r.abort()); // as with the Library off
        await page.goto("http://magpie.test/");
        await page.locator("#prefs").click();
        await openPart(page, "about");
        const row = page.locator("#about .row", { has: page.locator(".name", { hasText: w("Config folder") }) });
        const migrate = row.locator("button", { hasText: w("Migrate…") });
        const ask = page.locator(".rename-folder-ask");
        await migrate.click();
        await ask.waitFor();
        assert.deepEqual(await ask.locator(".rename-folder-path").allTextContents(), ["~/.config/magpie → ~/.config/megapie", "~/.cache/magpie → ~/.cache/megapie"]);
        assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "wider than the window");
        const [box, ...lines] = await ask.evaluate((e) => [e, ...e.querySelectorAll("p.lib-confirm:not(:empty)")].map((x) => x.getBoundingClientRect().width));
        assert.ok((await ask.innerText()).includes(w("MegaPie doesn't have these, so they are off here already and aren't migrated: masking, client certificates, disabled models, groups with rules, providers from seven relay presets, and choosing by price or speed (such a group goes in order). Each file as it was stays beside the new one (*.before-megapie).")), "says nothing of what isn't migrated");
        assert.ok((await ask.innerText()).includes(w("Conversations Magpie recorded stay in the config folder, under gateway-conversations: MegaPie doesn't show or delete them.")), "says nothing of the recorded conversations");
        assert.ok(lines.length === 7 && lines.every((l) => l > box * .85), `text ${lines} in a dialog ${box} wide`);
        if (process.env.ARTIFACT_DIR) await page.screenshot({ path: `${process.env.ARTIFACT_DIR}/${engine}-${lang}-${width}-rename.png` });
        await ask.locator("button", { hasText: w("Cancel") }).click();
        await ask.waitFor({ state: "detached" });
        if (process.env.ARTIFACT_DIR) await page.screenshot({ path: `${process.env.ARTIFACT_DIR}/${engine}-${lang}-${width}-about.png` });
        assert.deepEqual(posts, []);

        // refused, then another MegaPie serving, then made
        await migrate.click();
        const go = ask.locator("button.primary");
        answer = { status: 400, json: { error: "held open" } };
        await go.click();
        await ask.locator(".editor-error", { hasText: "held open" }).waitFor();
        answer = { json: { restart: false, view: { ...view, other: true, rename: { ...rename, pending: true } } } };
        await go.click();
        await ask.locator(".rename-folder-said", { hasText: w("Another MegaPie serves the gateway (megapie serve): stop it, then open MegaPie again to migrate") }).waitFor();
        await ask.locator("button", { hasText: w("Cancel") }).click();
        await ask.waitFor({ state: "detached" });
        answer = { json: { restart: true, view } };
        await migrate.click();
        await go.click();
        await page.waitForFunction((s) => document.querySelector(".rename-folder-ask .primary")?.textContent === s, w("Restarting…"));
        assert.deepEqual(posts, ["rename", "rename", "cancel", "rename"]);

        settings.oldFolder = false;
        await page.reload(); // back on the same page
        await row.waitFor();
        assert.equal(await migrate.count(), 0, "nothing to migrate");
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}: the app asks to migrate as it opens`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(6000);
        page.setDefaultNavigationTimeout(60000);
        const posts = [];
        let migrate = true;
        const view = { config: "~/.config/magpie", rename: { from: ["~/.config/magpie"], to: ["~/.config/megapie"], agents: true } };
        await page.route("**/*", fixture(lang, "light", []));
        await page.route("**/api/state*", (r) => r.fulfill({ json: { agents: [], profiles: [], settings: { lang, theme: "light" }, migrate } }));
        await page.route("**/api/datafolder", (r) => r.fulfill({ json: view }));
        await page.route("**/api/datafolder/*", (r) => {
          const a = new URL(r.request().url()).pathname.split("/").pop();
          posts.push(a);
          if (a === "offered") migrate = false;
          return r.fulfill({ json: a === "rename" ? { restart: true, view } : {} });
        });
        await page.route("**/library.css*", (r) => r.abort());
        await page.goto("http://magpie.test/");
        const ask = page.locator(".rename-folder-ask");
        await ask.locator("button", { hasText: w("Not now") }).click();
        await ask.waitFor({ state: "detached" });
        assert.deepEqual(posts, ["offered"]);
        await page.reload();
        await page.locator("#prefs").waitFor();
        await page.waitForTimeout(300);
        assert.equal(await ask.count(), 0, "asked again in the same run");

        migrate = true; // the app opened again
        await page.reload();
        await ask.locator("button.primary").click();
        await page.waitForFunction((s) => document.querySelector(".rename-folder-ask .primary")?.textContent === s, w("Restarting…"));
        assert.deepEqual(posts, ["offered", "offered", "rename"]);
      });

      test(`${engine} ${lang} ${width}: what was migrated is said once`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(6000);
        page.setDefaultNavigationTimeout(60000);
        const posts = [];
        let moved = { at: 1, folders: ["~/Library/Logs/megapie"], agents: ["Pi", "DeepSeek Harness"], sessions: 117, waiting: ["Alma"], left: 1 };
        await page.route("**/*", fixture(lang, "light", []));
        await page.route("**/api/state*", (r) => r.fulfill({ json: { agents: [], profiles: [], settings: { lang, theme: "light" }, moved } }));
        await page.route("**/api/datafolder/*", (r) => { posts.push(new URL(r.request().url()).pathname.split("/").pop()); moved = undefined; return r.fulfill({ json: {} }); });
        await page.route("**/library.css*", (r) => r.abort());
        await page.goto("http://magpie.test/");
        const said = page.locator(".moved-notice");
        await said.waitFor();
        const text = (await said.innerText()).replace(/\s+/g, " ");
        for (const x of [w("Migrated to MegaPie"), "~/Library/Logs/megapie", "Pi, DeepSeek Harness", "117", "Alma, " + w("1 session")]) assert.ok(text.includes(x), `${x} not in ${text}`);
        if (process.env.ARTIFACT_DIR) await page.screenshot({ path: `${process.env.ARTIFACT_DIR}/${engine}-${lang}-${width}-moved.png` });
        await said.locator("button", { hasText: w("OK") }).click();
        await said.waitFor({ state: "detached" });
        assert.deepEqual(posts, ["seen"]);
        await page.reload();
        await page.locator("#prefs").waitFor();
        await page.waitForTimeout(300);
        assert.equal(await said.count(), 0, "said again");
      });
    }
  }
}
