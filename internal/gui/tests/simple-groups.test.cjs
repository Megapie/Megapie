const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ROUTING_ASSETS || path.join(__dirname, "../assets"));

function serve(lang, theme, web, posts) {
  const state = {agents:[], profiles:[], settings:{lang,theme}};
  const g = {id:"auto-qwen",name:"Qwen",ref:"auto/qwen",members:["a/qwen","b/qwen"],routing:"order",context:256000,output:32000,disabled:true,ready:true,
    memberInfo:[{id:"a/qwen",name:"Spark A"},{id:"b/qwen",name:"Spark B"}]};
  const other = {...g, id:"auto-deepseek", ref:"auto/deepseek", name:"DeepSeek", members:["a/deepseek","b/deepseek"], memberInfo:[]};
  const groups = () => ({models:[],groups:g.disabled ? [other,g] : [g,other],pools:[{provider:"a",name:"Spark A",kind:"account",who:["one","two"]}]});
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"${theme}",web:${web}};` });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {}); // nothing more comes
      return json({ mine: true, now: new Date().toISOString(), seq: 1, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json(groups());

    if (url.pathname === "/api/groups/save") {
      const v=r.request().postDataJSON();
      posts.push(v);
      if (v.on !== undefined) g.disabled=!v.on;
      if (v.routing != null) g.routing=v.routing;
      if (v.members) { g.off=g.members.filter(m=>!v.members.includes(m)); g.members=[...v.members,...g.off]; }
      return json(groups());
    }
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file), contentType });
  };
}

async function open(t, engine, { lang, theme = "light", web = true, width = 1100 }) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  t.after(() => browser.close());
  const page = await (await browser.newContext({ viewport: { width, height: 700 } })).newPage();
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [], posts = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", serve(lang, theme, web, posts));
  await page.goto("http://magpie.test/?view=groups");

  return {page, errors, posts};
}

for (const engine of ["chromium","webkit"]) for (const lang of ["en","zh"]) test("Same model groups and independent account routing in "+lang+" / "+engine, async t => {
  const {page,errors,posts}=await open(t,engine,{lang,width:lang==="zh"?420:760});
  const view=page.locator("#view-groups");
  await view.getByText("Qwen",{exact:true}).first().waitFor();
  const group=view.locator('.rt-group[data-id="auto-qwen"]');
  const toggle=group.getByRole("switch");
  await toggle.hover();
  const start=await toggle.boundingBox();
  assert.doesNotMatch(await view.innerText(),/Advanced|高级设置|New group|手动创建|Speed first|速度优先|Stays|每个成员都忙/);
  await group.getByRole("switch").first().click();
  await group.locator('[role=switch][aria-checked=true]').first().waitFor();
  assert.equal((await toggle.boundingBox()).y,start.y,"the switch should stay under the pointer");
  assert.deepEqual(posts[0],{id:"auto-qwen",on:true});
  await group.getByText("Qwen",{exact:true}).first().click();
  await group.getByText("auto/qwen",{exact:true}).waitFor();
  await page.waitForFunction(()=>!document.querySelector(".sg-details").getAnimations().length); // open
  assert.match(await group.innerText(),/256K/i);
  assert.equal(await group.locator(".opt").count(),3);
  assert.match(await group.locator("label").first().innerText(),lang==="zh"?/2 个账号 · 额度优先/:/2 accounts · Quota first/);
  await group.getByText(lang==="zh"?"轮流":"In turn",{exact:true}).click();
  await group.locator(".opt.on").filter({hasText:lang==="zh"?"轮流":"In turn"}).waitFor();
  assert.deepEqual(posts[1],{id:"auto-qwen",routing:"rotate"});
  const before=await group.locator("label").last().innerText();
  await group.getByText("↑",{exact:true}).last().click();
  await page.waitForFunction(name=>document.querySelector(".rt-group .sg-line label")?.innerText===name,before);
  assert.deepEqual(posts[2],{id:"auto-qwen",members:["b/qwen","a/qwen"]});
  await group.getByRole("checkbox").last().uncheck();
  await page.waitForFunction(()=>document.querySelectorAll(".rt-group input:checked").length===1);
  assert.deepEqual(posts[3],{id:"auto-qwen",members:["b/qwen"]});
  assert.equal(await view.locator(".rt-pool .opt").count(),3);
  assert.equal(await view.evaluate(e=>e.scrollWidth<=e.clientWidth+1),true);
  assert.deepEqual(errors,[]);
});

// each circle as it lights: the row's letter and the account's number, x
// when it refused the turn, ! when it was left before being asked
const watchPips = (page) => page.evaluate(() => {
  window.lit = [];
  const seen = new WeakMap();
  new MutationObserver((records) => {
    for (const { target: e } of records) {
      if (!e.classList?.contains("sg-pip")) continue;
      const now = e.classList.contains("limited") ? "x" : e.classList.contains("spent") ? "!" : e.classList.contains("on") ? "" : null;
      if (now === (seen.has(e) ? seen.get(e) : null)) continue;
      seen.set(e, now);
      if (now !== null) lit.push("AB"[[...document.querySelectorAll(".sg-line")].indexOf(e.closest(".sg-line"))] + e.querySelector("b").textContent + now);
    }
  }).observe(document.body, { subtree: true, attributes: true, attributeFilter: ["class"] });
});

for (const engine of ["chromium","webkit"]) test("An open group plays its own accounts' routes and says what its strategy does / "+engine, async t => {
  const zh = engine === "webkit";
  const {page,errors,posts}=await open(t,engine,{lang:zh?"zh":"en",width:zh?390:1000});
  await page.emulateMedia({reducedMotion:"no-preference"});
  const day=864e5, at=(n)=>new Date(Date.now()+n*day).toISOString();
  const seat=(member,n,resets)=>({member,n,user:member+n+"@x.com",resets:at(resets)});
  // the gateway's order: in order, a's own strategy still picks its soonest
  const plan=[seat("a/qwen",2,2),seat("a/qwen",1,5),seat("b/qwen",1,6),seat("b/qwen",2,6)];
  const g={id:"auto-qwen",name:"Qwen",ref:"auto/qwen",members:["a/qwen","b/qwen"],routing:"",ready:true,plan,
    memberInfo:[{id:"a/qwen",name:"Spark A"},{id:"b/qwen",name:"Spark B"}]};
  const groups=()=>({groups:[g],pools:[{provider:"a",name:"Spark A",kind:"account",who:["1","2"]},{provider:"b",name:"Spark B",kind:"account",who:["1","2"],routing:"rotate"}]});
  await page.route("**/api/groups",r=>r.fulfill({json:groups()}));
  await page.route("**/api/groups/save",r=>{g.routing=r.request().postDataJSON().routing;return r.fulfill({json:groups()});});
  await page.reload();
  const group=page.locator('.rt-group[data-id="auto-qwen"]');
  await group.waitFor();
  assert.equal(await page.getByRole("button",{name:/路由示例|Routing example/}).count(),0);
  await watchPips(page);
  const took=(...rows)=>rows.map(r=>!r.length?"":(zh?"第 "+r.join("、")+" 轮":"Turn "+r.join(", ")));
  const played=async(expected,...rows)=>{
    await page.waitForFunction(n=>lit.length>=n&&!document.querySelector(".sg-flow .ps-dot"),expected.split(" ").length,{timeout:20000});
    assert.equal(await page.evaluate(()=>lit.splice(0).join(" ")),expected);
    assert.deepEqual(await group.locator(".sg-took").allInnerTexts(),took(...rows));
  };
  // quota first: the soonest reset, kept, and left before it refuses
  await group.locator(".sg-title").click();
  await group.getByText(zh?"快用完":"nearly used up",{exact:true}).first().waitFor();
  await played("A2 A2! A1 A1! B1",[1,2,3],[4]);
  assert.equal(await group.locator(".ps-wire").first().evaluate(e=>getComputedStyle(e).stroke!=="none" && e.getTotalLength()>0),true);
  assert.equal(await group.locator(".ps-wires").evaluate(e=>getComputedStyle(e).pointerEvents),"none");
  // the turns were made up: the accounts say their own quota again
  const quota=zh?["1\n5 天后重置","2\n2 天后重置"]:["1\nresets in 5d","2\nresets in 2d"];
  assert.deepEqual((await group.locator(".sg-pips").first().locator(".sg-pip").allInnerTexts()).map(s=>s.replace(/\s*\n\s*/g,"\n")),quota);
  const how=await group.locator(".sg-how").innerText();
assert.match(how,zh?/同一对话尽量沿用原账号/:/Keep the same account for the conversation/);
assert.match(how,zh?/确认账号额度耗尽、回复尚未开始.*组内换一次账号.*其他错误直接返回给客户端/:/Only confirmed account quota exhaustion.*once, before the reply starts.*All other errors go to the client/);
  await group.locator('[data-seg="order"]').click();
  await played("A2",[1,2,3,4],[]);
  await group.locator('[data-seg="rotate"]').click();
  await played("A2 B1 A2! A1 B2",[1,3],[2,4]);
  // read again, it stays where it ended; with motion reduced it never moves
  await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
  await page.waitForResponse(r=>r.url().endsWith("/api/groups"));
  await page.waitForFunction(()=>document.querySelectorAll(".sg-pip.used").length===4);
  assert.equal(await group.locator(".ps-dot").count(),0);
  await page.emulateMedia({reducedMotion:"reduce"});
  await group.getByRole("button",{name:zh?"重放":"Replay"}).click();
  assert.equal(await group.locator(".ps-dot").count(),0);
  assert.deepEqual(await group.locator(".sg-took").allInnerTexts(),took([1,3],[2,4]));
  assert.equal(await group.evaluate(e=>[e,...e.querySelectorAll(".sg-flow,.sg-line,.sg-details")].every(n=>n.scrollWidth<=n.clientWidth+1)),true);
  assert.deepEqual(posts,[]);
  assert.deepEqual(errors,[]);
});

for (const engine of ["chromium","webkit"]) test("A ticked provider the gateway won't use says why / "+engine, async t => {
  const {page,errors}=await open(t,engine,{lang:"zh"});
  const g={id:"auto-qwen",name:"Qwen",ref:"auto/qwen",members:["a/qwen","b/qwen","c/qwen"],routing:"order",ready:true,plan:[{member:"a/qwen",n:1}],
    memberInfo:[{id:"a/qwen",name:"Spark A"},{id:"b/qwen",name:"Spark B",off:true},{id:"c/qwen",name:"Spark C"}]};
  await page.route("**/api/groups",r=>r.fulfill({json:{groups:[g],pools:[]}}));
  await page.reload();
  await page.locator(".sg-title").click();
  await page.getByText("已关闭",{exact:true}).waitFor();
  await page.waitForFunction(()=>!document.querySelector(".sg-details").getAnimations().length);
  assert.deepEqual((await page.locator(".sg-took").allInnerTexts()).slice(1),["已关闭","当前不可用"]);
  assert.equal(await page.locator(".sg-flow .ps-wire").count(),1);
  assert.deepEqual(errors,[]);
});

for (const engine of ["chromium","webkit"]) test("A press the window's focus lands in still opens the group / "+engine, async t => {
  const {page,errors}=await open(t,engine,{lang:"en"});
  const group=page.locator('.rt-group[data-id="auto-qwen"]');
  const at=await group.locator(".sg-title").boundingBox();
  await page.mouse.move(at.x+at.width/2,at.y+at.height/2);
  await page.mouse.down();
  // clicked from another app, the window reads the groups again mid-press
  const read=page.waitForResponse(r=>r.url().endsWith("/api/groups"));
  await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
  await (await read).finished();
  await page.evaluate(()=>new Promise(r=>requestAnimationFrame(()=>setTimeout(r))));
  await page.mouse.up();
  await group.getByText("auto/qwen",{exact:true}).waitFor();
  // released, the list is read into the page again
  await page.route("**/api/groups",r=>r.fulfill({json:{groups:[],pools:[]}}));
  await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
  await page.locator(".sg-empty").waitFor();
  assert.deepEqual(errors,[]);
});

test("A failed group save in chromium leaves the switch in place and the details open", async t => {
  const {page,errors}=await open(t,"chromium",{lang:"en"});
  const group=page.locator('.rt-group[data-id="auto-qwen"]');
  await group.getByText("Qwen",{exact:true}).click();
  const toggle=group.getByRole("switch");
  const start=await toggle.boundingBox();
  await page.route("**/api/groups/save", r=>r.fulfill({status:400,json:{error:"Group changed"}}));
  const saved=page.waitForResponse(r=>r.url().endsWith("/api/groups/save"));
  await toggle.click();
  await saved;
  await page.getByText("Group changed",{exact:false}).first().waitFor();
  assert.equal(await toggle.getAttribute("aria-checked"),"false");
  assert.equal((await toggle.boundingBox()).y,start.y);
  assert.equal(await group.getByRole("checkbox").count(),2);
  assert.deepEqual(errors,[]);
});

test("Keyboard toggles keep focus on the same model in chromium", async t => {
  const {page,posts}=await open(t,"chromium",{lang:"en"});
  const toggle=page.getByRole("switch",{name:"Qwen",exact:true});
  await toggle.focus();
  for (const on of [true,false]) {
    await page.keyboard.press("Space");
    await page.locator('.rt-group[data-id="auto-qwen"] [role=switch][aria-checked='+on+']').waitFor();
    assert.equal(await toggle.evaluate(e=>e===document.activeElement),true);
    assert.deepEqual(posts.at(-1),{id:"auto-qwen",on});
  }
});
