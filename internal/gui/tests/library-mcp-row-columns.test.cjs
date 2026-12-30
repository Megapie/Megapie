// Run with Node's test runner and Playwright on the module path; see README.md.
// The library's MCP servers with nine agents and a week's calls, at the
// widths a window has (the owner, 12-29: at 960px the tags were cut and
// wrapped, rows had three heights, each row's Test, agents and switch sat
// at another place and the switch ran past the list). Every row is one
// height, its columns line up, the name and its tags are whole and nothing
// passes the row's edge. No backend: the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const icons=["claudecode-color","codex-color","gemini-color","cursor","deepseek-color","grok","claudecode-color","claude-color","claude-color"];
const ag=icons.map((icon,i)=>({id:"a"+i,name:"Agent "+i,icon,skills:"/Users/mg/.a"+i,mcp:"/Users/mg/.a"+i+".json",hub:"on"}));
const S=(name,command,args,skip=[])=>({name,transport:"stdio",command,args,agents:ag.map(x=>x.id).filter(x=>!skip.includes(x))});
const servers=[S("brave-search","npx",["-y","@brave/brave-search-mcp-server"]),S("editroom","/Applications/Editroom.app/Contents/MacOS/editroom",["mcp"],["a6"]),S("open-design","/Applications/Open Design.app/Contents/Resources/open-design",["mcp"],["a6"]),S("playwright","npx",["-y","@playwright/mcp@latest"]),{name:"surge",transport:"http",url:"http://127.0.0.1:6171/mcp",agents:["a0","a1","a2"]},{...S("unifi-network","uvx",["--python-preference","system","unifi-network-mcp"],["a6"]),hub:"direct"}];
const calls={editroom:[0,0,0,0,0,0,2],"open-design":[0,0,0,33,2,0,0],surge:[4,0,16,0,6,16,0]},tools={"brave-search":9,editroom:48,"open-design":22,playwright:25,surge:74,"unifi-network":8};
const lib={dir:"/l",backups:"/x",home:"/Users/mg",mcpHub:true,hubPath:"/h/",hubName:"la",hubFindsItself:[],agents:ag,instructions:{agents:[],sets:[]},projects:[],foundSkills:[],skills:[],problems:[],foundServers:[],servers};
const answer = (lang) => async r=>{const u=new URL(r.request().url()),j=d=>r.fulfill({json:d}),q=u.pathname;
if(q=="/boot.js")return r.fulfill({contentType:"text/javascript",body:`window.bootPrefs={lang:"${lang}",theme:"light",web:false};`});
if(q=="/api/state")return j({agents:[],profiles:[],settings:{lang,theme:"light",gateway:"http://127.0.0.1:3425"}});
if(q=="/api/library")return j(lib);if(q=="/api/library/check/servers")return j({"open-design":{warns:1,notes:0,kinds:["hidden"]}});
if(q=="/api/library/mcp/check")return j({servers:Object.fromEntries(r.request().postDataJSON().names.map(n=>[n,{state:"ok",tools:tools[n],toolList:[{name:"x",description:"y"}]}]))});
if(q=="/api/usage/mcp"){const z=[0,0,0,0,0,0,0];return j({period:"7d",starts:z.map((_,i)=>new Date(Date.now()-i*864e5).toISOString()).reverse(),bucket:"day",until:new Date().toISOString(),calls:79,failed:0,p50:1,p95:1,series:z,failed_series:z,prev_calls:0,prev_failed:0,agents:[],failures:[],servers:Object.entries(calls).map(([name,s])=>({name,calls:s.reduce((a,b)=>a+b),failed:0,p50:1,p95:1,series:s,failed_series:z,tools:[]}))})}
if(q=="/api/plugins")return j({plugins:[]});if(q=="/api/usage/quotas")return j([]);if(q=="/api/groups")return j({groups:[]});if(q=="/api/providers")return j({providers:[],gateway:{running:true}});
if(q.startsWith("/api/"))return j({});
const f=path.join(assets,q=="/"?"index.html":q);try{await r.fulfill({body:await fs.readFile(f),contentType:{".html":"text/html",".js":"text/javascript",".css":"text/css",".svg":"image/svg+xml",".png":"image/png"}[path.extname(f)]})}catch{r.fulfill({status:404,body:""})}};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": the MCP servers' rows line up", async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL || "chromium" }));
    t.after(() => browser.close());
    for (const lang of ["en", "zh"]) for (const width of [760, 920, 921, 960, 1250]) {
      await t.test(`${lang} ${width}px`, async () => {
        const ctx = await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" });
        const page = await ctx.newPage(), errors = [];
        page.setDefaultTimeout(10000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.addInitScript(() => { localStorage.setItem("magpie.libTab", "mcp"); localStorage.setItem("magpie.mcpPart", "servers"); });
        await page.route("**/*", answer(lang));
        await page.goto("http://magpie.test/?mode=window");
        await page.locator('button[data-view="library"]').click();
        for (const s of servers) await page.locator(`.lib-health.has-list[data-server="${s.name}"]`).waitFor();
        await page.locator(".lib-server .lib-scantag").waitFor();
        await page.locator('.lib-calls[data-server="surge"]').waitFor();
        await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
        const bad = await page.evaluate(() => {
          const out = [], at = {}, heights = [];
          for (const r of document.querySelectorAll("#view-library .lib-server")) {
            const n = r.dataset.server, b = r.getBoundingClientRect();
            heights.push(b.height);
            for (const c of r.children) if (c.getClientRects().length && c.getBoundingClientRect().right > b.right - 8) out.push(`${n}: ${c.className} passes the row's edge`);
            for (const x of [".lib-test", ".lib-ag.all", ".lib-switch"]) (at[x] ||= []).push(r.querySelector(x).getBoundingClientRect().left);
            const name = r.querySelector(".name");
            if (name.scrollWidth > name.clientWidth + 1) out.push(n + ": the name is cut");
            const who = r.querySelector(".who").getBoundingClientRect();
            for (const g of r.querySelectorAll(".lib-tag")) if (g.scrollWidth > g.clientWidth + 1 || g.getBoundingClientRect().right > who.right + 1) out.push(`${n}: "${g.textContent}" is cut`);
          }
          const apart = (xs) => Math.max(...xs) - Math.min(...xs);
          if (apart(heights) > 1.5) out.push("rows are " + heights.join(", ") + "px high");
          for (const [x, xs] of Object.entries(at)) if (apart(xs) > 1) out.push(`${x} starts at ${xs.join(", ")}`);
          return out;
        });
        assert.deepEqual(bad, []);
        assert.deepEqual(errors, []);
        await ctx.close();
      });
    }
  });
}
