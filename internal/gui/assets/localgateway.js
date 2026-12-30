// Settings › Models › Replies' Concise output (#8530): only the final answer
// is asked to be shorter; model, route, reasoning and provider parameters
// stay as the agent and user set them. The core Settings page draws the row
// before ours, and app.js calls this wrapper after each redraw.
const renderRepliesWithoutConcise = renderReplies;
renderReplies = function (s, keep) {
  renderRepliesWithoutConcise(s, keep);
  const after = $("#replyModelRow");
  if (!after) return;
  after.after(segRow("conciseOutputRow", t("Concise output"),
    t("Ask for a shorter final answer without changing the model, route, reasoning or provider settings"),
    [["off", t("Off")], ["on", t("On")]], s.conciseOutput ? "on" : "off",
    (v) => savePrefs({ ...keep, conciseOutput: v === "on" })));
};

function gatewayAddressRow(url, protocol, onProtocol, { picker, warning } = {}) {
  const row = el("div", "row pref lan-address-row");
  const who = el("div", "who");
  who.append(el("div", "name", t("Address")));
  if (warning) who.append(el("div", "sub", warning));
  const controls = el("div", "lan-address-controls"), copy = el("span", "lan-copy");
  const base = (u) => protocol === "openai" ? u + "/v1" : u;
  const text = picker ? el("span", "lan-url") : el("code", "lan-address-text");
  const address = picker ? picker(base, text) : text;
  const update = () => {
    const value = base(url);
    address.title = value;
    text.textContent = value;
    const label = protocol === "openai" ? "OpenAI" : "Anthropic";
    const what = t("{label} address", { label });
    const button = copyBtn(value, what, t("Copied {label} address", { label }));
    button.ariaLabel = t("Copy") + " " + what;
    copy.replaceChildren(button);
  };
  controls.append(segs([["openai", "OpenAI"], ["anthropic", "Anthropic"]], protocol,
    (v) => { protocol = v; onProtocol(v); update(); }), address, copy);
  row.append(who, controls);
  update();
  return row;
}

