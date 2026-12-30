// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { watchSettingsReads, settingsDrawn, reach } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const file = async (route, url) => {
  const f = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
  const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(f)];
  await route.fulfill({ body: await fs.readFile(f), contentType });
};
const boot = (route, lang) => route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });

const FP = Array.from({ length: 32 }, (_, i) => (i * 7 + 16).toString(16).toUpperCase().padStart(2, "0")).join(":");
const FAR = "this page is open from another computer, and HTTPS changes how it is reached: turn it on or off from the computer MegaPie runs on";
const NOKEY = "a certificate but no private key: give the key's file too";

function server(lang, posts, over = {}) {
  const s = {
    theme: "light", lang, tray: "panel", currency: "usd", version: "0.1.400", dir: "/config/magpie",
    gateway: "http://127.0.0.1:3425", proxyNow: "none", proxySource: "none", login: false,
    visionModels: [], imageGenModels: [], allowIPs: [],
    lan: true, lanURLs: ["http://192.168.1.20:3425"],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false }, ...over.settings,
  };
  let h = { on: false, served: false };
  let trust = {};
  const LFP = FP.split(":").reverse().join(":");
  const served = (from) => ({
    on: true, served: true, trust,
    cert: { from, names: from === "magpie" ? ["mac.local", "192.168.1.20", "2001:db8::1234", "192.168.1.30"] : ["nas.home"], issuer: from === "magpie" ? "MegaPie CA" : "Test Root", until: "2027-11-10T00:00:00Z" },
  });
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data, status = 200) => route.fulfill({ json: data, status });
    if (url.pathname === "/boot.js") return boot(route, lang);
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" }, fx: s.fx });
    if (url.pathname === "/api/providers") return json({ providers: [], gateway: { running: true, mine: true, url: s.gateway, lan: s.lan, lanURLs: s.lanURLs, calls: [], groups: [] } });
    if (url.pathname === "/api/settings") return json(s);
    if (url.pathname === "/api/settings/https" && route.request().method() === "GET") return json(h);
    if (url.pathname.startsWith("/api/settings/https")) {
      const body = route.request().postDataJSON();
      posts.push({ path: url.pathname, body });
      if (url.pathname === "/api/settings/https") {
        if (over.farPage) return json({ error: FAR }, 400);
        s.https = body.on;
        h = body.on ? served("magpie") : { on: false, served: false };
      } else if (url.pathname.endsWith("/import")) {
        if (body.files.length < 2) return json({ error: NOKEY }, 400);
        h = served("imported");
      } else if (url.pathname.endsWith("/remove")) {
        h = served("magpie");
      } else if (url.pathname.endsWith("/trust")) {
        if (over.trustFails) return json({ error: over.trustFails }, 400);
        if (!over.cancel) trust = body.on ? { trusted: true, fingerprint: LFP } : {};
        h = { ...h, trust };
      } else if (url.pathname.endsWith("/ca")) {
        return json({ ...h, saved: "~/Downloads/magpie-ca.crt" });
      }
      return json(h);
    }
    if (url.pathname === "/api/copy") { posts.push({ path: url.pathname, body: route.request().postDataJSON() }); return json({}); }
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    await file(route, url);
  };
}

const en = {
  sub: "When enabled, other devices must use HTTPS. Local apps can still use HTTP.",
  trust: "Trust on this computer",
  mine: "Imported certificate",
  signed: "Self-signed certificate",
  ca: "Export CA",
  pick: "Import certificate",
  replace: "Replace certificate",
  switch: "Use self-signed",
  far: "This page is open from another computer: turn HTTPS on or off from the computer MegaPie runs on",
  nokey: "A certificate but no private key: choose the key’s file too",
};
const zh = { signed: "自签证书", mine: "已导入证书", ca: "导出 CA", pick: "导入证书", trust: "在本机信任" };
const others = [
  "Managed by --tls-cert",
  "A private key but no certificate: choose the certificate’s file too",
  "The private key belongs to none of the certificates",
  "The private key has a passphrase: choose one without",
  "No PEM certificate or key in the files chosen",
  "This page is open from another computer: trust MegaPie from the computer it runs on",
  "MegaPie doesn’t know where this system keeps its trusted certificates",
];

async function open(browser, lang, posts, over) {
  const page = await (await browser.newContext({ viewport: { width: 390, height: 640 }, reducedMotion: "reduce" })).newPage();
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", server(lang, posts, over));
  await watchSettingsReads(page);
  await page.goto("http://127.0.0.1:4999/?view=gateway");
  await settingsDrawn(page);
  return { page, errors };
}

