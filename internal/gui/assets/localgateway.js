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

// restShown: a rest in force, or a rate limit or quota whose rest ended
// before the limit did (r.notice, gateway.LimitNotice, @eachg0 on X):
// shown till the time the vendor named, or, with none, till the gateway
// drops it once the account or key answers again
const restShown = (r) => !!r && (r.notice && !(Date.parse(r.until) > 0) || new Date(r.until) > Date.now());
// a rest's line: why, till when, the vendor's words, Try now (#1869). A
// notice says when the limit resets, or since when, and has no Try now:
// nothing rests. The chip is the line (canlee886 on X, 12-04: agy's
// "Third-party quota reached. Please switch to Gemini models…" beside
// each model's chip made the account's row tall): the vendor's words, what
// the rest means and what Try now does are its .hint lines, which rest
// out of sight where there is hover and settingshints.js shows whole in
// its card (.hint-row); a touch screen keeps the vendor's words in place.
// An account its vendor disabled for its terms (by "disabled", Rest.Vendor)
// says so, with no time: it is out until Check again or Remove (canlee886
// on X: one of two agy accounts banned, and no row said which). A ChatGPT
// API account OpenAI won't let share its plan (by "ineligible") says that
// the same way, with Add as ChatGPT: the way that account works (zyh6036
// on X). One that doesn't rest but refused a conversation, which the gateway
// keeps from it for now (by "conversation", IAn2018cs on X), says till when.
function restLineOf(r, model, title, name, lifted) {
  const e = Date.parse(r.until) > 0, why = (r.status ? r.status + " " : "") + t(keyFail(r)), time = restBack(r.notice && !e ? r.at : r.until), nope = r.by === "ineligible" && !r.notice, off = r.by === "disabled" && !r.notice || nope, conv = r.by === "conversation", many = r.conversations > 1;
  const s = el("span", "key-rest" + (off ? " off" : ""), conv ? t(many ? "{vendor} refused {n} conversations, retry after {time}" : "{vendor} refused a conversation, retry after {time}", { vendor: r.vendor, n: r.conversations, time }) : nope ? t("Not eligible for subscription sharing") : off ? t("Disabled by {vendor}", { vendor: r.vendor || t("the vendor") }) : r.notice ? (model ? model + " " : "") + t(e ? "{why} · resets at {time}" : "{why} since {time}", { why, time }) : (model ? t("{model} resting · {why} · back at {time}", { model, why, time }) : t("Resting · {why} · back at {time}", { why, time })) + (r.probed ? " · " + t("checked in the background, back as soon as it answers") : ""));
  if (off) title = nope ? t("The gateway leaves this account out until you check it again or remove it.") : t("The gateway leaves this account out until you check it again or remove it. Appeal with {vendor} first.", { vendor: r.vendor || t("the vendor") });
  if (conv) title = t(many ? "Until then those conversations go to other accounts and providers. Every other conversation still uses this one." : "Until then that conversation goes to other accounts and providers. Every other conversation still uses this one.");
  const go = el("button", "text key-unrest", t(off ? "Check again" : "Try now"));
  go.onclick = async (e) => {
    e.stopPropagation();
    go.classList.add("busy");
    try {
      await api("gateway/unrest", { key: r.key });
      lifted();
      renderProviders();
      status(t("{key} is asked again from the next request", { key: name }), "ok");
    } catch (err) { go.classList.remove("busy"); statusErr(err); }
  };
  // its .hint lines: .key-rest-said, then .key-rest-why (what the rest
  // means, and what Try now does)
  const line = el("div", "key-rest-line hint-row", s), add = (c, x) => line.append(el("span", "hint key-rest-" + c, x));
  // the vendor's words, magpie's hint after them in the reader's language
  if (r.error) add("said", tHint(r.error));
  add("why", r.notice ? t(e ? "The gateway asks it again; this shows until the limit resets" : "The gateway asks it again; this shows until a request on it is answered") : title);
  // a key reaches the card: a notice has no Try now to stop on
  if (r.notice) s.tabIndex = 0;
  else line.append(go), add("why", t(off ? "The next request asks it again. Refused again, it stays out." : conv ? many ? "Used again from those conversations' next requests" : "Used again from that conversation's next request" : "Ends the rest: the next request asks it again. Refused again, it rests again."));
  if (nope) {
    const as = el("button", "text key-as-chatgpt", t("Add as ChatGPT"));
    as.onclick = (e) => { e.stopPropagation(); pluginSignIn("codex", e); };
    line.append(as);
  }
  return line;
}