// renderPort: the gateway's address on this computer (Magic_zero on Discord:
// 3425 taken by another program, or one easier to tell apart). Only its
// port, 1024 up, is typed here; magpie moves its gateway there and every
// agent it connected with it, or says why it can't (another program has
// it). MAGPIE_ADDR, a whole host:port, comes first and the field shows it,
// off, the row titled an address then (Chicring on Discord: the row was
// titled a port while it showed one).
let localProtocol = "openai";
let portDraft = { value: null, err: "" };
// portSays is the gateway's word on a port it couldn't take, in the page's
// language: it says the port, so it is matched rather than looked up
function portSays(m) {
  let x;
  if ((x = /^port (\d+) is the gateway's/.exec(m))) return t("The MegaPie gateway uses port {p}. Choose another sharing port.", { p: x[1] });
  if ((x = /^port (\d+) is in use by another program/.exec(m))) return t("Port {p} is in use by another program: pick another one", { p: x[1] });
  if ((x = /^port (\d+) is reserved by Windows/.exec(m))) return t("Windows reserves port {p} for Hyper-V, WSL or Docker: pick another one", { p: x[1] });
  if ((x = /^another MegaPie serves the gateway at (\S+):/.exec(m))) return t("Another MegaPie serves the gateway at {url}: set its port there, or quit it first", { url: x[1] });
  if (/from 1024 to 65535/.test(m)) return t("A port is a number from 1024 to 65535");
  return t(m);
}
function renderPort(s) {
  const box = $("#portList");
  const r = el("div", "row pref port-row");
  const who = el("div", "who");
  // a port is all that is typed here, so it is called one; MAGPIE_ADDR's
  // whole host:port is an address (the owner, 11-12: the row titled an
  // address over a field that takes 3425)
  const title = t(s.addrEnv ? "Gateway address" : "Gateway port");
  who.append(el("div", "name", title));
  const sub = el("div", "sub");
  const d = portDraft;
  const now = s.addrEnv ? "" : String(s.port || 3425);
  const field = input(d.value ?? now, "3425");
  field.className = "words gateway-port";
  field.inputMode = "numeric";
  field.setAttribute("aria-label", title);
  const save = el("button", "text", t("Apply"));
  if (s.addrEnv) {
    field.value = s.addrEnv;
    field.disabled = save.disabled = true;
    sub.textContent = t("MAGPIE_ADDR={addr} sets the gateway’s whole address, host:port: unset it to set the port here", { addr: s.addrEnv });
  } else if (d.err) {
    sub.textContent = d.err;
    sub.classList.add("err");
  } else sub.textContent = t("Choose a port from 1024 to 65535. Connected agents move with it. Set MAGPIE_ADDR=host:port to specify the full address.");
  who.append(sub);
  save.onclick = () => {
    const p = Number(field.value.trim());
    if (!Number.isInteger(p) || p < 1024 || p > 65535) {
      d.value = field.value; d.err = t("A port is a number from 1024 to 65535");
      return renderPort(s);
    }
    if (p === (s.port || 3425)) { d.value = null; d.err = ""; return renderPort(s); }
    save.disabled = true;
    writingPrefs(api("settings/port", { port: p }).then((res) => res.settings && (prefs = res.settings, res)))
      .then((res) => {
        portDraft = { value: null, err: "" };
        const n = res.port?.moved?.length || 0;
        if (res.port?.error) status(res.port.error, "err");
        else status(n ? t("Gateway on port {p}; {n} agents moved with it", { p, n }) : t("Gateway on port {p}", { p }), "ok", 2500);
        if (res.settings?.gateway) providersEarly = null;
        if (providers) loadProviders().catch(() => {});
        renderSettings();
      })
      .catch((e) => { d.value = field.value; d.err = portSays(e.message); status(d.err, "err"); renderSettings(); });
  };
  field.oninput = () => { d.value = field.value; };
  field.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") save.onclick(); if (e.key === "Escape") { portDraft = { value: null, err: "" }; renderPort(s); } };
  const val = el("div", "val");
  val.append(field, save);
  r.append(who, val);
  const rows = [r];
  if (s.gateway) rows.unshift(gatewayAddressRow(s.gateway, localProtocol, (v) => { localProtocol = v; }));
  box.replaceChildren(...rows);
}

// renderBareIds: Model ids without the provider (settings.bareModelIDs,
// love1sbug on X, moving from CLIProxyAPI): the gateway's /v1/models
// lists each model by its own id as well, gpt-5.6-sol beside
// codex/gpt-5.6-sol. Only lists it by that id alone, in place of the
// provider/model ids it stands for (settings.bareModelIDsOnly, qQianye on
// X: a Docker magpie's client listed every model twice, and a gateway has
// no Agents page to pick models on). Posted on its own; off by default.
function renderBareIds(s) {
  renderBusyLoad(s); // Models › Routing's row
  renderContextCap(s);
  const now = !s.bareModelIDs ? "off" : s.bareModelIDsOnly ? "only" : "on";
  $("#bareIdsSegs").replaceChildren(segs([["off", t("Off")], ["on", t("On")], ["only", t("Only")]], now, (v) =>
    writingPrefs(api("settings/bare-ids", { on: v !== "off", only: v === "only" })).then((ns) => { prefs = state.settings = ns; renderSettings(); })
      .catch((e) => { status(t(e.message), "err"); renderSettings(); })));
}

// renderBusyLoad, in Settings › Models › Routing with the other rows on
// where a request goes: the load past which a model its plugin says is busy
// (magpie.load) goes behind the others (settings.BusyLoad, axelburks on
// Discord). Custom… opens a field for any other number, 1 to 9999, which
// is then shown as its own choice; Enter or Apply saves it, Escape closes
let busyDraft = null;
const BUSY_CUSTOM = -1;
function renderBusyLoad(s) {
  const at = s.busyLoad || 0, sub = $("#busyLoadRow .sub"), d = busyDraft;
  const put = (n) => writingPrefs(api("settings/busy-load", { at: n })).then((ns) => { busyDraft = null; prefs = state.settings = ns; renderSettings(); })
    .catch((e) => { status(t(e.message), "err"); renderSettings(); });
  sub.dataset.en ??= sub.textContent; // its English, as translateStatic keeps it
  sub.classList.toggle("err", !!d?.err);
  sub.textContent = d ? d.err || t("A load is in percent, as the plugin reports it: 100 is all its vendor serves at once, and past 100 requests queue (200 is twice that). Type 1 to 9999") : t(sub.dataset.en);
  if (d) {
    const field = input(d.value, "150");
    field.className = "words busy-load-at";
    field.style.cssText = "width:84px;flex:none";
    field.inputMode = "numeric";
    field.setAttribute("aria-label", t("Busy models last"));
    const save = el("button", "text", t("Apply")), no = el("button", "text", t("Cancel"));
    const close = () => { busyDraft = null; renderBusyLoad(s); };
    save.onclick = () => {
      const v = field.value.trim(), n = Number(v);
      if (!/^\d+$/.test(v) || n < 1 || n > 9999) { busyDraft = { value: field.value, err: t("Type a whole number from 1 to 9999") }; renderBusyLoad(s); return $("#busyLoadRow .busy-load-at").focus(NO_SCROLL); }
      save.disabled = true;
      put(n);
    };
    no.onclick = close;
    field.oninput = () => { d.value = field.value; };
    field.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") save.onclick(); if (e.key === "Escape") close(); };
    const val = el("div", "val");
    val.append(field, save, no);
    return $("#busyLoadSegs").replaceChildren(val);
  }
  const opts = [0, 50, 70, 80, 90];
  if (!opts.includes(at)) opts.push(at);
  opts.sort((a, b) => a - b);
  $("#busyLoadSegs").replaceChildren(segs([...opts.map((n) => [n, n ? t("Over {n}%", { n }) : t("Off")]), [BUSY_CUSTOM, t("Custom…")]], at, (n) => {
    if (n !== BUSY_CUSTOM) return put(n);
    busyDraft = { value: [0, 50, 70, 80, 90].includes(at) ? "" : String(at), err: "" };
    renderBusyLoad(s);
    $("#busyLoadRow .busy-load-at").focus(NO_SCROLL);
  }));
}

// renderContextCap: one longest context for every model (settings.ContextCap,
// WJaunita45604 on X). A window a model or its provider has set itself wins;
// empty or "off" takes the cap away.
function renderContextCap(s) {
  const field = input(s.contextCap ? contextsText({ "*": s.contextCap }) : "", t("None"));
  field.className = "words context-cap";
  field.style.cssText = "width:96px;flex:none";
  field.setAttribute("aria-label", t("Longest context"));
  const save = () => {
    const v = field.value.trim().toLowerCase();
    let at = 0;
    if (v && v !== "off") {
      const r = parseContexts(v);
      if (r.error || !r.map["*"]) { status(t("Longest context: {v} is not a number of tokens like 272k", { v: field.value }), "err"); return renderContextCap(s); }
      at = r.map["*"];
    }
    if (at === (s.contextCap || 0)) return renderContextCap(s);
    writingPrefs(api("settings/context-cap", { at })).then((ns) => { prefs = state.settings = ns; renderSettings(); })
      .catch((e) => { status(t(e.message), "err"); renderSettings(); });
  };
  field.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") field.blur(); if (e.key === "Escape") { field.value = s.contextCap ? contextsText({ "*": s.contextCap }) : ""; field.blur(); } };
  field.onchange = save;
  // which windows it holds: only models with none of the user's own, or
  // every model (the shorter of the two is told; settings.ContextCapAll)
  const mode = el("button", "proto pick context-cap-mode");
  mode.type = "button";
  mode.setAttribute("aria-label", t("Longest context holds"));
  mode.replaceChildren(el("span", "", t(s.contextCapAll ? "Every model" : "Models without their own")), svg(CHEV, 11, 1.6));
  mode.onclick = (e) => {
    e.stopPropagation();
    if (mode.classList.contains("open")) return closeProtoMenu();
    openProtoMenu(mode, [{ v: "own", name: t("Models without their own") }, { v: "all", name: t("Every model") }], s.contextCapAll ? "all" : "own",
      (v) => { if ((v === "all") === !!s.contextCapAll) return; writingPrefs(api("settings/context-cap-mode", { all: v === "all" })).then((ns) => { prefs = state.settings = ns; renderSettings(); }).catch((er) => { status(t(er.message), "err"); renderSettings(); }); },
      "Longest context holds", "context-cap-menu");
  };
  const box = el("div", "");
  box.style.cssText = "display:flex;gap:8px;align-items:center;justify-content:flex-end";
  box.append(mode, field);
  $("#contextCapVal").replaceChildren(box);
}

function renderKeyHere(s) {
  const list = $("#localKeyList");
  if (!list) return;
  const was = list.querySelector(".keyhere-row");
  const r = el("div", "row pref keyhere-row");
  const who = el("div", "who");
  who.append(el("div", "name", t("Require a key on this computer")));
  const val = el("div", "val");
  val.append(segs([["off", t("Off")], ["on", t("On")]], s.localKey ? "on" : "off", (v) =>
    writingPrefs(api("settings/localkey", { on: v === "on" })).then((ns) => {
      prefs = ns;
      renderSettings();
      if (ns.rekeyed) status(ns.rekeyed, "err");
    }).catch((e) => { status(t(e.message), "err"); renderSettings(); })));
  r.append(who, val);
  was?.remove();
  list.append(r);
}

// Only a tab opened by the tray may manage shared links.
let webPageState = null, webPagePort = null;
function renderWebPage(asked) {
  const head = $("#webPageHead"), box = $("#webPageList");
  if (!box) return;
  head.hidden = box.hidden = !desktop;
  // in a browser on the page, its passkeys stand in its place (passkeys.js)
  if (!desktop) {
    if (!asked) window.renderPasskeys ? renderPasskeys() : import(new URL("passkeys.js", document.baseURI).href).then(() => renderPasskeys(), () => {});
    return;
  }
  if (!asked) api("web-page").then((r) => { webPageState = r; renderWebPage(true); }).catch(() => {});
  const s = webPageState;
  if (!s) return;
  const set = (body) => writingPrefs(api("web-page", body))
    .then((r) => {
      if (r.next) return location.replace(r.next);
      webPageState = r; webPagePort = null; renderWebPage(true);
    })
    .catch((e) => { status(portSays(e.message), "err"); webPagePort = null; renderWebPage(true); });
  const rows = [];
  const row = (name, sub, ...tools) => {
    const r = el("div", "row pref");
    const who = el("div", "who");
    who.append(el("div", "name", name));
    if (sub) who.append(sub instanceof Node ? sub : el("div", "sub", sub));
    const val = el("div", "val");
    val.append(...tools);
    r.append(who, val);
    rows.push(r);
    return r;
  };
  row(t("Share this page"),
    t("The tray signs you in automatically. Use the sharing link to sign in elsewhere. For a tunnel, use http://127.0.0.1:{port}.", { port: s.port }),
    segs([["", t("Off")], ["local", t("This computer")], ["lan", t("Local network")]], s.mode || "", (mode) => set({ mode }))).classList.add("web-page-mode");
  if (s.mode) {
    const why = s.error ? el("div", "sub err", portSays(s.error))
      : el("div", "sub say", s.serving ? t("Served; anyone with this link can change every setting") : t("Starting…"));
    const links = [s.link, ...(s.mode === "lan" ? s.network || [] : [])].filter(Boolean);
    const box2 = el("div", "web-page-links");
    for (const l of links) {
      const line = el("span", "web-page-link");
      line.append(el("code", "", l.replace(/\?k=.*/, "?k=…")), copyBtn(l, t("Link"), t("Copied")));
      box2.append(line);
    }
    const rekey = el("button", "text", t("New key"));
    rekey.onclick = () => set({ newKey: true });
    row(t("Link"), why, box2, rekey).classList.add("web-page-link-row");
    const field = input(webPagePort ?? String(s.port), "3430");
    field.className = "words gateway-port";
    field.inputMode = "numeric";
    field.setAttribute("aria-label", t("Port"));
    const save = el("button", "text", t("Apply"));
    save.onclick = () => {
      const p = Number(field.value.trim());
      if (!Number.isInteger(p) || p < 1024 || p > 65535) return status(t("A port is a number from 1024 to 65535"), "err");
      set({ port: p });
    };
    field.oninput = () => { webPagePort = field.value; };
    field.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") save.onclick(); };
    row(t("Port"), "", field, save);
    if (s.mode === "lan" && !s.tls) {
      const r = row(t("Not encrypted"), t("Other computers reach the page over plain HTTP, so anyone on this network can read its key: on a network you don’t trust, keep it on This computer and reach it through a tunnel"));
      r.classList.add("web-page-warn");
    }
  }
  box.replaceChildren(...rows);
}

function renderLocalGateway(s) {
  renderPort(s);
  renderKeyHere(s);
  renderBareIds(s);
  renderWebPage();
}
