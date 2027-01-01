const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
for (const off of [[], ["gateway"], ["library", "usage", "gateway", "groups", "warmups"]]) {
  test("Settings opens every section with " + (off.length === 1 ? "gateway sharing off" : off.length ? "optional pages off" : "built-ins on"), async (t) => {
    const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_EXECUTABLE });
    t.after(() => browser.close());
    const page = await browser.newPage();
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.stack));
    const settings = {
      archive: { on:false, folder:"~/archive", cap:1<<30 },
      theme: "light", lang: "en", tray: "panel", currency: "usd", version: "0.1", dir: "/test",
      gateway: "http://127.0.0.1:3425", proxyNow: "none", proxySource: "none",
      visionModels: [], imageGenModels: [], allowIPs: [],
    };
    await page.route("**/*", async (r) => {
      const url = new URL(r.request().url());
      const file = url.pathname;
      const js = (body) => r.fulfill({ contentType: "text/javascript", body });
      if (file === "/boot.js") return js(`window.bootPrefs = {lang:"en",theme:"light",web:${off.length !== 1},featuresOff:${JSON.stringify(off)}};`);
      if (file === "/api/plugins/builtin") return r.fulfill({ json: [
        { id: "library", name: "Library", on: !off.includes("library") },
        { id: "groups", name: "Routing groups", on: !off.includes("groups") },
      ] });
      if (file === "/api/state") return r.fulfill({ json: { agents: [], profiles: [], settings } });
      if (file === "/api/settings") return r.fulfill({ json: settings });
      if (file.startsWith("/api/")) return r.fulfill({ json: {} });
      if (file === "/") {
        const html = await fs.readFile(path.join(assets, "index.html"), "utf8");
        const body = html.split("\n").filter((line) => !off.some((id) => line.includes(`"plugins/${id}/`))).join("\n");
        return r.fulfill({ contentType: "text/html", body });
      }
      if (url.host !== "magpie.test") return r.abort();
      return r.fulfill({ path: path.join(assets, file) });
    });
    await page.goto("http://magpie.test/?view=settings");
    await page.locator("#view-settings:not(.set-wait):visible").waitFor({ timeout: 5000 });
    assert.equal(await page.locator("#find, #pin, #dockRow").count(), 0);
    assert.equal(await page.locator("#sideGw, .side-foot .side-gw").count(), 0);
    assert.ok(await page.locator("#setQ").isVisible());
    assert.equal(await page.locator("#sync").isVisible(), false);
    assert.equal(await page.locator("#setTab-models, #setPage-models, #groupDraftRow, .nav-s[data-of=setTab-models]").count(), 0);
    for (const id of ["general", "usage", "network", "privacy", "sync", "about"]) {
      const link = page.locator(`.nav-s[data-of="setTab-${id}"]:visible`);
      await link.click({ timeout: 3000 });
      const panel = page.locator("#setPage-" + id);
      assert.ok(await panel.isVisible(), id);
      assert.equal(await panel.locator("details.adv-fold > summary").filter({ hasText: /^Advanced$/ }).count(), 0, id + " still has a collapsible Advanced section");
      if (id === "privacy") {
        assert.doesNotMatch(await panel.innerText(), /Hide accounts|Hide provider names too|Count me as a user|Share the agents, providers/);
        assert.ok(await panel.locator("#agentTelemetryAllRow").isVisible());
        assert.ok(await panel.locator("#requestArchive").isVisible());
        assert.equal(await page.locator("#rtMask").count(), 0);
      }
      if (id === "about") {
        assert.doesNotMatch(await panel.innerText(), /Website|Community|Report a problem|Gateway URL|127\.0\.0\.1|Public address/);
        assert.ok(await panel.getByText("Open-source licenses", { exact: true }).isVisible());
      }
      if (id === "network") {
        await page.locator("#portList .gateway-port:visible").waitFor({timeout: 2500});
        assert.equal(await panel.locator(".join-row, .join-link-row, #remoteHead, #remoteList").count(), 0);
        const local = panel.locator("#portList .lan-address-row");
        assert.equal(await local.locator("code").innerText(), settings.gateway + "/v1");
        await local.getByText("Anthropic", {exact: true}).click();
        assert.equal(await local.locator("code").innerText(), settings.gateway);
        const copy = page.waitForRequest("**/api/copy");
        await local.locator(".copy").click();
        assert.equal((await copy).postDataJSON().text, settings.gateway);
        assert.ok(await page.locator("#localKeyList .keyhere-row").isVisible(), "local key always available");
        assert.equal(await panel.locator("#lanList, #allowList, #mtlsList, #httpsList, .tunnels-row").count(), 0);
        assert.equal(await page.locator("#view-gateway #lanList").count(), off.includes("gateway") ? 0 : 1);
        assert.equal(await panel.locator("#corsList").count(), 0);
        assert.equal(await page.locator("script[src*='plugins/gateway/']").count(), off.includes("gateway") ? 0 : 3);
      }
      assert.ok(await panel.locator(".row:visible").count(), id + " is empty: " + await page.locator("#status").textContent());
    }
    await page.locator('#nav button[data-view="plugins"]').click();
    await page.locator("#view-plugins:visible").waitFor({ timeout: 3000 });
    assert.equal(await page.locator("#sync").isVisible(), false);
    const taken = await page.evaluate(() => ["f", "k"].flatMap((key) =>
      ["ctrlKey", "metaKey"].filter((mod) => !window.dispatchEvent(new KeyboardEvent("keydown", {
        key, code: "Key" + key.toUpperCase(), [mod]: true, cancelable: true, bubbles: true,
      }))).map((mod) => mod + "+" + key)));
    assert.deepEqual(taken, []);
    assert.ok(await page.locator("#view-plugins").isVisible(), "search shortcut redirected to settings");
    if (off.includes("library")) {
      const switches = page.locator('#builtinList [role="switch"]');
      await switches.first().waitFor({ timeout: 3000 });
      assert.equal(await page.locator('link[href*="plugins/library/"]').count(), 0);
      assert.deepEqual(await switches.evaluateAll((buttons) => buttons.map((b) => {
        const knob = b.querySelector("i").getBoundingClientRect();
        return knob.width > 0 && knob.height > 0 && getComputedStyle(b).backgroundColor !== "rgba(0, 0, 0, 0)";
      })), [true, true]);
    }
    assert.deepEqual(errors, []);
  });
}