async function fits(box) {
  const bad = await box.evaluate((b) => {
    const out = [];
    const right = b.getBoundingClientRect().right + 0.5;
    for (const e of b.querySelectorAll(".row, button, .name, code")) {
      const r = e.getBoundingClientRect();
      if (r.right > right || r.width === 0) out.push(e.className + " " + r.right + ">" + right);
      if (e.matches("button, .name") && e.scrollWidth > e.clientWidth + 1) out.push("cut: " + e.textContent);
    }
    if (document.documentElement.scrollWidth > innerWidth) out.push("page scrolls sideways");
    return out;
  });
  assert.deepEqual(bad, []);
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": HTTPS in Gateway sharing (zhangly1 on X)", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());

    await t.test("every language has the strings", async () => {
      const { page } = await open(browser, "en", []);
      for (const lang of ["zh"]) {
        const missing = await page.evaluate(([lang, keys]) => keys.filter((k) => !I18N[lang]?.[k] || I18N[lang][k] === k),
          [lang, [...Object.values(en), ...others]]);
        assert.deepEqual(missing, [], lang);
      }
      await page.context().close();
    });

    for (const lang of ["en", "zh"]) {
      await t.test(lang + ": local trust without address or commands", async () => {
        const posts = [];
        const { page, errors } = await open(browser, lang, posts, { settings: { lan: false, lanURLs: [] } });
        const w = {};
        for (const [k, s] of Object.entries(en)) w[k] = await page.evaluate((s) => t(s), s);
        const box = page.locator("#httpsList");
        const toggle = box.locator(".https-row");
        await toggle.waitFor();
        assert.equal(await box.locator(".https-local").count(), 0, "no address while off");
        const on = toggle.locator("button.opt").last();
        await reach(page, on);
        await on.click();
        await box.locator(".https-trust").waitFor();
        assert.equal(await box.locator("code, .https-local, .copy").count(), 0);
        for (const far of [".https-cert", ".https-ca", ".https-step"]) assert.equal(await box.locator(far).count(), 0, far + " shows without other computers");
        const trustRow = box.locator(".https-trust");
        assert.equal((await trustRow.locator(".name").textContent()).trim(), w.trust);
        assert.equal(await trustRow.locator(".opt.on").getAttribute("data-seg"), "off");
        assert.equal(await box.locator(".https-node").count(), 0);
        await fits(box);
        const trustOn = trustRow.locator("button.opt").last();
        await reach(page, trustOn);
        await trustOn.click();
        await box.locator(".https-trust .sub").waitFor({ state: "attached" });
        assert.deepEqual(posts.at(-1), { path: "/api/settings/https/trust", body: { on: true } });
        assert.equal(await box.locator(".https-trust .opt.on").getAttribute("data-seg"), "on");
        assert.match((await box.locator(".https-trust .sub").textContent()).trim(), /^SHA-256 [0-9A-F:]{95}$/);
        assert.equal(await box.locator("code, .copy").count(), 0);
        await fits(box);

        const trustOff = box.locator(".https-trust button.opt").first();
        await reach(page, trustOff);
        await trustOff.click();
        await box.locator(".https-trust .sub").waitFor({ state: "detached" });
        assert.deepEqual(posts.at(-1), { path: "/api/settings/https/trust", body: { on: false } });
        assert.equal(await box.locator(".https-trust .sub").count(), 0);
        const border = await box.locator(".row").first().evaluate((r) => getComputedStyle(r).borderLeftWidth);
        assert(border === "0px" || border === "", "no left border accent: " + border);
        assert.equal(await box.locator("select").count(), 0);
        assert.deepEqual(errors, []);
        await page.context().close();
      });
    }

    await t.test("the system's prompt dismissed leaves trust off", async () => {
      const posts = [];
      const { page, errors } = await open(browser, "en", posts, { settings: { lan: false, lanURLs: [] }, cancel: true });
      const box = page.locator("#httpsList");
      await box.locator(".https-row").waitFor();
      await box.locator(".https-row button.opt").last().click();
      const trustOn = box.locator(".https-trust button.opt").last();
      await trustOn.waitFor();
      await reach(page, trustOn);
      await trustOn.click();
      await page.waitForFunction(() => document.querySelector("#httpsList .https-trust .opt.on")?.dataset.seg === "off");
      assert.deepEqual(posts.at(-1), { path: "/api/settings/https/trust", body: { on: true } });
      assert.equal(await box.locator(".https-node").count(), 0);
      assert.deepEqual(errors, []);
      await page.context().close();
    });

    await t.test("a refusal to trust is told in the page's language", async () => {
      const posts = [];
      const { page, errors } = await open(browser, "zh", posts, { settings: { lan: false, lanURLs: [] }, trustFails: "the system could not prompt for permission" });
      const box = page.locator("#httpsList");
      await box.locator(".https-row").waitFor();
      await box.locator(".https-row button.opt").last().click();
      const trustOn = box.locator(".https-trust button.opt").last();
      await trustOn.waitFor();
      await reach(page, trustOn);
      await trustOn.click();
      const says = await page.evaluate(() => t("The system could not prompt for permission"));
      await page.waitForFunction((s) => document.querySelector("#status")?.textContent.includes(s), says);
      assert.deepEqual(errors, []);
      await page.context().close();
    });

    for (const lang of ["en", "zh"]) {
      await t.test(lang + ": self-signed, export, import, switch back, off", async () => {
        const posts = [];
        const { page, errors } = await open(browser, lang, posts);
        const w = {};
        for (const [k, s] of Object.entries(en)) {
          w[k] = await page.evaluate((s) => t(s), s);
          if (lang !== "en") assert.notEqual(w[k], s, `"${s}" has no ${lang} translation`);
          if (lang === "zh" && zh[k]) assert.equal(w[k], zh[k]);
        }
        const box = page.locator("#httpsList");
        const toggle = box.locator(".https-row");
        await toggle.waitFor();
        assert.equal((await toggle.locator(".name").textContent()).trim(), "HTTPS");
        assert.equal((await toggle.locator(".sub").textContent()).trim(), w.sub);
        assert.equal(await box.locator(".https-cert").count(), 0, "no certificate row while off");
        await fits(box);

        const on = toggle.locator("button.opt").last();
        await reach(page, on);
        await on.click();
        await box.locator(".https-ca").waitFor();
        assert.deepEqual(posts.at(-1), { path: "/api/settings/https", body: { on: true } });
        const certSub = (await box.locator(".https-cert .sub").textContent()).trim();
        assert.equal(await box.locator(".https-cert .name").textContent(), w.signed);
        assert.ok(certSub.includes("mac.local, 192.168.1.20"), certSub);
        assert.ok(!certSub.includes("2001:db8::1234"), certSub);
        const more = box.locator(".https-cert .sub-more");
        await more.click();
        assert.match(await box.locator(".https-cert .sub").innerText(), /2001:db8::1234/);
        await fits(box);
        await more.click();
        assert.equal(await box.locator(".https-ca").textContent(), w.ca);
        assert.equal(await box.locator("code, .copy, .https-step, .https-local").count(), 0);
        await fits(box);

        const fold = toggle.locator(".https-fold");
        await fold.click();
        assert.equal(await box.locator(".row").count(), 1);
        assert.equal(await fold.getAttribute("aria-expanded"), "false");
        await fold.click();
        const save = box.locator(".https-ca");
        await reach(page, save);
        await save.click();
        const savedSays = await page.evaluate(() => t("Saved to {path}", { path: "~/Downloads/magpie-ca.crt" }));
        await page.waitForFunction((s) => document.querySelector("#status")?.textContent.includes(s), savedSays);
        assert.deepEqual(posts.at(-1), { path: "/api/settings/https/ca", body: {} });

        // a certificate without its key is refused, in the page's language
        const input = box.locator(".https-cert input[type=file]");
        await input.setInputFiles([{ name: "cert.pem", mimeType: "application/x-pem-file", buffer: Buffer.from("-----BEGIN CERTIFICATE-----\nAA==\n-----END CERTIFICATE-----\n") }]);
        await page.waitForFunction((s) => document.querySelector("#status")?.textContent.includes(s), w.nokey);
        assert.equal(posts.at(-1).path, "/api/settings/https/import");
        await input.setInputFiles([
          { name: "cert.pem", mimeType: "application/x-pem-file", buffer: Buffer.from("CERT") },
          { name: "key.pem", mimeType: "application/x-pem-file", buffer: Buffer.from("KEY") },
        ]);
        await box.locator(".https-cert .name", { hasText: w.mine }).waitFor();
        assert.deepEqual(posts.at(-1), { path: "/api/settings/https/import", body: { files: ["CERT", "KEY"] } });
        assert.equal(await box.locator(".https-ca").count(), 0, "no CA row with the user's own certificate");
        const remove = box.locator(".https-cert button").last();
        await reach(page, remove);
        await remove.click();
        await page.locator(".action-confirm button.primary").click();
        await box.locator(".https-ca").waitFor();
        assert.deepEqual(posts.at(-1), { path: "/api/settings/https/remove", body: {} });

        const off = box.locator(".https-row button.opt").first();
        await reach(page, off);
        await off.click();
        await page.waitForFunction(() => !document.querySelector("#httpsList .https-cert"));
        assert.deepEqual(posts.at(-1), { path: "/api/settings/https", body: { on: false } });
        const border = await box.locator(".row").first().evaluate((r) => getComputedStyle(r).borderLeftWidth);
        assert(border === "0px" || border === "", "no left border accent: " + border);
        assert.equal(await box.locator("select").count(), 0);
        assert.deepEqual(errors, []);
        await page.context().close();
      });
    }

    await t.test("a page on another computer is told why it can't, in its language", async () => {
      const posts = [];
      const { page, errors } = await open(browser, "zh", posts, { farPage: true });
      const toggle = page.locator("#httpsList .https-row");
      await toggle.waitFor();
      const on = toggle.locator("button.opt").last();
      await reach(page, on);
      await on.click();
      const says = await page.evaluate((s) => t(s), en.far);
      assert.notEqual(says, en.far);
      await page.waitForFunction((s) => document.querySelector("#status")?.textContent.includes(s), says);
      await page.waitForFunction(() => document.querySelector("#httpsList .https-row .opt")?.classList.contains("on"));
      assert.deepEqual(errors, []);
      await page.context().close();
    });
  });
}