const accountRestLines = (p, user) => {
  const u = String(user).toLowerCase(), rs = p.accountRests?.[u] || [];
  return rs.filter(restShown).map((r) => restLineOf(r, r.model, r.model ? t("Until then {model} goes to another account; its other models are used as before", { model: r.model }) : t("The gateway passes this account over until then, and tries the next one"), r.model ? r.model + " · " + shownText(p, user) : shownText(p, user), () => p.accountRests[u] = rs.filter((x) => x !== r)));
};

// accountRestsRead: p's rests again, once user's usage has been read and
// the row says one: a 429 that reading ended goes from the row with it
const accountRestsRead = async (p, user) => {
  if (!p?.accountRests?.[String(user).toLowerCase()]) return;
  const next = (await api("providers").catch(() => null))?.providers?.find((x) => x.id === p.id), shown = next && provById(p.id);
  if (shown) shown.accountRests = next.accountRests;
};

// a key's rest, worded as the Routing page words a failure
const KEY_FAIL = { rate: "rate limited", credit: "out of credit", quota: "quota used up", other: "failed", auth: "sign-in required", verify: "needs verification", refused: "refused (safety filter)", proxy: "proxy not reachable", slow: "slow to start", suspended: "suspended by the vendor", restricted: "restricted by the vendor", overloaded: "servers overloaded" };
// Rest.Rate: the vendor called it a rate limit; Rest.By "overloaded":
// the vendor's servers were too busy, not the account (DongMou85990 on X)
const keyFail = (r) => r.why === "quota" && r.rate ? KEY_FAIL.rate : r.why === "other" && r.by === "overloaded" ? KEY_FAIL.overloaded : KEY_FAIL[r.why] || "failed";

// paceOffAt is what a row shows to turn Keep pace off when it has no meter:
// its reading failed, or it is a key and Usage is switched off. Then its
// usage cap's menu does it (accountCapMenu), "" when the meter is there.
function paceOffAt(h) {
  const key = h.kind !== "account", own = (v) => String(v || "").trim().toLowerCase();
  const failed = (q) => !q.from && q.error && (q.provider === h.provider || q.provider === h.agent)
    && (q.key ? h.id === h.provider + "#" + q.key : !q.user || own(q.user) === own(h.user || h.who));
  if (!(key && featuresOff.has("usage") || Array.isArray(quotas) && quotas.some(failed))) return "";
  const p = provById(h.provider), at = String(h.id || "").lastIndexOf("#");
  const cap = accountCapOf(p, !key ? h.user || h.who : at >= 0 ? h.id.slice(at + 1) : p?.keyList?.[0]?.id);
  return cap ? t("Cap {n}%", { n: capNum(cap) }) : t("Caps by window");
}

// capHeldSaid (Routing and the Gateway page): why magpie's own 429 held one
// account at the cap the user set (a route's or call's capHeld, the gateway's capHeldOne), in the
// reader's words: short for a request's row, which window, its use and the
// cap, the part a cut row keeps; long for its story (title, a line each),
// with who,
// that credits or extra usage it is set to spend come only past 100% so
// the cap holds it before them, and where that cap is changed (zwm_vincent
// on X: "every account at its usage cap" at 98% of a 99% cap said none).
// One held as its window is kept to its pace (capPace) has the share of
// the window's time gone by for its cap
function capHeldSaid(h, who) {
  if (!h?.capped) return null;
  const cap = h.capShare || h.capped, whole = Number.isInteger(cap);
  const used = whole ? Math.floor(h.used || 0) : Math.floor((h.used || 0) * 10) / 10;
  const v = { window: h.capWindow ? winWord(h.capWindow) : t("A usage window"), used, cap: capNum(cap) };
  const short = t(h.capPace ? "{window} at {used}%, past its pace: {cap}% of its time gone by" : h.capTurn > 0 && (h.used || 0) < cap ? "{window} at {used}%, its next turn would pass the {cap}% cap you set" : "{window} at {used}%, reached the {cap}% cap you set", v);
  const lines = [who ? t("{who} is held: {why}.", { who, why: short }) : short];
  if (h.capSpends === "credits") lines.push(t("Its credits are spent only past 100%, so this cap holds it before any are used."));
  else if (h.capSpends === "extra usage") lines.push(t("Its extra usage is spent only past 100%, so this cap holds it before any is used."));
  else if (h.capSpends === "wallet balance") lines.push(t("Its wallet balance is spent only past 100%, so this cap holds it before any is used."));
  const pill = h.capPace && paceOffAt(h);
  lines.push(pill ? t("It goes on once time has caught up. To use it now, turn off Keep pace: Providers → the account's “{pill}”", { pill })
    : h.capPace ? t("It goes on once time has caught up. To use it now, turn off Keep pace: Providers → the account → click its “{window}” meter", v) : h.capOwn && h.capWindow
    ? t("To use it now, raise or lift the cap: Providers → the account → click its “{window}” meter", v)
    : t("To use it now, raise or lift the cap: Providers → the account's “{pill}”", { pill: t("Cap {n}%", { n: capNum(cap) }) }));
  return { short, long: lines.join(" "), title: lines.join("\n") };
}

