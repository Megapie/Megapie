const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const sheets = ["app.css", "plugins.css", "plugins/library/library.css"].map((f) => path.resolve(__dirname, "../assets", f));
const probe = `<div class="modal" id=m></div><div class="pop" id=p></div>
<div class="view"><div class="pop" id=vp></div><div class="lib-subbar" id=sb></div></div>
<div id="view-settings"><div class="set-head" id=h>x</div></div>
<div class="view-ends" id=ve></div><div class="set-hint" id=sh></div>
<div id="addSheet"><div class="row-head" id=ah>x</div></div>
<div id="view-agents"><div class="ag-head">x</div></div><div class="lib-head">x</div>
<div id="view-plugins" class="pm-hold"><div class="pm-bar">x</div></div>`;
// what is held at the top while the page scrolls under it, by its ::before
const held = ["#view-settings .set-head", "#addSheet .row-head", "#view-agents .ag-head", ".lib-head", "#view-plugins .pm-bar"];
const menus = ["#p", "#vp", "#sh", "#ve"];
// a background image, as appearance.go draws it: the pages' cards let it through
const WALL = require("./fixtures/look-wallpaper.json");
const styled = async (page, cls) => {
  await page.setContent(`<body class="${cls}">${probe}</body>`);
  for (const f of sheets) await page.addStyleTag({ content: await fs.readFile(f, "utf8") });
};

for (const [name, engine] of [["chromium", chromium], ["webkit", webkit]].filter(([name]) => !process.env.BROWSER || name === process.env.BROWSER)) {
  test(`${name}: browser surfaces keep their backdrop blur`, async () => {
    const b = await engine.launch();
    try {
      {
        const page = await b.newPage();
        await styled(page, "window web");
        const filters = await page.evaluate(() => {
          const bf = (el, pseudo) => { const s = getComputedStyle(el, pseudo); return s.backdropFilter || s.webkitBackdropFilter || "none"; };
          return [bf(m), bf(p), bf(h, "::before"), bf(ve), bf(sh), bf(ah, "::before")];
        });
        await page.close();
        for (const v of filters) assert.notEqual(v, "none");
      }
    } finally { await b.close(); }
  });
  test(`${name}: sticky headers have translucent backgrounds`, async () => {
    const b = await engine.launch();
    try {
      for (const colorScheme of ["light", "dark"]) {
        const page = await b.newPage({ colorScheme });
        await styled(page, "window web");
        const grounds = await page.evaluate((held) => held.map((q) => getComputedStyle(document.querySelector(q), "::before").backgroundColor), held);
        for (const [i, v] of grounds.entries()) {
          const clear = /(\/|,) 0?\.92\)$/.test(v);
          assert(clear, `${colorScheme}: ${held[i]} is ${v}`);
        }
        await page.close();
      }
    } finally { await b.close(); }
  });
  test(`${name}: menus and the bar over sub-rules remain translucent`, async () => {
    const b = await engine.launch();
    try {
      for (const colorScheme of ["light", "dark"]) {
        const page = await b.newPage({ colorScheme });
        await styled(page, "window web");
        const look = (of) => page.evaluate((of) => of.map((q) => getComputedStyle(document.querySelector(q)).backgroundColor), of);
        for (const wall of ["", ", over a wallpaper"]) {
          if (wall) await page.addStyleTag({ content: WALL[32] });
          // a wallpaper makes the menus glass (chen on Discord), only where it blurs
          for (const [i, v] of (await look([...menus, "#sb"])).entries()) assert.match(v, wall && i < menus.length ? /\/ 0?\.64\)$/ : /(\/|,) 0?\.9[246]\)$/, `${colorScheme}${wall}: ${[...menus, "#sb"][i]}`);
        }
        await page.close();
      }
    } finally { await b.close(); }
  });
}
