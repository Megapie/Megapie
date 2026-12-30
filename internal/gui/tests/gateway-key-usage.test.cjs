// A gateway key can be let see every request of this computer, whoever
// made it, so a Remote magpie on another computer shows them on its Usage
// page (#6211): off unless turned on, from its row's menu under Advanced,
// the pick saying in one line what is seen. Such a key says so in its row.
// A read-only key, Magpie Browser's and the sharing key aren't offered it.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { fixture, showKeyRows } = require("./fixtures/caller-keys.cjs");
const { watchSettingsReads, settingsDrawn } = require("./reader.cjs");

const words = {
  en: { more: "Key actions", adv: "Advanced", head: "This computer's usage", off: "Off", on: "On", note: "Every request here: agent, model, tokens and cost, never its text", tag: "Sees this computer's usage", madeOn: "Server can see this computer's usage", madeOff: "Server can't see this computer's usage" },
  zh: { more: "密钥操作", adv: "高级", head: "本机用量", off: "关闭", on: "开启", note: "这台电脑上的每个请求：Agent、模型、token 和费用，不含对话内容", tag: "可查看本机用量", madeOn: "Server 现在可查看本机用量", madeOff: "Server 不能再查看本机用量" },
};

const keys = () => [
  { id: "air", name: "Air", masked: "sk-magpie-key-…000000", usage: true },
  { id: "server", name: "Server", masked: "sk-magpie-key-…222222" },
  { id: "laptop", name: "Laptop", masked: "sk-magpie-key-…111111", readOnly: true },
  { id: "magpie", name: "Magpie", masked: "sk-magpie-key-…444444", lan: true },
];

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const width of [1100, 420]) {
    for (const [lang, w] of Object.entries(words)) {
      test(`${engine} ${width} ${lang}: a gateway key is let see this computer's usage and has it taken away`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width, height: 700 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(6000);
        page.setDefaultNavigationTimeout(60000);
        const events = [], errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", fixture(lang, "light", events, { lan: true, keys: keys() }));
        await watchSettingsReads(page);
        await page.goto("http://magpie.test/?view=gateway");
        await settingsDrawn(page);
        await page.locator("#gatewayKeys .acc[data-key]").last().waitFor();
        const row = (id) => page.locator(`#gatewayKeys .acc[data-key="${id}"]`);
        const tag = (id) => row(id).locator(".key-usage");
        const item = (name) => page.locator(".row-menu [role=menuitem]").filter({ hasText: name });
        const level = (name) => page.locator(".proto-menu .pm-item").filter({ has: page.locator(".pm-name", { hasText: new RegExp(`^${name}$`) }) });
        const menu = async (id) => {
          const more = row(id).getByRole("button", { name: w.more, exact: true });
          await more.hover();
          await more.click();
          await page.locator(".row-menu").waitFor();
        };
        const levels = async (id) => {
          await menu(id);
          await item(w.adv).click();
          await item(w.head).click();
          await page.locator(".proto-menu").waitFor();
          assert.equal((await page.locator(".proto-menu .pm-head").textContent()).trim(), w.head);
        };
        const sets = () => events.filter((e) => e.action === "usage-key").map((e) => e.body);
        const said = (want) => page.waitForFunction((want) => document.querySelector("#status")?.textContent.trim() === want, want);

        // said always, not only on hover
        await page.mouse.move(0, 0);
        assert.equal((await tag("air").textContent()).trim(), w.tag);
        assert.equal(await tag("air").getAttribute("title"), w.note);
        assert.ok(await page.waitForFunction(() => document.querySelector('#gatewayKeys .acc[data-key="air"] .key-usage')?.getBoundingClientRect().width > 0).then(() => true, () => false), "the tag is hidden");
        assert.equal(await tag("server").count(), 0);

        const view = page.locator("#view-gateway");
        const scrolled = async () => [await view.evaluate((v) => v.scrollTop), await page.evaluate(() => window.scrollY)];
        await showKeyRows(page);
        const before = await scrolled();

        await levels("server");
        assert.equal(await level(w.off).getAttribute("aria-checked"), "true", "on with nobody having turned it on");
        assert.equal((await level(w.on).locator(".pm-note").textContent()).trim(), w.note);
        const box = await page.locator(".proto-menu").boundingBox();
        assert.ok(box.x >= 0 && box.x + box.width <= width, "the menu runs out of the window");
        assert.ok(await level(w.on).locator(".pm-note").evaluate((e) => e.scrollWidth <= e.clientWidth + 1), "its line is cut");
        if (process.env.ARTIFACT_DIR) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-key-usage.png`) });
        }
        await level(w.on).click();
        await page.waitForFunction(() => !!document.querySelector('#gatewayKeys .acc[data-key="server"] .key-usage'));
        assert.deepEqual(sets(), [{ key: "server", usage: true }]);
        await said(w.madeOn);

        await levels("server");
        assert.equal(await level(w.on).getAttribute("aria-checked"), "true");
        await level(w.off).click();
        await page.waitForFunction(() => !document.querySelector('#gatewayKeys .acc[data-key="server"] .key-usage'));
        assert.deepEqual(sets().at(-1), { key: "server", usage: false });
        await said(w.madeOff);

        // keys that can't hold it aren't offered it
        for (const id of ["laptop"]) {
          await menu(id);
          assert.equal(await item(w.adv).count(), 0, `${id} offers Advanced`);
          await page.keyboard.press("Escape");
        }
        await menu("magpie");
        await item(w.adv).click();
        await item(await page.evaluate(() => t("Effort"))).waitFor();
        assert.equal(await item(w.head).count(), 0, "the sharing key is offered it");
        await page.keyboard.press("Escape");
        for (const id of ["laptop", "magpie"]) assert.equal(await tag(id).count(), 0);
        assert.equal(sets().length, 2);
        assert.deepEqual(await scrolled(), before, "a click moved the page");

        const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
        assert.ok(over <= 0, `the page scrolls sideways by ${over}px`);
        const rowBox = await row("air").boundingBox(), b = await tag("air").boundingBox();
        assert.ok(b.x >= rowBox.x && b.x + b.width <= rowBox.x + rowBox.width + 1, "the tag runs out of its row");
        assert.equal(await page.locator("select").count(), 0, "no native select");
        assert.deepEqual(errors, []);
      });
    }
  }
}