// gatewayFixSays is why a take-over or a restart didn't go, in the page's
// language, naming the process it was
function gatewayFixSays(o) {
  const p = { port: o.port || "", pid: o.pid || "", path: o.path || "", v: o.version || "", error: o.error || "", name: o.name || "", alt: o.alt || "8443" };
  switch (o.reason) {
    case "not-magpie": return t("Port {port} is held by {path} (pid {pid}), which isn't MegaPie, so MegaPie leaves it alone. Quit it yourself, or move the gateway to another port in Settings.", p);
    // leslie_luo on Discord: an old magpie in OrbStack, its helper named
    // as the program to quit
    case "container": return t("Port {port} is forwarded by {path} (pid {pid}) to a container or a VM: the MegaPie {v} answering there runs inside it, out of this MegaPie's reach. Stop that container (docker ps lists it, docker stop <name> stops it, or stop it in OrbStack or Docker Desktop), or move this MegaPie's gateway to another port in Settings.", p);
    case "unseen": return t("MegaPie can't see which process holds port {port}: it runs as another user or as administrator. Quit it there.", p);
    case "denied": return t("MegaPie {v} (pid {pid}, {path}) runs as another user or as administrator, so this MegaPie can't quit it. Quit it there.", p);
    case "stuck": return t("MegaPie {v} (pid {pid}) didn't quit. End it in your system's process list (Activity Monitor, Task Manager).", p);
    case "respawned": return t("Something started MegaPie on port {port} again at once ({path}, pid {pid}): a login item or a service keeps it running (a LaunchAgent, a systemd unit, a scheduled task). Remove that, then try again.", p);
    // Shen Bao on Discord: Windows keeps the port for Hyper-V, WSL or
    // Docker, and no program has it for netstat to show
    case "reserved": return t("Windows reserves port {port} for Hyper-V, WSL or Docker. Move the gateway to another port in Settings, or as administrator run net stop winnat, then net start winnat. To check: netsh interface ipv4 show excludedportrange protocol=tcp", p);
    // pluoki on X: Tailscale's serve on the gateway's port number, found
    // only by trial and error; the program is named when it can be read
    case "taken": return o.reserved
      ? gatewayFixSays({ ...o, reason: "reserved" })
      : o.tailscale
      ? t("Tailscale's serve or funnel has port {port}. Point it at MegaPie from another port: tailscale serve --https={alt} http://127.0.0.1:{port} (or move the gateway to another port in Settings).", p)
      : p.name && !p.path
      ? t("Port {port} is in use by {name} (pid {pid}): quit it, or move the gateway to another port in Settings.", p)
      : p.pid
      ? t("Port {port} is in use by {path} (pid {pid}): quit it, or move the gateway to another port in Settings.", p)
      : t("Port {port} is in use by another program: quit it, or move the gateway to another port in Settings.", p);
    case "other": return t("MegaPie {v} serves the gateway, and it isn't older than this one: quit it there to serve the gateway here.", p);
  }
  return t("The gateway couldn't be served here: {error}", p);
}
