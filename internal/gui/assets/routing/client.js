// Routing, live: the gateway's own trace of each request, played as it
// happens. A magpie carries each request from its agent through magpie to
// the account routing put first; another brings the answer back — or,
// from one that can't answer, the failure back to magpie, and the first
// takes the request on to the next. Every agent sending at once plays at
// once, each from its own place on the left. Every row, number and sentence comes from what the gateway
// recorded while deciding (see internal/gateway/trace.go) — the order it
// weighed the accounts in, what it weighed them by, what each answered,
// how long a failed one rests. Nothing here is worked out again or made up.

// toProvider: a provider's editor on Providers, opened from a Routing
// page, with the way back to it (chen on Discord: a provider's name led to
// Providers and nothing led back). jumpFrom (app.js) gives the header its
// Back, and the editor leads there too while it covers the header.
function toProvider(id, o) {
  jumpFrom("providers");
  return openProvider(id, o);
}
// editorBack: the editor's head (app.js drawEditor) leads back to the
// Routing page it was opened from, as the header's Back does: the sheet
// covers the header. It asks first about changes, as leaving the page
// does (show)
window.editorBack = (h) => {
  const from = backTo?.view;
  if (from === view || (from !== "routing" && from !== "groups")) return;
  const page = t(pageName(from)), b = el("button", "text eback", "‹ " + page);
  b.type = "button";
  b.title = t("Back to {page}", { page });
  b.setAttribute("aria-label", b.title);
  b.onclick = () => $("#navBack").click();
  h.append(b);
};

function routingPage(part) {
  const box = $("#rt");
  if (!box) return;
  // the groups' way in where the header's row has no tab for them (markNav)
  const toGroups = $("#rtToGroups");
  if (toGroups) toGroups.onclick = async () => { if (await window.show("groups")) openedFrom(toGroups); };
  const NS = "http://www.w3.org/2000/svg";
  const still = calm;
  const shown = () => !$("#view-routing").hidden && !document.hidden;
  // the Routing groups page, which this script draws too (gsec)
  const gView = () => $("#view-groups");
  const gShown = () => !gView().hidden && !document.hidden;
  // steady redraws a part of the page where the reader is: WebKit has no
  // scroll anchoring, and a part emptied and filled again, measured between,
  // pulls the page up to what was left of it for that moment
  function steady(fn, v = $("#view-routing")) {
    const top = v.scrollTop;
    try { return fn(); } finally { if (v.scrollTop !== top) v.scrollTop = top; }
  }

  // ---------- the stage ----------

  const top = el("div", "rt-top");
  const what = el("div", "rt-what");
  const mode = el("p", "rt-mode");
  // how far the stage opens (openTo), picked at the head's end
  const depthPick = el("button", "text rt-depth"), depthWord = el("span", "", t("Expand"));
  depthPick.type = "button";
  depthPick.id = "rtDepth";
  depthPick.setAttribute("aria-haspopup", "menu");
  depthPick.setAttribute("aria-expanded", "false");
  depthWord.dataset.t = "";
  depthWord.dataset.en = "Expand";
  depthPick.dataset.tt = "Expand routes to";
  depthPick.title = t("Expand routes to");
  depthPick.innerHTML = '<svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m5 6 3-3 3 3M5 10l3 3 3-3"/></svg>';
  depthPick.append(depthWord);
  const topRow = el("div", "rt-toprow");
  topRow.append(what, depthPick);
  top.append(topRow, mode);
  const stage = el("div", "rt-stage");
  const wires = document.createElementNS(NS, "svg");
  wires.setAttribute("class", "rt-wires");
  wires.setAttribute("aria-hidden", "true");
  // the wires flowing, drawn over the rest in an svg of their own (flowNear)
  const flows = document.createElementNS(NS, "svg");
  flows.setAttribute("class", "rt-flows");
  flows.setAttribute("aria-hidden", "true");
  const srcs = el("div", "rt-srcs"); // an agent's node each
  const hub = el("div", "rt-node rt-hub");
  const logo = document.createElementNS(NS, "svg");
  logo.setAttribute("viewBox", "0 0 44 44");
  logo.setAttribute("class", "rt-bird");
  logo.innerHTML = '<use href="#bird"/>';
  const hubSub = el("small"), chip = el("i");
  hub.append(logo, el("b", "", "MegaPie"), hubSub, chip);
  const list = el("ol", "rt-accts");
  const listHold = { key: "", hs: [], t: 0, f: 0, on: false, ways: "", wayAt: 0, go: 0 }; // its room held (holdList)
  // the magpies fly over the nodes, the wires run under them
  const sky = document.createElementNS(NS, "svg");
  sky.setAttribute("class", "rt-sky");
  sky.setAttribute("aria-hidden", "true");
  stage.append(wires, flows, srcs, hub, list, sky);
  // the dots held at their accounts, faded together (slowTick)
  const heldG = document.createElementNS(NS, "g");
  heldG.setAttribute("class", "rt-held");
  sky.appendChild(heldG);
  const foot = el("div", "rt-foot");
  const cap = el("p", "rt-cap");
  cap.setAttribute("aria-live", "polite");
  const stats = el("div", "rt-stats");
  const statB = [];
  for (const k of ["requests", "rerouted", "errors your agent saw"]) {
    const s = el("span"), b = el("b", "", "0");
    s.append(b, el("span", "", k));
    s.dataset.label = k;
    if (k === "errors your agent saw") {
      // the newest request whose agent got an error, to see what it got
      s.classList.add("rt-errs");
      s.title = t("Show the latest request that failed");
      s.addEventListener("click", () => {
        const r = listed().find(failedRoute);
        if (r) pick(r);
      });
    }
    statB.push(b);
    stats.append(s);
  }
  foot.append(cap, stats);
  const log = el("div", "rt-log");
  const logHead = el("div", "rt-log-head");
  const steps = el("ol", "rt-steps");
  // what the request's prompt held: its context window (context.js)
  const ctxBox = el("div", "rt-ctx");
  // each session's context window, under the card, while several send at
  // once: under it, so the strip coming or going never moves the card
  const ctxSess = el("div", "rt-ctx-sess");
  ctxSess.hidden = true;
  // the request's own request and response, opened from its head
  const bodies = el("div", "rt-bodies");
  bodies.hidden = true;
  log.append(logHead, steps, bodies, ctxBox, ctxSess);
  const off = el("div", "none rt-off");
  // over the stage while a replay plays: the time it is replaying, which
  // requests are in flight then, and where it is among them
  const rbar = el("div", "rt-replay");
  const rTop = el("div", "rp-top"), rClock = el("b", "rp-clock"), rDay = el("small", "rp-day"), rSkip = el("span", "rp-skip");
  const rSpeed = el("button", "text"), rStop = el("button", "text");
  rTop.append(el("span", "rp-tag"), rClock, rDay, rSkip, el("span", "grow"), rSpeed, rStop);
  const rWhat = el("div", "rp-what");
  const rTrack = el("div", "rp-track"), rHead = el("i", "rp-head");
  rTrack.append(rHead);
  rbar.append(rTop, rWhat, rTrack);
  rbar.hidden = true;
  box.append(top, rbar, stage, foot, log, off);

  // under the stage: every request the gateway keeps, and each account or
  // key as those requests found it
  const more = $("#rtMore");
  const reqHead = el("div", "row-head rt-req-head"), reqNote = el("span", "note");
  const reqs = el("div", "list rt-reqs");
  // the days the history keeps on disk, to look back at one: see listed
  const dayBar = el("div", "rt-days");
  // the days past the bar's width go under one more pill, whose menu lists
  // them (#961): the bar scrolled with its scrollbar hidden, so they were cut
  // off and out of reach of a mouse wheel. The day looked at stays in
  // sight: when it is one of them, the pill is named by it
  const moreDays = el("button", "rt-day rt-day-more");
  moreDays.type = "button";
  moreDays.setAttribute("aria-haspopup", "menu");
  moreDays.setAttribute("aria-expanded", "false");
  let unseenDays = [];
  moreDays.onclick = (e) => {
    e.stopPropagation();
    if (moreDays.classList.contains("open")) return closeProtoMenu();
    openProtoMenu(moreDays, unseenDays.map((d) => ({ v: d.day, name: dayName(d.day), literalName: true, note: fmtN(d.requests) })),
      day, (v) => { if (v !== day) lookAt(v); }, "Earlier days", "rt-days-menu");
  };
  function nameMoreDays() {
    const picked = unseenDays.find((d) => d.day === day);
    moreDays.classList.toggle("on", !!picked);
    moreDays.setAttribute("aria-pressed", String(!!picked));
    moreDays.replaceChildren(el("span", "", picked ? dayName(picked.day) : t("Earlier days")),
      ...(picked ? [count(picked.requests)] : []), svg(CHEV, 10, 1.6));
  }
  function fitDays() {
    if (!dayBar.clientWidth) return; // out of sight: fitted when it shows
    const pills = [...dayBar.children].filter((x) => x !== moreDays);
    for (const x of pills) x.hidden = false;
    unseenDays = [];
    if (dayBar.scrollWidth <= dayBar.clientWidth + 1) { moreDays.remove(); return; }
    dayBar.append(moreDays);
    // pills[0] is Live, pills[i] days[i - 1], newest first: the oldest go
    for (let i = pills.length - 1; i >= 1; i--) {
      pills[i].hidden = true;
      unseenDays.unshift(days[i - 1]);
      nameMoreDays();
      if (dayBar.scrollWidth <= dayBar.clientWidth + 1) break;
    }
  }
  new ResizeObserver(() => fitDays()).observe(dayBar);
  // the list by request, by session, or by the gateway key each came
  // with, as the Usage page splits it (acezan on Discord): By key only
  // once there is a key (callerKeys, from Gateway keys)
  const groupBar = el("div", "rt-group-by");
  let groupBy = "request", callerKeys = [];
  try { groupBy = localStorage.getItem("magpie.routingGroupBy") === "key" ? "key" : localStorage.getItem("magpie.routingBySession") === "1" ? "session" : "request"; } catch {}
  const groupButtons = [["request", "By request"], ["session", "By session"], ["key", "By key"]].map(([on, label]) => {
    const b = el("button", "rt-day");
    b.dataset.label = label;
    b.dataset.by = on;
    b.onclick = () => {
      groupBy = on;
      try { localStorage.setItem("magpie.routingBySession", on === "session" ? "1" : "0"); localStorage.setItem("magpie.routingGroupBy", on); } catch {}
      steady(renderHist);
    };
    groupBar.append(b);
    return b;
  });
  const hist = el("div", "rt-cols");
  const colA = el("div", "rt-col");
  const filters = el("div", "rt-filters");
  const purposeTools = el("div", "rt-purpose-tools");
  const purposePick = el("button", "text rt-purpose"), purposeLabel = el("span");
  purposePick.type = "button";
  purposePick.id = "rtPurpose";
  purposePick.setAttribute("aria-haspopup", "menu");
  purposePick.setAttribute("aria-expanded", "false");
  purposePick.append(purposeLabel, svg(CHEV, 11, 1.6));
  const purposeClear = el("button", "text rt-purpose-clear");
  purposeClear.type = "button";
  purposeClear.id = "rtPurposeClear";
  purposeClear.append(svg(CROSS, 11, 1.6));
  purposeTools.append(purposePick, purposeClear);
  const metricOptions = [["duration", "Duration"], ["ttft", "First token"], ["tokens", "Tokens"],
    ["cache", "Cache hit rate"], ["speed", "Output speed"], ["cost", "Cost"]];
  let visibleMetrics = metricOptions.map(([key]) => key);
  try {
    const saved = JSON.parse(localStorage.getItem("magpie.routingMetrics"));
    if (Array.isArray(saved)) visibleMetrics = metricOptions.map(([key]) => key).filter((key) => saved.includes(key));
  } catch {}
  const metricPick = el("button", "text rt-metric-pick"), metricLabel = el("span");
  metricPick.type = "button";
  metricPick.id = "rtMetrics";
  metricPick.setAttribute("aria-haspopup", "menu");
  metricPick.setAttribute("aria-expanded", "false");
  metricPick.append(metricLabel, svg(CHEV, 11, 1.6));
  metricPick.onclick = (e) => {
    e.stopPropagation();
    if (metricPick.classList.contains("open")) return closeProtoMenu();
    openProtoMenu(metricPick, metricOptions.map(([v, name]) => ({ v, name, note: "" })), visibleMetrics, (keys) => {
      visibleMetrics = keys;
      try { localStorage.setItem("magpie.routingMetrics", JSON.stringify(keys)); } catch {}
      steady(renderHist);
    }, "Metrics to show", "rt-metric-menu", "right", true);
  };
  let purpose = [];
  purposeClear.onclick = () => {
    closeProtoMenu();
    purpose = [];
    steady(followListed);
    purposePick.focus({ preventScroll: true });
  };
  filters.append(dayBar, groupBar);
  colA.append(reqHead, filters, reqs);
  hist.append(colA);
  more.append(hist);
  // the narrow and wide layouts go by a box's own width, as container
  // queries would, set here as a class (max560: 560px wide or less). Not
  // by container queries: with query containers in it, WebKit pulled the
  // scrolling view back from its end a frame after each scroll there, so
  // the page couldn't be scrolled to its bottom (#1249). Set on the next
  // frame: a class changed in the observer's own call changes the box's
  // height, which WebKit reports as a ResizeObserver loop (see quotaFit).
  // Out of sight a box is 0 wide: it keeps the layout it had, or coming
  // back laid out narrow and then, a frame later, wide again (#4652)
  const mark = (node, marks, w) => { for (const [cls, fits] of Object.entries(marks)) node.classList.toggle(cls, fits(w)); };
  const byWidth = (node, marks) => new ResizeObserver(([e]) => {
    const w = e.contentRect.width;
    if (!w) return;
    requestAnimationFrame(() => mark(node, marks, w));
  }).observe(node);
  // marked now, not a frame later, where a row's height is read before
  // the first frame (measureTall)
  const markNow = (node, marks) => { const w = node.clientWidth; if (w) mark(node, marks, w); };
  const boxMarks = { max560: (w) => w <= 560, max720: (w) => w <= 720 };
  const listMarks = { max460: (w) => w <= 460, max560: (w) => w <= 560 };
  byWidth(box, boxMarks);
  byWidth(list, listMarks);
  byWidth(more, { max520: (w) => w <= 520 });
  byWidth(colA, { max440: (w) => w <= 440, max760: (w) => w <= 760 });
  // A request's numbers on a line of their own, under where it went, where
  // they no longer fit their column on one line (#2288): a list of about
  // 800px cut where the request
  // went to "Op… · deepseek-v4.1-fla…" and broke its numbers over two lines.
  // Measured on one line each time, the mark taken off and put back before
  // the frame is drawn: measured under, they can fit their column's share
  // and still wrap beside a wide model, and the row would flip each frame.
  // The rows are shorter on one line, so what scrolls keeps its place.
  const metaWraps = () => [...reqs.querySelectorAll(".rt-req .meta:not([hidden])")].some((m) => {
    const k = m.children;
    return k.length > 1 && k[k.length - 1].getBoundingClientRect().top - k[0].getBoundingClientRect().top > 2;
  });
  let metaFitting = 0;
  const metaFit = () => { if (!metaFitting) metaFitting = requestAnimationFrame(() => {
    metaFitting = 0;
    if (colA.classList.contains("max760") || !reqs.offsetParent) return;
    const kept = [], under = colA.classList.contains("meta-under");
    for (let p = reqs; p; p = p.parentElement) if (p.scrollTop) kept.push([p, p.scrollTop]);
    colA.classList.remove("meta-under");
    inMetaFit = true;
    fitCols(); // the rows' columns for the layout measured, not the one before
    const wraps = metaWraps();
    colA.classList.toggle("meta-under", wraps);
    fitCols();
    inMetaFit = false;
    for (const [p, top] of kept) if (p.scrollTop !== top) p.scrollTop = top;
    if (colA.classList.contains("meta-under") !== under) { redrawList(); fitSoon(); } // the rows' heights changed
  }); };
  // only a new width can make the numbers wrap or fit: measured on its
  // height too, the mark it sets made the rows taller and measured them
  // again, flipping back and forth (#2524: 8 times in 8s, ~200ms each).
  // Out of sight (0 wide) is no new width: back, nothing is measured (#4652)
  let metaW = -1;
  new ResizeObserver(() => { const w = colA.clientWidth; if (w && w !== metaW) { metaW = w; metaFit(); } }).observe(colA);
  const path = () => { const p = document.createElementNS(NS, "path"); wires.appendChild(p); return p; };
  const setText = (e, s) => { if (e.textContent !== s) e.textContent = s; };
  // setAttr: an attribute written only when it changes, as setText: the
  // list's head is told again on every trace answer (#3731)
  const setAttr = (e, k, v) => { if (e.getAttribute(k) !== v) e.setAttribute(k, v); };
  // rerun: a class's animation played again from its start. Taking the
  // class off and reading offsetWidth to start it again laid the whole page
  // out, three or four times a request (gpboyer2, #3731). The class comes
  // off when its animation ends, or is cut short, so putting it on again
  // starts it with nothing read. One still playing plays on: rewinding it
  // asked the element for its animations, which works every style on the
  // page out first, a few times a request, and with many accounts open and
  // requests coming several a second that was the page's biggest cost
  // (@shittosurunano on X: 账号很多且展开，高并发时很卡顿)
  const replaying = new WeakMap(); // element → the animations rerun plays on it
  const rerun = (e, cls, name) => {
    let names = replaying.get(e);
    if (!names) replaying.set(e, names = new Set());
    if (!names.has(name)) {
      names.add(name);
      const off = (ev) => { if (ev.target === e && ev.animationName === name) e.classList.remove(cls); };
      e.addEventListener("animationend", off);
      e.addEventListener("animationcancel", off);
    }
    e.classList.add(cls);
  };
  const tick = (e) => rerun(e, "tick", "rttick");
  const tagFor = new WeakMap(); // a row's failure tag: the timer that takes it down
  // a row its tag lifted (routing.css .lift) is skipped again only once
  // it is out of sight: one in sight went back to content-visibility: auto
  // and, until the browser found it near the view, was painted for a frame
  // with nothing in it, so the card blinked as the tag went (unscientific-9
  // on Discord, a 429 every few requests)
  const unlift = typeof IntersectionObserver === "function" ? new IntersectionObserver((es) => {
    for (const e of es) if (!e.isIntersecting && !e.target.classList.contains("tagged")) { e.target.classList.remove("lift"); unlift.unobserve(e.target); }
  }) : null;

  // ---------- words ----------

  let skew = 0; // the gateway's clock less this page's
  // now is the gateway's time — or, in a replay, the time it is replaying
  const now = () => rp ? rp.real : Date.now() + skew;
  // the times the trace says, each read once: every route names each of
  // its keys' rest and try times, and a provider of hundreds of keys
  // (#3164) had the stage, the story and the lists parse ~1M of them a
  // second, more than a third of the page's time
  const atOf = new Map();
  const at = (s) => {
    if (typeof s !== "string") return new Date(s).getTime();
    let v = atOf.get(s);
    if (v === undefined) {
      if (atOf.size > 50000) atOf.clear();
      atOf.set(s, v = new Date(s).getTime());
    }
    return v;
  };
  // when each rest was lifted by hand, by the key it rests by (#1869), on
  // the gateway's clock: here, or anywhere else the trace tells of
  // (d.lifted: the provider's editor's Try now, a key's new value)
  const liftedAt = new Map();
  function noteLifted(m) {
    for (const [k, v] of Object.entries(m || {})) if (at(v) > (liftedAt.get(k) || 0)) liftedAt.set(k, at(v));
  }
  // lifted: the rest by key, found at found, was lifted since — by the
  // time shown, so a replay of a request before the lift shows its rest
  const lifted = (key, found) => { const l = liftedAt.get(key) || 0; return !!key && l >= found && l <= now(); };
  // sunkKey is what a row sank by, as its rest's key is (restKey): an
  // account by its provider and user, a key by its own id
  const sunkKey = (w) => w.kind === "account" && w.who ? w.provider + "@" + w.who.toLowerCase() : w.id;
  const known0 = (s) => s && !s.startsWith("0001-");
  function dur(ms) {
    const s = Math.max(1, Math.round(ms / 1000));
    if (s < 60) return t("{n} s", { n: s });
    const m = Math.round(s / 60);
    if (m < 60) return t("{n} min", { n: m });
    const h = Math.floor(m / 60), mm = m % 60;
    if (h < 10 && mm) return t("{h} h {m} min", { h, m: mm });
    if (h < 48) return t("{n} h", { n: Math.round(m / 60) });
    return t("{n} d", { n: Math.round(m / 1440) });
  }
  const took = (ms = 0) => ms < 1000 ? t("{n} ms", { n: ms }) : t("{n} s", { n: (ms / 1000).toFixed(ms < 10e3 ? 1 : 0) });
  // A reply in flight (#4951): the bytes the agent has had, what the content
  // is worth in tokens, and how long ago content last came. For requests
  // still out only: an ended row has its own metrics, which say more.
  const liveSize = (n) => n >= 1048576 ? (n / 1048576).toFixed(1) + " MiB"
    : n >= 1024 ? (n / 1024).toFixed(1) + " KiB" : Math.round(n || 0) + " B";
  // an estimate always carries ≈, and with no rate learned yet there is none
  const liveTokens = (r) => r.estTok ? t("≈ {n} tokens", { n: tokens(r.estTok) }) : "";
  // quiet is not failed: the row says how long ago, and its dot stops
  // pulsing after liveQuietMs with no content
  const liveQuietMs = 15e3;
  const liveSince = (r, now = Date.now()) => r.contentAt ? t("{d} ago", { d: dur(Math.max(0, now - r.contentAt)) }) : "";
  // liveSpeed: how fast a reply in flight writes so far (a309871271 on X:
  // 最好可以看到实时的token速度), its estimated tokens over the ms from its
  // first content to its last (the gateway's liveMs), as the account
  // answering it says it; an estimate, so with ≈. None before its content
  // has come over liveSpeedMs, a second or two of chunks reading as any
  // pace, nor at one no stream writes at (ledDecode's 10,000 tok/s). An
  // average from the first content, as the speed the request settles on
  // is, so it steadies as it goes and doesn't jump with each chunk
  const liveSpeedMs = 2000;
  const liveSpeed = (r) => r.done || !(r.estTok > 0) || !(r.liveMs >= liveSpeedMs) || r.estTok * 1000 > 10000 * r.liveMs ? ""
    : t("≈ {n} tok/s", { n: Math.round(r.estTok * 1000 / r.liveMs) });
  // (the formats made once: made for each call, they were much of what the
  // accounts' countdowns cost), made again when the GUI's language changes
  let fmtLang = null, HM, WD;
  function clock(s) {
    const d = new Date(s), n = new Date();
    if (fmtLang !== intlLang()) {
      fmtLang = intlLang();
      HM = new Intl.DateTimeFormat(fmtLang, { hour: "2-digit", minute: "2-digit" });
      WD = new Intl.DateTimeFormat(fmtLang, { weekday: "short" });
    }
    const hm = HM.format(d);
    return d.toDateString() === n.toDateString() ? hm : WD.format(d) + " " + hm;
  }
  // when a place is free, to the next whole minute: cut to its own, it
  // could stand before the very request it was not free for
  const freeClock = (s) => clock(Math.ceil(at(s) / 60e3) * 60e3);
  const reasoningOf = (r) => r.reasoning ?? (r.usage?.length ? r.usage[r.usage.length - 1].reasoning || 0 : 0);
  function speedRow(r, timing = r) {
    return {
      out: r.out, reasoning: reasoningOf(r), ms: timing.ms, ttft_ms: timing.ttft,
      first_text_ms: timing.firstText, flow_ms: timing.flow,
      first_reasoning_ms: timing.firstReasoning, reasoning_hidden: timing.reasoningHidden,
    };
  }
  // rowSpeed is a done request's speed as its row says it: measured, else
  // ledFloor_'s "≥", with what it was told from. null for none
  function rowSpeed(r, how) {
    if (!r.done || noAnswer(how) || r.status >= 400) return null;
    const row = speedRow(r), d = ledDecode(row), v = outputSpeed(d);
    if (v) return { v, text: t("{n} tok/s", { n: Math.round(v) }) };
    const f = ledFloor_(row, d);
    if (!f) return null;
    return {
      v: f.n * 1000 / f.w, text: "≥" + t("{n} tok/s", { n: Math.round(f.n * 1000 / f.w) }),
      title: f.answer ? t("At least: {n} answer tokens in {ms} after the first token, the {r} reasoning tokens left out. No first text was recorded, so reasoning after the first token is counted too", { n: ledNum(f.n), ms: took(f.w), r: ledNum(reasoningOf(r)) })
        : t("At least: {n} output tokens in {ms}, from the request to its last token, the wait for the first one counted too", { n: ledNum(f.n), ms: took(f.w) }),
    };
  }
  function promptOf(r) {
    let prompt = 0, read = 0;
    // Input excludes both cache tiers. Include writes in the denominator,
    // and every billable try, as the request's cost does. Older history
    // without the tiers cannot tell a hit rate, even when it has tokens.
    // A vendor that counts no cache tokens (cache_unknown: Kiro tells
    // credits only) has no hit rate, not 0%.
    for (const u of r.usage || []) {
      if (u.cache_unknown) continue;
      read += u.cache_read || 0;
      prompt += (u.in || 0) + (u.cache_read || 0) + (u.cache_write || 0);
    }
    return { prompt, read };
  }
  function tokenBreakdown(rs) {
    let input = 0, output = 0, read = 0, write = 0, recorded = 0;
    for (const r of rs) {
      if (!r.usage?.length) continue;
      recorded++;
      for (const u of r.usage) {
        input += u.in || 0; output += u.out || 0;
        read += u.cache_read || 0; write += u.cache_write || 0;
      }
    }
    if (!recorded) return t("No token breakdown was recorded");
    // The recorded tiers are disjoint: cached input is not counted again
    // as uncached input, nor is reasoning counted again outside output.
    const lines = [t("Token breakdown"), ...[["Input (uncached)", input], ["Output", output], ["Cache read", read], ["Cache write", write]]
      .map(([label, n]) => t(label) + ": " + ledNum(n))];
    if (rs.some((r) => r.tries.length > 1)) lines.push(t("Includes token usage from billable retries; the row totals show the final attempts"));
    if (recorded < rs.length) lines.push(t("Breakdown available for {n} of {total} requests", { n: recorded, total: rs.length }));
    return lines.join("\n");
  }
  function requestMetrics(r, how) {
    const { prompt, read } = r.done ? promptOf(r) : { prompt: 0, read: 0 };
    // Both times start at the request, so subtracting them leaves the
    // reply's decode window even after a retry. Output is the reply's,
    // not the prompt or the output of earlier billable tries.
    const speed = rowSpeed(r, how);
    const values = {
      duration: ["duration", "Duration", r.done && r.ms ? took(r.ms) : "—", ""],
      ttft: ["ttft", "First token", r.done && r.ttft ? took(r.ttft) : "—", t("First token")],
      tokens: ["tokens", "Tokens", r.tokens ? tokens(r.tokens) : "—", tokenBreakdown([r])],
      cache: ["cache-hit", "Cache", prompt ? hitPct(read / prompt) : "—",
        tipLines(hitTip(read, prompt), t("Cache hit rate") + ": " + t("The share of the prompt read from the cache"))],
      speed: ["speed", "Speed", speed ? speed.text : "—", speed?.title ||
        t("All output tokens the vendor counted, reasoning and tool calls included, a second from the first output to the end, over the streamed replies") + ". " + t("A reply whose stream didn't show its reasoning being written is timed from when its request went out")],
      cost: ["cost", "Cost", routeCost(r), [r.priced ? costNote() : routeCredits([r]) ? "" : t("No known price or token counts for this request"), routeCredits([r]) ? creditsNote() : ""].filter(Boolean).join("\n")],
    };
    return visibleMetrics.map((key) => values[key]).filter((metric) => metric[2] !== "—");
  }
  function metricElement([cls, label, value, help], compact = false) {
    const metric = el("span", "rt-metric " + (cls === "cost" ? "cost-metric" : cls));
    if (!compact || cls === "ttft" || cls === "cache-hit") metric.append(el("span", "k", t(label)));
    metric.append(el("span", "v" + (cls === "cost" ? " cost" : ""), value));
    if (compact && cls === "tokens") metric.append(el("span", "k", t("{n} tokens", { n: "" }).trim()));
    metric.title = help || t(label);
    return metric;
  }
  function firstNote(r, tr) {
    let s = tr.ttft ? " · " + t("first token in {ms}", { ms: took(tr.ttft) }) : "";
    if (tr.ttft && tr.firstText > tr.ttft) s += " · " + t("first text in {ms}", { ms: took(tr.firstText) });
    const v = outputSpeed(ledDecode(speedRow(r, tr)));
    if (v) s += " · " + t("{n} tok/s", { n: Math.round(v) });
    const { prompt, read } = promptOf(r);
    if (prompt) s += " · " + t("request cache hit rate {p}", { p: hitPct(read / prompt) });
    return s;
  }
  // a count short (fmtN: 12.3K, 1.2 万), exact on hover when they differ
  // (skyhuang1994 on Discord: "看这么长串的数字有点懵逼")
  const exactN = (n) => fmtN(n) == String(n) ? "" : ledNum(n);
  const count = (n) => Object.assign(el("small", "", fmtN(n)), { title: exactN(n) });
  const tokens = (n) => n >= 1e6 ? (n / 1e6).toFixed(1) + "M" : n >= 1e3 ? (n / 1e3).toFixed(1) + "k" : String(Math.round(n));
  // usd is an estimate, read in US dollars and said in Settings' currency
  // as a sum across providers is (costInYuan with none: a group's calls,
  // or staying against moving, span providers): cents for a whole one or
  // more, else to the tenth of a cent
  const usd = (v) => {
    const y = costInYuan(), n = y ? v * fx.rate : v;
    return (y ? "¥" : "$") + (n >= 1 ? n.toFixed(2) : n.toFixed(3));
  };
  const pct = (n) => Math.round(n) + "%";
  const share = (w) => w.used;
  // the account's own count before it, when its vendor counts in amounts
  // (WorkBuddy's credits, #659): "355 / 500 credits · 71% used"
  // a prepaid wallet tells what it has left in its unit, no share (#3950):
  // "6,291 points left", whichever way the meters read
  const balText = (w) => (countFormat.format(w.balance) + " " + t(w.unit || "")).trim();
  // and what of it is lost first, as the Usage card says it from the
  // wallet's window (runsOutText): "6,291 points left · 185 points expire
  // 23:59", the day's batch otherwise unseen beside the total (#3964).
  // Live only, as winsOf: a kept day's figure was read long ago
  const lapses = (w) => {
    const ws = day ? [] : (cardOf(w)?.windows || []).filter((x) => x.balance != null && (x.unit || "") === (w.unit || ""));
    const x = ws.find((x) => x.balance === w.balance) || (ws.length === 1 ? ws[0] : null);
    const out = x ? runsOutText(x) : "";
    return out ? " · " + out : "";
  };
  // the window the share is of before it, when the account has more than
  // one (Weighed.UsedWindow): its fullest, which sets it aside under every
  // routing, In turn's too: "7d 41% used", not a bare 41% read as its
  // five hours (Wing8Aqua on X). model: the model the row's chip names,
  // which the window's name doesn't say again (modelLed)
  const quota = (w, used, left, vars, model = "") => w.balance != null ? t(left, { n: balText(w), ...vars }) + lapses(w)
    : (w.usedWindow ? usedShort(w, model) + " " : "") + (w.limit > 0 ? quotaCount(w) + " · " : "") + t(used, { n: pct(share(w)), ...vars });
  const fill = (w) => Math.max(0, Math.min(100, share(w))) + "%";
  const FAIL = { rate: "rate limited", credit: "out of credit", quota: "quota used up", other: "failed", auth: "sign-in required", canceled: "canceled", foreign: "another account's reasoning", floor: "reply too short", verify: "needs verification", refused: "refused (safety filter)", shape: "request not understood", sight: "images not taken", proxy: "proxy not reachable", unreached: "no reply from its host", offline: "network down", overloaded: "servers overloaded", local_capacity: "local plugin capacity", plugin_runtime: "Bun not ready", effort: "reasoning effort not in its plan", overflow: "too long for its model", room: "reply limit didn't fit", slow: "slow to start", prompt: "agent's prompt turned away", restricted: "account restricted by the vendor", suspended: "suspended by the vendor" };
  // a refusal the vendor called a rate limit, resting as out of quota
  // until the time it named (Rest.Rate), says rate limited: WorkBuddy's
  // per-model "频率限制" read as the account's quota used up, its credits
  // left (taoxiaoxin on Discord)
  // and a rest the vendor's overload set (Rest.By "overloaded") says
  // servers overloaded, not "529 · failed" (DongMou85990 on X)
  const failWord = (why, rest) => t(why === "quota" && rest?.rate ? FAIL.rate : why === "other" && rest?.by === "overloaded" ? FAIL.overloaded : FAIL[why] || "failed");
  // a resting row: a failure that names no kind says the status it
  // answered, and the vendor's own words are over it (restTip), as
  // "failed · back in 16s" alone said nothing of why (GanHei37443 on X)
  const restSay = (rest) => `${!FAIL[rest.why] || rest.why === "other" ? (rest.status ? rest.status + " · " : "") : ""}${failWord(rest.why, rest)} · ${restWhen(rest)}`;
  const restTip = (rest) => (typeof rest.error === "string" && rest.error) || "";
  // a try that answered: one whose reply broke off after it began (its 200
  // sent, then the vendor's error, #733) didn't, and has a fail
  const tryOk = (tr) => tr.status < 400 && !tr.fail;
  // what the vendor said, word for word, without the hint magpie put after
  // it (HINTS): the steps' "It said", and the row of a try gone on from
  const saidOf = (tr) => {
    const e = typeof tr.error === "string" ? tr.error : "", hint = e && HINTS.find((h) => e.endsWith(" — " + h));
    return { said: hint ? e.slice(0, -(hint.length + 3)) : e, hint };
  };
  // a row the request went on from: its status, magpie's reading of the
  // failure when it has a kind (a proxy down, a rate limit) and the vendor's
  // own words (Dazzle_sys on X), cut short on the row and read whole over it
  const wentSay = (tr) => {
    const { said } = saidOf(tr), status = tr.status, fail = failWord(tr.fail, tr.rest);
    if (!said) return t("{status} · {fail} · went on to the next", { status, fail });
    const error = said.length > 600 ? said.slice(0, 600) + "…" : said;
    return FAIL[tr.fail] && tr.fail !== "other" ? t("{status} · {fail} · went on to the next · {error}", { status, fail, error })
      : t("{status} · went on to the next · {error}", { status, error });
  };
  // a row a new conversation passed over: a session kept whole went to the
  // one fewer sessions are on (Affinity.Spread), and this one, ahead of it,
  // holds more
  const spreadPast = (r, w) => {
    const a = r.affinity, i = a?.why === "first" && a.spread > 0 ? r.order.findIndex((y) => seat(y) === seat(w)) : -1;
    return i >= 1 && i <= a.spread;
  };
  const API = { anthropic: "Anthropic", chat: "OpenAI", responses: "OpenAI Responses", gemini: "Gemini" };
  const MODES = {
    "": ["Quota first", "Quota first: the account whose allowance renews soonest goes first, by its week; one at 90% of its five hours goes last."],
    order: ["In order", "In order: the first answers everything until it can't; then the next."],
    // the unit that goes round is the user's message (Wing8Aqua on X)
    rotate: ["In turn", "Each new turn goes to the next provider, account or key. Tool calls stay on the same one. DeepSeek may reuse a cached conversation."],
  };
  const modeOf = (r) => MODES[r] || MODES[""];
  const GROUP_ORDER = "In order: member by member, the first model the group names until it can't answer, each over its own accounts or keys as its provider routes them.";

  const KEYS_SMART = "Quota first: keys that suit the request go first — one made for the model's own API — then in their order. One resting after a failure goes last.";
  // MODE_SAYS: what a routing does in one short line, under the stage's
  // head beside its name (Dark_Modest on Discord: the line read as a
  // paragraph). The whole of it is the line's title; "keys" is Quota first
  // over a provider's keys (KEYS_SMART). A JS plugin's routing says its own
  const MODE_SAYS = {
    "": "The account whose quota renews soonest goes first.",
    order: "The first one answers until it can't, then the next.",
    rotate: "Each message you send goes to the next account.",
    keys: "Keys that suit the request go first, then in their order.",
  };
  const LONE = "Only one account or key is on for this, so routing has nothing to choose between. Turn on a second in the provider's editor, and how it routes is set under Several accounts or keys below.";

  // a client the user named on the Requests page (settings.clientLooks)
  // after the agents magpie knows, which it never stands over
  // In a list of agents magpie's own
  // requests go by what they are (app.js's ownAgentName), not as an agent
  // named "magpie" (eiyuuzaki2333 on X). The stage and the rows keep
  // "magpie": there it is the caller, and a row's tag says what it asked.
  const ownNamed = (a) => a && ownAgentName(a.id) ? { ...a, name: ownAgentName(a.id) } : a;
  const agentOf = (id) => (state.clients || state.agents).find((a) => a.id === id)
    || (state.settings?.clientLooks?.[id] && { id, name: state.settings.clientLooks[id].name, icon: state.settings.clientLooks[id].icon || "generic" });
  // uaName is a client as the gateway names one it doesn't know
  // (usage.AgentOf): its User-Agent's product name, before the first / or
  // space, in lower case. "SillyTavern/1.12" is
  // sillytavern; a comma would part it in two (ParseRule)
  const uaName = (s) => String(s || "").trim().split(/[\/\s,]/)[0].toLowerCase();
  const agentName = (id) => agentOf(id)?.name || (id && id !== "other" ? id : t("your agent"));
  // callerName is who sent a request, as the stage and the lists name it:
  // the gateway key it came with, by the key's name now, else the name it
  // had then; a request with no named key, its agent (acezan on Discord:
  // a script's key read "Python-urllib"). srcOf is the stage's node for
  // it: each key's its own, two keys' scripts saying one User-Agent too.
  // Never the key's secret: a route carries its id and name alone.
  // An agent magpie knows keeps its name beside the key's, as Usage's
  // rows read ("DimCode · Server"): DimCode calling a Docker magpie by a
  // key named "Magpie" read as that alone (Yayoi_no_yume on X).
  // A request from another computer names it after (r.client, its name
  // when the gateway has learnt it, else its address): agents on two
  // computers sharing this one's gateway both read "DeepSeek Harness",
  // as one node, with nothing to say which asked (jzing.draw on Discord).
  // The stage's nodes say the computer on their small line (whoName,
  // computerOf), where a narrow node's cut name can't lose it.
  // A Codex turn another app ran (r.agentHost: T3 Code, Claude Code's
  // Codex plugin) is named by both, "T3 Code · Codex", and is a node apart
  // from Codex run on its own (#8590).
  function whoName(r) {
    const k = r.callerKey && (callerKeys.find((x) => x.id === r.callerKey)?.name || r.callerKeyName);
    const ag = r.agentHost ? `${agentName(r.agentHost)} · ${agentName(r.agent)}` : agentOf(r.agent)?.name;
    if (!k) return ag || agentName(r.agent);
    return ag && ag !== k ? `${ag} · ${k}` : k;
  }
  // A request a proxy passed on (r.clientFwd: magpie in a cluster behind
  // an ingress, which every client reached it through, named by the
  // cluster's DNS: justforlxz on X) is named by the client the proxy says
  // it came from, by the proxy's address, and told apart by it. That
  // address is the proxy's word, which the gateway judges nothing by: it
  // is shown as such under the pointer (proxyReported).
  const computerOf = (r) => r.clientFwd ? t("{client} via {proxy}", { client: r.clientFwd, proxy: r.client })
    : r.client ? r.clientName || r.client : "";
  // a node's small line has room for the client alone: the proxy is under
  // the pointer, and in the rows and the panel's rows
  const nodeComputer = (r) => r.clientFwd || computerOf(r);
  const proxyReported = (r) => t("{client}, as the proxy at {proxy} reported it", { client: r.clientFwd, proxy: r.clientName ? `${r.clientName} (${r.client})` : r.client });
  const callerName = (r) => [whoName(r), computerOf(r)].filter(Boolean).join(" · ");
  // whoText: whoName's words (and a tail after them: the computer's), the
  // gateway key's name in a span of its own. A key's name is the user's
  // own label (own-name), which Hide accounts doesn't hide as an account
  // of the same text (0xBCD18E on X).
  function whoText(r, tail = "") {
    const f = document.createDocumentFragment(), s = whoName(r);
    const k = r.callerKey && (callerKeys.find((x) => x.id === r.callerKey)?.name || r.callerKeyName);
    if (k && (s === k || s.endsWith(" · " + k))) f.append(s.slice(0, s.length - k.length), el("span", "own-name", k));
    else f.append(s);
    if (tail) f.append(" · " + tail);
    return f;
  }
  // setWho: e says whoText(r), written only when its words change, as
  // setText
  const setWho = (e, r) => { if (e.textContent !== whoName(r)) e.replaceChildren(whoText(r)); };
  // callerLines head a caller's tooltip: its name, then its agent's when
  // the name doesn't say it already, then its computer's address when the
  // name gives the computer's name, or what the proxy reported
  const callerLines = (r) => {
    const c = callerName(r), a = agentName(r.agent);
    return [...(r.agentHost || c === a || c.startsWith(a + " · ") ? [c] : [c, a]), ...(r.clientFwd ? [proxyReported(r)] : r.client && r.clientName ? [r.client] : [])];
  };
  // one proxy's clients each their own; a proxy's word never joins a
  // computer that reached magpie itself (the "\u0003")
  const srcOf = (r) => (r.callerKey ? r.agent + "\u0001" + r.callerKey : r.agent) + (r.client ? "\u0002" + (r.clientFwd ? "\u0003" + r.clientFwd : r.client) : "") + (r.agentHost ? "\u0004" + r.agentHost : "");
  // userShown is an account of provider as the user named it in magpie
  // (provider.AccountNames, #1515), else as its plugin's usage names it
  // (accountUsers, #4416), else as its vendor names it. The name
  // is looked up as the page is drawn, by the account a request kept (its
  // vendor's name, which the user's name is kept by), so every request
  // reads by the name the account has now, one from before a rename too
  // (plugins#310: a renamed Kiro account kept its old name on requests
  // made after). Requests are still told apart by that vendor's name.
  const userShown = (provider, user) => user && shownText(provider, user) || user;
  // keyRef is the key a weighed key is (its id is provider#key, a
  // provider's only key its id alone)
  const keyRef = (w) => { const i = String(w.id || "").lastIndexOf("#"), ks = provById(w.provider)?.keyList; return i >= 0 ? w.id.slice(i + 1) : ks?.length === 1 ? ks[0].id : ""; };
  // whoShown is the account or key a weighed one is, as the user named it
  // now (shownOf): a key by its name, which a rename after the request
  // changes too, else by what the trace kept (the name then, or the mask)
  const whoShown = (w) => w.kind === "account" ? userShown(w.provider, w.who) : w.kind === "key" ? shownText(w.provider, "", keyRef(w), w.who) || w.who : w.who;
  // idShown names what a rest or a try kept by id alone (provider@user,
  // provider#key, provider) as whoShown would
  // (RestParts in internal/provider: the first mark ends the provider's id,
  // the first "/" after it the account or key, a model after that)
  const idShown = (id) => {
    const s = String(id || ""), m = s.search(/[@#/]/);
    if (m <= 0) return provById(s)?.name || s;
    const pid = s.slice(0, m), [who, ...model] = s.slice(m + 1).split("/"), md = model.length ? " · " + model.join("/") : "";
    if (s[m] === "@") return userShown(pid, who) + md;
    if (s[m] === "#") return (shownText(pid, "", who) || who) + md;
    return (provById(pid)?.name || pid) + " · " + s.slice(m + 1);
  };
  // whoOnly names a seat under a heading that already names its provider
  const whoOnly = (w) => w.kind === "provider" ? w.name : whoShown(w);
  // whoOwn: the seat goes by the name the user gave it (an account's, a
  // key's), which Hide accounts leaves in sight (.own-name)
  const whoOwn = (w) => w.kind === "account" ? !!(w.who && accountNameOf(provById(w.provider), w.who))
    : w.kind === "key" && !!keyOf(provById(w.provider), keyRef(w))?.name;
  // seatCls marks the element naming a seat alone; seatPart is that name
  // as a part of a longer text (setTip, partsEl), for Hide accounts to take
  // it for what it is: the user's own word, or an account (#2462)
  const seatCls = (w) => whoOwn(w) ? " own-name" : w.kind === "account" ? " acct-raw" : "";
  const seatPart = (w) => ({ text: whoShown(w), own: whoOwn(w), raw: w.kind === "account" && !whoOwn(w) });
  // where names one as a place a request went: the provider, and the
  // account or key when it has one and it isn't named as the provider
  const where = (w) => { const n = w.name || w.provider, s = w.kind !== "provider" && w.who && whoShown(w); return s && s !== n ? `${n} · ${s}` : n; };
  // seatBits is a text in parts, the seats of the places named in it (where),
  // in the order they stand there, each a part of its own
  function seatBits(text, ...ws) {
    const out = [];
    for (const w of ws) {
      const at = w ? where(w) : "", i = w && at !== (w.name || w.provider) ? text.indexOf(at) : -1;
      if (i < 0) continue;
      const s = seatPart(w), end = i + at.length;
      out.push(text.slice(0, end - s.text.length), s);
      text = text.slice(end);
    }
    return text ? [...out, text] : out;
  }
  const partsEl = (tag, cls, parts) => {
    const e = el(tag, cls);
    e.append(...partEls(parts));
    return e;
  };
  // seatIn is a text naming w (who) as what to append: its account or key
  // an element of its own, for the same
  const seatIn = (text, w) => {
    const s = w && w.kind !== "provider" ? seatPart(w) : null, i = s?.text ? text.indexOf(s.text) : -1;
    return i < 0 ? [text] : partEls([text.slice(0, i), s, text.slice(i + s.text.length)]);
  };
  // seatsIn is a sentence in parts, every account and named key of ws in
  // it, wherever it says one, a part of its own (the story's lines, #2462);
  // not in a model's id, as the teamx of teamx/gpt-5 is a provider. One
  // that is magpie's own word there (said: an account called 账号 in "the
  // only account that can serve it", at `at` of the whole line) stays;
  // seatsOf are those a request's sentences may name
  const seatsOf = (r, ...ws) => [...new Set([...ws, ...r.order, ...(r.left || [])].filter(Boolean))];
  function seatsIn(text, ws, line = text, at = 0) {
    const seats = new Map(), out = [];
    for (const w of ws) {
      const s = w.kind === "provider" ? null : seatPart(w);
      if (s?.text && (s.raw || s.own && !seats.has(s.text))) seats.set(s.text, s);
    }
    let from = 0;
    for (let i = 0; seats.size && i < text.length; i++) {
      if (/[A-Za-z0-9_]/.test(text[i - 1] || "")) continue;
      let hit = null;
      for (const [n, s] of seats) if (n.length > (hit?.text.length || 0) && text.startsWith(n, i) && !/[A-Za-z0-9_/]/.test(text[i + n.length] || "")) hit = s;
      if (!hit) continue;
      const n = hit.text;
      out.push(text.slice(from, i), hit);
      from = i + n.length;
      i = from - 1;
    }
    out.push(text.slice(from));
    return out.filter((x) => x !== "");
  }
  // toldOf is a sentence about a request, about its member w, as the
  // caption takes it (say)
  const toldOf = (r, text, w) => text ? { parts: seatsCut(text, r, w).flatMap((x) => x.parts) } : null;
  // who names one in a sentence: a key by its provider too, as its name
  // or mask alone can't say which provider it is (#6982)
  const who = (w) => w.kind === "key" ? where(w) : whoOnly(w);
  // one held at what the user lets it spend, a provider's budget (#1410)
  // or a key's spend cap, comes as capped 100 too, with figures of its
  // own: it says those, in the currency they were typed in, never a usage
  // window's cap nobody set (a spent budget read "held at its 100% usage
  // cap")
  const spendHeld = (w) => w.capped > 0 && (w.budgetTokens > 0 || w.spendCap > 0);
  // spendSums: what is spent, held by requests under way, and the most
  const spendSums = (w) => {
    if (w.budgetTokens > 0) {
      const n = (v) => tokens(v || 0).replace(/\.0(?=\D)/, "");
      return { spent: n(w.tokensUsed), flight: w.tokensFlight > 0 ? n(w.tokensFlight) : "", cap: t("{n} tokens", { n: n(w.budgetTokens) }) };
    }
    const cny = w.spendCur === "cny" && w.spendRate > 0;
    const money = (v) => (cny ? "¥" : "$") + (v || 0).toFixed(2), own = (v) => money((v || 0) * (cny ? w.spendRate : 1));
    return { spent: own(w.spent), flight: w.spendFlight > 0 ? own(w.spendFlight) : "", cap: money(cny ? w.spendAmount : w.spendCap) };
  };
  const spendUsed = (w) => t({ week: "{spent} of {cap} this week", month: "{spent} of {cap} this month", total: "{spent} of {cap} in all" }[w.spendPeriod] || "{spent} of {cap} today", spendSums(w));
  const spendWord = (w) => w.spendUnread ? t("usage not known") : t(w.budget ? "budget used up" : "spend cap used up");
  // spendWhy is the whole of it, with when it goes on: a cap in all has no
  // renewal, so only raising it does
  const spendWhy = (x) => {
    if (x.spendUnread) return t("{who} is left out: {why}.", { who: who(x), why: t(x.budget ? "MegaPie's usage can't be read right now, so the provider is held rather than spend past its budget" : "MegaPie's usage can't be read right now, so the key is held rather than spend past its cap") });
    const { flight } = spendSums(x), back = known0(x.capBack) ? at(x.capBack) - now() : 0;
    return [
      t(x.budget ? "{who} is left out: its provider's budget is used up ({used})." : "{who} is left out: the spend cap set on it is reached ({used}).", { who: who(x), used: spendUsed(x) }),
      flight && t("Requests under way hold {n} more.", { n: flight }),
      back > 0 ? t("It is back in {d}, or once you raise it under Providers.", { d: dur(back) }) : x.capBack ? "" : t("It is back once you raise it under Providers."),
    ].filter(Boolean).join(" ");
  };
  // why one is left out: an account's plan lacks the model; a key's list
  // from its vendor does — relays list each key its own group's models
  // or the user set the account or key to serve other models only (#474)
  // or it is held at the usage cap the user set on the account. Signed
  // out, it says so, as its row under Providers does; held as what it
  // has left can't be read (Unread), it says that is unknown, never that
  // it is at its cap (chen on Discord: a Raccoon account whose sign-in
  // its vendor refused read "held at its 90% usage cap")
  const unlistedWord = (w) => w.refused ? t("refused this conversation earlier") : w.heldBy ? t("not an account {group} may use", { group: w.heldBy }) : w.held ? t("not an account the gateway key may use") : (w.capped || w.noCredits) && signedOut(w) ? t("Sign-in required") : spendHeld(w) ? spendWord(w) + (w.spendUnread ? "" : " · " + spendUsed(w)) : w.noCredits ? t(w.wallet ? "held: its allowance used up, not let spend its wallet balance" : "held: its allowance used up, set not to spend credits") : w.capped && w.unread && !cardOf(w) ? (cardError(w) ? t("Allowance unavailable — hover for why") : t("what's left not known yet")) : w.capPace ? t("held: ahead of its pace") : w.capped ? t("held at its {cap}% usage cap", { cap: w.capped }) : w.standIn ? t("set never to be another model's fallback") : w.barred ? t("set to serve other models, not {model}", { model: w.model }) : w.kind === "key" ? t("{name}'s list for this key has no {model}", { name: w.name, model: w.model }) : t("its plan doesn't list {model}", { model: w.model });
  // noURLWord: its keys are all set to a protocol its provider has no URL
  // for, so it went out on the URLs it has (#1702)
  const noURLWord = (w) => t("key set to {api} only, no {api} URL · sent on the others", { api: API[w.noURL] || w.noURL });
  // group is the tier Smart and Use before expiry put one in: 90% of a
  // week alone (weekLow) is kept with those that have room, as what it
  // has left is lost at its reset (ysicing_01858 on Discord)
  const group = (w) => w.used >= 98 ? "spent" : w.used >= 90 && !w.weekLow ? "low" : "fine";
  // tiered: its routing holds one running low back (routes.seatTier)
  const tiered = (w) => !w.routing;
  const renews = (w) => (w.renews || []).map((s) => known0(s) ? at(s) : 0);
  // usedRenews is when the window w.used is the share of renews: a row
  // says the two together, so they are of one window, a Factory account's
  // 32% of its week renewing with the week, not with its month (#1778).
  // Without it (a route from before the gateway said so) only an account
  // of one window says when.
  const usedRenews = (w) => known0(w.usedRenews) ? at(w.usedRenews) : (w.renews || []).length === 1 ? renews(w)[0] : 0;
  // renewsBy is renews as Smart ranks them, the gateway's own key (soon,
  // Allowance.Renewal): a credit pack ending before its window resets
  // renews then (#5646), an auto-used Codex reset that starts the windows
  // again sooner (restarts) too (#718), and the biggest windows that
  // can't be used up before they renew any more (unreached: a month its
  // weeks can't carry) rank it no more (#5639). A route from before the
  // gateway told soon is read from renews and restarts.
  const renewsBy = (w) => {
    if (w.soon) return w.soon.slice(w.unreached || 0).map((s) => known0(s) ? at(s) : 0);
    const rs = known0(w.restarts) ? at(w.restarts) : 0;
    return renews(w).slice(w.unreached || 0).map((x) => rs && (!x || rs < x) ? rs : x);
  };
  // lapseOf: when the soonest of its credits left are lost (Seat.Lapse),
  // 0 when not told; expiresAt: its k-th window as ranked is that end
  // rather than its reset, as its credits run out first
  const lapseOf = (w) => known0(w.lapse) ? at(w.lapse) : 0;
  const expiresAt = (w, k) => {
    const H = 3600e3, x = renewsBy(w)[k], l = lapseOf(w);
    return !!x && !!l && Math.floor(x / H) === Math.floor(l / H) && !known0(w.restarts);
  };

  // cmpRenews orders two accounts as Smart does: their windows, the
  // biggest first, to the hour, one not known after those known; then,
  // renewing in the same hours, the one whose credits lapse first, one
  // telling none after (routes.Smart). It says which window decided, k,
  // or that the lapse did.
  function cmpRenews(a, b) {
    const ra = renewsBy(a), rb = renewsBy(b), H = 3600e3;
    for (let k = 0; k < ra.length || k < rb.length; k++) {
      const x = ra[k] ? Math.floor(ra[k] / H) : 0, y = rb[k] ? Math.floor(rb[k] / H) : 0;
      if (x === y) continue;
      if (!x || !y) return { c: x ? -1 : 1, k };
      return { c: x < y ? -1 : 1, k };
    }
    const x = Math.floor(lapseOf(a) / H), y = Math.floor(lapseOf(b) / H);
    if (x !== y) return { c: !x || !y ? (x ? -1 : 1) : x < y ? -1 : 1, k: -1, lapse: true };
    return { c: 0, k: -1 };
  }

  // restModel is the one model a rest is for, "" when it is the account's
  // or key's as a whole (#1960): an account out of a pool that counts some
  // models only (Antigravity's Claude & GPT) still answers its others
  // (gemini-3.8-flash, in a pool of its own). The gateway names it; a kept
  // request from before it did has it on the end of the key it rests by,
  // after the model of the seat that carried it.
  const restModel = (rest, m) => rest.model || (m && rest.key?.endsWith("/" + m) ? m : "");
  // how long a rest is from a moment: now for a row, the moment it was
  // decided for the story of a request
  function restWhen(rest, from = now()) {
    const left = at(rest.until) - from;
    return left < 3600e3 ? t("back in {d}", { d: dur(left) }) : t("back at {time} · in {d}", { time: clock(rest.until), d: dur(left) });
  }
  // restHow says how long a failed account sits out, and what said so.
  function restHow(rest, from) {
    const d = dur(at(rest.until) - from), time = clock(rest.until);
    switch (rest.by) {
      case "retry-after": return t("It rests {d}, as the vendor's Retry-After says", { d });
      case "credit": return t("It sits out half an hour, until someone tops it up");
      case "window": return t("Its allowance is used up: it rests until that renews, at {time}", { time });
      case "resets": return t("It rests until {time}, when the vendor says the limit resets", { time });
      case "quota": return t("It rests 15 minutes: out of quota, with no word of when it resets");
      // a Codex account that holds credits, refused again once asked
      // again onto them: not benched until its window renews
      case "credits": return t("It holds credits, so it rests only {d} and its usage is read again, not until its allowance renews", { d });
      case "verify": return t("The vendor wants the account verified first: it rests half an hour, or until you say it's verified");
      // its provider set never to rest for a limit (provider.LimitRestOff)
      case "off": return t("It doesn't rest: its provider is set to ask it again after an error like this");
      // its provider set to rest only out of quota (provider.RateRestOff)
      case "rate-off": return t("It doesn't rest: it was rate limited with no sign of a used-up quota, and its provider rests only for that");
      // the vendor restricted the account itself (#1849): only its lifting,
      // which the vendor's appeal asks for, brings it back
      case "restricted": return t("The vendor restricted the account: it rests {d}, as only the vendor lifting the restriction brings it back. Appeal with the vendor; once it's lifted, try it again here", { d });
      // disabled for the vendor's terms (Google's ToS suspension): out
      // until the user tries it again or removes it, no time to wait out
      case "disabled": return rest.vendor && rest.vendor !== "Google" ? t("Disabled by {vendor}", { vendor: rest.vendor }) // it says no more than suspended
        : t("{vendor} disabled the account for its terms: it stays out until you try it again here or remove it. Appeal with {vendor} first", { vendor: rest.vendor || t("the vendor") });
      // xAI turned the account's requests away with a 403 that says neither
      // quota nor sign-in (restTurnedAway), n of them in a row
      case "turned-away": return rest.failures > 1
        ? t("{vendor} refused this account's requests {n} times in a row: it rests {d}, longer if it's refused again", { vendor: rest.vendor || t("the vendor"), n: rest.failures, d })
        : t("It rests {d}, longer if it fails again", { d });
      // an Azure key that answered before, refused 401: its subscription
      // disabled till its credit renews, asked in the background
      case "suspended": return t("Its key answered before, so the vendor has most likely suspended it (an Azure subscription out of credit): checked in the background, back as soon as it answers");
      // the vendor says the account's plan doesn't have the model (planLacks)
      case "plan": return t("Its plan doesn't include this model: it rests {d}, longer if refused again, or until MegaPie reads a changed plan", { d });
      case "backoff": return rest.why === "rate"
        ? t("It was rate limited again as soon as it was back ({n} times in a row): it rests {d}, longer each time until it answers", { n: rest.failures, d })
        : (rest.failures > 1
          ? t("It has failed {n} times in a row: it rests {d}, longer each time", { n: rest.failures, d })
          : t("It rests {d}, longer if it fails again", { d }))
          // asked in the background meanwhile, and back once it answers
          + (rest.probed ? " · " + t("checked in the background, back as soon as it answers") : "");
      case "cooldown": return rest.why === "rate"
        ? t("It cools down {d}: the vendor didn't say for how long", { d })
        : t("It rests {d}", { d });
      default: return t("It rests {d}", { d });
    }
  }

  // the model a request went on: the one asked for, or the one set for
  // an agent's subagents that magpie put a subagent on in its place
  const wentOn = (r) => (r.subagent && !r.subagent.kept ? r.subagent.to : r.model);

  // the routing of the group x's place is in: the innermost group in the
  // group (via), else the group asked for; "" when no group was
  const placeRouting = (r, x) => {
    const via = x.via || [];
    return via.length ? r.group?.subs?.find((s) => s.id === via[via.length - 1])?.routing || "" : r.group?.routing || "";
  };
  // a group routed in order tries each member whole, in its
  // place, over its own accounts or keys as its provider routes them
  // (planLevel): its members aren't weighed against each other
  const wholeMembers = (r, x) => !!r.group && placeRouting(r, x) === "order";
  // weighedWith is the rows x was weighed against, x among them: in a
  // group routed in order, its own member's; else every one
  // in its place (the group's own, or one group in it). A fallback is
  // weighed with its own provider's alone (plan). bitssly on X: an In
  // order group said its later members, whose allowance isn't known, went
  // after the first because the first's was
  function weighedWith(r, x) {
    const whole = wholeMembers(r, x);
    return r.order.filter((y) => !!y.fallback === !!x.fallback && viaKey(y) === viaKey(x) && (!(x.fallback || whole) || oneMember(r, x, y)));
  }
  const viaKey = (y) => (y.via || []).join(">");
  // oneMember: y is of x's member of its group, in the same place: the
  // same model on two pinned accounts is two members (#9671)
  const oneMember = (r, x, y) => viaKey(y) === viaKey(x) && y.provider === x.provider && y.model === x.model && (y.fixed || "") === (x.fixed || "") && !!y.fast === !!x.fast && pinOf(r, y) === pinOf(r, x);
  // pinOf: the account w's member of r's group is pinned to, as the seat's
  // stable accountId has it, "" when its member serves every account
  function pinOf(r, w) {
    const own = String(w.accountId || "").toLowerCase();
    if (!own) return "";
    const id = w.provider + "/" + w.model + (w.fixed ? ":" + w.fixed : "");
    return (r.group?.members || []).some((x) => {
      const [model, level, acct] = splitMember(x);
      return acct.toLowerCase() === own && model + (level ? ":" + level : "") === id;
    }) ? own : "";
  }

  // walletWhy: f, a prepaid wallet, goes before the next of its
  // provider's in its unit as it has more left (routes.byLeft, #3950)
  function walletWhy(r, f) {
    const o = r.order.find((x) => x !== f && !x.fallback && !x.rest && x.balance != null && x.provider === f.provider && x.unit === f.unit);
    return f.balance != null && o && f.balance > o.balance
      ? t("{who} goes first: of those alike, its wallet has the most left — {n}, where {other} has {m}.", { who: who(f), n: balText(f), other: who(o), m: balText(o) }) : null;
  }

  // why a request has no one weighed for it: magpie holds it before
  function noneWhy(r) {
    if (!r.done) return r.phase === "queue"
      ? t("This request waits for the turn before it on an account near its usage cap, so it goes out when that one is done.")
      : t("MegaPie hasn't routed this request yet, so who takes it isn't picked yet.");
    const held = capHeldSaid(r.capHeld, r.capHeld && who(r.capHeld));
    if (held) return held.long;
    if (r.error) return t("Nothing took this request: {error}", { error: r.error });
    return t("Nothing could take {model}.", { model: r.model });
  }

  // a price in words, a media request's by what its model is billed for
  // (SeatPrice.Unit); "" for a unit not known here
  const EACH = { image: "{p} an image", megapixel: "{p} a megapixel", second: "{p} a second", minute: "{p} a minute", character: "{p} a million characters", token: "{p} a million tokens" };
  const priceSays = (p) => p.free ? t("free")
    : EACH[p.unit] ? t(EACH[p.unit], { p: fmtCost({ cost: p.each }) })
    : p.unit ? ""
    : t("{in} in, {out} out a million tokens", { in: fmtCost({ cost: p.input }), out: fmtCost({ cost: p.output }) });
  // samePrice: two that cost as much; byPrice: whether those that cost
  // something could be compared: not a media request's of different units
  // (sameUnit in the gateway)
  const samePrice = (p, q) => p?.input === q?.input && p?.output === q?.output && p?.unit === q?.unit && p?.each === q?.each;
  const byPrice = (r, f) => !r.media || !f.price || !!f.price.free || r.order.every((x) => !x.price || x.price.free || x.price.unit === f.price.unit);
  // a media request's count lately, as it fades (Weighed.calls)
  const callsSay = (n) => n < .1 ? 0 : Math.max(1, Math.round(n));

  // why routing put the first where it did
  function firstWhy(r) {
    const f = r.order[0];
    if (!f) return noneWhy(r);
    const w = who(f);
    if (r.sealedTask && r.leadAccount === f.id) return t("{who} goes first: it answered the parent agent and may be needed to read this encrypted task.", { who: w });
    if (r.compaction && r.order.length === 1) return t("{who} compacted this conversation natively, and only it can read that compaction, so the conversation stays on it: other accounts aren't asked. Start a new conversation to use them.", { who: w });
    if (r.order.length === 1) {
      if (f.rest) return t("{who} is the only one, so it's tried though it is resting.", { who: w });
      return f.kind === "account" ? t("{who} is the only account on for {model} — nothing to choose between.", { who: w, model: wentOn(r) })
        : t("{name} has one key on — nothing to choose between.", { name: f.name });
    }
    if (f.rest) return t("Every one is resting after a failure, so {who}, first in line, is tried all the same.", { who: w });
    if (f.creditsLast) return t("Every one here has used up its allowance and goes on on its credits, set to spend them only after everything else, so {who}, first in line, goes first.", { who: w });
    if (f.fallback) {
      const name = r.order.find((x) => !x.fallback)?.name || r.provider;
      return t("{name} is resting, so its fallback {fb} goes first.", { name, fb: `${f.provider}/${f.model}` });
    }
    if (wholeMembers(r, f)) {
      // first as the group's member: by its place, or the round's pick;
      // weighed only against its own member's others, if any
      const own = weighedWith(r, f);
      if (own.length > 1) return firstWhy({ ...r, order: own, group: null });
      const ahead = r.order.filter((x) => x !== f && x.rest);
      return ahead.length
        ? t("In order: with {rested} resting after a failure, {who} is the first that can answer.", { rested: memList(ahead), who: w })
        : t("In order: {who} is first, and answers everything while it can.", { who: w });
    }
    const peers = r.order.filter((x) => x !== f && !x.fallback && !x.rest);
    const someKnown = r.order.some((x) => x.known);
    const rested = r.order.filter((x) => x !== f && !x.fallback && x.rest);
    const restedTo = (s) => rested.length ? t("With {rested} resting after a failure, {who} goes first: ", { rested: memList(rested), who: w }) + s : null;
    const acrossProviders = r.group && r.order.some((x) => !x.fallback && x.provider !== f.provider);
    switch (acrossProviders ? r.group.routing : f.routing) {
      case "order": return rested.length
        ? t("In order: with {rested} resting after a failure, {who} is the first that can answer.", { rested: memList(rested), who: w })
        : t("In order: {who} is first, and answers everything while it can.", { who: w });
      case "rotate": return t("In turn: this message goes to {who}, the next message to the one after.", { who: w });
    }
    // its provider set to be used first (Provider.UseFirst, routes.Seat.Lead):
    // Smart puts it ahead of the others it weighs it with, whatever they
    // have left (hzh_1119 on Discord)
    if (f.useFirst && peers.some((p) => !p.useFirst)) return restedTo(t("its provider is set to be used first."))
      || t("{who} goes first: its provider is set to be used first.", { who: w });
    // keys that read their own windows (a sub2api key's limits) are
    // weighed by them, as accounts are, and one not read yet beside them
    // too: told below as one
    if (f.kind === "key" && !someKnown) {
      if (!f.fit && peers.some((p) => p.fit > 0)) return t("{who} goes first: it's made for {api}, the API {model} is at home in, so nothing is translated.", { who: w, api: API[f.speaks] || f.speaks, model: f.model });
      return restedTo(t("the others go in their order.")) || t("{who} goes first: keys go in their order, those that suit the request first.", { who: w });
    }
    if (f.kind !== "account" && !f.known) return t("{who} goes first.", { who: w });
    if (f.learns && peers.some((p) => p.known)) return t("{who} goes first: what it has left isn't known yet, and its answer tells — kept behind those known, it would never answer and never be known.", { who: w });
    if (!f.known && !peers.some((p) => p.known)) return t("The vendor hasn't said yet what these accounts have left, so they go in their order: {who} first.", { who: w });
    if (group(f) === "spent" && f.credits) return t("Every account is all but used up, so {who} goes first: it goes on on its credits, which the vendor spends once its allowance is used up.", { who: w });
    if (group(f) !== "fine") return r.order.some((x) => x.kind !== "account" && x.known)
      ? t("Every key and account here is at 90% or more of its allowance, so the one with the most left goes first: {who}, at {n}.", { who: w, n: pct(f.used) })
      : t("Every account is at 90% or more of its allowance, so the one with the most left goes first: {who}, at {n}.", { who: w, n: pct(f.used) });
    const next = peers.find((p) => p.known && group(p) === "fine");
    const soon = renewsBy(f).find(Boolean);
    if (!next) return t("{who} goes first: it has quota to spare, and the others are kept for last.", { who: w });
    const { c, k, lapse } = cmpRenews(f, next);
    if (c < 0 && k === 0 && known0(f.restarts)) return t("{who} goes first: of those with quota to spare, its allowance starts again soonest — one of its Codex resets about to run out is used by itself in {d}, and what it has left then is lost. {other} renews later and keeps its own.", { who: w, d: dur(at(f.restarts) - at(r.time)), other: who(next) });
    // its credits run out before its window renews, and before the next
    // one's does: Smart ranked it by that end (#5646)
    if (c < 0 && k >= 0 && expiresAt(f, k)) return t("{who} goes first: its credits expire in {d}, before {other} renews, and what is left of them then is lost — so they're used first.", { who: w, d: dur(renewsBy(f)[k] - at(r.time)), other: who(next) });
    if (c < 0 && k === 0 && f.unreached) return t("{who} goes first: its longer window has more left than its shorter one can still let through before it renews, so the shorter one decides — it renews soonest, in {d}, and what it has left then is lost. {other} renews later and keeps its own.", { who: w, d: dur(renewsBy(f)[0] - at(r.time)), other: who(next) });
    if (c < 0 && k === 0) return t("{who} goes first: of those with quota to spare, its allowance renews soonest — in {d} — and what it has left then is lost. {other} renews later and keeps its own.", { who: w, d: dur(renewsBy(f)[0] - at(r.time)), other: who(next) });
    if (c < 0 && k > 0) return t("{who} goes first: its allowance renews in the same hour as {other}'s, and its shorter one sooner — in {d}.", { who: w, other: who(next), d: dur(renewsBy(f)[k] - at(r.time)) });
    // renewing in the same hour, its credits lapse first (Seat.Lapse)
    if (c < 0 && lapse) return t("{who} goes first: it renews within the same hour as {other}, but its credits expire sooner — in {d} — so they're used first.", { who: w, other: who(next), d: dur(lapseOf(f) - at(r.time)) });
    if (c === 0 && walletWhy(r, f)) return walletWhy(r, f);
    // the order given stands only where every key Smart sorts by ties
    if (c === 0 && soon) return t("{who} and {other} renew within the same hour, so the order given stays — and the vendor's prompt cache stays warm.", { who: w, other: who(next) });
    if (c === 0) return t("{who} goes first, in the order given: when its allowance renews isn't known.", { who: w });
    return t("{who} goes first.", { who: w });
  }

  // behindWhy is why an account Smart weighed, with quota to spare, isn't
  // the one tried first for the request it was weighed for, when its row
  // would otherwise say only what it has left and read as passed over
  // (demonyins on X: a Design Plan at 75% left, behind a Claude Max whose
  // week renewed sooner, read as paused): "kept" when the conversation
  // stays on the one that answered it, "sooner" when the first's allowance
  // renews sooner (cmpRenews, as the gateway ranks them), "expires" when
  // the first's credits expire sooner, the key Smart went by (#5646). null when it is
  // first, or behind for what the row or another reason says already.
  // A conversation kept on one Smart puts first anyway says "sooner" or
  // "expires", not "kept": a new conversation goes there too, and "kept"
  // read as every conversation stuck to one account (YsiCing on X: three
  // Codex accounts, two at 0% "conversation kept on another").
  // "own" when its provider, routed its own way in the group (the
  // gateway's ownRouting), put the first, an account of its own, ahead
  // (#9388, Kevin8 on Discord: WorkBuddy on Least used first in a group
  // on Free quota by expiry, the account that expired first said nothing)
  function behindWhy(r, w) {
    // the row's own seat: two members on one account (a model each) are
    // two rows of one id
    const f = r.order[0], x = r.order.find((y) => seat(y) === seat(w)) || r.order.find((y) => y.id === w.id);
    if (!f || !x || x === f || f.rest || f.fallback || x.fallback) return null;
    const kept = ["session", "turn", "cache"].includes(r.affinity?.why) ? "kept" : null;
    if (r.group && x.routing && x.routing !== placeRouting(r, x) && oneMember(r, x, f)) return r.sealedTask ? kept : kept || "own";
    if (x.routing || !x.known || group(x) !== "fine") return null;
    if (!weighedWith(r, x).includes(f) || memberSplit(r, f, x)) return null;
    if (r.sealedTask || f.learns || !f.known || group(f) !== "fine" || f.useFirst && !x.useFirst) return kept;
    const { c, k, lapse } = cmpRenews(f, x);
    return c >= 0 ? kept : lapse || expiresAt(f, k) ? "expires" : "sooner";
  }

  // memberSplit: the group that put x behind f, when it is one that takes
  // its members whole (in order) and f and x are of different
  // members of it — with the names of those members and the group; null
  // when they are of one member, or of a group that pools its members'
  // accounts (Smart and the rest), where what x has left is why
  function memberSplit(r, f, x) {
    if (!r.group) return null;
    const fv = f.via || [], xv = x.via || [];
    const subOf = (id) => r.group.subs?.find((s) => s.id === id);
    const at = (w, v, i) => i < v.length ? "group/" + v[i] : `${w.provider}/${w.model}${w.fixed ? ":" + w.fixed : ""}#${pinOf(r, w)}`;
    // a member pinned to an account is said with it: ChatGPT (a@x)
    const named = (w, v, i) => i < v.length ? subOf(v[i])?.name || v[i] : (w.name || w.provider) + (pinOf(r, w) && w.who ? ` (${whoShown(w)})` : "");
    let g = r.group;
    for (let i = 0; i <= Math.max(fv.length, xv.length); i++) {
      const a = at(f, fv, i), b = at(x, xv, i);
      if (a !== b) {
        const routing = g?.routing || "";
        if (routing !== "order") return null;
        // the first there by the round's pick, or by the order, not kept
        // on for its conversation
        if (r.affinity?.kept) return null;
        return { routing, member: named(x, xv, i), first: named(f, fv, i), group: g.name || g.id };
      }
      if (i >= fv.length || i >= xv.length) return null; // one member
      g = subOf(fv[i]);
    }
    return null;
  }

  // leftWhy is why a member was skipped before it was tried (r.left)
  const leftWhy = (x) => x.refused
    ? t("{who} is left out for now: it refused this conversation earlier.", { who: who(x) })
    : x.heldBy
    ? t("{who} is left out: the routing group {group} is held to other accounts of its provider.", { who: who(x), group: x.heldBy })
    : x.held
    ? t("{who} is left out: the gateway key asking may not use its account.", { who: who(x) })
    : x.window
    ? t("{who} is left out: this request is longer than its {n} context window, so it would only refuse it. It's asked only once every one with room is out of its allowance.", { who: who(x), n: ctxShort(x.window) })
    : (x.capped || x.noCredits) && signedOut(x)
    ? t("{who} is left out: it is signed out, so what it has left can't be read. Choose Sign in again on this account under Providers.", { who: who(x) })
    : spendHeld(x)
    ? spendWhy(x)
    : x.noCredits && x.wallet
    ? t("{who} is left out: a usage window is used up, and the account isn't let spend its wallet balance past the plan, so it counts as used up until that window renews.", { who: who(x) })
    : x.noCredits
    ? t("{who} is left out: a usage window is used up, and the account is set not to spend its credits, so it counts as used up until that window renews.", { who: who(x) })
    : x.capped && x.unread && !cardOf(x)
    ? t("{who} is left out: a usage cap is set on it and what it has left can't be read, so it isn't asked until a reading shows it has room.", { who: who(x) })
    : x.capped && x.capPace
    ? t("{who} is left out: {window} is {n} used with {gone}% of its time gone by, and is kept to its pace, so it goes on once time has caught up.", { who: who(x), window: winWord(x.capWindow), n: pct(x.used), gone: x.capped })
    : x.capped
    ? t("{who} is left out: a usage window is at {n}, past the {cap}% cap set on the account, so it counts as used up until that window renews.", { who: who(x), n: pct(x.used), cap: x.capped })
    : x.standIn
    ? t("{who} is left out: it is set never to be a fallback for another model.", { who: who(x) })
    : x.barred
    ? t("{who} is left out: it is set to serve other models, not {model}.", { who: who(x), model: x.model })
    : x.kind === "key"
    ? t("{who} is left out: {name} lists {model} to its other keys, not this one.", { who: who(x), name: x.name, model: x.model })
    : t("{who} is left out: its plan doesn't list {model}.", { who: who(x), model: x.model });

  // asides: the others' places, where they say something
  // Each line about one member says which (out.about): its logo is that
  // member's, not another's of the same name (tmr11235 on X: a ChatGPT API
  // account's "not known yet" line wore its Codex twin's logo, so the
  // Codex row read as known above and unknown below).
  function asides(r) {
    const out = [];
    out.about = []; // by the line's place: two may say the same words
    const of = (x, s) => { out.about[out.length] = x; out.push(s); };
    const told = new Set(); // the members told as behind by order
    const aff = affWhy(r, true) ? null : affWhy(r, false);
    if (aff) out.push(aff);
    const smart = (x) => !x.routing && (x.kind === "account" || x.known);
    // weighed with one known: its place among them is what Smart says
    const someKnown = (x) => weighedWith(r, x).some((y) => y !== x && y.known);
    const f0 = r.order[0];
    // signed out as the request was planned, or found so as it waited
    for (const x of r.order.filter((x) => x.signedOut)) of(x, t("{who} is signed out: it is asked only when nothing else is left.", { who: who(x) }));
    // as many conversations on it as Sessions at once lets it serve
    for (const x of r.order.filter((x) => x.sessionsFull)) of(x, x.sessionsFree
      ? t("{who} has no room for another session ({n} at once): a place is free at {time}.", { who: who(x), n: x.sessionsFull, time: freeClock(x.sessionsFree) })
      : t("{who} has no room for another session ({n} at once): each has a request running.", { who: who(x), n: x.sessionsFull }));
    for (const x of r.order.slice(1).filter((x) => !x.signedOut)) {
      // behind the first by a group's order, which take
      // each member whole: not by what x has left (Creat.wu: a group in
      // a group by weight, its accounts at 91%, read as passed over)
      if (x.creditsLast && f0 && !f0.creditsLast) {
        // behind everything not on its credits, as the user set it
        of(x, t("{who} has used up its allowance and goes on on its credits, which it is set to spend only after everything else: it is tried after every other account, key and fallback.", { who: who(x) }));
        continue;
      }
      const by = !x.rest && !x.sunk && !x.planPeak && f0 ? memberSplit(r, f0, x) : null;
      if (by && smart(x) && (x.known ? group(x) === "low" : someKnown(x))) {
        if (!told.has(by.member)) {
          told.add(by.member);
          out.push(t("{member} isn't passed over for being near its limit: it comes after {first} in {group}'s order.", { member: by.member, first: by.first, group: by.group }));
        }
        continue;
      }
      // in its plan's peak hours, behind the same model on another plan
      // (gateway's peak.go)
      if (x.planPeak && !x.rest && !x.sunk) of(x, t("{who} is in its plan's peak hours until {time}, when each call uses more of its allowance, so the same model on another plan goes first.", { who: who(x), time: clock(x.planPeak) }));
      else if (x.sunk && !x.rest) of(x, t("{who} was rate limited at {time} while it had quota left, so it went to the back: it comes round again once those ahead of it are rate limited in turn.", { who: who(x), time: clock(x.sunk) }));
      else if (x.rest) of(x, t("{who} is resting — {why}, {when} — so it waits at the back.", { who: who(x), why: `${x.rest.status} · ${failWord(x.rest.why, x.rest)}`, when: restWhen(x.rest, at(r.time)) }));
      else if (smart(x) && x.known && group(x) === "spent" && x.credits) of(x, t("{who} is at {n} of its allowance but goes on on its credits — ahead of those used up with nothing to go on with, after those with allowance left.", { who: who(x), n: pct(x.used) }));
      else if (smart(x) && x.known && group(x) === "spent" && weighedWith(r, x).length > 1) of(x, t("{who} is at {n} — all but used up, it answers only when nothing else can.", { who: who(x), n: pct(x.used) }));
      else if (smart(x) && x.known && group(x) === "low" && weighedWith(r, x).length > 1) of(x, t("{who} is at {n} — kept for when the others can't.", { who: who(x), n: pct(x.used) }));
      else if (smart(x) && x.learns && someKnown(x)) of(x, t("{who}: what it has left isn't known yet, and its answer tells, so it goes before those known.", { who: who(x) }));
      else if (smart(x) && !x.known && someKnown(x)) of(x, t("{who}: what it has left isn't known yet, so it goes after those known.", { who: who(x) }));
    }
    // past the cap set on it, which doesn't hold the auto mode check
    // (maoye_eth on X)
    for (const x of r.order.filter((x) => x.pastCap)) of(x, t("{who} is past the usage cap set on it, but a cap doesn't hold Claude Code's auto mode check: the check uses the room the cap keeps.", { who: who(x) }));
    const pooled = r.order.find((x) => !x.aside && x.kind === "key");
    // held back, the provider's accounts at once taken by those before it
    // in the list (01huadalang on Discord, ZCode)
    for (const x of r.order.filter((x) => x.reserve)) of(x, t("{who} is in reserve: {n} of its provider's accounts or keys take requests at once, the first in the list, so it's tried only once they have all failed.", { who: who(x), n: x.reserve }));
    for (const x of r.order.filter((x) => x.refused)) of(x, t("{who} refused this conversation earlier, so it is tried only after the others.", { who: who(x) }));
    for (const x of r.order.filter((x) => x.aside && !x.reserve)) of(x, t("{who} is made for {api}, not {other} as the keys routed over are, so it isn't one of them: it's tried after them.", { who: who(x), api: API[x.speaks] || x.speaks || t("any API"), other: API[pooled?.speaks] || pooled?.speaks || t("any API") }));
    for (const x of r.left || []) of(x, leftWhy(x));
    return out;
  }

  // affWhy tells whether a request stayed with who answered its
  // conversation last, and why — as the gateway decided it. With lead, only
  // when that is what put the first where it is.
  function affWhy(r, lead) {
    const a = r.affinity;
    if (!a) return null;
    const lw = r.order.find((x) => x.id === a.last), last = lw ? who(lw) : idShown(a.last);
    const routing = r.group ? r.group.routing : r.order[0]?.routing;
    const ago = known0(a.at) ? dur(at(r.time) - at(a.at)) : "";
    switch (a.why) {
      case "session": return t("Kept on {who}: it answered this conversation before, and affinity keeps a session with one account.", { who: last });
      case "turn": return t("Kept on {who}: {agent} is handing back tool results within turn {n}, and moving now would lose what the vendor cached of it.", { who: last, agent: agentName(r.agent), n: a.turn });
      case "cache": return t("Kept on {who}: {d} ago the vendor read {r} tokens of this conversation from its cache and wrote {w} to it; anyone else would be sent them afresh and paid in full.", { who: last, r: tokens(a.cacheRead || 0), w: tokens(a.cacheWrite || 0), d: ago });
      case "lead": return t("Put on {first}, where this session's {model} is: one session goes on one account.", { first: who(r.order[0]), model: a.leadModel || "" });
      case "compacted": return a.forked
        ? t("Put on {who}: the conversation this one came from was compacted into a plain-text summary there, so it goes on the same ChatGPT account.", { who: last })
        : t("Kept on {who}: this conversation was compacted into a plain-text summary, so MegaPie doesn't move it to another ChatGPT account.", { who: last });
      case "strict": return a.main ? t("{who}, a fallback, answered this conversation last. The provider's own {first} is ready again, but Stays is Strict, which never moves a conversation, so it stays on the fallback; new conversations go to {first}.", { who: last, first: who(a.main) }) : null;
      case "new-turn": return routing === "rotate"
        ? t("Turn {n} begins: in turn, it goes to the one after {who}, which answered the last turn — {next}.", { n: a.turn, who: last, next: who(r.order[0]) })
        : lead ? null : t("Turn {n} begins: affinity keeps a conversation only within a turn, so routing decides afresh.", { n: a.turn });
    }
    if (lead) return null;
    switch (a.why) {
      case "resting": return t("{who} answered this conversation last, but it is resting, so the conversation moves.", { who: last });
      case "spent": return t("{who} answered this conversation last, but its allowance is all but used up, so the conversation moves.", { who: last });
      case "reserve": return t("{who} answered this conversation last, but it is in reserve while those before it in the list can take requests, so the conversation moves back to them.", { who: last });
      case "credits": return t("{who} answered this conversation last, but it is on its credits now, set to spend them only after everything else, so the conversation moves to {first}.", { who: last, first: who(r.order[0]) });
      case "gone": return t("{who} answered this conversation last, but it is no longer one to route to.", { who: last });
      case "order": return r.group
        ? t("{who} answered this conversation last, but the group goes in order and {first}, ahead of it, is ready again, so turn {n} goes back to {first}.", { who: last, first: who(r.order[0]), n: a.turn })
        : t("{who} answered this conversation last, but the provider goes in order and {first}, ahead of it, is ready again, so turn {n} goes back to {first}.", { who: last, first: who(r.order[0]), n: a.turn });
      case "main": return t("{who}, a fallback, answered this conversation last, but the provider's own {first} is ready again, so turn {n} goes back to it.", { who: last, first: who(r.order[0]), n: a.turn });
      case "back": return t("{who} took this conversation while {first}, listed ahead of it in the group, couldn't; {first} is ready again, so turn {n} goes back to it.", { who: last, first: who(r.order[0]), n: a.turn });
      // Stays: Auto, at the first request after a compaction
      case "compaction": return t("{who} answered this conversation last, but its agent compacted it since, so little of it is cached there now, and routing decides afresh: it goes to {first}.", { who: last, first: who(r.order[0]) });
      case "refused": return t("{who} answered this conversation last, but refused it since, so the conversation goes to {first}.", { who: last, first: who(r.order[0]) });
      case "no-cache": return t("{who} answered this conversation last, but the vendor then read only {r} tokens of it from its cache and wrote {w} — not worth staying for.", { who: last, r: tokens(a.cacheRead || 0), w: tokens(a.cacheWrite || 0) });
      case "cold": return t("{who} answered this conversation {d} ago, longer than the 5 minutes a vendor keeps a prompt cached — so routing decides afresh.", { who: last, d: ago });
      case "off": return t("Affinity is off: each request is routed afresh, whoever answered its conversation before.");
    }
    return null;
  }

  // memList writes a sentence's list of members, names or the order's own;
  // while a story is told it is kept with what it counts, for its line to
  // fold (memsIn)
  let memLists = null;
  const memList = (xs, s) => {
    const of = (k) => xs.every((x) => x.kind === k);
    s ??= xs.map((x) => typeof x === "string" ? x : who(x)).join(", ");
    memLists?.set(s, { list: s, n: xs.length, say: of("account") ? "{n} accounts" : of("key") ? "{n} keys" : "{n} models" });
    return s;
  };
  // memsIn is the longest list in a line, when it takes more than a line of
  // the story's width: the steps' width is kept (memsW, measured again by
  // their observer), as reading it lays the page out (#3164)
  let memsW = 0, memsFont = "";
  const memsPen = document.createElement("canvas").getContext("2d");
  function memsIn(s) {
    let f = null;
    for (const l of memLists.values()) if (l.n > 3 && s.includes(l.list) && l.list.length > (f?.list.length || 0)) f = l;
    if (!f || !(memsW ||= steps.clientWidth)) return null;
    memsPen.font = memsFont ||= "12.5px " + getComputedStyle(steps).fontFamily;
    return memsPen.measureText(f.list).width > memsW - 20 ? f : null;
  }
  // memFold writes a line with its list folded to how many it names, opened
  // by a click anywhere on the line: dozens of a group's members took 11
  // lines before the story began (skingstyle48487 on X). One opened stays
  // open in the next requests' lines with the same list.
  const memsOpen = new Set();
  function memFold(li, s, f, told) {
    const b = el("button", "rt-memb", t(f.say, { n: f.n })), box = partsEl("div", "rt-mems", f.parts);
    b.type = "button";
    b.append(svg(CHEV, 11, 1.7));
    const draw = () => {
      box.hidden = !memsOpen.has(f.list);
      b.setAttribute("aria-expanded", String(!box.hidden));
    };
    draw();
    li.classList.add("folds");
    li.append(...told(s.replace(f.list, () => "\0")).flatMap((x) => {
      const i = typeof x === "string" ? x.indexOf("\0") : -1;
      return i < 0 ? [x] : [x.slice(0, i), b, x.slice(i + 1)];
    }), box);
    li.onclick = (e) => {
      // the list, and words of the line being selected, are for copying
      if (!b.contains(e.target) && (box.contains(e.target) || e.target.closest("button, a") || String(getSelection()))) return;
      if (!memsOpen.delete(f.list)) memsOpen.add(f.list);
      draw();
      storyDrawn = ""; // measured again at its new height
      holdStory();
    };
  }
  // nestedWhy tells which group in the group the one that went first came
  // through
  function nestedWhy(r) {
    const f = r.order[0];
    if (!f?.via?.length || !r.group) return [];
    const names = f.via.map((id) => r.group.subs?.find((s) => s.id === id)?.name || id);
    const inner = r.group.subs?.find((s) => s.id === f.via[f.via.length - 1]);
    return [t("{who} is one of {path}, a group in {name}; that group routes {mode}.", { who: who(f), path: names.join(" › "), name: r.group.name, mode: t(modeOf(inner?.routing || "")[0]).toLowerCase() })];
  }
  // how the reasoning a try was sent at came to be
  function effortNote(r, tr) {
    const agent = agentName(r.agent);
    // a group's member fixed at an effort is sent it whatever was asked
    if (tr.fixed) return r.effort && r.effort !== tr.effort
      ? t("{level} reasoning, fixed on this model in the group; {agent} asked for {asked}", { level: tr.effort, agent, asked: r.effort })
      : t("{level} reasoning, fixed on this model in the group", { level: tr.effort });
    return r.effort && r.effort !== tr.effort
      ? t("{level} reasoning: the model's nearest to the {asked} {agent} asked for", { level: tr.effort, agent, asked: r.effort })
      : t("{level} reasoning, as {agent} asked", { level: tr.effort, agent });
  }

  // a try in words, and how its reasoning came to differ from the agent's
  // answered: what the caption shows of a try that answered, its
  // figures each in a place of its own (Puremilk_chun on X: a sentence
  // whose length and line breaks moved with every value had the reader
  // look for each one again): who, on which model and at what effort over
  // the time it took, its tokens, its first token, its speed and how much
  // of its prompt the cache held. A figure not told is a dash in its place,
  // so the others stay where they are. The sentence is on hover, and in
  // the list of steps below.
  function answered(r, i) {
    const tr = r.tries[i], w = tried(r, tr), text = tryWhy(r, i);
    const card = () => {
      const box = el("div", "rt-done");
      const model = w ? (tr.auto?.length ? `${w.model} → ${tr.auto[tr.auto.length - 1].model}` : w.model) : tr.model || "";
      box.append(el("b", "who" + (w && w.kind !== "key" ? seatCls(w) : ""), w ? who(w) : idShown(tr.id)), el("span", "mdl", model || ""), el("span", "effort-of", tr.effort || ""));
      const v = outputSpeed(ledDecode(speedRow(r, tr)));
      const { prompt, read } = promptOf(r);
      for (const [value, label] of [
        [tr.ms ? took(tr.ms) : "", "Duration"],
        [r.tokens ? tokens(r.tokens) : "", "Tokens"],
        [tr.ttft ? took(tr.ttft) : "", "First token"],
        [v ? t("{n} tok/s", { n: Math.round(v) }) : "", "Speed"],
        [prompt ? hitPct(read / prompt) : "", "Cache"],
      ]) {
        const f = el("span", "fig" + (value ? "" : " none"));
        // the number large, its unit beside it small: "40 tok/s"
        const b = el("b"), m = value && /^([\d.,]+) (\S.*)$/.exec(value);
        if (m) b.append(m[1], el("small", "", " " + m[2]));
        else b.textContent = value || "—";
        // a hit rate's exact share on hover
        if (value && label === "Cache") f.title = hitTip(read, prompt);
        f.append(b, el("span", "", t(label)));
        box.append(f);
      }
      return box;
    };
    return { ...toldOf(r, text, w), card };
  }
  function tryWhy(r, i) {
    const tr = r.tries[i], said = trySaid(r, i);
    // a prompt turned away is turned away at every level: the level is no part of it
    if (!tr.effort || !r.effort || r.effort === tr.effort || tr.fail === "prompt") return said;
    const agent = agentName(r.agent);
    return said + (/[。！？]$/.test(said) ? "" : " ") + (tr.fixed
      ? t("The group fixes this model at {fixed} reasoning, in place of the {asked} {agent} asked for.", { fixed: tr.fixed, asked: r.effort, agent })
      : t("{level} is the model's nearest to the {asked} {agent} asked for.", { level: tr.effort, asked: r.effort, agent }));
  }

  // where a try's time went (gateway.TryNet, Discord Magic_zero: the
  // gateway looked slow): magpie's own, the network's on the way out, and
  // the vendor's, from the try's start to its end, the parts that took
  // none left out. Only a try whose request magpie sent itself has it: one
  // that went out some other way (a plugin's own fetch), or a trace from
  // before magpie measured it, says nothing more than the time it took.
  const ms1 = (n) => n < 10 ? t("{n} ms", { n: (Math.round(n * 10) / 10).toString() }) : took(Math.round(n));
  function timeParts(tr) {
    const n = tr.net, out = [], add = (who, label, v, up) => { if (v >= 0.1) out.push({ who, label, v, up }); };
    if (!n) return out;
    add("magpie", "Waiting for a slot", tr.queued || 0);
    add("magpie", "In MegaPie", n.own || 0);
    add("net", "Requests before it", n.before || 0);
    // what's left of the pool's wait once a dial is out is a rounding
    if ((n.pool || 0) >= 1) add("net", "Waiting for a connection", n.pool);
    add("net", "DNS", n.dns || 0);
    add("net", "Connecting", n.connect || 0);
    add("net", "TLS", n.tls || 0);
    // with how fast the body went up, when it told (TryNet.Up)
    add("net", "Sending", n.send || 0, n.up);
    add("vendor", "Vendor (first byte)", n.wait || 0);
    const head = n.head || 0;
    if (tr.ttft > 0) {
      add("vendor", "First token", tr.ttft - head);
      add("vendor", "Streaming", (tr.ms || 0) - tr.ttft);
    } else add("vendor", "Reading the reply", (tr.ms || 0) - head);
    return out;
  }
  // why a run was claude -p, by gateway.claudePrint's code
  const ENTRY_WHY = {
    off: "the interactive mode is turned off",
    os: "this system can't run the interactive mode",
    "no-shim": "this system can't run the interactive mode",
    missing: "Claude Code isn't installed on this computer",
    image: "the request has an image known by its URL, which only claude -p takes",
    "third-party": "the interactive mode was turned away over this agent's system prompt",
    unpasted: "the interactive mode here didn't take the message, or an image pasted into it; the plan counts claude -p at about twice the interactive mode's, and it starts without the interactive run's cache",
    "cache-marks": "the client's cache marks keep history that a fresh interactive run would write again",
    "auto-mode": "the agent gets Anthropic's auto mode check only this way",
  };
  // entryNote: what a try's entry point chip says (Try.Entry)
  function entryNote(tr) {
    if (tr.entry === "tui") return t("Claude Code ran this request in its interactive mode (TUI)");
    const why = ENTRY_WHY[tr.entryWhy];
    return t("Claude Code ran this request as claude -p") + (why ? ": " + t(why) : "");
  }
  const partTook = (p) => ms1(p.v) + (p.up > 0 ? " (" + speedText(p.up) + ")" : "");
  const WHO = { magpie: "MegaPie {ms}", net: "network {ms}", vendor: "vendor {ms}" };
  // why a try that went out some other way has no split (gateway.sentBy)
  const SENT_BY = {
    plugin: "Its plugin sent this request itself, so MegaPie can't split its time",
    claude: "Claude Code sent this request itself, so MegaPie can't split its time",
  };
  function timeSaid(tr) {
    const parts = timeParts(tr);
    if (!parts.length) return "";
    const sum = {};
    for (const p of parts) sum[p.who] = (sum[p.who] || 0) + p.v;
    const whose = Object.keys(WHO).filter((k) => sum[k] > 0).map((k) => t(WHO[k], { ms: ms1(sum[k]) }));
    return [t("Where the time went"), whose.join(" · "), parts.map((p) => t(p.label) + " " + partTook(p)).join(" · ")].filter(Boolean).join(": ");
  }
  function timeElement(tr) {
    const parts = timeParts(tr), total = parts.reduce((a, p) => a + p.v, 0) || 1;
    const box = el("div", "rt-time");
    const head = el("div", "rt-time-head", t("Where the time went"));
    const sum = {};
    for (const p of parts) sum[p.who] = (sum[p.who] || 0) + p.v;
    for (const k of Object.keys(WHO)) if (sum[k] > 0) head.append(el("span", "rt-time-who " + k, t(WHO[k], { ms: ms1(sum[k]) })));
    const bar = el("div", "rt-time-bar");
    bar.setAttribute("aria-hidden", "true");
    const list = el("ul", "rt-time-parts");
    for (const p of parts) {
      const seg = el("span", p.who);
      seg.style.flexGrow = String(p.v / total);
      seg.title = t(p.label) + " " + partTook(p);
      bar.append(seg);
      const li = el("li", p.who);
      li.append(el("span", "k", t(p.label)), el("span", "v", partTook(p)));
      list.append(li);
    }
    box.append(head, bar, list);
    return box;
  }

  // what the gateway adds to WorkBuddy's "unapproved channel" refusal
  // (provider.WBRefusedHint, #182): the agent gets it in English, the page
  // says it apart from the vendor's words, in its own language
  const WB_REFUSED = "WorkBuddy refuses chats from Codex and Claude Code (their system prompt); use it from Hermes, OpenCode or Pi, or add another provider to this group";
  // what it adds to a vendor's edge firewall's block page (provider.BlockedHint)
  const BLOCKED = "the provider's network firewall blocked requests from this IP; wait a while, or switch to another network or proxy";
  // what the ZCode plugin adds to the Start Plan's 405 code 3012, an
  // account ZCode's risk control blocked (provider.ZCodeRestrictedHint,
  // plugins#348)
  const ZCODE_BLOCKED = "ZCode's risk control blocked this account for unusual activity (code 3012); it rests, and the group's other providers are used. If the ZCode app fails on this account too, only ZCode support can lift the block";
  // what it adds to Antigravity's 429 for Claude Code's and the Agent SDK's
  // system prompt (antigravityTurnedAwayHint, #666, #1425)
  const AG_TURNED_AWAY = "Antigravity answers this 429 to the system prompt of Claude Code and the Claude Agent SDK (Claude Desktop's chats) whatever quota is left, so it is not a quota and waiting won't help; use another provider for these chats, or put one after Antigravity in a routing group";
  // what it adds to the same 429 for Codex's own GPT-5 system prompt, which
  // a thread begun on a GPT model keeps after a switch (antigravityCodexHint)
  const AG_CODEX = "Antigravity answers this 429 to Codex's own system prompt for GPT-5 models whatever quota is left, so it is not a quota and waiting won't help; a Codex chat begun on a GPT model keeps that prompt after a model switch or a fork, so start a new chat on this model";
  // what it adds to the same 429 for Hermes Agent's persona, today's or the
  // earlier one (antigravityHermesHint)
  const AG_HERMES = "Antigravity answers this 429 to Hermes Agent's default persona (\"You are Hermes Agent, …\" in its SOUL.md), the current one and the earlier one alike, whatever quota is left, so it is not a quota and waiting won't help; MegaPie sends it as \"You're Hermes Agent, …\", which goes through, so start SOUL.md another way, or use another provider for these chats";
  // ... for OpenCode's prompts (antigravityOpenCodeHint)
  const AG_OPENCODE = "Antigravity answers this 429 to OpenCode's system prompt (\"You are OpenCode, …\") whatever quota is left, so it is not a quota and waiting won't help; MegaPie sends that line as \"You're OpenCode, …\", which goes through, so use another provider for these chats, or put one after Antigravity in a routing group";
  // ... for Codex's prompt for a model it has none of its own for
  // (antigravityCodexCLIHint)
  const AG_CODEX_CLI = "Antigravity answers this 429 to Codex's prompt for a model it has none of its own for (\"You are a coding agent running in the Codex CLI\") whatever quota is left, so it is not a quota and waiting won't help; MegaPie sends that line as \"You're …\", which goes through, so use another provider for these chats, or put one after Antigravity in a routing group";
  // ... for pi's default prompt (antigravityPiHint)
  const AG_PI = "Antigravity answers this 429 to pi's default system prompt (\"You are a coding assistant running inside pi\") whatever quota is left, so it is not a quota and waiting won't help; MegaPie sends that line as \"running within pi\", which goes through, so give pi a system prompt of your own (--system-prompt) or use another provider for these chats";
  // what it adds to the same 429 for oh-my-pi's RFC 2119 line
  // (antigravityRFCHint)
  const AG_RFC = "Antigravity answers this 429 to the line \"RFC 2119 keywords: MUST, REQUIRED, SHOULD, RECOMMENDED, MAY, OPTIONAL.\" that starts oh-my-pi (omp)'s system prompt, and to any prompt that has it, whatever quota is left, so it is not a quota and waiting won't help; MegaPie sends that line as \"RFC 2119 key words: …\", which goes through, so this one came from a copy of it that was worded another way";
  // what it adds to WorkBuddy's 403 11140 for an account it restricted
  // (provider.WBRestrictedHint, #1849)
  const WB_RESTRICTED = "WorkBuddy restricted this account for unusual activity; it stays out until WorkBuddy lifts that, which an appeal (Submit feedback in WorkBuddy) asks for";
  // what it adds to GitHub's refusal of a Copilot account under its terms
  // (provider.CopilotToSHint)
  const COPILOT_TOS = "GitHub turned this account's Copilot requests away under its Terms of Service (its limits on automated and heavy use), not for its sign-in, so signing in again doesn't help; the account rests, and other accounts and providers are used. If it lasts, look for mail from GitHub about the account, or ask GitHub Support";
  // what it adds to the Cline API's 401 for a ClinePass key it doesn't
  // take, whose own words tell the user to update Cline
  // (provider.ClineKeyHint)
  const CLINE_KEY = "Cline didn't take this provider's API key: it is mistyped, deleted, or not a Cline API key. Its advice to update applies to Cline's own app, not to MegaPie; make a key at app.cline.bot under Settings › API Keys and paste it into this provider";
  // what it adds to a vendor's refusal of an account it suspended, its name
  // first (provider.SuspendedHint), and to xAI's of one its chat endpoint
  // isn't open to (provider.XAIDeniedHint)
  const SUSPENDED = "{vendor} has suspended this account: it isn't asked again until you press Check again on it in MegaPie, and other accounts and providers are used meanwhile";
  const SUSPENDED_BY = new Map(["xAI", "Kiro", "AutoClaw"].map((vendor) => [SUSPENDED.replace("{vendor}", vendor), { vendor }]));
  const XAI_DENIED = "xAI turns this account away from its chat API whatever is asked, so it rests, and other accounts and providers are used meanwhile";
  const HINTS = [...SUSPENDED_BY.keys(), XAI_DENIED, WB_REFUSED, BLOCKED, ZCODE_BLOCKED, AG_TURNED_AWAY, AG_CODEX, AG_HERMES, AG_OPENCODE, AG_CODEX_CLI, AG_PI, AG_RFC, WB_RESTRICTED, COPILOT_TOS, CLINE_KEY];

  function trySaid(r, i) {
    const tr = r.tries[i], w = tried(r, tr), agent = agentName(r.agent);
    let name = w ? `${who(w)} (${w.model})` : idShown(tr.id);
    // Copilot's Auto: the model it picked last, which this try went as
    if (w && tr.auto?.length) name = `${who(w)} (${w.model} → ${tr.auto[tr.auto.length - 1].model})`;
    if (tr.effort && tr.fail !== "prompt") name += " " + t("at {level} reasoning", { level: tr.effort });
    if (!tr.done) return t("{who} is answering…", { who: name });
    // what came of a try is what the gateway did next, never guessed from
    // where it stood in the order: a later try is the request going on,
    // as the gateway appends one only as it asks it, and with none the
    // error ended the request, the agent's once the route is done (#2281)
    const next = r.tries[i + 1], nw = next && tried(r, next);
    // a Codex reset spent by itself: with Codex's own sign-in the one try
    // it was spent for is the one that then answered
    const spent = tr.reset && tr.status < 400
      ? t("Its week was used up, so one of {account}'s Codex resets was used by itself first.", { account: userShown(w?.provider, tr.reset.who) }) + " "
      // Codex's own sign-in asked again onto its credits: the one try
      : tr.credits && tr.status < 400
      ? t("Its allowance had just run out and it was refused, so it was asked again at once to spend its credits.") + " "
      : "";
    if (tr.status < 400 && tr.fail)
      return tr.rest
        ? t("{who} began answering, then broke off · {fail}. {agent} got what was said before the error; {how}, so {agent}'s next request goes to another first.",
          { who: name, fail: failWord(tr.fail, tr.rest), how: restHow(tr.rest, at(tr.start) + (tr.ms || 0)), agent })
        : t("{who} began answering, then broke off. {agent} got what was said before the error; the conversation isn't kept on {who} for its next request.", { who: name, agent });
    if (tr.status < 400) {
      const tk = (r.tokens ? " · " + t("{n} tokens", { n: tokens(r.tokens) }) : "") + firstNote(r, tr);
      return spent + (i > 0
        ? t("{who} answered in {ms}{tk}. {agent} got one clean reply and never saw the {n} that failed first.", { who: name, ms: took(tr.ms), tk, agent, n: i })
        : t("{who} answered in {ms}{tk}.", { who: name, ms: took(tr.ms), tk }));
    }
    if (tr.reset)
      return t("{who} answered {status}: its week is used up and nobody else could take the request, so one of {account}'s Codex resets was used by itself and the request is asked again, before any of the reply reaches {agent}.",
        { who: name, status: tr.status, account: userShown(w?.provider, tr.reset.who), agent });
    // a Codex account that holds credits, refused as its allowance ran
    // out: asked again at once, for the vendor to spend its credits
    if (tr.credits)
      return t("{who} answered {status}: its allowance had just run out, but the account holds credits, which the vendor spends once the allowance is used up, so it is asked again at once, before any of the reply reaches {agent}.",
        { who: name, status: tr.status, agent });
    if (tr.fail === "canceled")
      return t("{agent} canceled the request while {who} was answering: nobody failed, so nobody rests and nobody else is asked.", { who: name, agent });
    if (tr.fail === "auth")
      return next
        ? t("{who} could not authenticate. Sign in again in MegaPie; this login is not retried. The request went to {next}.", { who: name, next: nw ? who(nw) : t("the next") })
        : t("{who} could not authenticate. Sign in again in MegaPie; this login is not retried. No other account could answer.", { who: name });
    if (tr.fail === "foreign")
      return t("{who} couldn't read the reasoning another account wrote earlier in this conversation, so it is asked again without it, before any of the reply reaches {agent}.", { who: name, agent });
    if (tr.fail === "floor")
      return t("{who} takes no request for a reply as short as this one asked for, so it is asked again for the shortest it gives, before any of the reply reaches {agent}.", { who: name, agent });
    if (tr.fail === "update")
      return t("{who} turned away the reasoning effort changed mid-conversation as an update that keeps its cache, so it is asked again at the new effort the usual way, before any of the reply reaches {agent}.", { who: name, agent });
    if (tr.fail === "verify" && !r.tries[i + 1])
      return t("{who} answered {status}: the vendor wants the account verified before it serves it again, and nobody is left to try, so {agent} gets the error with how to verify it. For a minute {agent}'s retries get the same answer without asking the vendor.", { who: name, status: tr.status, agent });
    if (tr.fail === "refused")
      return r.tries[i + 1]
        ? t("{who}'s safety filter refused the request before saying anything, so it goes on to the next before any of the reply reaches {agent}. Nothing is wrong with {who}, so it doesn't rest.", { who: name, agent })
        : t("{who}'s safety filter refused the request before saying anything, and nobody is left to try, so {agent} gets an error saying so, not an empty reply to ask again for.", { who: name, agent });
    if (tr.fail === "prompt")
      return r.tries[i + 1]
        ? t("{who} answered {status}: the vendor turns away {agent}'s system prompt whichever account it goes to, so it goes on to the next before any of the reply reaches {agent}. Nothing is wrong with {who}, so it doesn't rest.", { who: name, status: tr.status, agent })
        : t("{who} answered {status}: the vendor turns away {agent}'s system prompt whichever account it goes to, and nobody else is left to try, so {agent} gets the error. Nothing is wrong with {who}, so it doesn't rest.", { who: name, status: tr.status, agent });
    if (tr.fail === "sight")
      return t("{who} answered {status}: it takes no images, so it is asked again with the images described by the image recognition model, before any of the reply reaches {agent}. Later requests to it are described first. Nothing is wrong with {who}, so it doesn't rest.", { who: name, status: tr.status, agent });
    if (tr.fail === "toolimages")
      return t("{who} answered {status}: it takes no image in a tool's result, so it is asked again with the tool's images in a message after the result, before any of the reply reaches {agent}. Later requests to it are sent the same way. Nothing is wrong with {who}, so it doesn't rest.", { who: name, status: tr.status, agent });
    if (tr.fail === "shape")
      return t("{who} answered {status}: its API couldn't read something in the request that another's may, so it goes on to the next before any of the reply reaches {agent}. Nothing is wrong with {who}, so it doesn't rest.", { who: name, status: tr.status, agent });
    if (tr.fail === "effort")
      return r.tries[i + 1]
        ? t("{who} answered {status}: its plan doesn't take the reasoning effort asked for, so another account goes on with it before any of the reply reaches {agent}. {who} serves other efforts, so it doesn't rest.", { who: name, status: tr.status, agent })
        : t("{who} answered {status}: its plan doesn't take the reasoning effort asked for, and no account left that does could answer, so {agent} gets an error saying so.", { who: name, status: tr.status, agent });
    if (tr.fail === "slow")
      // the last one left, let go once at FirstToken and asked again on a
      // new connection (lastCut, uk.jent on Discord)
      return next && next.id === tr.id && next.model === tr.model
        ? t("{who} hadn't begun answering after {ms}, so it was asked again once, on a new connection, before any of it reached {agent}, and then waited for. Nothing is wrong with {who}, so it doesn't rest.", { who: name, ms: took(tr.ms), agent })
        : !next && r.done
        ? t("{who} hadn't begun answering after {ms}, and nobody is left to try, so {agent} gets the error.", { who: name, ms: took(tr.ms), agent })
        // slow again and again on this account: its model rests here
        : tr.rest
        ? t("{who} hadn't begun answering after {ms}, {n} times in a row, so the request went on to the next before any of it reached {agent}. It rests {d} for {model} alone, longer each time it is slow again; its other models answer as before.",
          { who: name, ms: took(tr.ms), n: tr.rest.failures, model: tr.rest.model || tr.model, d: dur(at(tr.rest.until) - at(tr.start) - (tr.ms || 0)), agent })
        : t("{who} hadn't begun answering after {ms}, so the request went on to the next before any of it reached {agent}. Nothing is wrong with {who}, so it doesn't rest.", { who: name, ms: took(tr.ms), agent });
    // this computer had no network (usrname1833 on Discord)
    if (tr.fail === "offline")
      return r.tries[i + 1]
        ? t("{who}: this computer had no network, so the request never reached the vendor and goes on to the next. Nothing is wrong with {who}, so it doesn't rest: once the network is back it is asked first again.", { who: name })
        : t("{who}: this computer had no network, so the request never reached the vendor, and nobody is left to try: {agent} gets the error. Nothing is wrong with {who}, so it doesn't rest.", { who: name, agent });
    // the connection to a subscription's host broke or was never made
    // (Conan on Discord): the way there, not the account
    if (tr.fail === "unreached")
      return r.tries[i + 1]
        ? t("{who} got no reply: the connection to its host broke or couldn't be made, so the request is asked again. Nothing is wrong with {who}'s account, so it doesn't rest.", { who: name })
        : t("{who} got no reply: the connection to its host broke or couldn't be made, and nobody left goes another way: {agent} gets the error. Nothing is wrong with {who}'s account, so it doesn't rest. Check the network or proxy to that host.", { who: name, agent });
    if (tr.fail === "proxy")
      return r.tries[i + 1]
        ? t("{who}: the proxy MegaPie goes through didn't take the connection, so the request never reached the vendor and goes on to the next. Nothing is wrong with {who}, so it doesn't rest: once the proxy is up it is asked first again.", { who: name })
        : t("{who}: the proxy MegaPie goes through didn't take the connection, so the request never reached the vendor, and nobody is left to try: {agent} gets the error. Start the proxy, or change it in Settings.", { who: name, agent });
    if (tr.fail === "local_capacity")
      return r.tries[i + 1]
        ? t("{who}: MegaPie's local plugin host had no free call slot, so the request never reached the vendor and moves to a non-plugin candidate. Nothing is wrong with {who}, so it doesn't rest.", { who: name })
        : t("{who}: MegaPie's local plugin host had no free call slot, so the request never reached the vendor, and {agent} gets the local capacity error. Nothing is wrong with {who}, so it doesn't rest.", { who: name, agent });
    if (tr.fail === "plugin_runtime")
      return r.tries[i + 1]
        ? t("{who}: Bun, which MegaPie's plugins run on, isn't on this computer yet, so the request never reached the vendor and moves to a non-plugin candidate. Nothing is wrong with {who}, so it doesn't rest.", { who: name })
        : t("{who}: Bun, which MegaPie's plugins run on, isn't on this computer yet, so the request never reached the vendor, and {agent} gets the error. MegaPie downloads it by itself. Nothing is wrong with {who}, so it doesn't rest.", { who: name, agent });
    // the agent left while magpie waited to ask again (#1894): the
    // story ends there, not on a retry that never came
    if (tr.gone)
      return t("{who} answered {status} · {fail}, and was to be asked again in {d}, but {agent} canceled the request before then, so nobody is asked again.",
        { who: name, status: tr.status, fail: failWord(tr.fail, tr.rest), d: took(tr.again), agent });
    if (tr.replan)
      return t("{who} answered {status} · {fail}, and every member had failed with an error that may pass, so after {d} the {n} of them are asked again, in turn, before any of the reply reaches {agent}. The group waits up to {p} for one to answer.",
        { who: name, status: tr.status, fail: failWord(tr.fail, tr.rest), d: took(tr.again), n: tr.replan, p: took((tr.patience || 0) * 1000), agent });
    // kept on it for its cache, so asked once more before it moves (jiabubu)
    if (tr.again && tr.kept)
      return t("{who} answered {status} · {fail}, a failure that may pass. The conversation is kept on {who} for what its vendor cached of it, so it is asked once more in {d} before the request moves to another.",
        { who: name, status: tr.status, fail: failWord(tr.fail, tr.rest), d: took(tr.again) });
    if (tr.again)
      return t("{who} answered {status} · {fail}, and nobody else is left to ask — a failure that may pass, so it is tried again in {d}, before any of the reply reaches {agent}.",
        { who: name, status: tr.status, fail: failWord(tr.fail, tr.rest), d: took(tr.again), agent });
    // the last one left out of its allowance, after another failed
    // otherwise: the agent was told that one's error (Try.Earlier)
    if (tr.earlier && !next)
      return t("{who} answered {status} and nobody is left to try. {agent} gets the error an earlier try gave, not this used-up allowance, so it doesn't stop as if every account were out.", { who: name, status: tr.status, agent });
    // its provider passes errors on as they come (Try.Passed): the
    // setting stopped it here, not the error (Boss_Xiaoyin on X)
    if (tr.passed && !next)
      return t("{who} answered {status}. Its provider's Errors is set to Pass through, so {agent} gets the error as it came: no other account is asked, and nobody rests.",
        { who: name, status: tr.status, agent });
    // the error came, and nothing after it is known yet
    if (!next && !r.done) return t("{who} answered {status}.", { who: name, status: tr.status });
    const how = tr.rest && restHow(tr.rest, at(tr.start) + (tr.ms || 0));
    if (next)
      return tr.rest
        ? t("{who} answered {status} · {fail}. {how}; the request goes on to {next} before any of the reply reaches {agent}.",
          { who: name, status: tr.status, fail: failWord(tr.fail, tr.rest), how, next: nw ? who(nw) : t("the next"), agent })
        : t("{who} answered {status}, and the request goes on to {next} before any of the reply reaches {agent}. {who} doesn't rest for it.",
          { who: name, status: tr.status, next: nw ? who(nw) : t("the next"), agent });
    if (tr.rest)
      return t("{who} answered {status} · {fail}. {how}; nobody is left to try, so {agent} gets the error.",
        { who: name, status: tr.status, fail: failWord(tr.fail, tr.rest), how, agent });
    // the gateway stopped here with accounts left in the order: one it
    // would not go on from (the same history refused on every account of
    // a vendor, with no other vendor left)
    return i >= r.order.length - 1
      ? t("{who} answered {status} and nobody is left to try, so {agent} gets the error.", { who: name, status: tr.status, agent })
      : t("{who} answered {status} — an error another account wouldn't fix, so {agent} gets it.", { who: name, status: tr.status, agent });
  }

  // ---------- state ----------

  const routes = new Map(); // id → the latest of each route
  let seq = 0, mine = true, loaded = false, daysAt = 0, by = null;
  // the sessions' listing the routes here were named by (the trace's
  // owners): sent back, so a listing that came after them sends them all
  // again, named — the gateway never holds the trace for it (yyhhyyyyyy on X)
  let owners = null;
  let traceTotals = { requests: 0, rerouted: 0, errors: 0 };
  let offMsg = ""; // why the trace can't be watched here, when it can't
  // the request the window was opened on (?req=), from the tray panel
  let wanted = document.body.classList.contains("window") && Number(params.get("req")) || 0;
  let cur = null;           // the route the header and the log tell of: the newest played
  let pinned = null;        // a past route picked from the strip
  let rows = new Map();     // id → { li, wire, st, bi, tg, w, rid, up }
  // a request's session, and what its agent's own files name it: the
  // list's session heads and the stage's rows read them, the stage from
  // its first pass, so they are made here
  const groupSession = (r) => r.parentSession || r.session || "";
  const sessionKey = (r) => groupSession(r) ? JSON.stringify([r.agent || "other", groupSession(r)]) : "";
  // Other agents' sessions are named from their own files, by the id the
  // agent gave (magpie's X-Magpie-Session can stand in front of it), so a
  // Claude Code session heads its group with its title, not its UUID
  // (#1293). Kept here by agent:id, as each trace update brings its rows
  // anew; a key not asked about yet is asked about at once. Codex's are
  // kept by its thread id, from its own name index, for the same reason.
  const ownSession = (r) => r.native_session || r.session || "";
  const ownKey = (r) => r.agent && r.agent !== "codex" && ownSession(r) ? r.agent + ":" + ownSession(r) : "";
  const otherTitles = new Map(), askedTitles = new Set(), codexNames = new Map(), codexAsked = new Set();
  let namesBusy = false, askSoon = 0;
  const namesDue = new Set(); // asked about, not yet read by a pass
  // the title of the session a request is of, as its agent named it, or
  // nothing: never one matched to it by its prompt (parentMatched), which
  // the list's head says is a guess (connor_yang on Discord)
  const titleOf = (r) => oneLine(!r || r.parentMatched ? "" : r.agent === "codex" ? codexNames.get(groupSession(r)) || "" : otherTitles.get(ownKey(r)) || "");
  // sessionName is what a request's session is called where it has a
  // name: its agent's title for it (the trace's, or one read since), else
  // nothing
  const sessionName = (r) => oneLine(r.sessionTitle) || titleOf(r);
  // oneLine is a title as one line. A title is often its session's first
  // prompt, and WebKit breaks a line at U+2028/U+2029 even under nowrap, so
  // a session's block meant for one line of it stacked every line of the
  // prompt (tz_188 on Discord)
  function oneLine(s) { return s ? String(s).replace(/[\s\u0085]+/g, " ").trim() : ""; }
  const subs = new Map();   // a group in the group's way down → its heading { li, wire, key, up }
  // A provider's keys serving one model, FOLD_AT or more of them side by
  // side, fold into one row that tells of them all (#1319: 53 keys for one
  // model were 53 rows alike); opened, it heads them as a group in the
  // group does. Which are open is remembered by provider and model.
  // A provider's accounts for one model fold the same way, and so does a
  // group in the group, from its heading (Aiirobyte on Discord: a group of
  // many accounts pushed the groups to edit far down the page). Keys start
  // folded; accounts and a group in the group start folded when LONG or
  // more of them, else open. Which the reader opened or folded is kept, by
  // provider and model, or "group/<id>", whatever the default.
  const FOLD_AT = 3, LONG = 6;
  // a route alone on the stage folds under its heading when it has this
  // many rows or more and they run past the window's foot: the long lists
  // asked about (13 and 20 providers), not a stage of six or eight that
  // runs a row past it (skingstyle48487 on X named nine)
  const TALL = 9;
  const folds = new Map();  // foldKey → { li, wire, st, tg, n, w, ids, up, open, pk }
  let keysOpen = new Set(), keysShut = new Set();
  try { keysOpen = new Set(JSON.parse(localStorage.getItem("magpie.routingKeysOpen") || "[]")); } catch {}
  try { keysShut = new Set(JSON.parse(localStorage.getItem("magpie.routingFolded") || "[]")); } catch {}
  const isOpen = (k, dflt) => keysShut.has(k) ? false : keysOpen.has(k) ? true : dflt;
  function keepOpen(k, open) {
    // the reader's own fold: the list's held room goes (holdList)
    listHold.hs = [];
    list.style.minHeight = "";
    if (open) { keysOpen.add(k); keysShut.delete(k); } else { keysOpen.delete(k); keysShut.add(k); }
    keepFolds();
  }
  function keepFolds() {
    try {
      localStorage.setItem("magpie.routingKeysOpen", JSON.stringify([...keysOpen]));
      localStorage.setItem("magpie.routingFolded", JSON.stringify([...keysShut]));
    } catch {}
  }
  // How far the stage opens (ipsikent on X: often only which model a
  // route uses matters, not which provider's account): "" as above, long
  // lists folded; "models" folds every provider's accounts and keys, two
  // or more, into their one row; "accounts" opens each. Both open every
  // group in the group. Picked from the
  // stage head's Expand, kept in localStorage magpie.routingDepth. Picking
  // one forgets what the reader opened or folded on the stage, so every
  // row follows it at once; a row clicked after is kept as before.
  const DEPTHS = [["", "Automatic", "Long lists start folded, short ones open"],
    ["models", "Models", "A row for each provider's model, its accounts and keys folded into it"],
    ["accounts", "Accounts", "A row for each account and key"]];
  let openTo = "";
  try { openTo = localStorage.getItem("magpie.routingDepth") || ""; } catch {}
  if (!DEPTHS.some(([v]) => v === openTo)) openTo = "";
  // a member's bar is its plan's shortest window, not its longest
  // (barWindow), ticked in the same menu, kept in localStorage
  // magpie.routingBarWindow; the groups page's lines follow it
  let barShort = false;
  try { barShort = localStorage.getItem("magpie.routingBarWindow") === "short"; } catch {}
  const BAR_SHORT = "\u0001short";
  // From how many accounts a provider's accounts for one model start
  // folded under Automatic (enocxzlw on X: with many providers, even two
  // accounts read cleaner folded): LONG unless the reader picked 2 to 5 or
  // never in Expand's Fold accounts from, kept in localStorage
  // magpie.routingFoldAt. Picking one
  // sets Automatic, which it is a part of. Unpicked it is LONG, as before;
  // nothing writes it but the pick, which is kept as picked, LONG too.
  const FOLD_ATS = ["2", "3", "4", "5", String(LONG), "never"], FOLD_AT_PICK = "\u0001foldAt";
  let acctsAt = "";
  try { acctsAt = localStorage.getItem("magpie.routingFoldAt") || ""; } catch {}
  if (!FOLD_ATS.includes(acctsAt)) acctsAt = "";
  const acctsLong = () => acctsAt === "never" ? Infinity : +acctsAt || LONG;
  const acctsAtName = (v) => v === "never" ? t("Never") : t("{n} accounts", { n: +v || LONG });
  // from how many a provider's accounts (acct) or keys start folded. Keys
  // start folded from FOLD_AT, or from fewer when the reader picked fewer:
  // a key is often an account of its own (cxzlw on Discord: 2 picked,
  // Baidu Qianfan's two keys, each a Baidu account, stayed two rows). A
  // pick never opens keys that started folded before it.
  const foldLong = (acct) => acct ? acctsLong() : Math.min(FOLD_AT, acctsLong());
  // a stage fold of n accounts (acct) or keys starts open?
  const foldStartsOpen = (acct, n) => openTo === "accounts" || !openTo && n < foldLong(acct);
  // how many side by side fold: two already when only models are shown,
  // or when the reader folds accounts from two
  const foldAt = (acct) => openTo === "models" ? 2 : !openTo ? Math.min(FOLD_AT, foldLong(acct)) : FOLD_AT;
  {
    depthPick.onclick = (e) => {
      e.stopPropagation();
      if (depthPick.classList.contains("open")) return closeProtoMenu();
      openProtoMenu(depthPick, [...DEPTHS.map(([v, name, title]) => ({ v, name, note: "", title: t(title) })),
        { v: BAR_SHORT, name: "Bars show the shortest window", note: "", ticked: barShort, title: t("An account's bar is its 5 hours, not its week, month or credits") },
        { v: FOLD_AT_PICK, name: "Fold accounts from", note: acctsAtName(acctsAt) }], openTo, (v) => {
        if (v === FOLD_AT_PICK) return pickFoldAt();
        if (v === BAR_SHORT) {
          barShort = !barShort;
          try { if (barShort) localStorage.setItem("magpie.routingBarWindow", "short"); else localStorage.removeItem("magpie.routingBarWindow"); } catch {}
          render();
          return;
        }
        setDepth(v);
        refold((k) => !/\/[@*]$/.test(k));
      }, "Expand routes to", "rt-depth-menu", "right");
      depthMenuOpener();
    };
  }
  function setDepth(v) {
    openTo = v;
    try { if (v) localStorage.setItem("magpie.routingDepth", v); else localStorage.removeItem("magpie.routingDepth"); } catch {}
  }
  // refold forgets what the reader opened or folded on the stage of the
  // folds own(k) says, so they follow the pick at once, and lays it out
  function refold(own) {
    keysOpen = new Set([...keysOpen].filter((k) => !own(k)));
    keysShut = new Set([...keysShut].filter((k) => !own(k)));
    keepFolds();
    const rs = staged();
    if (rs.length) steady(() => rebuild(rs, false));
    render();
  }
  // Fold accounts from opens its own menu, as a submenu does
  function depthMenuOpener() {
    const b = [...document.querySelectorAll(".rt-depth-menu .pm-item")].at(-1);
    if (!b) return;
    b.setAttribute("role", "menuitem");
    b.removeAttribute("aria-checked");
    b.setAttribute("aria-haspopup", "menu");
    b.classList.add("rt-foldat");
  }
  function pickFoldAt() {
    openProtoMenu(depthPick, FOLD_ATS.map((v) => ({ v, name: acctsAtName(v), literalName: true, note: "" })), acctsAt || String(LONG), (v) => {
      acctsAt = v;
      try { localStorage.setItem("magpie.routingFoldAt", v); } catch {}
      setDepth("");
      refold((k) => /@$/.test(k));
    }, "Fold accounts from", "rt-depth-menu rt-foldat-menu", "right");
  }
  const agents = new Map(); // agent → { node, ic, name, sub, wire }
  let sets = [];            // the account sets on the stage, in the order they came
  const playing = new Map(); // the routes being played → the gen playing each
  let rp = null;            // a replay playing: see replay
  let day = "", days = [], past = [], pastCut = false; // a kept day looked at ("" for live), the days kept, its routes
  const src = () => rp ? rp.routes : routes; // the routes the stage plays from
  // LINGER is how long an agent's last request on a route stays on the
  // stage once it ends. Agents send the next request of a turn as soon as
  // its tools have run: over a week of one machine's 21k model calls, the
  // gap from one request's end to the same agent's next on the same model
  // was under 1s for 37%, under 5s for 57% and under 12s for 65%, against
  // 72% under a minute; past 12s the gaps are thin (a long tool run, or
  // the person's own turn), so a route idle longer is no longer in use
  const LINGER = 12e3;
  let gen = 0, trips = [], waiters = [];
  // a dot let go at an account waits there while it answers (held: it
  // fades, slowTick), and between flights a dot waits where the last one
  // ended: at magpie for routing to pick, or for the next try after one
  // failed, or at the account for the reply's tokens. Wherever it waits it
  // stays at the end of the wires it waits by as the stage is laid out
  // again, another agent coming onto it, the window resized or the view
  // coming back narrow then wide (#1859: posed once, it stayed where the
  // account had been). Only a held dot followed, so one back at magpie
  // for a try a minute later stayed where magpie had been, floating off
  // every wire (@shittosurunano on X, 12-02). The wires are looked up
  // each time: a stage built again has new ones.
  const holds = new Set(); // packets held at the row that answers
  const rests = new Map(); // packet → the legs it waits at the end of, as they are now
  function holdAll() {
    for (const [dot, legs] of rests) pose({ dot, legs: legs() }, 1);
  }
  const rest = (dot, legs) => { rests.set(dot, legs); pose({ dot, legs: legs() }, 1); };
  let capQ = [], capAt = -1e9, capLo = false, sliding = false;
  const capHold = { w: 0, h: 0, t: 0 }; // the caption's height held (show)
  // the frame loop's own state; see frame below
  let seen = false, lastFrame = 0, ticking = 0, capTimer = 0;
  // moving: something on the stage still moves — a flight, rows sliding to
  // their new places. Only then does the loop ask for frames; an idle stage
  // asks for none (#2827: a frame every vsync, nothing drawn, cost a
  // renderer without a GPU a core and more). A caption waiting its turn
  // (up to 1.7s, and three may wait) is not motion: a timer wakes the loop
  // when it is due (capLater). Asking for a frame every vsync until then
  // kept the Routing page busy with motion reduced, where nothing flies
  // (氘氚 on Discord)
  const moving = () => trips.length > 0 || slides.size > 0 || sliding;
  const capGap = () => capLo && !capQ[0].lo ? 500 : 1700;
  function capLater() {
    clearTimeout(capTimer);
    capTimer = setTimeout(() => { capTimer = 0; kick(); }, Math.max(0, capAt + capGap() - performance.now()) + 8);
  }
  // kick wakes the loop for new motion. Waking from idle is not a gap in
  // the frames — the page was in sight and still — so the gap resume()
  // looks for counts from now
  function kick() {
    if (ticking || !shown()) return;
    if (seen) lastFrame = performance.now();
    ticking = requestAnimationFrame(frame);
  }

  // fly carries a dot along paths one after another, as one flight — and
  // the magpie holding it in its beak, if there is one
  const fly = (dot, bird, legs, ms) => new Promise((res) => {
    rests.delete(dot); // it waits no more: it flies
    if (!shown()) { res(); return; } // no hidden frame is needed to finish it
    const tr = { dot, bird, legs, t0: performance.now(), ms: still() ? 0 : ms, res, g: gen };
    pose(tr, 0);
    trips.push(tr);
    kick();
  }).finally(() => { for (const l of legs) if (l.j) l.p.remove(); });

  // measured is a path's length, and the tips of it flights met, for the d
  // it had: measured again only when its d changes. Every frame poses
  // every flight, and measured each leg and each wire end anew — with
  // three agents sending at once, ~10 s of a 40 s look at the page went to
  // getTotalLength and getPointAtLength alone, and the page lagged
  // (yg6888 on X: "打开页面很卡").
  // Neither is asked of the browser for a d of magpie's own: its length is
  // that of its points (flat) and the wire ends a flight meets are read
  // from it (wireEnds). While rows slide every wire's d is new each frame,
  // and getTotalLength on each was a quarter of a busy page's time
  // (#3813).
  const measured = new WeakMap(); // path → { d, L, tips, pts, flat, ends }
  // p is undefined for a row with no wire yet: a folded group in a group
  // while the stage is rebuilt (#8767)
  function measure(p) {
    const d = p?.isConnected && p.getAttribute("d");
    if (!d) return null;
    let m = measured.get(p);
    if (!m || m.d !== d) measured.set(p, m = { d, tips: [], pts: [] });
    return m;
  }
  const lengthOf = (p, m) => {
    if (m.L === undefined) {
      if (m.flat === undefined) m.flat = flat(m.d);
      m.L = m.flat ? m.flat.len[m.flat.len.length - 1] : p.getTotalLength?.() || 0;
    }
    return m.L;
  };
  const pathLength = (p) => { const m = measure(p); return m ? lengthOf(p, m) : 0; };
  // pointAt is the point s along p, read between the points measured every
  // ptStep along it, each measured once for its d: every flight asked
  // getPointAtLength three times a frame, and the flights on one wire asked
  // for the same points again. Between two points 8 px apart, a wire's
  // curve is off its chord by a fraction of a pixel.
  const ptStep = 8;
  // flat is a d as points close together, with the length along it to
  // each, read once for its d: getPointAtLength walks the path from its
  // start on each call, and in WebKit the flights along wires to keys
  // hundreds of rows down spent a sixth of the page's time in it (#3164).
  // Only what the stage draws with, an absolute M then L, Q and C; any
  // other d is read from the browser, a point every ptStep
  function flat(d) {
    const n = d.match(/[A-Za-z]|-?(?:\d+\.?\d*|\.\d+)(?:e[-+]?\d+)?/gi) || [], k = { M: 2, L: 2, Q: 4, C: 6 };
    const xs = [], ys = [], len = [];
    const to = (x, y) => {
      const j = xs.length - 1;
      len.push(j < 0 ? 0 : len[j] + Math.hypot(x - xs[j], y - ys[j]));
      xs.push(x); ys.push(y);
    };
    let c = "";
    for (let i = 0; i < n.length;) {
      if (/[A-Za-z]/.test(n[i])) { c = n[i++]; continue; }
      if (!k[c] || (c === "M" && xs.length)) return null;
      const a = n.slice(i, i += k[c]).map(Number);
      if (a.length < k[c] || a.some(isNaN)) return null;
      if (c === "M") { to(a[0], a[1]); c = "L"; continue; }
      if (!xs.length) return null;
      const P = [xs[xs.length - 1], ys[ys.length - 1], ...a];
      if (c === "L") { to(a[0], a[1]); continue; }
      // pieces no longer than 2 px along the curve's control points
      let hull = 0;
      for (let j = 2; j < P.length; j += 2) hull += Math.hypot(P[j] - P[j - 2], P[j + 1] - P[j - 1]);
      const steps = Math.max(1, Math.ceil(hull / 2));
      for (let j = 1; j <= steps; j++) {
        const t = j / steps, u = 1 - t;
        const w = c === "Q" ? [u * u, 2 * u * t, t * t] : [u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t];
        let x = 0, y = 0;
        w.forEach((wi, q) => { x += wi * P[2 * q]; y += wi * P[2 * q + 1]; });
        to(x, y);
      }
    }
    return xs.length > 1 && len[len.length - 1] > 0 ? { xs, ys, len } : null;
  }
  function pointAt(p, s) {
    const m = measure(p);
    if (!m || !lengthOf(p, m)) return p.getPointAtLength(s);
    s = Math.max(0, Math.min(m.L, s));
    if (m.flat) {
      const { xs, ys, len } = m.flat, u = s;
      let lo = 0, hi = len.length - 1;
      while (hi - lo > 1) { const mid = (lo + hi) >> 1; if (len[mid] <= u) lo = mid; else hi = mid; }
      const f = len[hi] > len[lo] ? (u - len[lo]) / (len[hi] - len[lo]) : 0;
      return { x: xs[lo] + (xs[hi] - xs[lo]) * f, y: ys[lo] + (ys[hi] - ys[lo]) * f };
    }
    const k = Math.floor(s / ptStep), s0 = k * ptStep, s1 = Math.min(m.L, s0 + ptStep);
    const at = (i, si) => m.pts[i] || (m.pts[i] = p.getPointAtLength(si));
    const a = at(k, s0);
    if (s === s0 || s1 <= s0) return a;
    const b = at(k + 1, s1), f = (s - s0) / (s1 - s0);
    return { x: a.x + (b.x - a.x) * f, y: a.y + (b.y - a.y) * f };
  }

  // tip is where a flight meets a wire's end or start, and which way it
  // heads there: along the wire, or back along it
  const tip = (p, atEnd, back) => () => {
    const m = measure(p);
    if (!m) return null; // not laid out: nowhere to meet it yet
    const key = (atEnd ? 2 : 0) + (back ? 1 : 0);
    if (m.tips[key]) return m.tips[key];
    if (m.ends === undefined) m.ends = wireEnds(m.d);
    let a, tx, ty;
    if (m.ends) {
      const e = m.ends[atEnd ? 1 : 0];
      a = e; tx = e.tx; ty = e.ty;
    } else {
      const L = lengthOf(p, m);
      if (!L) return null;
      a = p.getPointAtLength(atEnd ? L : 0);
      const b = p.getPointAtLength(atEnd ? Math.max(0, L - 2) : Math.min(L, 2));
      tx = atEnd ? a.x - b.x : b.x - a.x; ty = atEnd ? a.y - b.y : b.y - a.y;
    }
    if (back) { tx = -tx; ty = -ty; }
    const n = Math.hypot(tx, ty) || 1;
    return m.tips[key] = { x: a.x, y: a.y, tx: tx / n, ty: ty / n };
  };
  // wireEnds are a d's start and end, each with the way it heads there (along
  // the path at its end, into it at its start), read off its first and
  // last pieces: the line or control point next to each end that isn't
  // the end itself. Only for magpie's own absolute M, L, Q and C, and
  // null for any other d, or one with no way at all, which the browser
  // measures instead.
  function wireEnds(d) {
    const n = d.match(/[A-Za-z]|-?(?:\d+\.?\d*|\.\d+)(?:e[-+]?\d+)?/gi) || [], k = { M: 2, L: 2, Q: 4, C: 6 };
    const pts = []; // [x, y], each point the d names in turn
    let c = "";
    for (let i = 0; i < n.length;) {
      if (/[A-Za-z]/.test(n[i])) { c = n[i++]; continue; }
      if (!k[c] || (c === "M" && pts.length)) return null;
      const a = n.slice(i, i += k[c]).map(Number);
      if (a.length < k[c] || a.some(isNaN)) return null;
      for (let j = 0; j < a.length; j += 2) pts.push([a[j], a[j + 1]]);
      if (c === "M") c = "L";
    }
    if (pts.length < 2) return null;
    const way = (from, step) => {
      const [x, y] = pts[from];
      for (let j = from + step; j >= 0 && j < pts.length; j += step) {
        const tx = (pts[j][0] - x) * step, ty = (pts[j][1] - y) * step, h = Math.hypot(tx, ty);
        if (h > 1e-9) return { x, y, tx: tx / h, ty: ty / h };
      }
      return null;
    };
    // at its start, from the start to what comes next; at its end, from
    // what came before to the end
    const s = way(0, 1), e = way(pts.length - 1, -1);
    return s && e ? [s, e] : null;
  }
  // via is the way through magpie from one wire to the next: an arc along
  // its edge, carrying on the way the flight came in and leaving the way
  // the next wire goes — or, out the side it came in, a loop round inside.
  // It follows the wires as they move.
  function via(from, to) {
    const p = document.createElementNS(NS, "path");
    p.setAttribute("class", "via");
    sky.appendChild(p);
    // j runs each frame a flight is on it: the arc is laid again only when
    // a wire's end moved, not made anew sixty times a second (#1481)
    let ax = NaN, ay = NaN, atx = NaN, aty = NaN, bx = NaN, by = NaN, btx = NaN, bty = NaN;
    const j = () => {
      const a = from(), b = to();
      if (!a || !b) { p.removeAttribute("d"); ax = NaN; return; }
      if (a.x === ax && a.y === ay && a.tx === atx && a.ty === aty && b.x === bx && b.y === by && b.tx === btx && b.ty === bty) return;
      ax = a.x; ay = a.y; atx = a.tx; aty = a.ty; bx = b.x; by = b.y; btx = b.tx; bty = b.ty;
      const dx = b.x - a.x, dy = b.y - a.y, dist = Math.hypot(dx, dy);
      let c1, c2;
      if (dist < 4) {
        const h = hub.getBoundingClientRect(), k = Math.min(h.width, h.height) * .42, m = k * .6;
        const nx = a.ty, ny = -a.tx;
        c1 = [a.x + a.tx * k - nx * m, a.y + a.ty * k - ny * m];
        c2 = [b.x - b.tx * k + nx * m, b.y - b.ty * k + ny * m];
      } else {
        // the sky is over the cards (the owner, 11-09): a magpie crossing
        // magpie's box keeps to its edge, off its name and address. Side
        // to side it goes along the top edge; round a corner, by it.
        // the box layout read with the wires, not read again: a read here
        // laid the stage out again mid-flight
        const h = hubBox || { l: 0, t: 0, r: 0, b: 0 }, L = h.l, T = h.t, R = h.r, B = h.b, wide = R > L;
        const side = (p) => { const e = [Math.abs(p.x - L), Math.abs(p.y - T), Math.abs(p.x - R), Math.abs(p.y - B)]; return e.indexOf(Math.min(...e)); }; // left, top, right, bottom
        const sa = side(a), sb = side(b);
        if (wide && sa % 2 === 0 && sb % 2 === 0 && sa !== sb) {
          // up the side it came in, over the top a little above the edge
          // ((a.y + 3cy + 3cy + b.y) / 8 = T - 8) and down the side it
          // leaves by: the magpie trails its dot, and anywhere lower its
          // tail swept the name
          const cy = (8 * (T - 8) - a.y - b.y) / 6;
          c1 = [a.x, cy];
          c2 = [b.x, cy];
        } else if (wide && sa % 2 !== sb % 2) {
          const x = sa % 2 === 0 ? a.x : b.x, y = sa % 2 === 1 ? a.y : b.y;
          c1 = [x, y];
          c2 = [x, y];
        } else {
          const k = dist * .38, l = Math.min(16, dist * .12), nx = dy / dist, ny = -dx / dist;
          c1 = [a.x + a.tx * k + nx * l, a.y + a.ty * k + ny * l];
          c2 = [b.x - b.tx * k + nx * l, b.y - b.ty * k + ny * l];
        }
      }
      // set only when it moved: a new d is measured again (measure)
      const d = `M${a.x} ${a.y} C${c1[0]} ${c1[1]} ${c2[0]} ${c2[1]} ${b.x} ${b.y}`;
      if (p.getAttribute("d") !== d) p.setAttribute("d", d);
    };
    j();
    return { p, j };
  }
  const until = (f) => f() ? Promise.resolve() : new Promise((res) => waiters.push({ f, res }));
  const wake = () => { const w = waiters; waiters = []; for (const x of w) if (x.f()) x.res(); else waiters.push(x); };
  function say(s, lo) {
    if (!s) return;
    if (!shown()) { capQ = []; show({ s, lo }); return; }
    if (lo && capQ.length) return;
    if (!lo) capQ = capQ.filter((c) => !c.lo);
    capQ.push({ s, lo });
    if (capQ.length > 3) capQ.shift();
    kick();
  }
  // a caption is words, or a try's answer laid out (answered), its words
  // on hover
  function show(c) {
    capLo = !!c.lo;
    if (c.s.card) { cap.replaceChildren(c.s.card()); setTip(cap, c.s.parts); }
    else { cap.replaceChildren(...partEls(c.s.parts)); cap.removeAttribute("title"); }
    rerun(cap, "in", "rtin"); capAt = performance.now();
    if (capHold.h) capHeld();
  }
  // the caption keeps its tallest at this width while captions come, and
  // for a minute (MODE_HELD) after the last, as the accounts' list keeps
  // its tallest (holdList). A try's answer (answered) is a line of names
  // over a line of figures, and under 720px four lines, 55px taller than
  // a line of words: each time an answer and words took turns, what is
  // under the stage went down 55px and up again (#9509, WebKit at 560px,
  // requests coming late and bunched on a busy machine). Read in its
  // ResizeObserver, after the layout it needs anyway, and written in the
  // next frame (a size written in its own observer's callback is a loop
  // WebKit reports): a caption that shrinks is held at its height and isn't
  // reported; one that grows is, and becomes the height held
  new ResizeObserver(([e]) => {
    const w = Math.round(e.contentRect.width), h = e.borderBoxSize?.[0]?.blockSize ?? cap.offsetHeight;
    if (!w) return;
    if (w !== capHold.w) {
      capHold.w = w; capHold.h = 0;
      // a new width lays the caption out anew: its height there, unheld,
      // is the first held (a resize that keeps it isn't reported)
      if (cap.style.minHeight) { requestAnimationFrame(() => { if (!capHold.h && capHold.w === w) { cap.style.minHeight = ""; capHold.h = cap.getBoundingClientRect().height; cap.style.minHeight = capHold.h + "px"; capHeld(); } }); return; }
    }
    if (h <= capHold.h + 0.5) return;
    capHold.h = h;
    requestAnimationFrame(() => { if (capHold.h === h) cap.style.minHeight = h + "px"; });
    capHeld();
  }).observe(cap);
  function capHeld() {
    clearTimeout(capHold.t);
    capHold.t = setTimeout(() => { capHold.h = 0; cap.style.minHeight = ""; }, MODE_HELD);
  }

  // curve is a wire's S from (x0, y0) to (x3, y3), its bends at mx: one
  // cubic, cut into exact pieces of it about 1000 px tall (the middle ones
  // up to 1.5 times that). WebKit dashes a cubic at a cost that grows faster
  // than its length, and a key's fold hundreds of rows from magpie (#3164)
  // had its flowing wire as one 18,000 px cubic: ~75 ms of each frame. The
  // pieces trace the same curve.
  function curve(x0, y0, mx, x3, y3) {
    let a = [x0, y0], b = [mx, y0], c = [mx, y3];
    const d = [x3, y3], lerp = (p, q, t) => [p[0] + (q[0] - p[0]) * t, p[1] + (q[1] - p[1]) * t];
    let s = `M${x0} ${y0}`;
    for (let n = Math.min(64, Math.ceil(Math.abs(y3 - y0) / 1000)); n > 1; n--) {
      const t = 1 / n, ab = lerp(a, b, t), bc = lerp(b, c, t), cd = lerp(c, d, t), abc = lerp(ab, bc, t), bcd = lerp(bc, cd, t), m = lerp(abc, bcd, t);
      s += ` C${ab[0]} ${ab[1]} ${abc[0]} ${abc[1]} ${m[0]} ${m[1]}`;
      a = m; b = bcd; c = cd;
    }
    return s + ` C${b[0]} ${b[1]} ${c[0]} ${c[1]} ${x3} ${y3}`;
  }

  // a flowing wire is dashed only near what is in sight (#3164): one to a
  // key hundreds of rows down is tens of thousands of pixels long, and
  // WebKit stroked every dash of it again on each frame it flowed, under
  // 50 fps with two groups open. Its dashes from a screen above to a screen
  // below what is in sight are kept, from a multiple of their 8px so they
  // stay in step with the whole wire's; the rest of it is a gap, out of
  // sight (dashFor). Nothing is laid out for it: where the
  // stage and what is in sight were is kept by layout, which reads them
  // anyway (sight), and the view's scroll since by its scroll events.
  // Reading them here laid the stage out again after each update.
  // Each is drawn by a copy in flows, a layer of its own, and itself hidden:
  // in the svg of every wire, Chromium (WebView2) drew all 800 again on the
  // GPU each frame one flowed, 31 fps with both groups open (#3164)
  const flowing = new Map();
  let flowAsked = 0, sight = null, scrolled = 0;
  // The copies' dashes move 8px each .7s (--rt-dash on flows), and a dot
  // held at an account while it answers fades to .45 and back each 1.2s
  // (the opacity of the group they are in), both set from a timer 15
  // times a second, not by CSS animations: Chromium draws an animated
  // dash offset, or an SVG dot's opacity under its drop shadow, on the
  // main thread every frame, and each flowing wire spans the stage. With
  // five requests in flight the Routing page took a quarter of a core and
  // more in WebView2 (chenxiang, #5467). The timer runs only while a wire
  // flows or a dot is held and in sight.
  // With motion reduced (the system's or Settings') it doesn't run at all:
  // a request in flight shows as it stands, its wire dashed in its agent's
  // colour (one over is whole, or grey) and its dot held at the account
  // answering, and its magpie fades in and out (bird). The wires and the
  // dot fading in a loop instead (50eec4994, vantiboolean) kept the timer
  // going 15 times a second with "Reduce motion" on: 氘氚 on Discord turned
  // animations off and the Routing page still moved and kept the CPU busy.
  const SLOW_EVERY = 1000 / 15;
  let slowTimer = 0;
  const slowNeeded = () => (flowing.size > 0 || holds.size > 0) && shown() && !still();
  function slowTick() {
    if (!slowNeeded()) {
      // stopped where it was, a dot held on would stay faded and still
      clearInterval(slowTimer); slowTimer = 0;
      flows.style.removeProperty("--rt-dash");
      heldG.style.removeProperty("opacity");
      return;
    }
    const now_ = performance.now(), fade = (1 - .55 * (1 - Math.cos(2 * Math.PI * (now_ % 1200) / 1200)) / 2).toFixed(3);
    // a fade is the opacity of the one group it fades: a custom property
    // set on the layer is inherited, and Chromium worked out the style of
    // every wire and dot under it again 15 times a second, a cost that
    // grew with the requests in flight (9Unscientific on X)
    if (flowing.size) flows.style.setProperty("--rt-dash", (-(now_ % 700) / 700 * 8).toFixed(2) + "px");
    if (holds.size) heldG.style.opacity = fade;
    else heldG.style.removeProperty("opacity");
  }
  function slowMove() {
    if (slowTimer || !slowNeeded()) return;
    slowTick();
    slowTimer = setInterval(slowTick, SLOW_EVERY);
  }
  const flowSoon = () => { if (!flowAsked) flowAsked = requestAnimationFrame(() => { flowAsked = 0; flowNear(); }); };
  function flowNear() {
    const live = new Set([...wires.querySelectorAll("path.live[d]")].filter((p) => !p.classList.contains("rest")));
    for (const [p, f] of flowing) if (!live.has(p)) { f.copy.remove(); p.classList.remove("flown"); flowing.delete(p); }
    if (!live.size || !sight) return;
    // in the stage's own terms, a screen more each way, in steps of 200px
    // so a scroll redashes a wire only now and then
    const at = sight.at - (scrolled - sight.scroll), m = Math.max(sight.hi - sight.lo, 200);
    const top = Math.floor((sight.lo - m - at) / 200) * 200, bottom = Math.ceil((sight.hi + m - at) / 200) * 200;
    for (const p of live) {
      // the same wire with the same in sight is dashed as it was: this is
      // asked after every update
      const d = p.getAttribute("d"), hue = p.style.getPropertyValue("--agent"), key = `${d}|${hue}|${top}|${bottom}`;
      let f = flowing.get(p);
      if (f?.key === key) continue;
      if (!f) { f = { copy: document.createElementNS(NS, "path"), dash: "" }; flows.appendChild(f.copy); flowing.set(p, f); p.classList.add("flown"); }
      f.key = key;
      if (f.copy.getAttribute("d") !== d) f.copy.setAttribute("d", d);
      if (hue) f.copy.style.setProperty("--agent", hue); else f.copy.style.removeProperty("--agent");
      const dash = dashFor(d, top, bottom);
      if (f.dash === dash) continue;
      f.dash = dash;
      if (dash) f.copy.style.setProperty("stroke-dasharray", dash);
      else f.copy.style.removeProperty("stroke-dasharray");
    }
    slowMove();
  }
  // dashFor is a wire's dashes from top to bottom, measured from its d,
  // which is magpie's own M, L, Q and C: WebKit's getPointAtLength took
  // milliseconds a wire, and a wire's d changes with most updates. Each
  // bend is walked in 16 straight steps, a little shorter than the bend,
  // so its ends are moved out by 64px each way, more than that is off
  const dashFor = (d, top, bottom) => {
    const n = (d.match(/-?[\d.]+(?:e-?\d+)?/g) || []).map(Number), cmd = d.match(/[MLQC]/g) || [];
    let x = n[0], y = n[1], k = 2, len = 0, s0 = Infinity, s1 = -Infinity;
    const mark = (l) => { s0 = Math.min(s0, l); s1 = Math.max(s1, l); };
    if (y >= top && y <= bottom) mark(0);
    for (const c of cmd.slice(1)) {
      const q = c === "L" ? 2 : c === "Q" ? 4 : 6, v = n.slice(k, k += q), steps = c === "L" ? 1 : 16;
      for (let i = 1; i <= steps; i++) {
        const t = i / steps, u = 1 - t;
        const [px, py] = c === "L" ? [v[0], v[1]]
          : c === "Q" ? [u * u * x + 2 * u * t * v[0] + t * t * v[2], u * u * y + 2 * u * t * v[1] + t * t * v[3]]
          : [u * u * u * x + 3 * u * u * t * v[0] + 3 * u * t * t * v[2] + t * t * t * v[4], u * u * u * y + 3 * u * u * t * v[1] + 3 * u * t * t * v[3] + t * t * t * v[5]];
        // where a step crosses an edge of the band, a straight one
        // thousands of pixels long too
        const l = Math.hypot(px - x, py - y);
        for (const e of [top, bottom]) if (py !== y && (y - e) * (py - e) <= 0) mark(len + l * (e - y) / (py - y));
        len += l; x = px; y = py;
        if (y >= top && y <= bottom) mark(len);
      }
    }
    if (s0 === Infinity) return `0 ${Math.ceil(len) + 64}`;
    const a = Math.max(0, Math.floor(s0 / 8) * 8 - 64), z = Math.ceil(s1 / 8) * 8 + 64;
    return a <= 0 && z >= len ? "" : `0 ${a} ${"3 5 ".repeat((z - a) / 8)}0 ${Math.ceil(len) + 64}`;
  };
  let scrollAt = -1e9; // when the reader last scrolled the page or its list (bird)
  $("#view-routing").addEventListener("scroll", (e) => { scrolled = e.currentTarget.scrollTop; scrollAt = performance.now(); tuck(); flowSoon(); if (win) placeSoon(); }, { passive: true });

  // with hundreds of keys open (#3164) only the keys near sight are in the
  // list: a run of the others is one gap as tall as they are, and a key in
  // it has the box it would have there, so its wire is drawn as before.
  // Each update laid out, read and moved every key, in WebKit longer than
  // a frame. Scrolled half a screen on, the list is made again around it.
  const VIRT_AT = 200;
  let gapOf = new Map(), win = null, laid = [], listAt = 0, viewH = 0, listGap = 7, placeAsked = 0;
  const laidHs = new WeakMap(), usual = new Map(); // a li → { h, nobar } as last laid out; nobar → a key's height
  const isKey = (e) => !e.classList.contains("rt-fold") && !e.classList.contains("rt-sub");
  // saying: a card shows what it did for the last request (its .pick, the
  // last of its parts, has words) or still holds the room for it (li.hold,
  // lineMoved), a line taller than when it doesn't
  const saying = (e) => { const p = e.lastElementChild; return !!(p?.classList.contains("pick") && (p.firstChild || e.classList.contains("hold"))); };
  const heightOf = (e) => {
    const nobar = e.classList.contains("nobar"), m = laidHs.get(e);
    return m && m.nobar === nobar ? m.h : usual.get(nobar) ?? usual.get(!nobar) ?? 38;
  };
  function place(els) {
    laid = els;
    gapOf = new Map();
    win = null;
    let n = 0;
    for (const e of els) if (isKey(e)) n++;
    if (n < VIRT_AT) return els;
    const m = viewH || innerHeight, lo = scrolled - listAt - m, hi = scrolled - listAt + (viewH || innerHeight) + m;
    win = { lo, hi };
    const out = [];
    let y = 0, run = null;
    // a gap is new each time, never one used for other rows: app.js's
    // click hold may keep a clicked row's neighbour where it was, and a
    // gap standing for other rows would take the view with it
    const end = () => {
      if (!run) return;
      const g = el("li", "rt-gap");
      g.setAttribute("aria-hidden", "true");
      g.style.height = Math.max(0, run.h - listGap) + "px";
      run.g = g;
      out.push(g);
      run = null;
    };
    for (const e of els) {
      const h = heightOf(e);
      if (isKey(e) && (y + h < lo || y > hi)) {
        if (!run) run = { g: null, h: 0 };
        gapOf.set(e, { run, off: run.h, h });
        run.h += h + listGap;
      } else { end(); out.push(e); }
      y += h + listGap;
    }
    end();
    return out;
  }
  // put puts what is to be in the list there, moving only the nodes out of
  // order: moving a node restarts what it plays, and the list made again
  // around a scroll put every key back, a fold held where it was clicked
  // moving again with them
  function put(out) {
    const mine = new Set(out);
    for (const li of [...list.children]) if (!mine.has(li)) li.remove();
    let at = list.firstElementChild;
    for (const e of out) {
      if (e === at) at = at.nextElementSibling;
      else list.insertBefore(e, at);
    }
  }
  const placeSoon = () => { if (!placeAsked) placeAsked = requestAnimationFrame(() => {
    placeAsked = 0;
    if (!win || !list.isConnected) return;
    // read again: a fold opened is held where it was by a scrollTop set
    // after the layout that asked, and the scroll event of it can come a
    // frame after this one, the list left around where the view was
    scrolled = $("#view-routing").scrollTop;
    const m = (viewH || innerHeight) / 2, lo = scrolled - listAt;
    if (lo - m >= win.lo && lo + viewH + m <= win.hi) return;
    // what is in sight stays where it is, the gaps above it as tall as
    // they guess or not
    const vt = $("#view-routing").getBoundingClientRect().top;
    const anchor = [...list.children].find((e) => !e.classList.contains("rt-gap") && e.getBoundingClientRect().bottom > vt);
    const was = anchor?.getBoundingClientRect().top;
    put(place(laid));
    if (anchor?.isConnected) {
      const d = anchor.getBoundingClientRect().top - was;
      if (Math.abs(d) >= 1) $("#view-routing").scrollTop += d;
    }
    layout();
  }); };

  // hubBox is magpie's box as layout last read it, on the stage, for via
  let hubBox = null;
  // slides: the rows sliding to their new places (rebuild's FLIP), each
  // li → its animation and how far from its place it set off; slid is
  // how far it is from it now, by the animation's own progress, which the
  // browser answers without laying the page out
  const slides = new Map();
  const slid = (s) => s.dy * (1 - (s.a.effect.getComputedTiming().progress ?? 1));
  const shifted = (v, d) => d ? { ...v, t: v.t + d, b: v.b + d, cy: v.cy + d } : v;
  // lastRead is what the last full layout read, a sliding row where it
  // slides to: { w, h, boxes: element → box }
  let lastRead = null;
  const unread = {};
  // layout(sliding), each frame while rows slide, reads nothing: the
  // stage, cards and rows are where the last full layout read them, each
  // sliding row moved by slid. Reading them again there, after the
  // frame's flights had moved, laid the page out twice a frame: with a
  // request every 0.4s, 137 layouts a second for 60 frames, now 85
  // (justforlxz on X).
  // A box it has no reading of has it lay the stage out as before
  function layout(sliding) {
    if (sliding && lastRead) try { return drawWires(sliding); } catch (e) { if (e !== unread) throw e; }
    return drawWires(false);
  }
  function drawWires(quick) {
    const r = quick ? { width: lastRead.w, height: lastRead.h } : stage.getBoundingClientRect();
    if (!r.width) return;
    // every box is read before any wire is drawn, each once: a wire drawn
    // between two reads had the next read lay the stage out again, and
    // hundreds of keys open (#3164) laid it out once a row, seconds a time
    const boxes = new Map(), sets = [], read = quick ? null : new Map();
    const b = (e) => {
      let v = boxes.get(e);
      if (v) return v;
      const at = !e.isConnected && gapOf.get(e), s = slides.get(e);
      if (at) { // a key in a gap: where it would be in it
        const g = b(at.run.g), l = g.l + (parseFloat(e.style.getPropertyValue("--depth")) || 0) * 18, t = g.t + at.off;
        v = { l, r: g.r, t, b: t + at.h, cx: (l + g.r) / 2, cy: t + at.h / 2 };
      } else if (quick) {
        v = lastRead.boxes.get(e);
        if (!v) throw unread;
        if (s) v = shifted(v, slid(s));
      } else {
        // a row shaking (.hit's translate, routing.css) is read where it
        // rests: a wire drawn mid-shake stayed a few pixels off its row
        // until the next layout, and nothing may come for a while
        const x = e.getBoundingClientRect(), sh = e.classList.contains("hit") && parseFloat(getComputedStyle(e).translate) || 0, L = x.left - r.left - sh;
        v = { l: L, r: L + x.width, t: x.top - r.top, b: x.bottom - r.top, cx: L + x.width / 2, cy: (x.top + x.bottom) / 2 - r.top };
        read.set(e, s ? shifted(v, -slid(s)) : v);
      }
      boxes.set(e, v);
      return v;
    };
    const h = hubBox = b(hub), low = b(srcs).b;
    // a key off screen is not drawn, and its content is as tall as a drawn
    // key's (routing.css, #3164); a slide changes no height
    // (one saying what it did for the last request is a line taller
    // than the rest: .pick, nudge)
    let row = !quick && list.firstElementChild;
    while (row && (row.matches(".rt-fold, .rt-sub, .idle") || saying(row) || !row.firstElementChild?.checkVisibility?.({ contentVisibilityAuto: true }))) row = row.nextElementSibling;
    const pad = row && getComputedStyle(row), rowH = row && Math.round((b(row).b - b(row).t - parseFloat(pad.paddingTop) - parseFloat(pad.paddingBottom) - parseFloat(pad.borderTopWidth) - parseFloat(pad.borderBottomWidth)) * 100) / 100;
    for (const a of agents.values()) {
      const s = b(a.node), mx = (s.r + h.l) / 2;
      sets.push([a.wire, h.l > s.r ? curve(s.r, s.cy, mx, h.l, h.cy) : `M${s.cx} ${s.b} L${h.cx} ${h.t}`]);
    }
    const fromHub = (a) => {
      if (a.l > h.r) {
        const mx = (h.r + a.l) / 2;
        return curve(h.r, h.cy, mx, a.l, a.cy);
      }
      // the accounts sit under magpie: a lane down their left, from below the agents too
      const x = a.l - 12, y = Math.max(h.b, low - 8);
      return `M${h.cx} ${h.b} L${h.cx} ${y} C${h.cx} ${y + 22} ${x} ${y + 2} ${x} ${y + 24} L${x} ${a.cy - 10} Q${x} ${a.cy} ${a.l} ${a.cy}`;
    };
    // a group in the group: its models hang from its heading, a lane down
    // from where the wire to it ends (under the heading) to each
    const fromSub = (s, a) => {
      const p = b(s.li), x = p.l + 9;
      return `M${p.l} ${p.cy} Q${x} ${p.cy} ${x} ${p.cy + 9} L${x} ${a.cy - 9} Q${x} ${a.cy} ${a.l} ${a.cy}`;
    };
    for (const s of subs.values()) {
      const up = s.up && subs.get(s.up);
      sets.push([s.wire, up ? fromSub(up, b(s.li)) : fromHub(b(s.li))]);
    }
    for (const f of folds.values()) {
      if (!f.li.isConnected) { sets.push([f.wire, null]); continue; }
      const up = f.up && subs.get(f.up);
      sets.push([f.wire, up ? fromSub(up, b(f.li)) : fromHub(b(f.li))]);
    }
    for (const row of rows.values()) {
      // a key folded away has no wire: its fold's is the way to it
      if (!row.li.isConnected && !gapOf.has(row.li)) { sets.push([row.wire, null]); continue; }
      const f = row.fold && folds.get(row.fold);
      const up = f?.open ? f : row.up && subs.get(row.up), a = b(row.li);
      sets.push([row.wire, up ? fromSub(up, a) : fromHub(a)]);
    }
    // a Remote magpie's own routing: each line from the one over it, the
    // first from its seat
    for (const f of fars.values()) for (const x of f.nodes.values()) {
      const up = x.up ? x.up.li : f.up;
      sets.push([x.wire, x.li.isConnected && (up.isConnected || gapOf.has(up)) ? fromSub({ li: up }, b(x.li)) : null]);
    }
    // set after this frame: the keys not drawn changing size resize the
    // stage, which in its own ResizeObserver WebKit reports as a loop
    if (rowH && list.style.getPropertyValue("--rt-row") !== rowH + "px") requestAnimationFrame(() => list.style.setProperty("--rt-row", rowH + "px"));
    // read before the wires are set, which lays the stage out again; the
    // view and the rows' heights stay as they were while rows slide
    if (!quick) {
      const view = $("#view-routing"), v = view.getBoundingClientRect();
      scrolled = view.scrollTop;
      // what place() lays the next list out by: the list's top in the view's
      // content, and each li's height as it is now
      listAt = b(list).t + r.top - v.top + scrolled;
      viewH = v.height;
      listGap = parseFloat(getComputedStyle(list).rowGap) || 0;
      for (const e of list.children) {
        if (e.classList.contains("rt-gap") || e.classList.contains("idle")) continue;
        const x = b(e), nobar = e.classList.contains("nobar");
        laidHs.set(e, { h: x.b - x.t, nobar });
        if (isKey(e) && !saying(e) && e.firstElementChild?.checkVisibility?.({ contentVisibilityAuto: true })) usual.set(nobar, x.b - x.t);
      }
      sight = { at: r.top, scroll: scrolled, lo: Math.max(0, v.top), hi: Math.min(innerHeight, v.bottom) };
      lastRead = { w: r.width, h: r.height, boxes: read };
    }
    const box = `0 0 ${r.width} ${r.height}`;
    for (const svg of [wires, flows, sky]) if (svg.getAttribute("viewBox") !== box) svg.setAttribute("viewBox", box);
    for (const [p, d] of sets) {
      if (d === null) { if (p.hasAttribute("d")) p.removeAttribute("d"); }
      else if (p.getAttribute("d") !== d) p.setAttribute("d", d);
    }
    flowSoon();
    // the view moved by more than a scroll told of (a row held in place,
    // the stage grown under it): the list made again around where it is
    if (win && !quick) placeSoon();
    holdAll();
    return true;
  }

  // rankOf is an account's or key's place in its provider's own list, the
  // order its page shows and a drag sets (#217): the list as it is now, so
  // a drag moves it at once; else as the request found it
  function rankOf(w) {
    const p = providers?.providers?.find((x) => x.id === w.provider);
    let i = -1;
    if (p?.account && w.kind === "account") {
      const user = (w.who || "").toLowerCase();
      i = loginsInOrder(p.account, p).findIndex((l) => (l.user || "").toLowerCase() === user);
    } else if (p && w.kind === "key") i = keyRank(p, w.id);
    return i >= 0 ? i : (p ? 1000 : 0) + (w.rank || 0);
  }
  // keyRank is where a key is in its provider's list, by an index made
  // once for the list: a sort of a route's hundreds of keys asked it for
  // each comparison, and each looked through every key (#3164). An index
  // the list has moved under (a drag reorders it in place) is made again.
  const keyRanks = new WeakMap(); // keyList → { n, at: key id → place }
  function keyRank(p, id) {
    const ks = p.keyList || [], pre = p.id + "#";
    if (!id.startsWith(pre)) return -1;
    const kid = id.slice(pre.length);
    let x = keyRanks.get(ks), i = x?.n === ks.length ? x.at.get(kid) : undefined;
    if (!x || x.n !== ks.length || (i !== undefined && ks[i]?.id !== kid)) {
      keyRanks.set(ks, x = { n: ks.length, at: new Map(ks.map((k, j) => [k.id, j])) });
      i = x.at.get(kid);
    }
    return i ?? -1;
  }

  // seated: a route's accounts and keys each in a place of its own, not in
  // the order routing weighed them this time — the group's members in the
  // group's order, a provider's fallbacks after its own, then each
  // provider's in its own order — so the column holds still while the one
  // put first moves.
  // One whose vendor doesn't list the model to it is never asked, so it
  // isn't drawn — only told of, among why it went where it did. One held
  // at its usage cap, or used up and set not to spend credits, is drawn,
  // faded and saying so, as a resting one is: it is the user's own and
  // comes back when its window renews, and a group member held so would
  // otherwise vanish from the stage (#2129, wyq0x55: d-task's gpt-sol-6.1,
  // used up, wasn't shown while a used-up Claude was).
  // window: passed over as the request is longer than its model's
  // context window (#3749), a row of its own as one at a cap is
  const heldOut = (w) => !w.held && !!(w.capped || w.noCredits || w.window);
  function seated(r) {
    const members = r.group?.members || [];
    const key = (w) => {
      const id = w.provider + "/" + w.model + (w.fixed ? ":" + w.fixed : "");
      const same = (x) => {
        const [model, level] = splitMember(x);
        return model + (level ? ":" + level : "") === id;
      };
      // a pinned member is the same model on one stable account, not the
      // first member of its provider (#9671): that pin's place, else the
      // member that serves every account
      // and of the group it is reached through: two groups in the group
      // with the same model on accounts of their own are two members, and
      // each one's accounts sit at its own (abcd___1 on Discord)
      const pin = pinOf(r, w), vias = r.group?.via || [], wv = viaKey(w);
      const at = (ok) => {
        const i = members.findIndex((x, j) => ok(x) && (vias[j] || "") === wv);
        return i < 0 ? members.findIndex(ok) : i;
      };
      let m = at((x) => same(x) && splitMember(x)[2].toLowerCase() === pin);
      if (m < 0) m = at((x) => x.startsWith(w.provider + "/"));
      return [w.fallback ? 1 : 0, m < 0 ? members.length : m, w.name || w.provider, w.aside ? 1 : 0, rankOf(w), w.who || "", w.id];
    };
    const cmp = (x, y) => {
      for (let i = 0; i < x.length; i++) if (x[i] !== y[i]) return typeof x[i] === "number" ? x[i] - y[i] : String(x[i]).localeCompare(String(y[i]));
      return 0;
    };
    const on = new Set(r.order.map(seat));
    // each one's key made once, not at each comparison (#3164)
    return [...r.order, ...(r.left || []).filter((w) => heldOut(w) && !on.has(seat(w)))]
      .map((w) => [key(w), w]).sort((a, b) => cmp(a[0], b[0])).map(([, w]) => w);
  }

  // a seat is one of a route's keys or accounts for one model: two of a
  // group's models on one provider go over the same keys, and are two seats
  // — as is one model a group has twice, each at an effort of its own
  const seat = (x) => x.id + "\u0000" + (x.model || "") + (x.fixed ? ":" + x.fixed : "");
  // seatRow is the stage's row for a seat on a route's way (wayOf): two
  // routing groups that share a member each have it under their own
  // heading. Keyed by the seat alone, the member was one row, under the
  // heading of the first group to have it, and the second group's heading
  // went without it (Norethcy on X: groups A and B both had P's model a,
  // and with both in use, B showed no a)
  const seatRow = (r, x) => wayOf(r) + "\u0004" + seat(x);
  // tried is the seat a try went to. A try's fixed is the effort it was
  // sent at by force — the member's own, or one its agent asked in the
  // model's id (a Claude Code tier at high) — where its seat's is the
  // member's own only, so a member following the group's effort is found by
  // its key and model (#865)
  const tried = (r, tr) => r.order.find((x) => seat(x) === seat(tr))
    || r.order.find((x) => x.id === tr.id && (x.model || "") === (tr.model || ""))
    || r.order.find((x) => x.id === tr.id);
  // tryseat is the row a try went to, on its route's way (seatRow)
  const tryseat = (r, tr) => seatRow(r, tried(r, tr) || tr);
  // made once for each route's list, which a trace update replaces whole
  const setsOf = new WeakMap();
  const setOf = (r) => {
    let s = setsOf.get(r.order);
    if (s === undefined) setsOf.set(r.order, s = r.order.map(seat).sort().join("\n"));
    return s;
  };
  // whole fills in the lists a route's JSON can leave null: a route the
  // gateway weighed no seats for has "order": null, and the page reads
  // r.order, r.tries and r.left as lists everywhere — one null threw in
  // pick, and clicking such a request (a refused one) opened nothing
  const whole = (r) => {
    if (r) { r.order ||= []; r.tries ||= []; r.left ||= []; }
    return r;
  };
  // liveOnly: b is a, sent again with only its reply's running numbers
  // moved (the gateway's liveBytes): what a reply under way has had, when
  // it last wrote and what that is worth. A stream's every write sends it
  // again, so with requests under way each trace answer is mostly these
  const LIVE_KEYS = new Set(["seq", "bytes", "contentAt", "estTok", "liveMs"]);
  function liveOnly(a, b) {
    if (!a || !b || a.done || b.done) return false;
    let n = 0;
    for (const k in b) {
      if (!Object.hasOwn(b, k) || LIVE_KEYS.has(k)) continue;
      n++;
      const x = a[k], y = b[k];
      if (x === y) continue;
      if (!x || !y || typeof x !== "object" || typeof y !== "object" || JSON.stringify(x) !== JSON.stringify(y)) return false;
    }
    for (const k in a) if (Object.hasOwn(a, k) && !LIVE_KEYS.has(k)) n--;
    return n === 0;
  }
  const liveShape = (r) => digits(liveParts(probeOf(r)).map((p) => p[0]).join("|"));

  // wayOf is the route a request went by, as the stage heads it: its
  // routing group, or the provider its model is of. A key of its own, no
  // ">" in it, as a group in the group's way down is joined by them.
  const wayOf = (r) => "\u0002" + (r.group ? "g:" + r.group.id : "p:" + r.provider).replace(/>/g, "\u0003");
  let ways = null; // with more than one route on the stage, or one too tall for it, each one's heading: way → info
  // A route whose rows, open, are LONG or more and run past the foot of
  // the window gets its heading, folded, alone on the stage too
  // (skingstyle48487 on X: a group of 13 providers, and of 20, took more
  // than a screen, its wires with it). Measured once, the first time its
  // rows are drawn open (tallSoon, render), and kept while the page is
  // open: a request, an account coming or the window resized never folds
  // or opens it under the reader. What the reader picks on its heading is
  // kept as any heading's is; Expand's Models and Accounts open it.
  const tallOf = new Map(); // way → too tall for the window, open
  let tallSoon = null; // the stage's rows, each with its route, while a route waits to be measured
  // wayInfos tells of each route on the stage as its latest request found
  // it, and of the agents sending to it, by name
  function wayInfos(rs) {
    const out = new Map();
    for (const r of rs) {
      const key = wayOf(r), g = r.group, f = r.order.find((x) => !x.fallback) || r.order[0];
      const agents = [...new Set([...(out.get(key)?.agents || []), callerName(r)])];
      out.set(key, g ? { id: key, route: true, gid: g.id, pk: "route/group/" + g.id, name: g.name, ref: g.ref || "group/" + g.id, routing: g.routing || "", agents }
        : { id: key, route: true, pk: "route/" + r.provider, prov: f ? ownOf(f) : "", name: f?.name || r.provider, ref: r.model, routing: f?.routing || "", icon: f ? f.icon || f.preset || "generic" : "",
          lone: r.order.filter((x) => !x.fallback).length <= 1, agents });
    }
    return out;
  }

  // staged: the routes the stage shows — a picked one alone; else those
  // playing, and each agent's latest on each route (wayOf) while it
  // lingers, a few agents at most. Each route, not only the agent's
  // newest: an agent on two groups at once (its main model and a small
  // one) had the group whose reply ended first leave the stage at once,
  // its request no longer playing nor the agent's newest, and come back
  // with its next request a second later, dozens of times in half an
  // hour (chen on Discord). Now it stays LINGER after its last request
  // ends, as an agent's last route always did.
  function staged() {
    if (pinned) return [pinned];
    if (day && !rp) return [];
    const n = now(), last = new Map(), map = src();
    const rs = [...map.values()].filter(matchesPurpose).sort((a, b) => a.id - b.id);
    const lastKey = (r) => srcOf(r) + "\u0005" + wayOf(r);
    for (const r of rs) last.set(lastKey(r), r);
    const out = rs.filter((r) => playing.has(r.id) || (last.get(lastKey(r)) === r && (!r.done || at(r.time) + (r.ms || 0) > n - LINGER)));
    const c = cur && map.get(cur.id);
    if (c && !out.includes(c)) out.push(c);
    const ags = [...new Set(out.map(srcOf))].slice(-4);
    return out.filter((r) => ags.includes(srcOf(r))).sort((a, b) => a.id - b.id);
  }

  // hueOf is the colour an agent's requests and answers fly in, and it is
  // marked with. PALETTE is twelve quiet colours of one lightness and
  // chroma around the wheel, Claude's clay first; an agent asks for its
  // maker's (HUES, a place in it) or one by its id, and is given the first
  // from there no other agent has had, kept for as long as the page is
  // open. Picked by id alone, 49 of 59 agents shared 8 colours and two
  // on the stage at once were often marked alike (Pkh on Discord). The
  // agents shown together (hues) are kept apart when more than twelve
  // have come. None is red: red on this page is a failure, and an agent
  // marked in it read as one (zhouatie on X: "openai" drew rose).
  // routing-agent-hue-not-red.test.cjs holds every colour here away from it.
  const PALETTE = ["#d97757", "#bd8638", "#a59234", "#849e4a", "#5aa66c", "#25a98f", "#00a6b0", "#2e9fc9", "#5e95d7", "#858ad7", "#a47fca", "#bb77b1"];
  const HUES = {
    claude: 0, codex: 9, gemini: 7, copilot: 10, cursor: 5, opencode: 2, crush: 11, goose: 3, pi: 4, omp: 11, omo: 10, dsh: 6,
    commandcode: 1, mimocode: 8, deveco: 7,
  };
  const given = new Map(); // agent → its colour
  function hueOf(id, near) {
    let c = given.get(id);
    if (c && !near?.has(c)) return c;
    let h = HUES[id];
    if (h == null) { h = 0; for (const ch of String(id || "")) h = (h * 31 + ch.charCodeAt(0)) >>> 0; }
    const had = new Set(given.values()), from = (k) => PALETTE[(h + k) % PALETTE.length];
    const ks = [...PALETTE.keys()];
    c = from(ks.find((k) => !had.has(from(k)) && !near?.has(from(k))) ?? ks.find((k) => !near?.has(from(k))) ?? 0);
    given.set(id, c);
    return c;
  }
  function hues(ids) {
    const near = new Set();
    for (const id of ids) near.add(hueOf(id, near));
  }
  // foldersOf: the folders routes say, each once, in their order;
  // lastLevel, a folder's last level ("workspace/magpie" → "magpie")
  const foldersOf = (rs) => [...new Set(rs.map((r) => r.folder).filter(Boolean))];
  const lastLevel = (f) => f.split("/").pop();
  function agentNode(id) {
    let a = agents.get(id);
    if (a) return a;
    // its small line: the model, and the effort it went at, which the
    // model's ellipsis never cuts (aodlaodl261224 on X)
    const node = el("div", "rt-node rt-src"), ic = el("span", "rt-ic"), name = el("b"), sub = el("small"), mdl = el("span", "m"), ef = el("span", "ef");
    sub.append(mdl, ef);
    node.append(ic, name, sub);
    a = { node, ic, name, sub, mdl, ef, wire: path() };
    node.dataset.agent = id;
    node.style.setProperty("--agent", hueOf(id));
    a.wire.style.setProperty("--agent", hueOf(id));
    agents.set(id, a);
    return a;
  }

  // subNode is the heading of a group in the group, key its way down
  // ("fast>cheap"), at depth d
  // It folds from its heading: what it routes to is then the heading's,
  // which says what they do together, as a fold of keys does.
  function subNode(key, info, d) {
    let s = subs.get(key);
    if (!s) {
      const li = el("li", "rt-sub"), name = el("b"), id = el("code", "mdl"), mode = el("i"), n = el("span", "n"), chev = el("span", "chev");
      const st = el("em"), tg = el("span", "tag");
      chev.append(svg(CHEV, 12, 1.7));
      cutTip(st);
      // a route's heading has its provider's logo, a group's the fan
      li.append(info.route && info.icon ? icon(info.icon) : svg(FAN, 14, 1.5), name, id, n, mode, chev, st, tg);
      li.classList.toggle("rt-route", !!info.route);
      li.tabIndex = 0;
      li.setAttribute("role", "button");
      s = { li, name, id, mode, n, st, tg, wire: path(), key, sub: true };
      // its name opens the group's editor instead, or its provider's (leads)
      li.onclick = (e) => { if (!e.target.closest?.(".rt-open")) toggleSub(s); };
      li.onkeydown = (e) => { if ((e.key === "Enter" || e.key === " ") && !e.target.closest?.(".rt-open")) { e.preventDefault(); toggleSub(s); } };
      subs.set(key, s);
    }
    s.up = d ? key.slice(0, key.lastIndexOf(">")) : null;
    s.pk = info.route ? info.pk : "group/" + info.id;
    s.li.style.setProperty("--depth", d);
    setText(s.name, info.name || info.id);
    setText(s.id, info.ref || "group/" + info.id);
    // a group's name on the stage opens its editor, as the agent's node
    // and the head do (KaCli on Discord); a route's, its provider's while
    // it is in the list. A heading nothing found (no info) stays plain.
    const gid = info.route ? info.gid || "" : info.known ? info.id : "";
    const pid = !gid && info.route && info.prov && providers?.providers?.some((x) => x.id === info.prov) ? info.prov : "";
    const nm = info.name || info.id;
    if (gid) leads(s.name, "group", gid, t("Edit routing group {name}", { name: nm }));
    else leads(s.name, "provider", pid, pid ? t("Open {name} in Providers", { name: nm }) : "");
    // a provider with one key on routes nothing: no way to name
    setText(s.mode, info.lone ? "" : t(modeOf(info.routing || "")[0]));
    s.rules = info.route ? t("Sent by {agents}", { agents: info.agents.join(", ") }) : "";
    return s;
  }
  // shut marks a heading or a fold open or folded, as the reader sees it
  function shut(f, open, folded, opened) {
    f.open = open;
    f.li.classList.toggle("open", open);
    f.li.setAttribute("aria-expanded", String(open));
    const tip = t(open ? folded : opened);
    f.li.title = f.rules ? f.rules + "\n" + tip : tip;
  }
  function toggleSub(s) {
    keepOpen(s.pk, !s.open);
    const rs = staged();
    if (rs.length) steady(() => rebuild(rs, false));
    render();
  }
  // wiresTo is the way from magpie to a row: through the headings of the
  // groups it is in, then its own wire
  function wiresTo(row) {
    const out = [];
    if (row.sub) { // a group in the group folded: the way down to its heading
      const via = row.key.split(">");
      for (let d = 1; d <= via.length; d++) { const s = subs.get(via.slice(0, d).join(">")); if (s) out.push(s.wire); }
      return out;
    }
    const via = row.path || [];
    for (let d = 1; d <= via.length; d++) { const s = subs.get(via.slice(0, d).join(">")); if (s) out.push(s.wire); }
    const f = row.fold && folds.get(row.fold);
    if (f?.open) out.push(f.wire);
    return [...out, row.wire];
  }
  // shownRow is where a seat is on the stage: its own row, the fold it is
  // folded into, or the heading of the group in the group folded over it —
  // where a request to it flies, and its failure is tagged
  function shownRow(id) {
    const row = rows.get(id);
    if (row?.shut && subs.has(row.shut)) return subs.get(row.shut);
    const f = row?.fold && folds.get(row.fold);
    return f && !f.open ? f : row;
  }

  // foldKey: keys or accounts side by side that fold together — one
  // provider's, for one model at one effort, on one way down a group, all
  // fallbacks or none
  const foldKey = (w, path = w.via || []) => [path.join(">"), w.kind, w.provider, w.model || "", w.fixed || "", w.fallback ? 1 : 0, w.aside ? 1 : 0].join("\u0000");
  const folding = (w) => w.kind === "key" || w.kind === "account";
  // what is remembered open: the provider and model, whichever request
  const openKey = (w) => w.provider + "/" + (w.model || "") + (w.fixed ? ":" + w.fixed : "");
  function foldNode(key, w) {
    let f = folds.get(key);
    if (!f) {
      const li = el("li", "rt-fold"), b = el("b"), st = el("em"), tg = el("span", "tag");
      const n = el("span", "n"), chev = el("span", "chev"), bar = el("div", "bar quota-track"), bi = el("i");
      chev.append(svg(CHEV, 12, 1.7));
      cutTip(st);
      bar.append(bi);
      // the lines a row has under its bar: its windows, then what the one
      // picked did for the request (render's together)
      const wn = el("div", "wins"), pk = el("div", "pick"), dot = el("i", "dot");
      li.append(dot, b, st, chev, bar, tg, wn, pk);
      li.classList.add("nobar");
      li.tabIndex = 0;
      li.setAttribute("role", "button");
      // its provider's name opens the provider instead (leads), and its circle
      // pins the folded parent group (jumpMarks) without toggling the fold
      li.onclick = (e) => { if (!e.target.closest?.(".rt-open, .dot.pin")) toggleFold(f); };
      li.onkeydown = (e) => { if ((e.key === "Enter" || e.key === " ") && !e.target.closest?.(".rt-open, .dot.pin")) { e.preventDefault(); toggleFold(f); } };
      f = { li, dot, b, st, tg, n, bi, wn, pick: pk, wire: path(), key };
      folds.set(key, f);
    }
    f.w = w;
    f.pk = openKey(w) + (w.kind === "account" ? "@" : "");
    const name = w.fallback ? w.name : w.name || w.provider;
    const head = [icon(w.icon || (w.preset ? w.preset : "generic")), el("span", "who", name), " ", f.n,
      el("code", "mdl", w.fixed ? `${w.model}:${w.fixed}` : w.model)];
    if (w.fallback) head.push(el("small", "fb", t("fallback")));
    if (f.b.dataset.head !== openKey(w) + (w.fallback ? "|fb" : "")) { f.b.replaceChildren(...head); f.b.dataset.head = openKey(w) + (w.fallback ? "|fb" : ""); }
    return f;
  }
  // toggleFold opens a fold's keys in place, or folds them again: the row
  // clicked stays where it is (app.js holds it under the pointer)
  function toggleFold(f) {
    keepOpen(f.pk, !f.open);
    const rs = staged();
    if (rs.length) steady(() => rebuild(rs, false));
    render();
  }

  // what a row says, cut short on its one line (routing.css), is read
  // whole over it (yi_time on Discord). Measured as the pointer comes, not
  // on each render: hundreds of rows (#3164)
  function cutTip(st) {
    st.onpointerenter = () => {
      const cut = st.scrollWidth > st.clientWidth + 1;
      if (cut) st.dataset.cut = "1"; else delete st.dataset.cut;
      if (cut && !st.title) st.title = st.textContent;
    };
    st.onpointerleave = () => delete st.dataset.cut;
  }
  function makeRow(w) {
    const li = el("li"), b = el("b");
    b.append(icon(w.icon || (w.preset ? w.preset : "generic")));
    // a key's row is headed by its provider's name (prov), set in rebuild
    const prov = el("span", "prov", ""), name = el("span", "who" + seatCls(w), whoOnly(w));
    // the provider's name heads the card; a row names what differs
    const sub = el("span", "", rowSub(w, false, false));
    b.append(prov, name, " ", sub, el("code", "mdl", w.fixed ? `${w.model}:${w.fixed}` : w.model));
    if (w.fixed) b.title = t("{level} reasoning, fixed on this model in the group", { level: w.fixed });
    if (w.fast) {
      // the group sends this member in its vendor's fast mode
      const f = el("small", "fb", t(w.ultra ? "Ultrafast" : "fast"));
      f.title = t(w.ultra ? "Sent Ultrafast where the account offers it, as the group says" : "Sent in its vendor's fast mode, as the group says");
      b.append(f);
    }
    if (w.fallback) b.append(el("small", "fb", t("fallback")));
    // its bar is Usage's .quota-track, coloured alike (normalcoder_ on X)
    const st = el("em"), bar = el("div", "bar quota-track"), bi = el("i"), tg = el("span", "tag");
    bar.append(bi);
    cutTip(st);
    // every window the account has, as Usage reads them (the seat's windows
    // line), then what it did for the request it was picked for (render)
    const wn = el("div", "wins"), pk = el("div", "pick");
    const dot = el("i", "dot");
    li.append(dot, b, st, bar, tg, wn, pk);
    li.title = w.id;
    // its circle pins it in its group (jumpMarks), the row itself doesn't
    return { li, dot, wire: path(), st, bi, tg, wn, pick: pk, w, provEl: prov, subEl: sub, nameEl: name, nameWas: name.textContent };
  }
  // keyLed: a key's row is headed by its provider's name, the key's
  // after it, muted: a key's name is often only its masked secret
  // ("sk-4…ab10"), which says nothing of whose it is, so two relays' keys
  // each serving one model read alike (iamleehom on X). Under a fold,
  // whose heading names the provider, the key's name leads the row.
  const keyLed = (w, folded) => w.kind === "key" && !folded;
  // rowSub is what a row says after the name: a fallback's provider, an
  // account's plan; and the provider of an account (or a folded key) named
  // as one of another provider's on the stage is (twin), so two
  // providers' Key-01 rows, each of the same model, are told apart
  // (iamleehom on Discord); a key-led row says its provider before it
  const rowSub = (w, twin, folded) => keyLed(w, folded) ? planName(w.plan) || ""
    : w.fallback ? w.name : w.kind === "provider" ? "" : twin ? [w.name || w.provider, planName(w.plan)].filter(Boolean).join(" · ") : planName(w.plan) || "";

  // sync puts the staged routes on the stage: each agent on the left, and
  // the accounts they weighed, each route's in the order it weighed them —
  // a new order of the same accounts moves them to their places, so it
  // shows. Accounts and agents stay where they are while they stay.
  // Out of sight none of the stage is drawn: resume() draws it as it is
  // when the page comes back. Built while hidden, every trace update put
  // new agents, rows and wires in, and their entrance and live animations,
  // held by a timeline that doesn't run while the window is hidden, kept
  // each replaced node alive (#2515, #2513). Back in sight with the stage
  // built from what it would be built from now ("back"), it is brought up
  // to date as in sight, not taken down and built again: the same agents,
  // accounts and wires made anew each time the page was picked (#4652)
  let builtFrom = [];
  function sync(force) {
    if (!shown()) return;
    const rs = staged();
    if (!rs.length) return;
    const from = () => [cur, pinned, day, rp, purpose.join(), document.documentElement.lang, ...rs,
      ...rs.flatMap((r) => [...r.order, ...(r.left || [])].map(who))];
    const now = from(), same = now.length === builtFrom.length && now.every((x, i) => x === builtFrom[i]);
    if (force === "back" ? !same : force) steady(() => rebuild(rs, true));
    else rebuild(rs, false);
    builtFrom = from(); // as built: rebuild takes cur from the routes
  }
  // The routing behind a Remote magpie (enocxzlw on X: 我希望这个图也能
  //体现出 remote magpie 背后的路由): a seat that is another magpie's
  // model, a routing group there, has that group hung under it, read from
  // that magpie (GET /v1/magpie/plan, with the key the seat sends; the
  // gateway's remote_plan.go): its routing, the groups in it and each
  // member with how many accounts or keys serve it, never whose. The
  // read is kept here FAR_FOR, and asked again sooner (FAR_FRESH) only
  // when a member answered there that it doesn't have. Unknown (a read
  // failing, an older magpie, a key told nothing) the seat is a leaf as
  // before. Its lines are headings' (rt-sub), read-only but the group's
  // own, which folds as a group in the group does.
  const FAR_FOR = 60_000, FAR_FRESH = 10_000;
  const farPlans = new Map(); // provider\nmodel → { plan, at, reading }
  const fars = new Map();     // provider\nmodel → { k, up, upWire, head, nodes: key → { li, wire, up, m }, open, pk }
  const farOf = (w) => w && w.preset === "remote-magpie" && w.kind !== "account" && w.model ? w.provider + "\n" + w.model : "";
  // the gateway key a seat's last try there went with (its fingerprint)
  function farKey(rs, k) {
    for (let i = rs.length - 1; i >= 0; i--) {
      const r = rs[i];
      for (let j = r.tries.length - 1; j >= 0; j--) { const tr = r.tries[j]; if (tr.remote?.key && farOf(tried(r, tr)) === k) return tr.remote.key; }
    }
    return "";
  }
  function farAsk(k, w, key, fresh) {
    let s = farPlans.get(k);
    if (s?.reading || s && Date.now() - s.at < (fresh ? FAR_FRESH : FAR_FOR)) return s?.plan || null;
    if (!s) farPlans.set(k, s = { plan: null, at: 0 });
    s.reading = true;
    const q = { provider: w.provider, model: w.model, key: key || "" };
    if (fresh) q.fresh = "1";
    api("gateway/remote-plan?" + new URLSearchParams(q))
      .then((j) => j?.plan && Array.isArray(j.plan.members) && j.plan.members.length ? j.plan : null, () => null)
      .then((plan) => {
        const was = JSON.stringify(s.plan);
        s.plan = plan;
        s.at = Date.now();
        s.reading = false;
        if (JSON.stringify(plan) === was || !shown()) return;
        s.late = !was || was === "null";
        const rs = staged();
        if (rs.length) steady(() => rebuild(rs, false));
        render();
      });
    return s.plan;
  }
  function farLi(f, key, cls, up) {
    let x = f.nodes.get(key);
    if (!x) {
      x = { li: el("li", ("rt-sub rt-far " + cls).trim()), wire: path(), key, sig: "" };
      // read after the seat was drawn: its lines come in, once (a node
      // moved in the list would play it again)
      if (f.late) {
        x.li.classList.add("in");
        x.li.addEventListener("animationend", () => x.li.classList.remove("in"), { once: true });
      }
      f.nodes.set(key, x);
    }
    x.up = up;
    f.want.add(key);
    return x;
  }
  // farLines: the lines of k's plan under up (a row or a fold), at depth d
  function farLines(k, w, up, upWire, d, rs) {
    const plan = farAsk(k, w, farKey(rs, k), false);
    let f = fars.get(k);
    if (!plan) { if (f) farGone(f); return []; }
    if (!f) fars.set(k, f = { k, nodes: new Map(), pk: "far\n" + k });
    f.up = up;
    f.upWire = upWire;
    f.w = w;
    f.want = new Set();
    const st = farPlans.get(k);
    f.late = st.late && !still();
    st.late = false;
    const out = [];
    const h = farLi(f, "", "rt-farhead", null);
    if (!h.sig) {
      h.name = el("b");
      h.id = el("code", "mdl");
      h.n = el("span", "n");
      h.mode = el("i");
      const chev = el("span", "chev");
      chev.append(svg(CHEV, 12, 1.7));
      h.li.append(svg(FAN, 14, 1.5), h.name, h.id, h.n, h.mode, chev);
      h.li.tabIndex = 0;
      h.li.setAttribute("role", "button");
      const flip = () => { keepOpen(f.pk, !f.open); const rs = staged(); if (rs.length) steady(() => rebuild(rs, false)); render(); };
      h.li.onclick = flip;
      h.li.onkeydown = (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); flip(); } };
      h.sig = "made";
    }
    h.li.style.setProperty("--depth", d);
    setText(h.name, plan.name || plan.id || "");
    setText(h.id, plan.ref || "group/" + plan.id);
    setText(h.mode, t(modeOf(plan.routing || "")[0]));
    f.head = h;
    const hs = { li: h.li, rules: "" };
    shut(hs, isOpen(f.pk, openTo ? true : plan.members.length < LONG), "Fold this group into one row", "Show what this group routes to");
    f.open = hs.open;
    setText(h.n, f.open ? "" : t(plan.members.length === 1 ? "one on" : "{n} on", { n: plan.members.length }));
    out.push(h.li);
    if (f.open) {
      const subs = new Map((plan.subs || []).map((x) => [x.id, x]));
      for (const m of plan.members) {
        const via = Array.isArray(m.via) ? m.via : [];
        let upNode = h;
        for (let i = 0; i < via.length; i++) {
          const key = "s\u0000" + via.slice(0, i + 1).join(">"), sub = subs.get(via[i]) || { id: via[i] };
          const had = f.want.has(key), x = farLi(f, key, "", upNode);
          if (!had) {
            const sig = JSON.stringify([sub.name, sub.id, sub.routing]);
            if (x.sig !== sig) {
              x.sig = sig;
              x.li.replaceChildren(svg(FAN, 14, 1.5), el("b", "", sub.name || sub.id), el("i", "", t(modeOf(sub.routing || "")[0])));
            }
            x.li.style.setProperty("--depth", d + 1 + i);
            out.push(x.li);
          }
          upNode = x;
        }
        const key = "m\u0000" + [via.join(">"), m.provider, m.model, m.fixed || "", m.kind, m.fallback ? 1 : 0].join("\u0000");
        if (f.want.has(key)) continue;
        const x = farLi(f, key, "", upNode);
        x.m = m;
        const n = m.n > 0 ? m.n : 0;
        const count = m.kind === "account" ? t(n === 1 ? "1 account" : "{n} accounts", { n })
          : m.kind === "key" && n > 1 ? t("{n} keys", { n }) : "";
        const sig = JSON.stringify([m.icon, m.preset, m.name, m.provider, m.model, m.fixed, count, m.fallback]);
        if (x.sig !== sig) {
          x.sig = sig;
          x.li.replaceChildren(icon(m.icon || m.preset || "generic"), el("b", "", m.custom ? t(m.name) : m.name || m.provider), el("code", "mdl", m.fixed ? m.model + ":" + m.fixed : m.model),
            x.n = el("span", "n"), ...(m.fallback ? [el("small", "fb", t("fallback"))] : []), x.st = el("em"));
        }
        // some of its accounts resting there, the others not: how many
        setText(x.n, [count, m.resting > 0 && m.ready > 0 ? t("{n} resting", { n: m.resting }) : ""].filter(Boolean).join(" · "));
        x.li.classList.toggle("rest", !(m.ready > 0));
        x.li.style.setProperty("--depth", d + 1 + via.length);
        out.push(x.li);
      }
    }
    for (const [key, x] of f.nodes) if (!f.want.has(key)) { x.li.remove(); x.wire.remove(); f.nodes.delete(key); }
    return out;
  }
  function farGone(f) {
    for (const x of f.nodes.values()) { x.li.remove(); x.wire.remove(); }
    fars.delete(f.k);
  }
  // farLight lights the member that answered there (or last tried, as its
  // reply named it, X-Magpie-Model) while the seat over it is lit, and
  // the headings on the way down to it; a member the plan doesn't have
  // asks the plan again
  function farLight(f, rs) {
    const on = f.up.classList.contains("on"), lately = f.up.classList.contains("now");
    let said = "", w = null;
    if (on) {
      for (let i = rs.length - 1; i >= 0 && !said; i--) {
        const r = rs[i];
        for (let j = r.tries.length - 1; j >= 0; j--) { const tr = r.tries[j], x = tried(r, tr); if (tr.remote?.model && farOf(x) === f.k) { said = tr.remote.model; w = x; break; } }
      }
    }
    const seats = said ? [...f.nodes.values()].filter((x) => x.m) : [];
    let hit = seats.find((x) => x.m.provider + "/" + x.m.model === said);
    // a custom provider there (StagePlan) answers by another id than it is
    // drawn with: it is the one with this model, when only one has it
    const customs = hit || seats.some((x) => said.startsWith(x.m.provider + "/")) ? [] : seats.filter((x) => x.m.custom && said.endsWith("/" + x.m.model));
    if (customs.length === 1) hit = customs[0];
    // what a member with none ready waits for, where that magpie says it
    // (#6211: its key may see its usage there): as a row resting here says
    // it, never past its time. Such a plan is read again while it is shown
    if (farPlans.get(f.k)?.plan?.rests && f.open && !day && !rp) {
      let back = false;
      for (const x of f.nodes.values()) {
        const rest = x.m && !(x.m.ready > 0) && x.m.rest, over = !!rest?.until && at(rest.until) <= now();
        if (x.st) setText(x.st, !rest || over ? "" : rest.cap ? [t("at its usage cap"), rest.until && restWhen(rest)].filter(Boolean).join(" · ") : restSay(rest));
        back ||= over;
      }
      farAsk(f.k, f.w, farKey(rs, f.k), back);
    }
    if (said && !hit && !customs.length && f.open) farAsk(f.k, w, farKey(rs, f.k), true);
    const lit = new Set();
    for (let x = hit; x; x = x.up) lit.add(x);
    if (said && !f.open) lit.add(f.head);
    for (const x of f.nodes.values()) {
      const l = lit.has(x);
      lightRow(x.li, x.wire, l, l && lately);
      tint(x.wire, l ? f.upWire : null);
    }
  }
  function rebuild(rs, force) {
    // live, the request the card tells of stays (told), not the newest staged
    const stay = pinned || (!rp && !day && cur && src().get(cur.id)) || rs[rs.length - 1];
    cur = src().get(stay.id) || stay;
    if (force) {
      for (const row of rows.values()) row.wire.remove();
      rows = new Map();
      for (const s of subs.values()) s.wire.remove();
      subs.clear();
      for (const f of folds.values()) f.wire.remove();
      folds.clear();
      for (const f of fars.values()) farGone(f);
      list.replaceChildren();
      for (const a of agents.values()) a.wire.remove();
      agents.clear();
      srcs.replaceChildren();
    }
    // agents
    const ags = [...new Set(rs.map(srcOf))];
    for (const [id, a] of agents) if (!ags.includes(id)) { a.node.remove(); a.wire.remove(); agents.delete(id); }
    const keep = [...agents.keys()];
    const nodes = [...keep, ...ags.filter((a) => !keep.includes(a))].map((id) => agentNode(id).node);
    if (nodes.some((x, i) => srcs.children[i] !== x) || srcs.children.length !== nodes.length) srcs.replaceChildren(...nodes);
    srcs.classList.toggle("many", ags.length > 1);
    hues(ags);
    for (const id of ags) {
      const a = agents.get(id), r = rs.filter((x) => srcOf(x) === id).pop(), ag = agentOf(r.agent);
      for (const n of [a.node, a.wire]) n.style.setProperty("--agent", hueOf(id));
      if (a.icon !== (ag?.icon || "generic")) { a.icon = ag?.icon || "generic"; a.ic.replaceChildren(icon(a.icon)); }
      setWho(a.name, r);
      // one agent working in more than one folder at once: which, by
      // their last level (#1068). The stage holds an agent's latest
      // request alone, so its others still going, or just done, count too.
      const n = now(), going = pinned ? [] : [...src().values()].filter((x) => srcOf(x) === id && (!x.done || at(x.time) + (x.ms || 0) > n - LINGER));
      const fs = foldersOf([...new Set([...going, ...rs.filter((x) => srcOf(x) === id)])].sort((x, y) => x.id - y.id));
      // told again every second (countdown): only what changed is written
      const pc = nodeComputer(r), many = fs.length > 1;
      setText(a.mdl, pc || (many ? fs.map(lastLevel).join(", ") : r.model));
      // the effort the last try was sent at, else the one asked; how it
      // came to be on hover
      const tr = r.tries?.at(-1)?.effort ? r.tries.at(-1) : r.effort ? { effort: r.effort } : null;
      setText(a.ef, pc || many || !tr ? "" : tr.effort);
      // the group it asked for opens the group's editor (KaCli on Discord)
      const grp = !pc && !many && r.group ? r.group : null;
      leads(a.mdl, "group", grp?.id || "", grp ? t("Edit routing group {name}", { name: grp.name || grp.id }) : "");
      const tip = [...callerLines(r), r.model, ...(tr ? [effortNote(r, tr)] : []), ...fs.map((f) => t("Folder") + ": " + f)].join("\n");
      if (a.node.title !== tip) a.node.title = tip;
    }
    // the account sets, the latest of each
    const latest = new Map();
    for (const r of rs) latest.set(setOf(r), r);
    sets = [...sets.filter((k) => latest.has(k)), ...[...latest.keys()].filter((k) => !sets.includes(k))];
    // a Set beside the list: hundreds of keys looked each other up (#3164)
    const ids = [], has = new Set(), wOf = new Map(), rOf = new Map(), gOf = new Map();
    // the routes the sets are of, each its sets together. With more than
    // one on the stage, each route's rows hang under a heading naming it:
    // under a header naming one route, the rows of the other agents'
    // routes read as that one's (hoobnn on Discord: a group "3 on" over
    // five rows, Pi's zcode and OpenCode's Kimi Code among them)
    const byWay = new Map();
    for (const k of sets) { const w = wayOf(latest.get(k)); byWay.has(w) ? byWay.get(w).push(k) : byWay.set(w, [k]); }
    const tallNow = (w) => !openTo && !!tallOf.get(w);
    ways = byWay.size > 1 || [...byWay.keys()].some(tallNow) ? wayInfos(rs) : null;
    const wayAt = new Map();
    for (const [w, ks] of byWay) for (const k of ks) {
      for (const x of seated(latest.get(k))) { const id = seatRow(latest.get(k), x); if (!has.has(id)) { has.add(id); ids.push(id); wayAt.set(id, w); } }
    }
    // each row is the one seated drew: in order, else left as itself, never
    // the same account left again as held by another group in the group,
    // whose via names that group (abcd___1 on Discord: A组, B组 and C组
    // in one group each had their account under the last group's heading)
    for (const r of rs) {
      const mine = new Map(), left = r.left || [];
      for (const w of [...r.order, ...left.filter((x) => !x.held), ...left.filter((x) => x.held)]) if (!mine.has(seatRow(r, w))) mine.set(seatRow(r, w), w);
      for (const [id, w] of mine) { wOf.set(id, w); rOf.set(id, r.id); gOf.set(id, r.group?.id || ""); }
    }
    // where each was, of those on the stage: a key folded away was nowhere
    const before = new Map([...[...rows].map(([id, row]) => [id, row.li]), ...[...folds].map(([k, f]) => ["\u0001" + k, f.li])]
      .filter(([, li]) => li.isConnected).map(([id, li]) => [id, li.getBoundingClientRect().top]));
    for (const [id, row] of rows) if (!has.has(id)) { row.li.remove(); row.wire.remove(); rows.delete(id); }
    if (list.querySelector(".idle")) list.replaceChildren();
    for (const id of ids) {
      let row = rows.get(id);
      if (!row) {
        row = makeRow(wOf.get(id));
        rows.set(id, row);
        if (before.size && !still()) row.li.classList.add("new");
      }
      row.w = wOf.get(id);
      row.rid = rOf.get(id);
      row.gid = gOf.get(id) || "";
      // its way down: its route's heading, then the groups in the group
      row.path = ways ? [wayAt.get(id), ...(row.w.via || [])] : row.w.via || [];
    }
    // A shared member's later place can be the one chosen while the stage's
    // original member order still puts that model after another sibling.
    // Keep each path together so every model stands under its own heading.
    const together = (xs, depth = 0) => {
      const at = new Map();
      for (const id of xs) {
        const key = rows.get(id).path[depth] ?? Symbol();
        if (!at.has(key)) at.set(key, []);
        at.get(key).push(id);
      }
      return [...at.values()].flatMap((run) => run.length > 1 ? together(run, depth + 1) : run);
    };
    together(ids).forEach((id, i) => { ids[i] = id; });
    // a group in the group heads its models, which it routes by its own
    // routing, set in under it
    // keys or accounts side by side that fold together, FOLD_AT or more
    const foldOf = new Map();
    let run = [];
    const flush = () => {
      if (run.length && run.length >= foldAt(rows.get(run[0]).w.kind === "account")) {
        const w = rows.get(run[0]).w, f = foldNode(foldKey(w, rows.get(run[0]).path), w), acct = w.kind === "account";
        f.ids = run;
        shut(f, isOpen(f.pk, foldStartsOpen(acct, run.length)),
          acct ? "Fold these accounts into one row" : "Fold these keys into one row", acct ? "Show each account" : "Show each key");
        for (const id of run) foldOf.set(id, f);
      }
      run = [];
    };
    for (const id of ids) {
      const w = rows.get(id).w;
      if (folding(w) && run.length && foldKey(rows.get(run[0]).w, rows.get(run[0]).path) === foldKey(w, rows.get(id).path)) run.push(id);
      else { flush(); if (folding(w)) run = [id]; }
    }
    flush();
    // a row's name and what it says after it: a key named by its provider,
    // unless a fold over it names that; and a name more than one
    // provider's rows go by says the provider too
    const provsOf = new Map();
    for (const id of ids) {
      const w = rows.get(id).w;
      if (w.kind !== "provider" && !keyLed(w, foldOf.has(id))) { const n = whoOnly(w); provsOf.set(n, (provsOf.get(n) || new Set()).add(w.provider)); }
    }
    for (const id of ids) {
      const row = rows.get(id), folded = foldOf.has(id), led = keyLed(row.w, folded);
      setText(row.provEl, led ? row.w.name || row.w.provider : "");
      // the name as it is now: a rename after the row was made shows.
      // Written only when it changed, as Hide accounts masks what is in
      // the element and an unchanged write would undo its mask
      const nm = whoOnly(row.w);
      if (nm !== row.nameWas) row.nameEl.textContent = row.nameWas = nm;
      row.nameEl.classList.toggle("own-name", whoOwn(row.w));
      row.nameEl.classList.toggle("acct-raw", row.w.kind === "account" && !whoOwn(row.w));
      setText(row.subEl, rowSub(row.w, !led && provsOf.get(whoOnly(row.w))?.size > 1, folded));
      row.li.classList.toggle("keyled", led);
    }
    // how many each group in the group routes to, which folds it when LONG
    const under = new Map();
    for (const id of ids) {
      const via = rows.get(id).path;
      for (let d = 1; d <= via.length; d++) { const k = via.slice(0, d).join(">"); under.set(k, (under.get(k) || 0) + 1); }
    }
    const els = [], want = new Set(), infos = rs.flatMap((r) => r.group?.subs || []);
    const elWay = []; // the route each of els is under, null for a route's own heading
    const add = (e, w) => { els.push(e); elWay.push(w); };
    // a Remote magpie's own routing hangs under its seat, once a model
    const farsHung = new Set();
    const hang = (li, wire, w, d, way) => {
      const k = farOf(w);
      if (!k || farsHung.has(k)) return;
      farsHung.add(k);
      for (const e of farLines(k, w, li, wire, d, rs)) add(e, way);
    };
    for (const id of ids) {
      const row = rows.get(id), via = row.path, f = foldOf.get(id);
      row.fold = f ? f.key : null;
      const depth = String(via.length + (f ? 1 : 0));
      if (row.li.style.getPropertyValue("--depth") !== depth) row.li.style.setProperty("--depth", depth);
      row.up = via.length ? via.join(">") : null;
      row.shut = null;
      for (let d = 0; d < via.length; d++) {
        const key = via.slice(0, d + 1).join(">");
        if (!want.has(key)) {
          want.add(key);
          const way = !d && ways?.get(via[0]);
          const sub = !way && infos.find((x) => x.id === via[d]);
          const s = subNode(key, way || (sub ? { ...sub, known: true } : { id: via[d], name: via[d] }), d);
          // a route's heading starts open, whatever its length (a second
          // agent coming shouldn't fold the first's rows away), unless its
          // rows were measured too tall for the window (tallOf)
          if (way) shut(s, isOpen(s.pk, !tallNow(via[0])), "Fold this route into one row", "Show where this route goes");
          else shut(s, isOpen(s.pk, openTo ? true : under.get(key) < LONG), "Fold this group into one row", "Show what this group routes to");
          add(s.li, way ? null : wayAt.get(id));
        }
        // folded: what it routes to is its heading's
        if (!subs.get(key).open) { row.shut = key; break; }
      }
      if (row.shut) continue;
      if (f) {
        if (!want.has("\u0001" + f.key)) {
          want.add("\u0001" + f.key);
          f.up = row.up;
          f.li.style.setProperty("--depth", via.length);
          add(f.li, wayAt.get(id));
        }
        if (!f.open) { hang(f.li, f.wire, row.w, via.length + 1, wayAt.get(id)); continue; }
      }
      add(row.li, wayAt.get(id));
      hang(row.li, row.wire, row.w, via.length + (f ? 1 : 0) + 1, wayAt.get(id));
    }
    for (const f of [...fars.values()]) if (!farsHung.has(f.k)) farGone(f);
    for (const [k, s] of subs) if (!want.has(k)) { s.li.remove(); s.wire.remove(); subs.delete(k); }
    for (const [k, f] of folds) if (!want.has("\u0001" + k)) { f.li.remove(); f.wire.remove(); folds.delete(k); }

    put(place(els));
    // FLIP: from where each was to its new place
    let moved = false;
    const placed = [...[...rows].map(([id, row]) => [id, row.li]), ...[...folds].map(([k, f]) => ["\u0001" + k, f.li])].filter(([, li]) => li.isConnected);
    // each row's place read before any is moved: a row moved between two
    // reads laid the stage out again, once a row of hundreds (#3164)
    // (a row still sliding from the last move is read where it slides to)
    const dys = still() ? [] : placed.map(([id, li]) => before.has(id) ? before.get(id) - li.getBoundingClientRect().top + (slides.has(li) ? slid(slides.get(li)) : 0) : 0);
    // a route gone from the stage took its rows with it: the list keeps its
    // room, read with the rows just read, before anything is moved (once
    // what it reads is there: storyW is declared further down)
    const room = [listHold.key, listHold.hs];
    if (listHold.on) holdList();
    // each slides from there by its transform's transition (routing.css),
    // which says how far it has come (slid) without the page being laid
    // out to read it. A slide made with li.animate() instead painted the
    // rows again each frame of it, which cost the GPU process more than
    // the layouts saved
    const go = [];
    placed.forEach(([, li], i) => {
      if (!dys[i]) return;
      moved = true;
      li.style.transition = "none";
      li.style.transform = `translateY(${dys[i]}px)`;
      go.push([li, dys[i]]);
    });
    if (moved) {
      void list.offsetWidth;
      for (const [, li] of placed) { li.style.transition = ""; li.style.transform = ""; }
      for (const [li, dy] of go) {
        const a = li.getAnimations().find((x) => x.transitionProperty === "transform");
        if (!a) { slides.delete(li); continue; }
        const s = { a, dy };
        slides.set(li, s);
        const end = () => { if (slides.get(li) === s) slides.delete(li); };
        a.addEventListener("finish", end);
        a.addEventListener("cancel", end);
      }
      kick();
    }
    header(cur, ags.length);
    layout();
    // a route the reader folded is measured once they open it
    tallSoon = !openTo && [...byWay.keys()].some((w) => !tallOf.has(w) && (!ways || subs.get(w)?.open)) ? { rs, els, elWay, room } : null;
  }
  // after render has filled the rows in (a row is drawn empty first, and
  // its words decide its height): each route not measured yet and shown
  // open, how tall it is as if alone on the stage. One too tall is built
  // again under its heading, folded, in the same task, so the frame
  // painted never has it open
  function measureTall() {
    const m = tallSoon;
    tallSoon = null;
    if (!m || openTo || !shown()) return;
    // laid out as the first frame will be: marked for the width it is
    // now, and every row drawn, for this one reading (a row
    // content-visibility hasn't drawn yet is only its guessed height)
    markNow(box, boxMarks);
    markNow(list, listMarks);
    if (!layout()) return;
    let again = false;
    // a fold or group in the group the reader opened stays in sight: its
    // route isn't folded away over it
    const mine = new Set([...folds.values(), ...subs.values()].filter((x) => keysOpen.has(x.pk)).map((x) => x.li));
    for (const e of m.els) e.style.contentVisibility = "visible";
    // a card's line for the last request's words (.pick, routing.css),
    // on the cards picked only, is left out: which card says it changes
    // request by request, and a route folds or not by its rows alone
    const held = (e) => {
      const p = e.isConnected && e.querySelector(":scope > .pick");
      const r = p && p.getBoundingClientRect().height;
      return r ? r + (parseFloat(getComputedStyle(e).rowGap) || 0) : 0;
    };
    const hs = m.els.map((e) => e.isConnected ? e.getBoundingClientRect().height - held(e) : heightOf(e));
    for (const e of m.els) e.style.contentVisibility = "";
    for (const w of new Set(m.elWay)) {
      if (w == null || tallOf.has(w) || (ways && !subs.get(w)?.open)) continue;
      let n = 0, h = -listGap, opened = false;
      m.els.forEach((e, i) => { if (m.elWay[i] === w) { n++; h += hs[i] + listGap; opened ||= mine.has(e); } });
      const tall = !opened && n >= TALL && listAt + h > viewH;
      tallOf.set(w, tall);
      again ||= tall;
    }
    // the room the list held is put back as it was before these rows,
    // which are never painted: holdList read them open, and kept the
    // stage that tall for a minute with the route folded (#9527: it
    // reads them once the stage's width is known, which a trace
    // answering late, on a loaded machine, lets come first)
    if (again) {
      listHold.hs = listHold.key === m.room[0] ? m.room[1] : [];
      list.style.minHeight = "";
      steady(() => rebuild(m.rs, false));
      render();
    }
  }

  // header tells of the route the log tells of: its provider or group,
  // and how it routes
  // It names how the route routes where that can be changed, and takes
  // the reader to where it is (xczzhh on X: it said Smart, and nothing
  // changed it); a provider with only one account or key on has nothing
  // to route, and says so instead.
  let headOf = null; // what the head tells of, told again once the pools are in
  function header(r, many) {
    headOf = [r, many];
    const f = r.order.find((x) => !x.fallback) || r.order[0];
    const g = r.group;
    const routing = g ? g.routing || "" : f?.routing || "";
    const m = modeOf(routing);
    // a group is said by its members on as the request came (GroupRef's
    // members, those ready), not by who this request was weighed among:
    // a conversation held to one member (native compaction, Strict, a
    // sealed task, a key's models) read as the group having one on
    // (adorable_piglet on Discord: three of five on, "1 on"); why it went
    // to that one alone is the first line's to say
    const on = g?.members?.length || r.order.filter((x) => !x.fallback).length;
    const pool = !g && f ? poolOf(f.provider) : null;
    // none weighed: a request magpie holds before routing it (masked
    // first, or still read), or one nothing took. It says so, not "0 on"
    // over the one-account hint (Jason on Discord: a held Codex turn read
    // "magpie · 0 on" and "only one account is on")
    const none = !r.order.length;
    const lone = !g && on === 1 && !pool;
    // the head is told again every second: a chip whose text node is
    // swapped while it is pressed gets no click in WebKit (#2151), so
    // only what changed is written
    setText(chip, t(m[0]));
    chip.hidden = lone || (none && !g);
    goTo(chip, g ? "group:" + g.id : pool ? "pool:" + f.provider : "", g ? g.name : f?.name || r.provider);
    hubText();
    const name = g ? g.name : f?.name || r.provider, tail = (g ? " · " + t("routing group") : "")
      + (none ? (r.done ? "" : " · " + waitWord(r)) : " · " + t(on === 1 ? "one on" : "{n} on", { n: on }))
      + (many > 1 ? " · " + t("{n} agents at once", { n: many }) : "");
    // its name opens its settings (KaCli Core H on Discord): a group's
    // editor, or its provider's
    const pid = !g && f && providers?.providers?.some((x) => x.id === ownOf(f)) ? ownOf(f) : "";
    const open = g ? "group\u0000" + g.id : pid ? "provider\u0000" + pid : "";
    if (what.childElementCount < 2 || what.children[0].textContent !== name || what.children[1].textContent !== tail || (what.children[0].dataset.to || "") !== open) {
      const b = el("b", "", name);
      if (g) opens(b, "group", g.id, t("Edit routing group {name}", { name }));
      else if (pid) opens(b, "provider", pid, t("Open {name} in Providers", { name }));
      what.replaceChildren(b, el("span", "", tail));
    }

    // keys that read their own windows are weighed as accounts are
    const keys = !routing && f?.kind === "key" && !r.order.some((x) => x.known) && !g;
    const said = none ? noneWhy(r) : lone ? t(LONE) : g && routing === "order" ? t(GROUP_ORDER) : t(keys ? KEYS_SMART : m[1]);
    const sk = keys ? "keys" : m === MODES[routing] ? routing : m === MODES[""] ? "" : null;
    const short = !none && !lone && sk !== null && MODE_SAYS[sk];
    setText(mode, short ? t(short) : said);
    if (mode.title !== (short ? said : "")) mode.title = short ? said : "";
    holdMode();
  }
  // holdMode keeps the line under the head, live, as tall as the tallest
  // of the lines it said in the last minute: it sits over the list, so a
  // request picked whose line is shorter (one nothing took says so in a
  // line, where one account on gave three) pulled the list up under the
  // reader's click. Held by the words and when they were last said, not
  // by the last few requests: with several providers and groups the line
  // takes turns between one line and three, and the last three alone let
  // it shrink and grow again, moving the whole stage 36px each time
  // (unscientific-9 on Discord: the page jumped up and down). A layout is
  // read only when new words or a new width come (#3164)
  const MODE_HELD = 6e4;
  let modeHold = { key: "", told: new Map() };
  function holdMode() {
    const w = storyW;
    if (rp || day || !w) {
      if (mode.style.minHeight) mode.style.minHeight = "";
      modeHold = { key: "", told: new Map() };
      return;
    }
    const key = JSON.stringify([w, document.documentElement.lang]);
    if (key !== modeHold.key) modeHold = { key, told: new Map() };
    const at = performance.now();
    let own = modeHold.told.get(mode.textContent);
    if (!own) {
      mode.style.minHeight = "";
      modeHold.told.set(mode.textContent, own = [mode.getBoundingClientRect().height, at]);
    }
    own[1] = at;
    let held = 0;
    for (const [words, h] of modeHold.told) {
      if (at - h[1] > MODE_HELD) modeHold.told.delete(words);
      else held = Math.max(held, h[0]);
    }
    const min = held > own[0] ? held + "px" : "";
    if (mode.style.minHeight !== min) mode.style.minHeight = min;
  }
  // goTo makes what names a routing a way to where it is set: a provider's
  // own under Several accounts or keys, a group's its card
  function goTo(e, go, name) {
    e.classList.toggle("rt-go", !!go);
    if (go) {
      const title = t("Change how {name} routes", { name });
      if (e.dataset.go !== go) e.dataset.go = go;
      if (e.tabIndex !== 0) e.tabIndex = 0;
      if (e.getAttribute("role") !== "button") e.setAttribute("role", "button");
      if (e.title !== title) e.title = title;
    } else for (const a of ["data-go", "tabindex", "role", "title"]) e.removeAttribute(a);
  }
  async function goRouting(e, go) {
    const i = go.indexOf(":"), kind = go.slice(0, i), id = CSS.escape(go.slice(i + 1));
    const its = () => kind === "group" ? gList.querySelector(`.rt-group[data-id="${id}"]`) : pList.querySelector(`.rt-pool[data-provider="${id}"]`);
    let row = its();
    if (!row || featureHides(row)) return;
    // they are on the Routing groups page (on Routing with the groups
    // off: groupsHome): it opens, and the row comes
    // into sight as the reader's click asked. A page just opened is at the
    // row at once, and that is where the reader is in it (arrived): else
    // the page put itself back where the reader last left it
    const home = gsec.closest("main") || gView();
    const asked = window.scrollOnPurpose?.(e), opens = home.hidden;
    if (opens && !(await window.show(home.id.slice("view-".length)))) return;
    // from Routing: its toolbar leads back to the request (gBack)
    if (opens && home === gView() && e.target.closest?.("#view-routing")) openedFrom(e.target.closest(".rt-go"));
    if (asked) {
      readerScrolls(1000);
      row.scrollIntoView({ block: "center", behavior: opens || still() ? "auto" : "smooth" });
      if (opens) window.arrived?.(home);
    }
    row.classList.remove("rt-found");
    void row.offsetWidth;
    row.classList.add("rt-found");
    // unlit once it has faded, and the lines between rows come back
    row.onanimationend = (ev) => {
      if (ev.target !== row || ev.animationName !== "pm-lit") return;
      row.classList.remove("rt-found");
      row.onanimationend = null;
    };
    row.querySelector(".segs .opt.on")?.focus({ preventScroll: true });
  }
  // Settings › General › Advanced › Names open their settings Off (chen
  // on Discord, 12-15; settings.NoNameLinks, the root marked by prefs.js):
  // every name opens marks is plain words, no underline, no hover, and a
  // click on it does what a click on the words around it does. Each keeps
  // where it leads (data-to, data-to-title) for when it is On again.
  const linksOff = () => document.documentElement.dataset.nameLinks === "off";
  // dress: a name a way to its settings (.rt-open, a button with its
  // title) while it leads somewhere and the names are links; plain words
  // otherwise
  function dress(e) {
    const on = !!e.dataset.to && !linksOff();
    e.classList.toggle("rt-open", on);
    if (on) {
      e.tabIndex = 0;
      e.setAttribute("role", "button");
      e.title = e.dataset.toTitle || "";
    } else {
      e.removeAttribute("tabindex");
      e.removeAttribute("role");
      e.removeAttribute("title");
    }
  }
  function opens(e, kind, id, title) {
    e.dataset.to = kind + "\u0000" + id;
    e.dataset.toTitle = title;
    dress(e);
  }
  // leads keeps a name on the stage a way to its settings while id is
  // known, and plain words when it isn't (its provider not in the list):
  // written only when it changes, as the stage is told again each second
  function leads(e, kind, id, title) {
    const to = id ? kind + "\u0000" + id : "";
    if ((e.dataset.to || "") === to && (!to || e.dataset.toTitle === title) && e.classList.contains("rt-open") === (!!to && !linksOff())) return;
    if (to) return opens(e, kind, id, title);
    delete e.dataset.to;
    delete e.dataset.toTitle;
    dress(e);
  }
  // routingNameLinks: every name dressed again once the root's mark
  // changed (prefs.js's sync)
  window.routingNameLinks = () => {
    for (const e of document.querySelectorAll("[data-to-title]")) dress(e);
  };
  // ownOf: the provider a seat's settings are under; Codex's own sign-in
  // (relayed as Codex sent it) is the codex provider's
  function ownOf(w) { return w.provider === "openai" && w.agent === "codex" ? "codex" : w.provider; }
  async function openNamed(e, b) {
    const [kind, id] = b.dataset.to.split("\u0000");
    if (kind === "group") return window.routingOpenGroup?.(id, null, window.scrollOnPurpose?.(e, 3000));
    await toProvider(id);
  }
  // on Routing, and a provider named on a group's card (connor_yang on
  // Discord: Routing's names opened their provider, a group's didn't)
  for (const v of [$("#view-routing"), gView()]) {
    v?.addEventListener("click", (e) => {
      const b = e.target.closest?.(".rt-open[data-to]");
      if (b) { e.stopPropagation(); openNamed(e, b); }
    });
    v?.addEventListener("keydown", (e) => {
      const b = (e.key === "Enter" || e.key === " ") && e.target.closest?.(".rt-open[data-to]");
      if (!b) return;
      e.preventDefault();
      openNamed(e, b);
    });
  }
  // on both pages: a request's group, and a group or provider named in
  // another group's card
  for (const v of [$("#view-routing"), gView()]) {
    v?.addEventListener("click", (e) => {
      const g = e.target.closest(".rt-go[data-go]");
      if (g) goRouting(e, g.dataset.go);
    });
    v?.addEventListener("keydown", (e) => {
      const g = (e.key === "Enter" || e.key === " ") && e.target.closest?.(".rt-go[data-go]");
      if (!g) return;
      e.preventDefault();
      goRouting(e, g.dataset.go);
    });
  }

  // lightRow lights a row and its wire: on for the one answering or that
  // answered the request shown, now and a flowing wire only while a
  // request is with it (#2386)
  // tint: a fold's or a group's wire in the colour of the row lit under
  // it, or in none
  function tint(wire, from) {
    const c = from?.style.getPropertyValue("--agent");
    if (c) wire.style.setProperty("--agent", c); else wire.style.removeProperty("--agent");
  }
  function lightRow(li, wire, on, now) {
    li.classList.toggle("on", on);
    li.classList.toggle("now", on && now);
    wire.classList.toggle("live", on && now);
    wire.classList.toggle("lit", on && !now);
  }

  // what a row says now: resting, answering, or what routing weighed it by
  function render() {
    if (!cur) return;
    hubText();
    const n = now(), rs = staged();
    const trying = new Map(), busy = new Set(); // a seat → the request it answers now
    for (const r of rs) for (const tr of r.tries) if (!tr.done) { trying.set(tryseat(r, tr), r); busy.add(srcOf(r)); }
    askUnnamed(rs);
    const onWire = new Map(); // a seat → the agent whose MegaPie is at it
    for (const f of flying.values()) { onWire.set(f.id, f.agent); busy.add(f.agent); }
    // what each request found, read once a pass: hundreds of a route's
    // keys each read their route's whole list again (#3164)
    const found = new Map();
    // the providers in the list: a row's name opens its provider's editor
    // only while it is there, so it never leads nowhere (KaCli on Discord)
    const provIds = new Set((providers?.providers || []).map((x) => x.id));
    const leadTo = (e, w, on) => {
      const own = on && provIds.has(ownOf(w)) ? ownOf(w) : "";
      leads(e, "provider", own, own ? t("Open {name} in Providers", { name: w.name || w.provider }) : "");
    };
    for (const fo of folds.values()) { const who = fo.b.querySelector(".who"); if (who && fo.w) leadTo(who, fo.w, true); }
    // the cards whose last request's line (.pick) came or went this pass:
    // only those change height, and nudge slides the cards under them
    const grew = [];
    let lineGone = false, lineCame = false;
    // a line that came takes a line's room, unless its card still holds
    // it; one another card took over leaves its room held (li.hold) until
    // the lines have been still a while (unhold): with requests coming
    // every few hundred ms the line moves card to card on each, and the
    // cards stay where they are instead of sliding with every one (chen:
    // 鸟多的时候). A fold opened gives its line's room back at once.
    const lineMoved = (li, had, has, now) => {
      if (had === has) return;
      if (has) { if (li.classList.contains("hold")) li.classList.remove("hold"); else { grew.push(li); lineCame = true; } }
      else if (now) grew.push(li);
      else { li.classList.add("hold"); lineGone = true; }
    };
    const findings = (r) => {
      let f = found.get(r);
      if (f) return f;
      const answered = new Set(), rests = new Map(), gave = new Map(), went = new Map();
      // a rest lifted since it was found (#1869), here or in the
      // provider's editor, is over: the row doesn't say it until the next
      // request is refused again (zoecats on Discord)
      const restAt = (id, m, rest, since) => {
        if (lifted(rest.key, since)) return;
        const rm = restModel(rest, m); rests.set(rm ? id + "\u0000" + rm : id, rest);
      };
      const modelOf = (tr) => tried(r, tr)?.model || tr.model || "";
      for (const w of r.order) if (w.rest) restAt(w.id, w.model, w.rest, at(r.time));
      for (const tr of r.tries) {
        if (tr.done && tryOk(tr)) answered.add(tryseat(r, tr));
        // the error the agent got: the last try's, once the request is
        // done, not one the gateway went on from (#2281)
        else if (tr.done && !tr.rest && !tr.again && !tr.earlier && r.done && tr === r.tries[r.tries.length - 1]) gave.set(tryseat(r, tr), tr);
        // one the gateway went on from says what it answered, and that the
        // request went on, not that the agent got it: one that rested too,
        // whose rest the next on its account lifted by answering (Dazzle_sys
        // on X: GPT-6.2 Sol failed, GPT-6 Luna on the same Codex account
        // answered, and Sol's row said nothing of why); while it still
        // rests, the row says so instead
        else if (tr.done && !tr.again && !tr.credits && tr !== r.tries[r.tries.length - 1]) went.set(tryseat(r, tr), tr);
        if (tr.rest) restAt(tr.id, modelOf(tr), tr.rest, at(tr.start) + (tr.ms || 0));
      }
      // it answered: whatever rest it began in is over
      for (const tr of r.tries) if (tr.done && tryOk(tr)) { rests.delete(tr.id); rests.delete(tr.id + "\u0000" + modelOf(tr)); }
      found.set(r, f = { answered, rests, gave, went });
      return f;
    };
    for (const [id, row] of rows) {
      // each row as the latest staged request that weighed it found it
      // rests by key or account, and by key or account and model for a
      // rest of one model only: the account's other models' rows don't
      // rest with it (#1960)
      const r = src().get(row.rid) || pinned || cur, { answered, rests, gave, went } = findings(r);
      const active = trying.get(id);
      const w = row.w, rest = rests.get(w.id) || rests.get(w.id + "\u0000" + (w.model || "")), resting = rest && at(rest.until) > n;
      // its figure's window named without the model its chip names (chen
      // on Discord: "deepseek-v4.1-flash" beside "deepseek-v4.1-flash
      // tokens (est.)"), as every window on the row (modelLed)
      const rowQuota = (x, used, left, vars) => quota(x, used, left, vars, w.model);
      // v: w as its bar says it, the plan's window (planSeat); f: the
      // window its words say, v but where routing held it back by its own
      leadTo(row.nameEl, w, true);
      leadTo(row.provEl, w, !!row.provEl.textContent);
      const weighed = at(r.time), v = planSeat(w, weighed), heldBy = heldSeat(w, weighed);
      const tier = tiered(w) ? heldBy.tier : "fine";
      let f = v;
      // its account's card, the windows of the model it was weighed for
      const card = day ? null : seatCard(w);
      // the session it answers or answered, by its title, so which one
      // has the account shows (connor_yang on Discord): the request's
      // own, not each request's words
      // p: what the row did for the request it was picked for, on a line
      // of its own under its windows (chen on Discord: beside the row's
      // figure it ran to two lines on a fold of accounts); the row's own
      // status stays what it has left, as on a row not picked
      let s, b, p = "", named = "", figure = null, far = [];
      if (!w.unlisted && !resting && !w.window) {
        // a row another request weighed, answering that one: the header
        // tells of this request, so it says the answer is not this one's
        if (active) {
          // this request's progress beside the account answering it, its
          // speed so far first, where the speed it ends at goes; not when
          // the account answers another request, whose numbers they are
          const live = active.id === cur.id ? [liveSpeed(active), ...liveParts(active).map(([value]) => value)].filter(Boolean).join(" · ") : "";
          // gone quiet, it says the numbers only: "answering…" would read as
          // the vendor still writing
          const hushed = live && active.contentAt && Date.now() - active.contentAt >= liveQuietMs;
          p = hushed ? live
            : (active.id !== cur.id && agents.size <= 1 ? t("answering another request…") : t("answering…")) + (live ? " · " + live : "");
          named = titleOf(active);
        } else if (answered.has(id)) {
          // and how fast it wrote, as the request's row in the list says
          // it (a309871271 on X: 路由界面能否显示token的速度): on the row
          // whose try answered, none when it can't be told. Its try done
          // and the request not yet, the speed it wrote at so far stays
          // until the request's own takes its place
          const [, how, ok] = outcome(r), sp = !ok || tryseat(r, ok) !== id ? ""
            : r.done ? rowSpeed(r, how)?.text || "" : ok.done && tryOk(ok) ? liveSpeed(r) : "";
          p = (agents.size > 1 ? t("answered {agent}", { agent: agentName(r.agent) }) : t("answered this request")) + (sp ? " · " + sp : "");
          named = titleOf(r);
        }
      }
      // mine: the row says its own words, unless this request has it say
      // what it did instead (a failure, the intent, spread past)
      const sunkNow = w.sunk && !lifted(sunkKey(w), at(w.sunk));
      const mine = !w.unlisted && !resting && !w.window && !w.noURL && !w.reserve && !sunkNow && !w.free;
      // out: signed out, its vendor refused its sign-in (signedOut), so
      // what it has left isn't known and its bar is empty (chen on Discord)
      const out = day ? !!w.signedOut : signedOut(w);
      if (w.unlisted) s = unlistedWord(w);
      else if (resting) s = restSay(rest);
      else if (w.window) s = t("request longer than its {n} window · passed over", { n: ctxShort(w.window) });
      else if (!p && out) s = t("Sign-in required");
      // passed over: as many conversations on it as Sessions at once lets
      // it serve (saidSessionsFull), till one of them gives its place up
      else if (!p && w.sessionsFull && !(at(w.sessionsFree) <= n)) s = w.sessionsFree ? t("sessions full · free at {time}", { time: freeClock(w.sessionsFree) }) : t("sessions full");
      // picked, it says its figure: what it tried before it answered is
      // the log's, the intent is on its line (p)
      else if (!p && gave.has(id)) s = t("{status} · {fail} · passed to {agent}", { status: gave.get(id).status, fail: failWord(gave.get(id).fail, gave.get(id).rest), agent: agentName(r.agent) });
      else if (!p && went.has(id)) s = wentSay(went.get(id));
      else if (!p && spreadPast(r, w)) s = w.known ? (figure = v, rowQuota(v, "{n} used · other sessions on it · a new one went to one with fewer", "{n} left · other sessions on it · a new one went to one with fewer")) : t("other sessions on it · a new one went to one with fewer");
      else if (w.noURL) s = noURLWord(w);
      else if (w.reserve) s = t("in reserve · {n} at once", { n: w.reserve });
      else if (sunkNow) s = t("rate limited at {time} · at the back", { time: clock(w.sunk) });
      // in its plan's peak hours, behind the same model on another plan
      else if (w.planPeak && !p) s = w.known ? (figure = v, rowQuota(v, "{n} used · peak hours till {time}", "{n} left · peak hours till {time}", { time: clock(w.planPeak) })) : t("peak hours till {time} · after the others", { time: clock(w.planPeak) });
      // a model its vendor serves at no cost is no share of the account's
      // allowance: the windows are what the rest of it costs, so "100%
      // used" and its bar said the seat that always can answer was spent
      // (#3763). The gateway says .free under a routing that weighs by it.
      else if (w.free) s = t("free · costs nothing");
      // its figure is the plan's window, as its bar (v), but where the
      // words are why routing held it back, of the window it went by: the
      // row names that one ("5h 2% left · all but used up"), as a resting
      // row says its own in red
      else if (w.known) {
        if ((w.creditsLast && !r.order[0]?.creditsLast) || tier !== "fine") f = heldBy.seat;
        figure = f;
        const soon = usedRenews(f);
        s = w.creditsLast && !r.order[0]?.creditsLast ? rowQuota(f, "{n} used · on credits · after the others", "{n} left · on credits · after the others")
          : tier === "spent" && w.credits ? rowQuota(f, "{n} used · on credits", "{n} left · on credits")
          : tier === "spent" ? rowQuota(f, "{n} used · all but used up", "{n} left · all but used up")
          : tier === "low" ? rowQuota(f, "{n} used · kept for last", "{n} left · kept for last")
          : (b = behindWhy(r, w)) === "kept" ? rowQuota(f, "{n} used · conversation kept on another", "{n} left · conversation kept on another")
          : b === "sooner" && soon ? rowQuota(f, "{n} used · renews in {d} · one renewing sooner goes first", "{n} left · renews in {d} · one renewing sooner goes first", { d: dur(soon - n) })
          : b === "expires" && soon ? rowQuota(f, "{n} used · renews in {d} · one whose credits expire sooner goes first", "{n} left · renews in {d} · one whose credits expire sooner goes first", { d: dur(soon - n) })
          : b === "sooner" ? rowQuota(f, "{n} used · one renewing sooner goes first", "{n} left · one renewing sooner goes first")
          : b === "own" ? rowQuota(f, "{n} used · behind by its provider's own routing ({mode})", "{n} left · behind by its provider's own routing ({mode})", { mode: t(modeOf(w.routing)[0]) })
          : soon ? rowQuota(f, "{n} used · renews in {d}", "{n} left · renews in {d}", { d: dur(soon - n) }) : rowQuota(f, "{n} used", "{n} left");
      } else if (w.kind === "account") s = (!day && (leadPart(winParts(w, card, w.model), card)?.line || cardBalance(w) && t("{n} left", { n: cardBalance(w) }))) || (!day && cardError(w) ? t("Allowance unavailable — hover for why") : !day && !card && seatFreeModel(w) ? t("free · costs nothing") : t("what's left not known yet"));
      // another computer's magpie not weighed here: its card as the Usage
      // page read it from there, or why it couldn't (Yi_timeL on X: its
      // ChatGPT said "one key" under a Claude with its week)
      else if (!day && (far = remoteWinsOf(w, w.model)).length) s = far[0].text;
      else if (w.routing === "usage") s = t("{n} tokens lately", { n: tokens(w.tokens || 0) });
      else if (w.aside) s = t("{api} only · after the others", { api: API[w.speaks] || w.speaks || t("any API") });
      else if (w.speaks) s = t("{api} only", { api: API[w.speaks] || w.speaks });
      else s = w.kind === "key" ? t("API key") : t("one key");
      // when a known allowance renews stays on its row whatever the row is
      // doing (dzxx0496 on Discord): answering, kept for last, passed over.
      // A resting row says when it is back instead, a free one has nothing
      // to renew, and a row that says it already isn't told twice.
      // A window of its card used up while its bar is a longer one is
      // named, with when it is back (chen on Discord: the bar is the
      // month's, the 5 hours used up holds it now), and not listed again
      const cw = !resting && !w.unlisted && w.known && !w.free && card ? familyWindows(stopping(card).windows) || [] : [];
      const said1 = f.usedWindow || barWindow(cw)?.name, gone = cw.filter((x) => usedUp(x) && x.name !== said1);
      if (gone.length) s += " · " + gone.map((x) => spentSay(x, w.model)).join(" · ");
      if (!resting && !w.unlisted && w.known && !w.free) {
        const soon = usedRenews(f), renew = soon > n ? t("renews in {d}", { d: dur(soon - n) }) : "";
        if (renew && !s.includes(renew)) s += " · " + renew;
      }
      setText(row.st, s);
      // the intent and a session's title are the user's own words, of any
      // length: cut short on the row (routing.css), read whole over it
      const full = out && s === t("Sign-in required") ? t("Signed out — choose Sign in again on this account under Providers") : resting && !w.unlisted ? restTip(rest) : row.st.dataset.cut ? s : "";
      if (row.st.title !== full) { if (full) row.st.title = full; else row.st.removeAttribute("title"); } // an empty title would hide the row's own
      // what it did for the request, the session's title in a span of its
      // own, the line cut short (routing.css .pick); empty, it is not shown
      const line = p + (named ? " · " : "");
      if (row.pick.textContent !== line + named) {
        const had = !!row.pick.firstChild;
        if (named) row.pick.replaceChildren(line, el("span", "ses", named)); else row.pick.textContent = p;
        lineMoved(row.li, had, !!row.pick.firstChild);
      }
      const pfull = named ? line + named : "";
      if (row.pick.title !== pfull) { if (pfull) row.pick.title = pfull; else row.pick.removeAttribute("title"); }
      // an account's windows each, with when they reset, in its tooltip
      // (#1835), as the windows line under the bar says them. Live only, as
      // the list's are (winsOf).
      const tip = [w.id, ...(day ? [] : [...winsOf(w, card), cardError(w), ...far.map((x) => x.title || x.tip || x.text)].filter(Boolean))].join("\n");
      if (row.li.title !== tip) row.li.title = tip;
      // every window the account has, each with what it has left (or used,
      // as the Usage page's setting says) and when it starts again, in the
      // seat itself, not only on hover (YujunT46308 on X: a bar alone isn't
      // what they read the Usage page for). The one the row's status already
      // says is not told twice; a wallet's balance is its status; an account
      // not read says so there, not here. Live only, as winsOf.
      // The window its figure is of (figure: the plan's, or the one routing
      // went by) is that one, by name or as the card's only window: chen
      // on Discord, a month said on both lines of one card
      // Which windows are left out goes by the row's own words, not by what
      // a request has it say in their place: with a failure said there, the
      // figure's window came onto this line and went again, request by
      // request, and the card grew and shrank (unscientific-9 on Discord)
      const all = day || w.balance != null ? [] : winParts(w, card, w.model);
      const fig = figure || (mine && w.known ? v : null);
      const told = fig && (fig.usedWindow || (all.length === 1 ? all[0].x.name : ""));
      const lead = mine && !out && !w.known && w.kind === "account" && !day ? leadPart(all, card) : null;
      const wp = all.filter((pt) => pt !== lead && !gone.some((x) => x.name === pt.x.name) && pt.x.name !== told);
      const sig = wp.map((p) => p.k + "\u0000" + p.v + "\u0000" + p.r).join("\u0001");
      if (row.wn.dataset.sig !== sig) {
        row.wn.dataset.sig = sig;
        row.wn.replaceChildren(...wp.map((p) => {
          const e = el("span", "", "");
          e.append(el("span", "k", p.k), " ", ...(quotaNoShare(p.x) ? [] : [winBar(p.x), " "]), el("b", "", p.v), ...(p.r ? [" ", el("span", "r", p.r)] : []));
          e.title = p.tip;
          return e;
        }));
      }
      // each window's tick where its time has got to, moved in place
      for (const [i, e] of [...row.wn.children].entries()) { const b = e.querySelector(":scope > .wb"); if (b) paceAt(b, wp[i]?.x, 0.5); }
      // one held at the usage cap set on it keeps its bar, of what its
      // plan has left (v), its words saying it is held (chen on Discord:
      // at 90% the bar went, with 8.4% of the credits still there). One
      // with nothing left, its wallet at 0 or its card's balance alone
      // and that at 0 (quotaAtZero: a Command Code account on no plan, out
      // of credit), has an empty bar, not none, so its fold's rows still
      // read alike (chen on Discord)
      // One signed out, or held as what it has left can't be read
      // (Unread), has an empty track: not known, so neither full nor used
      // (chen on Discord: a Raccoon account refused at its token's
      // refresh had a full bar, its used 0 read as all of it left)
      const blank = out || !day && !!w.unread && !card;
      const empty = !day && !w.free && (w.balance != null ? !(w.balance > 0) : !w.known && !card && !!cardBalance(w) && !!globalThis.quotaAtZero?.(cardFor(w)));
      const cardBar = !day && !w.free && !w.unlisted && w.kind === "account" && w.balance == null && !!card && !!barWindow(familyWindows(stopping(card).windows) || []);
      const bar = blank || empty || (w.known || cardBar || (w.capped > 0 && w.used != null)) && !w.free && w.balance == null;
      row.li.classList.toggle("nobar", !bar);
      row.bi.style.width = !bar || blank ? "0" : empty ? fill({ used: 100 }) : fill(v);
      // and the tick of how much of its window's time has gone by: the
      // window its bar is (planSeat), of its card, as the Providers page
      // marks it (LongC24 on Discord)
      const cws = bar && !blank && !empty && card ? familyWindows(stopping(card).windows) || [] : [];
      paceAt(row.bi.parentNode, v.usedWindow ? cws.find((x) => x.name === v.usedWindow) : cws.length === 1 ? cws[0] : null, 0.1);
      // on: the row answers or answered the request shown; flying: a
      // request is with it now. Only that moves (the dot's pulse, the
      // wire's flow): an answer that is over stays lit, still, or a
      // finished request reads as one still being called (#2386)
      const flying = !resting && (trying.has(id) || onWire.has(id));
      const on = flying || (!resting && answered.has(id));
      lightRow(row.li, row.wire, on, flying);
      // quiet: the reply is still out but no content came for liveQuietMs;
      // the dot stops pulsing, as it has not failed
      const quiet = flying && (active || r).id === cur.id && !cur.done && cur.contentAt && Date.now() - cur.contentAt >= liveQuietMs;
      row.li.classList.toggle("quiet", !!quiet);
      row.li.classList.toggle("low", !!(w.known && tier !== "fine"));
      row.li.classList.toggle("rest", !!resting || gave.has(id));
      row.li.classList.toggle("left", !!w.unlisted || !!w.window);
      // in the colour of the agent whose request is on it: the one it
      // answers now, the one whose magpie is at it, else the request it
      // answered, and none once it is off, so a row kept from before
      // never shows the last agent's colour (Pkh on Discord)
      const by = trying.has(id) ? srcOf(trying.get(id)) : onWire.get(id) ?? srcOf(r);
      if (on) row.wire.style.setProperty("--agent", hueOf(by)); else row.wire.style.removeProperty("--agent");
      row.wire.classList.toggle("rest", !!resting || !!w.unlisted || !!w.window);
    }
    // a fold tells of its keys together: what they have left (sum), then
    // how many are there to route to and how many rest, and the one
    // answering or that answered, by name, with what it did. A fold of
    // accounts is a row as one account's is (chen on Discord): its figure
    // as its status, its other windows and the counts on the line under
    // its bar, and what the one picked did on a line under that, shown
    // while folded (open, that one's own row says it). A group in the
    // group heading them (no lines of its own) says it all in one.
    const together = (f, ms, sum) => {
      const has = (m, c) => m.li.classList.contains(c);
      const on = ms.find((m) => has(m, "now")) || ms.find((m) => has(m, "on")), resting = ms.filter((m) => has(m, "rest")).length;
      const held = ms.filter((m) => !has(m, "rest") && has(m, "left")).length; // at a cap, or used up (#2129)
      const counts = [];
      // a fold's head says how many it has: "4 available" beside "4
      // accounts" says it again, so it counts them only when some can't
      // take requests
      if (resting + held < ms.length && (!f.wn || resting + held)) counts.push(t("{n} available", { n: ms.length - resting - held }));
      if (resting) counts.push(t("{n} resting", { n: resting }));
      if (held) counts.push(t("{n} held", { n: held }));
      const did = on ? on.pick?.textContent || (f.wn ? "" : on.st.textContent) : "";
      const picked = on ? (did ? `${f.w ? whoOnly(on.w) : who(on.w)}: ${did}` : f.w ? whoOnly(on.w) : who(on.w)) : "";
      if (f.wn) {
        setText(f.st, sum ? sum.head : counts.join(" · "));
        const ws = sum ? [...sum.wins, ...counts.map((c) => ({ k: "", v: "", r: c }))] : [];
        const sig = ws.map((p) => p.k + "\u0000" + p.v + "\u0000" + p.r).join("\u0001");
        if (f.wn.dataset.sig !== sig) {
          f.wn.dataset.sig = sig;
          f.wn.replaceChildren(...ws.map((p) => {
            const e = el("span", "", "");
            if (p.k) e.append(el("span", "k", p.k), " ", ...(p.x && !quotaNoShare(p.x) ? [winBar(p.x), " "] : []), el("b", "", p.v), ...(p.r ? [" ", el("span", "r", p.r)] : []));
            else e.append(p.r);
            if (p.tip) e.title = p.tip;
            return e;
          }));
        }
        const had = !!f.pick.firstChild;
        setText(f.pick, f.open ? "" : picked);
        lineMoved(f.li, had, !!f.pick.firstChild, f.open);
        // a title or an intent the row cut short is read whole over the fold too
        const ptip = !f.open && on?.pick?.title ? f.pick.textContent : "";
        if (f.pick.title !== ptip) { if (ptip) f.pick.title = ptip; else f.pick.removeAttribute("title"); }
        const tip = sum?.tip || (f.st.dataset.cut ? f.st.textContent : "");
        if (f.st.title !== tip) { if (tip) f.st.title = tip; else f.st.removeAttribute("title"); }
      } else {
        setText(f.st, [picked, ...counts].filter(Boolean).join(" · "));
        const tip = on?.pick?.title || on?.st.title || f.st.dataset.cut ? f.st.textContent : "";
        if (f.st.title !== tip) { if (tip) f.st.title = tip; else f.st.removeAttribute("title"); }
      }
      lightRow(f.li, f.wire, !!on, ms.some((m) => has(m, "now")));
      tint(f.wire, on?.wire);
      return !!ms.length && resting + held === ms.length;
    };
    for (const f of folds.values()) {
      const ms = (f.ids || []).map((id) => rows.get(id)).filter(Boolean);
      setText(f.n, t(f.w.kind === "account" ? "{n} accounts" : "{n} keys", { n: ms.length }));
      // folded, a fold of accounts on one plan says what they have left
      // together, and its bar shows it (chen2652 on Discord); open, each
      // account's own row does, and the fold says nothing of it
      const sum = f.w.kind === "account" && !f.open && !day ? foldQuota(ms, f.w.model) : null;
      f.li.classList.toggle("nobar", !sum?.bar);
      const fill = sum?.bar ? quotaFill(sum.bar) + "%" : "0";
      if (f.bi.style.width !== fill) f.bi.style.width = fill;
      const all = together(f, ms, sum);
      f.li.classList.toggle("rest", all);
      f.wire.classList.toggle("rest", all);
    }
    // a group in the group lights while one it routes to answers; folded,
    // it tells of them together, as a fold does
    for (const s of subs.values()) {
      const ms = [...rows.values()].filter((row) => row.up === s.key || row.up?.startsWith(s.key + ">"));
      if (!s.open) {
        setText(s.n, t(ms.length === 1 ? "one on" : "{n} on", { n: ms.length }));
        const all = together(s, ms);
        s.li.classList.toggle("rest", all);
        continue;
      }
      setText(s.n, "");
      setText(s.st, "");
      s.li.classList.remove("rest");
      const lit = ms.find((row) => row.li.classList.contains("now")) || ms.find((row) => row.li.classList.contains("on"));
      lightRow(s.li, s.wire, !!lit, ms.some((row) => row.li.classList.contains("now")));
      tint(s.wire, lit?.wire);
    }
    for (const f of fars.values()) farLight(f, rs);
    for (const [id, a] of agents) a.wire.classList.toggle("live", busy.has(id));
    // a line come to a card holding no room for it while requests are
    // under way: every card takes a line's room with it, at once. Held
    // card by card, each card the requests reached first grew under the
    // reader, and with 20 accounts and a few requests at once the list
    // grew by a line, then another, and gave them all back in the next
    // pause: the cards slid up and down all the time (unscientific-9 on
    // Discord: the page jumps up and down). One request at a time, the
    // others keep no empty line (chen, routing-card-rows). Past VIRT_AT
    // the rows out of sight are measured by those without a line (usual),
    // so there it stays card by card.
    answering = trying.size;
    if (lineCame && answering && !win) {
      for (const li of list.children) {
        if (li.classList.contains("hold") || li.classList.contains("rt-fold") && li.classList.contains("open")) continue;
        const p = li.lastElementChild;
        if (!p?.classList.contains("pick") || p.firstChild) continue;
        li.classList.add("hold");
        grew.push(li);
        lineGone = true;
      }
    }
    if (grew.length) nudge(grew);
    if (lineGone) { clearTimeout(unholdT); unholdT = setTimeout(unhold, HOLD); }
    flowSoon();
    if (tallSoon) measureTall();
    if (!listHold.f) listHold.f = requestAnimationFrame(holdList);
  }
  // holdList keeps the accounts' list, live, as tall as it was at its
  // tallest in the last minute, the cards at its top. The list has a
  // section for each route the agents on the stage last asked (staged), and
  // with several providers and models in use, about five requests at once,
  // the routes come and go with the requests: each time one went, the list
  // shrank by its fold and its cards, and the agents, magpie and the
  // requests under the stage went up with it, then down again with the
  // next, 100 to 400px a few times a minute (unscientific-9 on Discord,
  // Windows, 3-4 providers and 20+ accounts: the page jumps up and down).
  // The tallest is kept as long as the head's line is (holdMode, MODE_HELD)
  // and let go when it lapses, or sooner once the routes on the stage
  // have stayed the same for ROOM_QUIET: a conversation that ended took
  // its route away, and nothing came in its place (Kevin8 on Discord: the
  // page stayed stretched with blank room under the list until another
  // page and back). Routes coming and going with the requests keep it.
  // The room left then slides shut (letRoomGo); a fold the reader opens or shuts (keepOpen)
  // lets it go at once, so what they shut gives its room back. Read as
  // rebuild puts the rows in, where they are read anyway (read in the next
  // frame instead, WebKit painted the list shrunk for a frame first), and
  // in the frame after a render, whose lines change the cards' heights
  function holdList() {
    clearTimeout(listHold.t);
    listHold.f = 0;
    if (!list.isConnected || !list.offsetParent) return;
    if (!cur || rp || day || win || !storyW) {
      if (list.style.minHeight) list.style.minHeight = "";
      listHold.hs = [];
      return;
    }
    const key = JSON.stringify([storyW, document.documentElement.lang, openTo]);
    if (key !== listHold.key) { listHold.key = key; listHold.hs = []; }
    const last = list.lastElementChild, own = last ? last.offsetTop + last.offsetHeight : 0;
    const at = performance.now();
    // the routes on the stage, and since when they are these
    const ways = [...subs.keys()].sort().join("\u0000");
    if (ways !== listHold.ways) { listHold.ways = ways; listHold.wayAt = at; }
    const quiet = at - listHold.wayAt >= ROOM_QUIET;
    // the heights still held, tallest first: one as tall or less than the
    // one now is let go after it, so it need not be kept
    const hs = listHold.hs = quiet ? [] : listHold.hs.filter((h) => h[0] > own && at - h[1] < MODE_HELD);
    hs.push([own, at]);
    const min = hs[0][0] > own + .5 ? hs[0][0] + "px" : "";
    if (quiet && parseFloat(list.style.minHeight) > own + .5) letRoomGo(own);
    else if (list.style.minHeight !== min && !listHold.go) list.style.minHeight = min;
    // let go when it lapses or the routes stay, even if nothing is drawn
    // until then
    if (min) listHold.t = setTimeout(holdList, Math.min(hs[0][1] + MODE_HELD, listHold.wayAt + ROOM_QUIET) - at + 50);
  }
  const ROOM_QUIET = 8e3;
  // letRoomGo: the list's held room slides shut to the list as it is,
  // ease-out, then is left to the list; at once with reduced motion
  function letRoomGo(own) {
    clearTimeout(listHold.go);
    listHold.go = 0;
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) { list.style.minHeight = ""; return; }
    list.style.transition = "min-height .24s cubic-bezier(.23, 1, .32, 1)";
    list.style.minHeight = own + "px";
    listHold.go = setTimeout(() => {
      listHold.go = 0;
      list.style.transition = "";
      list.style.minHeight = "";
    }, 260);
  }
  // the room held for lines gone, given back together once no line has
  // moved for HOLD ms and no request is under way: one slide when the
  // requests stop, none while they come. A pause between an agent's
  // requests, others still answering, gave it back and the next request
  // took it again (unscientific-9)
  const HOLD = 1500;
  let unholdT = 0, answering = 0;
  function unhold() {
    if (answering) { unholdT = setTimeout(unhold, HOLD); return; }
    const back = [];
    for (const li of list.querySelectorAll(":scope > li.hold")) {
      li.classList.remove("hold");
      if (!li.querySelector(":scope > .pick")?.firstChild) back.push(li);
    }
    if (back.length) nudge(back);
  }
  // nudge: a card whose last request's line came or went (render) is a
  // line taller or shorter at once, and each card under it slides from
  // where it was to where it is now, by transform alone (li.nudge,
  // routing.css), as rebuild's rows slide: the wires follow by slid(), and
  // nothing is laid out again each frame. Only a card that had no line and
  // has one, or the other way round, is measured; a new request to a card
  // already saying something changes its words, not its size
  function nudge(changed) {
    const was = changed.filter((li) => li.isConnected && laidHs.has(li)).map((li) => [li, laidHs.get(li).h]);
    if (!was.length || still() || !shown()) { layout(); return; }
    const by = new Map();
    for (const [li, h] of was) {
      const d = li.getBoundingClientRect().height - h; // laid out once, here
      if (Math.abs(d) >= 0.5) by.set(li, d);
    }
    if (!by.size) { layout(); return; }
    let off = 0;
    const go = [];
    for (const li of list.children) {
      if (off && !li.classList.contains("rt-gap")) {
        const s = slides.get(li), dy = -off + (s ? slid(s) : 0);
        li.classList.add("nudge");
        li.style.transition = "none";
        li.style.transform = `translateY(${dy}px)`;
        go.push([li, dy]);
      }
      off += by.get(li) || 0;
    }
    if (!go.length) { layout(); return; }
    void list.offsetWidth;
    for (const [li] of go) { li.style.transition = ""; li.style.transform = ""; }
    for (const [li, dy] of go) {
      const a = li.getAnimations().find((x) => x.transitionProperty === "transform");
      if (!a) { slides.delete(li); li.classList.remove("nudge"); continue; }
      const s = { a, dy };
      slides.set(li, s);
      const end = () => { if (slides.get(li) === s) { slides.delete(li); li.classList.remove("nudge"); } };
      a.addEventListener("finish", end);
      a.addEventListener("cancel", end);
    }
    layout();
    kick();
  }

  // ---------- the log: how one request was routed ----------

  // the log is drawn again only when what it says changes: it is asked to
  // on every trace update (#308)
  let logR = null, headKey = "", stepsKey = "", stepsFor = "";
  let bodiesFor = 0, bodiesKey = ""; // the request opened to its bodies (renderBodies)
  function renderLog() {
    const r = logR = pinned || cur;
    log.hidden = !r;
    if (!r) return;
    const on = () => listed().filter((x) => x.id >= logR.id);
    const head = JSON.stringify([document.documentElement.lang, !!rp, pinned?.id, r.id, r.time, r.done, !!pinned && on().length > 1, bodiesFor === r.id]);
    if (headKey !== head) {
      headKey = head;
      logHead.replaceChildren(
        el("span", "", rp ? t("How the request at {time} was routed", { time: clock(r.time) })
          : pinned ? t("How the request at {time} was routed", { time: clock(r.time) }) : t("How the last request was routed")));
      logHead.append(el("span", "grow"));
      if (!rp && r.done) {
        const usage = el("button", "text", t("View usage"));
        usage.dataset.feature = "usage"; // it opens on the Usage page
        usage.onclick = () => window.openUsageRoute(logR);
        const open = bodiesFor === r.id;
        const wire = el("button", "text rt-bodies-b", t(open ? "Hide request and response" : "Request and response"));
        wire.setAttribute("aria-expanded", String(open));
        wire.onclick = () => { bodiesFor = bodiesFor === logR.id ? 0 : logR.id; renderLog(); };
        logHead.append(wire, usage);
        const again = el("button", "text", t("Replay"));
        again.onclick = () => replay([logR], pinned);
        logHead.append(again);
        // and on from it: the requests listed after it, as they came
        if (pinned && on().length > 1) {
          const from = el("button", "text", t("Replay from here"));
          from.onclick = () => replay(on(), pinned);
          logHead.append(from);
        }
      }
      if (pinned && !rp) {
        const live = el("button", "text", t("Back to live"));
        live.onclick = () => { if (day) lookAt(""); else { pinned = null; followListed(); } };
        logHead.append(live);
      }
    }
    renderSteps(r);
    holdStory();
    renderBodies(r);
    renderCtx(r);
    renderCtxSessions();
  }
  // A request's request and response (Fate on Discord: a request on this
  // page, a Codex prediction say, couldn't be opened to what was sent and
  // what came back). The gateway's recent calls keep the last 40 calls'
  // bodies, cut at 256 KB and in memory only, read when asked as the
  // Gateway page's are (#1521); once they have let the request go, the
  // request archive's copy, when it was on. Nothing more is recorded for
  // it: without the archive an older request says how to keep them.
  const bodiesGot = new Map(); // route id → { busy } | its bodies | { gone } | { error }
  let archiveOn = prefs?.archive?.on;
  document.addEventListener("archivechange", () => { bodiesGot.clear(); bodiesKey = ""; bodies.replaceChildren(); });
  const wireOpen = new Set(); // route ids whose HTTP headers are open
  async function loadBodies(id) {
    const pending = { busy: true };
    bodiesGot.set(id, pending);
    let got;
    try {
      const res = await fetch("api/gateway/call?route=" + encodeURIComponent(id), { cache: "no-store" });
      if (res.status === 404) got = { gone: true };
      else if (!res.ok) got = { error: (await res.json().catch(() => null))?.error || res.statusText || String(res.status) };
      else got = await res.json();
    } catch (e) {
      got = { error: e.message };
    }
    if (bodiesGot.get(id) !== pending) return;
    bodiesGot.set(id, got);
    bodiesKey = "";
    if (logR) renderBodies(logR);
  }
  function renderBodies(r) {
    const open = !rp && r.done && bodiesFor === r.id;
    bodies.hidden = !open;
    if (!open) {
      if (bodiesKey) { bodiesKey = ""; bodies.replaceChildren(); }
      return;
    }
    if (prefs && prefs.archive?.on !== archiveOn) { archiveOn = prefs.archive?.on; bodiesGot.clear(); bodiesKey = ""; }
    if (!bodiesGot.has(r.id)) loadBodies(r.id);
    const got = bodiesGot.get(r.id);
    const key = JSON.stringify([document.documentElement.lang, r.id, r.archive || "", !!(prefs?.archive?.on ?? state.settings?.requestArchiveLocal), got.busy ? "busy" : got.gone ? "gone" : got.error ? "error" : got.hidden ? "hidden" : "in", wireOpen.has(r.id)]);
    if (key === bodiesKey) return;
    bodiesKey = key;
    if (got.busy) { bodies.replaceChildren(el("div", "none", t("Fetching…"))); return; }
    if (got.error) {
      const again = el("button", "text", t("Try again"));
      again.onclick = () => { bodiesGot.delete(r.id); bodiesKey = ""; renderBodies(logR); };
      bodies.replaceChildren(el("div", "call-archive-err", t(got.error)), again);
      return;
    }
    if (got.gone) {
      if (r.archive) {
        const draw = () => { if (bodiesFor === r.id) bodies.replaceChildren(archivePanel(r.archive, "rt|" + r.id, draw)); };
        draw();
        return;
      }
      // with the archive on, the request is one it didn't keep (made while
      // it was off, or not saved): saying to turn it on read as if it were
      // off (wangb on Discord). In gateway mode the requests are other
      // people's, and nothing asks to keep more of them (TuChuan9527 on X)
      bodies.replaceChildren(el("p", "rt-bodies-gone", (prefs?.archive?.on ?? state.settings?.requestArchiveLocal)
        ? t("MegaPie keeps the request and response of only the last 40 requests, until it quits. Request archive is on, but this request isn't in it: it was made while the archive was off, or it couldn't be saved.")
        : gatewayMode ? t("MegaPie keeps the request and response of only the last 40 requests, until it quits.")
          : t("MegaPie keeps the request and response of only the last 40 requests, until it quits. To keep every request's, turn on Request archive in Settings › Privacy & Security.")));
      return;
    }
    // Request archive off (llxth1 on X): no bodies, the headers kept
    if (got.hidden) bodies.replaceChildren(hiddenContentNote());
    else {
      const grid = el("div", "call-details");
      grid.append(
        callBodyPanel("Request Body", got.requestBody, got.requestTruncated, undefined, "rt|" + r.id + "|req"),
        callBodyPanel("Response Body", got.responseBody, got.responseTruncated, "rt|" + r.id),
      );
      bodies.replaceChildren(grid);
    }
    // the headers both ways, folded (wireHeadersView, usage/page.js)
    if (got.headers) bodies.append(wireHeadersView(got.headers, wireOpen.has(r.id), () => {
      if (wireOpen.has(r.id)) wireOpen.delete(r.id); else wireOpen.add(r.id);
      bodiesKey = "";
      renderBodies(logR);
    }));
  }
  // holdStory keeps the story of the live request, its head and its lines,
  // as tall as the tallest of the last few requests told, at this
  // width: a request under way is told in fewer lines than one answered
  // ("is answering…", then "answered in 4.0 s…" over two lines at a
  // phone's width), and its head gets View usage and Replay, taller than
  // the words, once it is done. So each new request moved the context
  // window under it up and back down (dumplings on Discord: the card
  // jittered on every request). Only the last STORY_HELD told count: one
  // told in many lines (a request handed on from member to member) no
  // longer holds the box that tall for good, and it shrinks back once
  // that many shorter ones have come after it (夜松云 on Discord: the box
  // grew and never shrank back). Each request told counts, answered or
  // under way, at the height it has now: on a busy gateway a request is
  // answered as the next starts, the two come in one trace, and the
  // newest is always under way, so counting only those told answered
  // held the long one for good (shensmart on Discord, a remote magpie in
  // a local browser: the room grew with use). A request picked, a replay
  // or a past day is drawn at its own height. A change of width measures it again at
  // once, as it is then (the list coming in under it can take a
  // scrollbar's width off it before the first live request)
  const STORY_HELD = 3;
  let storyHold = { key: "", told: new Map() }, storyDrawn = "", storyW = 0;
  listHold.on = true;
  function holdStory() {
    const follow = !pinned && !rp && !day;
    // the width as the observer below last found it: read here, it laid
    // the whole page out again on each of the story's ten draws a second,
    // half of what the story took with two folds open in WebKit (#3164)
    const w = storyW;
    const key = JSON.stringify([follow, w, document.documentElement.lang]);
    if (key === storyHold.key && storyDrawn === headKey + stepsKey) return;
    if (key !== storyHold.key) storyHold = { key, told: new Map() };
    storyDrawn = headKey + stepsKey;
    [logHead, steps].forEach((e) => { e.style.minHeight = ""; });
    if (!follow || !w || !logR) return;
    const hs = [logHead, steps].map((e) => e.getBoundingClientRect().height);
    // a request's own height as told now, kept by its id: the last few only
    storyHold.told.set(logR.id, hs);
    const ids = [...storyHold.told.keys()].sort((x, y) => y - x);
    for (const id of ids.slice(STORY_HELD)) storyHold.told.delete(id);
    [logHead, steps].forEach((e, i) => {
      const held = Math.max(0, ...[...storyHold.told.values()].map((h) => h[i]));
      if (held > hs[i]) e.style.minHeight = held + "px";
    });
  }
  // grown since it was measured (a font come in): measured again as it is
  // and the head's line told again, so it is held from the first width
  // on, not from the second's next telling (a pick before it isn't held).
  // On the next frame: holdStory sets the story's min-height, which in its
  // own ResizeObserver WebKit reports as a loop (as #5586; a Smart header
  // wrapping to more lines at 420px, #5639)
  let storySeen = 0;
  new ResizeObserver(() => {
    if (storySeen) return;
    storySeen = requestAnimationFrame(() => { storySeen = 0; storyW = steps.clientWidth; storyDrawn = "";
      // what fits on a line is another at another width
      if (storyW && memsW !== storyW) { memsW = storyW; memsFont = ""; if (logR) renderSteps(logR); }
      holdStory(); if (headOf) header(...headOf); });
  }).observe(steps);
  // renderCtx draws the request's context window under its story, with
  // its session's prompts request by request; drawn again only when what
  // it shows changes. Live, the next request is patched into the card
  // that is there, so only what changed changes and nothing under it moves
  // (Zhenzhen on Discord: each new request flashed the whole card, and its
  // grid went and came back); a request the reader picks comes in afresh,
  // its cells one after another
  //
  // ctxFor is a request opened to see its context window (the Usage
  // page's Context tab): its card shows unfolded, it alone, whatever the
  // reader keeps folded
  let ctxKey = "", ctxShown = 0, ctxFor = 0;
  function renderCtx(r) {
    if (!r.prompt || !window.ctxCard) {
      // a live request whose prompt the gateway is still reading keeps
      // the card in its place until it has it, rather than the card
      // going and coming back a moment later
      if (!r.prompt && !r.done && !pinned && ctxBox.firstElementChild?.ctxUpdate) return;
      if (ctxKey) { ctxKey = ""; ctxBox.replaceChildren(); }
      return;
    }
    const sk = sessionKey(r);
    // the session's requests, as the session's line draws them (the Usage
    // page's Context tab, contextOfRecs): the conversation's turns alone —
    // a subagent's prompt is its own conversation's, so its line is drawn
    // under its own sub, and in a session whose turns carry tools a
    // tool-less call is the agent's side call under its session id (a
    // classifier, a title), whose tokens cannot stand for the
    // conversation's — not a swing in it (#5561: a lead at 96K–108K read
    // as swings to 298K and back)
    const inSession = (x) => x.prompt && x.agent === r.agent && !x.kind && (sk ? sessionKey(x) === sk : r.conv && x.conv === r.conv);
    const withTools = (x) => (x.prompt?.parts || []).some((p) => p.kind === "tools" && p.tokens > 0);
    const sessionReqs = listed().filter(inSession);
    const tooled = sessionReqs.some((x) => !x.sub && withTools(x));
    const same = (x) => (x.sub || "") === (r.sub || "") && (!tooled || withTools(x));
    const series = (sk || r.conv) && !r.kind ? sessionReqs.filter(same).sort((a, b) => a.id - b.id)
      .map((x) => ({ id: x.id, tokens: x.prompt.tokens, time: x.time })) : null;
    // the request itself joins its line while the line is its to be on; a
    // side call in a tool-carrying session reads its session's line without
    // a point of its own, as Usage's Context tab draws it
    if (series && !series.some((x) => x.id === r.id) && (!tooled || withTools(r))) series.push({ id: r.id, tokens: r.prompt.tokens, time: r.time });
    if (ctxFor && ctxFor !== r.id) ctxFor = 0;
    // the session by its name where it has one (tjhhhh), else its id
    const named = sessionName(r), sess = named || groupSession(r) || r.conv || "";
    const cut = named ? 28 : 14;
    const key = JSON.stringify([document.documentElement.lang, ctxFor, r.id, r.done, r.prompt.tokens, r.prompt.counted, r.prompt.window, r.usage?.length, series?.map((x) => x.id + ":" + x.tokens).join(), sess]);
    if (key === ctxKey) return;
    ctxKey = key;
    const still = ctxShown === r.id;
    ctxShown = r.id;
    const card = ctxBox.firstElementChild;
    const draw = card?.ctxUpdate && (still || !pinned) ? card.ctxUpdate : (r, o) => ctxBox.replaceChildren(window.ctxCard(r, o));
    // the session's last answered request before this one, with usage:
    // its cache stands for a request under way's till that one is read
    const prev = !r.done && series ? sessionReqs.filter((x) => same(x) && x.done && x.id < r.id && x.usage?.length).sort((a, b) => b.id - a.id)[0] : null;
    draw(r, {
      still, series, place: "routing", foldable: true,
      session: sk || r.conv || series?.[0]?.id, prev,
      open: ctxFor === r.id, onFold: () => { ctxFor = 0; },
      crumbs: [agentName(r.agent), sess && (sess.length > cut ? sess.slice(0, cut - 2) + "…" : sess), "#" + r.id],
      onPoint: (pt) => {
        const x = routes.get(pt.id) || listed().find((y) => y.id === pt.id);
        if (x) pick(x);
      },
    });
  }
  // renderCtxSessions: each session sending now, its own small block with
  // its newest context reading, named as its agent named it (tjhhhh on
  // Discord: with several sessions through magpie at once the card went
  // from one's context to the other's, and which was which couldn't be
  // told). A reading is kept by the session the request is of, as the
  // card's own line of prompts is (renderCtx's same). A session is live
  // while it has a request under way or one within CTX_LIVE of the newest
  // request; the newest session comes first and each keeps its place while
  // the sessions take turns, as a block that moved on every request would
  // be the card's jumping again. One session alone is the card's own: none
  // are shown then, nor for a past day or a replay. A block clicked tells
  // of that session's newest request.
  const CTX_LIVE = 15 * 60e3, CTX_SESS_MAX = 6;
  const ctxSessBlocks = new Map(); // session → { b, name, sub, bar }
  const ctxSessionOf = (r) => !r.prompt || r.kind ? "" : sessionKey(r) || (r.conv ? JSON.stringify([r.agent || "other", "conv", r.conv]) : "");
  function renderCtxSessions() {
    const rs = day || rp ? [] : listed();
    const at = Math.max(0, ...rs.map((r) => Date.parse(r.time) || 0));
    const sessions = new Map(); // session → { last, first, rows }, rs newest first
    for (const r of rs) {
      const k = ctxSessionOf(r);
      if (!k) continue;
      const g = sessions.get(k);
      if (g) { g.first = r; g.rows.push(r); } else sessions.set(k, { key: k, last: r, first: r, rows: [r] });
    }
    const live = [...sessions.values()]
      .filter((g) => g.rows.some((r) => !r.done) || at - (Date.parse(g.last.time) || 0) <= CTX_LIVE)
      .sort((a, b) => b.first.id - a.first.id).slice(0, CTX_SESS_MAX);
    const showing = live.length > 1 && !!window.ctxStack;
    ctxSess.hidden = !showing;
    if (!showing) { if (ctxSess.firstChild) { ctxSess.replaceChildren(); ctxSessBlocks.clear(); } return; }
    setAttr(ctxSess, "aria-label", t("Each session's context window"));
    const on = logR && ctxSessionOf(logR);
    const els = live.map((g) => {
      let x = ctxSessBlocks.get(g.key);
      if (!x) {
        const b = el("button", "rt-ctx-s"), name = el("span", "nm"), sub = el("span", "sub");
        b.type = "button";
        b.append(name, sub);
        x = { b, name, sub, bar: null };
        ctxSessBlocks.set(g.key, x);
      }
      // the session's own reading, its newest turn of the conversation —
      // a subagent's prompt is its own conversation's, and a tool-less
      // call in a session whose turns carry tools is the agent's side
      // call — not whatever asked last (#5561: a subagent's 298K read as
      // the session's)
      const withTools = (x) => (x.prompt?.parts || []).some((p) => p.kind === "tools" && p.tokens > 0);
      const r = g.rows.find((x) => !x.sub && (!g.rows.some((y) => !y.sub && withTools(y)) || withTools(x))) || g.last, p = r.prompt, w = p.window || 0;
      const folder = g.rows.find((y) => y.folder)?.folder || "";
      const title = g.rows.map(sessionName).find(Boolean) || "";
      const id = groupSession(r) || r.conv || "";
      setText(x.name, title || (folder ? lastLevel(folder) : "") || id.slice(0, 8) || agentName(r.agent));
      setText(x.sub, agentName(r.agent) + " · " + window.ctxFmt(p.tokens) + (w ? " / " + window.ctxFmt(w) + " · " + Math.round(p.tokens / w * 100) + "%" : ""));
      const bar = window.ctxStack(p);
      if (!x.bar) { x.bar = bar; x.b.append(bar); }
      else {
        setAttr(x.bar, "aria-label", bar.getAttribute("aria-label"));
        [...bar.children].forEach((i, n) => { const o = x.bar.children[n]; if (o && o.style.width !== i.style.width) o.style.width = i.style.width; });
      }
      setAttr(x.b, "title", [title, folder && t("Folder") + ": " + folder, id && t("Session id") + ": " + id, t("Show this session's newest request")].filter(Boolean).join("\n"));
      setAttr(x.b, "aria-pressed", String(g.key === on));
      x.b.onclick = () => { const n = listed().find((y) => ctxSessionOf(y) === g.key); if (n) pick(n); };
      return x.b;
    });
    for (const k of [...ctxSessBlocks.keys()]) if (!live.some((g) => g.key === k)) ctxSessBlocks.delete(k);
    if (els.length !== ctxSess.children.length || els.some((e, i) => ctxSess.children[i] !== e)) ctxSess.replaceChildren(...els);
  }
  // logoed puts the provider's logo before the first account, key or
  // provider a line of the story names, so who it is about reads at a
  // glance (the owner: 这里在前面显示对应的 provider 图标会不会更直观一点)
  const logoOf = (w) => w.icon || w.preset || "generic";
  // A line names an order member, one skipped before it was tried (r.left,
  // #3953: a skipped OpenCode Zen Free's line had no logo, or another
  // member's), or both. Where two share the name at the same place (a key
  // called "API key" on two providers), the member the line is about wins,
  // then an order member over a skipped one. A line naming two that share
  // the name (two accounts of one nickname on two providers: "A and A
  // renew…", #5646) gives each further time it says that name the next
  // of them, each with its own logo, so it doesn't read as one. cutAtNames is
  // the line cut at those names, each { n, w }, the words between as they are.
  function cutAtNames(s, r, about) {
    const word = /[A-Za-z0-9_]/;
    const apart = (i, n) => !word.test(s[i - 1] || "") && !word.test(s[i + n.length] || "");
    const members = seatsOf(r, about);
    let hit = null;
    for (const w of members) {
      for (const n of new Set([who(w), w.name].filter(Boolean))) {
        for (let i = s.indexOf(n); i >= 0; i = s.indexOf(n, i + 1)) {
          if (!apart(i, n)) continue;
          if (!hit || i < hit.i || (i === hit.i && n.length > hit.n.length)) hit = { i, n, w };
          break;
        }
      }
    }
    if (!hit) return [s];
    const hits = [hit], seen = new Set([hit.w.id]);
    const alike = members.filter((w) => !seen.has(w.id) && who(w) === hit.n && (seen.add(w.id), true));
    for (let i = s.indexOf(hit.n, hit.i + hit.n.length); i >= 0 && alike.length; i = s.indexOf(hit.n, i + hit.n.length)) {
      if (apart(i, hit.n)) hits.push({ i, n: hit.n, w: alike.shift() });
    }
    const out = [];
    let from = 0;
    for (const h of hits) {
      out.push(s.slice(from, h.i), h);
      from = h.i + h.n.length;
    }
    out.push(s.slice(from));
    return out.filter((x) => x !== "");
  }
  // seatsCut is that line cut so, each piece in parts (seatsIn)
  const seatsCut = (s, r, about) => {
    let at = 0;
    return cutAtNames(s, r, about).map((x) => {
      const n = x.w ? x.n : x, parts = seatsIn(n, x.w ? [x.w] : seatsOf(r, about), s, at);
      at += n.length;
      return { w: x.w, parts };
    });
  };
  const logoed = (s, r, about) => seatsCut(s, r, about).flatMap(({ w, parts }) => {
    if (!w) return partEls(parts);
    const name = el("span", "rt-named");
    name.append(icon(logoOf(w)), ...partEls(parts));
    return [name];
  });

  function renderSteps(r) {
    const items = [];
    memLists = new Map();
    const main = r.order.find((x) => !x.fallback);
    items.push([r.group
      ? t("{agent} asked for the routing group {name}: {members}", { agent: agentName(r.agent), name: r.group.name, members: memList(r.group.members || [], (r.group.members || []).join(", ")) })
      : main && main.model !== r.model && wentOn(r) === r.model
      ? t("{agent} asked for {model}: {name} serves it, and the vendor is asked for {sent}", { agent: agentName(r.agent), model: r.model, name: main.name, sent: main.model })
      : t("{agent} asked for {model}", { agent: agentName(r.agent), model: r.model }) + " → " + (main?.name || r.provider), ""]);
    if (tagKind(r)) items.push([kindWhy(r), "aside kind"]);
    else if (r.subagent) items.push([subagentWhy(r), "aside"]);
    if (movedSays(r)) items.push([movedWhy(r), tagKind(r) ? "aside" : "aside stood"]);
    if (r.subagentEffort) items.push([t("The subagent effort set in MegaPie is {effort}; the model's supported levels and a routing group's fixed member effort still apply.", { effort: t(r.subagentEffort) }), "aside"]);
    if (r.sealedTask) items.push([t(r.group
      ? "This subagent task is encrypted. Only ChatGPT accounts can read it; other providers (such as Claude) are excluded regardless of quota."
      : "This subagent task is encrypted. Only ChatGPT accounts can read it."), "aside"]);
    items.push([affWhy(r, true) || firstWhy(r), "why"]);
    for (const s of nestedWhy(r)) items.push([s, "why"]);
    // the member a line is about, where it is one: a skipped one's line,
    // an order member's, a try's
    const as = asides(r);
    as.forEach((a, i) => items.push([a, "aside", undefined, as.about[i]]));
    r.tries.forEach((tr, i) => {
      items.push([tryWhy(r, i), tr.done ? (tryOk(tr) ? "ok" : "bad") : "wait", undefined, tried(r, tr)]);
      // the id it went out under, when another than its model's: the
      // variant a plugin picked for the effort (Antigravity's …-high), a
      // name set for the model upstream
      if (tr.wire) items.push([t("Sent to the vendor as {model}", { model: tr.wire }), "aside wire-said"]);
      // where its time went, once it is done
      const when = tr.done && timeSaid(tr);
      if (when) items.push([when, "aside time", tr]);
      // a plugin or Claude Code sent it, out of magpie's sight: said, so
      // its missing split doesn't read as a request that lost it (lute)
      if (tr.done && !tr.net && tryOk(tr) && SENT_BY[tr.sentBy]) items.push([t(SENT_BY[tr.sentBy]), "aside"]);
      // each model Copilot's Auto picked for it, where from, and whether
      // Copilot refused it, on which API and with Auto's session token or
      // without (#256)
      for (const p of tr.auto || []) {
        let s = t("Copilot's Auto picked {model} ({via})", { model: p.model, via: p.via === "fallback" ? t("the model the account may pick by hand") : p.via });
        if (p.skipped) s += " · " + t("not from /auto: {why}", { why: p.skipped });
        if (p.api) s += " · " + t(p.session ? "sent to {api} with Auto's session token" : "sent to {api}", { api: p.api });
        if (p.refused) s += " · " + t("Copilot refused it: {error}", { error: p.refused });
        items.push([s, "aside"]);
      }
      // what the vendor said, word for word: the why above is magpie's reading of it
      if (tr.done && !tryOk(tr) && tr.error) {
        const { said, hint } = saidOf(tr);
        items.push([t("It said: {error}", { error: said.length > 600 ? said.slice(0, 600) + "…" : said }), "aside said"]);
        if (hint) items.push([SUSPENDED_BY.has(hint) ? t(SUSPENDED, SUSPENDED_BY.get(hint)) : t(hint), "aside"]);
      }
      // the reply said another model answered it
      if (tr.done && tryOk(tr) && tr.swapped) items.push([swapWhy(tr), "swap", tr]);
      // another magpie's routing group named the member it routed to
      else if (tr.done && tryOk(tr) && tr.routed) items.push([routedWhy(tr), "aside", tr]);
      if (tr.done && tryOk(tr) && tr.upstream) items.push([upstreamWhy(tr), "aside upstream-said", tr]);
      // a Remote magpie took it: the member there, and its own routing of
      // it, read from that magpie when opened (thereFold; enocxzlw on X)
      if (tr.done && tr.remote) items.push([thereWhy(r, tr), "aside there", thereOf(r, tr), tried(r, tr)]);
    });
    // the request ended on a provider's refusal with nothing set to take
    // over: said where it ended, with the way to set something
    const lone = fallbackWanted(r);
    if (lone) items.push([t("{name} has no fallback, so nothing took over.", { name: lone.name }), "aside fallback-none", { model: lone.id }, lone.w]);
    const heldSaid = r.done && !r.tries.length && capHeldSaid(r.capHeld, r.capHeld && who(r.capHeld));
    if (heldSaid) items.push([heldSaid.long, "bad"]);
    else if (r.done && !r.tries.length) items.push([t("Nothing was tried: {error}", { error: r.error || r.status }), "bad"]);
    // one magpie held too long before routing it was stopped, and what
    // held it saved to a report (the app's log goes only to stderr, which
    // its user can't reach): its line copies it. Its name rides as the
    // line's model, so another held request's line is drawn anew.
    if (r.done && r.held) items.push([t("MegaPie saved a report of where it held this request. If it keeps happening, send the report with yours."), "aside held", { model: r.held }]);
    // a line's long list folded; the group's line says which one answered
    const by = r.group && [...r.tries].reverse().find((tr) => tr.done && tryOk(tr)), one = by && tried(r, by);
    const folds = items.map(([s, c], i) => {
      const f = c === "" || c === "why" ? memsIn(s) : null;
      return f && { ...f, end: i === 0 && one ? ` → ${one.provider}/${by.model || one.model}` : "" };
    });
    memLists = null;
    const aboutKey = (w) => w ? seat(w) : "";
    const logos = [...r.order, ...(r.left || [])].map(logoOf);
    const key = JSON.stringify([tagKind(r), items.map(([s, c, tr, w], i) => [s, c, tr?.model, tr?.served, aboutKey(w), folds[i]]), logos]);
    // a different request starts its steps at the top, even when they say
    // what the last one's said (the box is routing.css's, #3764); the same
    // request keeps its scroll while its steps grow
    if (stepsFor !== r.id) { steps.scrollTop = 0; stepsFor = r.id; }
    if (stepsKey === key) return;
    stepsKey = key;
    // A line that says the same stays the very node it was, and a new line
    // takes its logo from one going: a logo made afresh loads its picture
    // again and, in WebKit, blinks out for a frame, and the story is drawn
    // again on every request that comes in and at each of its steps, so
    // with an agent at work every logo in it blinked on and off
    const was = new Map([...steps.children].map((li) => [li.dataset.k, li]));
    const lis = items.map(([s, c, tr, w], i) => {
      const f = folds[i];
      const k = JSON.stringify([tagKind(r), s, c, tr?.model, tr?.served, aboutKey(w), logos, f]);
      const old = was.get(k);
      if (old) { was.delete(k); return { li: old }; }
      return { k, s, c, tr, w, f };
    });
    keepIcons(...was.values());
    replaceKeeping(steps, lis.map((x) => {
      if (x.li) return x.li;
      const { k, s, c, tr, w, f } = x;
      const li = el("li", c);
      li.dataset.k = k;
      const said = (s) => /^(why|ok|bad|wait|aside)$/.test(c) ? logoed(s, r, w) : partEls(seatsIn(s, seatsOf(r, w)));
      if (f) memFold(li, s + f.end, { ...f, parts: seatsIn(f.list, seatsOf(r, w)) }, said);
      else li.append(...said(s));
      if (c === "aside kind") li.prepend(kindTag(r), " ");
      if (c === "aside stood") li.prepend(movedTag(r), " ");
      if (c === "swap") li.prepend(swapTag(tr), " ");
      if (c === "aside time") li.replaceChildren(timeElement(tr));
      if (c === "aside held") li.append(" ", ...heldActions(tr.model));
      if (c === "aside fallback-none") li.append(" ", fallbackAction(tr.model));
      if (c === "aside there" && tr.there) thereFold(li, tr.there);
      return li;
    }));
    keptIcons = null;
  }

  // The routing behind a try a Remote magpie took (remote_route.go): its
  // reply named the member that answered there, or the last it tried, and
  // the id of its own route, which that magpie tells by GET
  // /v1/magpie/route?id= to the key the try went with. A magpie before
  // route ids names the member only, and the line has no fold.
  function thereWhy(r, tr) {
    const name = tried(r, tr)?.name || r.provider, model = tr.remote.model;
    if (!model) return t("{name} routed it", { name });
    return t(tryOk(tr) ? "{name} answered it with {model}" : "{name} last tried {model}", { name, model });
  }
  // the line's tr: its model the step's key, and what to ask for
  function thereOf(r, tr) {
    const x = tr.remote, provider = tried(r, tr)?.provider || "";
    const there = x.route && x.key && provider ? { provider, key: x.key, route: x.route, at: at(r.time) || 0 } : null;
    return { model: "there\n" + provider + "\n" + (x.model || "") + "\n" + (x.route || ""), there };
  }
  // what was read of each, by provider and route: a redraw of the steps
  // keeps one open, and a read still going draws into the line there now
  const thereRead = new Map(), thereDraw = new Map();
  function thereFold(li, x) {
    const k = x.provider + "\n" + x.route;
    const b = el("button", "link", t("Routing there"));
    const box = el("ul", "rt-there");
    const draw = () => {
      const s = thereRead.get(k);
      b.setAttribute("aria-expanded", s?.open ? "true" : "false");
      box.hidden = !s?.open;
      if (s?.open) box.replaceChildren(...thereLines(s));
    };
    thereDraw.set(k, draw);
    b.onclick = () => {
      let s = thereRead.get(k);
      if (!s) thereRead.set(k, s = { open: false });
      s.open = !s.open;
      // read again after an error; a route read stays as it was read
      if (s.open && !s.route && !s.reading) {
        s.reading = true;
        s.error = "";
        api("gateway/remote-route?" + new URLSearchParams({ provider: x.provider, key: x.key, route: String(x.route), at: String(x.at || "") }))
          .then((j) => { if (j?.route) s.route = j.route; else s.error = j?.error || "nothing read"; })
          .catch((e) => { s.error = String(e?.message || e); })
          .finally(() => { s.reading = false; thereDraw.get(k)?.(); });
      }
      draw();
    };
    draw();
    li.append(" ", b, box);
  }
  // a failed read says why, never an empty routing
  function thereLines(s) {
    if (s.reading) return [el("li", "aside", t("Reading…"))];
    if (s.error) return [el("li", "bad", thereErr(s.error))];
    const r = s.route, out = [], mode = MODES[r.routing || ""]?.[0];
    if (r.group_name) out.push(el("li", "aside", t("Routing group {name}", { name: r.group_name }) + (r.routing && mode ? " · " + t(mode) : "")));
    else if (mode) out.push(el("li", "aside", t(mode)));
    for (const x of r.tries || []) {
      const ok = x.done && x.status < 400 && !x.fail;
      const said = !x.done ? t("answering…") : ok ? t("answered this request") : (x.status ? x.status + " · " : "") + failWord(x.fail || "other");
      out.push(el("li", !x.done ? "wait" : ok ? "ok" : "bad", (x.model || "") + (x.who ? " (" + x.who + ")" : "") + " · " + said));
    }
    if (!r.tries?.length) out.push(el("li", "aside", t("Nothing was tried there")));
    return out;
  }
  const thereErr = (e) => /^the remote MegaPie no longer has/.test(e) ? t("That MegaPie no longer has this request's routing, or is too old to tell it")
    : /^the gateway key this request was sent with/.test(e) ? t("The gateway key this request went with is no longer in this provider")
    : /^remote MegaPie isn't shared/.test(e) ? t("That computer's MegaPie isn't shared — turn on Gateway › Service › Share on local network there")
    : /^remote MegaPie didn't take this key/.test(e) ? t("That computer's MegaPie didn't take this key — use one of its gateway keys in this provider")
    : /^couldn't reach the remote MegaPie/.test(e) ? t("Couldn't reach that computer's MegaPie — check that it is running and its address")
    : t("Couldn't read the routing there: {error}", { error: e });

  // fallbackWanted is the provider a request ended on, when it ended on
  // an error a fallback takes — rate limited, out of quota or credit,
  // overloaded, down, slow — with no fallback set for it, the agent having
  // asked for its model, not a group: null otherwise. jimlee0824v2 on X:
  // OpenCode Zen Free's DeepSeek ran out after a few requests, the agent
  // stopped on the 429, and the backup they asked for, a group to go on
  // to, is the provider's Fallback, under Advanced, where they didn't
  // find it.
  const FALLS_OVER = new Set(["rate", "quota", "credit", "overloaded", "slow"]);
  function fallbackWanted(r) {
    const tr = r.tries.at(-1);
    if (!r.done || r.group || !tr?.done || tryOk(tr) || tr.gone) return null;
    if (!(tr.status === 429 || tr.status >= 500 || FALLS_OVER.has(tr.fail))) return null;
    if ([...r.order, ...(r.left || [])].some((x) => x.fallback)) return null;
    const w = tried(r, tr);
    if (!w || w.fallback || !w.provider) return null;
    // as the provider is now: one given a fallback since asks for none
    const p = providers?.providers?.find((x) => x.id === w.provider);
    if (providers && (!p || p.fallback?.length || decideOnly(p))) return null;
    return { id: w.provider, name: p?.name || w.name || w.provider, w };
  }
  // fallbackAction opens the provider's editor at its Fallback, Advanced
  // open, where a model or a routing group is picked
  function fallbackAction(id) {
    const b = el("button", "link", t("Set a fallback"));
    b.onclick = async () => {
      advanced = { of: id, open: true };
      await toProvider(id);
      // an editor first drawn waits for advgroups.js (app.js advMod)
      await advMod();
      if (editing !== id) return;
      const q = document.querySelector(".editor .fallback input");
      q?.scrollIntoView({ block: "center" });
      q?.focus(NO_SCROLL);
    };
    return b;
  }

  // heldActions are a held request's report's buttons: Copy Report, and
  // the folder it is kept in, on this computer only
  function heldActions(name) {
    const cp = el("button", "link", t("Copy Report"));
    cp.onclick = async () => {
      try {
        const got = await api("gateway/held/" + encodeURIComponent(name));
        await copy(got.text, "", cp, t("Report copied"));
      } catch (e) {
        status(t("Couldn't read the report: {error}", { error: t(e.message) }), "err");
      }
    };
    if (window.bootPrefs?.web) return [cp];
    const open = el("button", "link", t("Open Folder"));
    open.onclick = () => api("gateway/held/reveal", {}).catch((e) => status(e.message, "err"));
    return [cp, " ", open];
  }

  // pick sets the stage to a past request, or back to live with the newest.
  // The page stays where it is: a request clicked in the list stays under
  // the pointer, and the stage and its story change above it (it used to
  // go up to the stage, which read as the page jumping to its top)
  function pick(r) {
    pinned = !day && r.id === newest()?.id ? null : r;
    awayAt = 0;
    if (rp) { rp = null; rbar.hidden = true; }
    stopPlays();
    cur = r;
    sync(true); renderAll();
    say(toldOf(r, affWhy(r, true) || firstWhy(r)));
  }

  // o.context: opened to see its context window (the Usage page's
  // Context tab), which shows unfolded for it
  // routeOf: a request's route, for the Usage page's details, read once,
  // from this window's routes or the routing history (null when neither
  // has it): the model its usage said it was counted against (counted) is
  // kept there and not in the ledger
  const read = new Map();
  window.routeOf = (id, time) => {
    const r = routes.get(id);
    if (r) return Promise.resolve(r);
    if (!read.has(id)) {
      read.set(id, fetch("api/gateway/route?id=" + encodeURIComponent(id) + "&day=" + encodeURIComponent(String(time).slice(0, 10)))
        .then((res) => res.ok ? res.json() : null).catch(() => null));
    }
    return read.get(id);
  };
  part.openRoute = async (id, time, o = {}) => {
    let r = routes.get(id);
    if (!r) {
      const res = await fetch("api/gateway/route?id=" + encodeURIComponent(id) + "&day=" + encodeURIComponent(time.slice(0, 10)));
      if (res.status === 404) throw new Error(t("Routing history for this request is no longer available."));
      if (!res.ok) throw new Error(await res.text());
      r = whole(await res.json());
    }
    day = routes.has(id) ? "" : r.time.slice(0, 10);
    if (day) {
      await loadDays(day);
      if (!past.some((x) => x.id === id)) past.push(r);
    }
    if (!matchesPurpose(r)) purpose = [];
    offline("");
    window.show("routing");
    if (o.context) ctxFor = r.id;
    pick(r);
  };

  // a Claude Code subagent's turn, Desktop's or a terminal's, names no kind
  // (Route.SubagentID): it is tagged and told as Codex's subagents are, its
  // purpose left unmarked as the ledger keeps it
  const tagKind = (r) => r.kind || (r.subagentId ? "collab_spawn" : "");
  function kindTag(r) {
    const k = el("span", "kind", kindName(tagKind(r)));
    k.title = kindWhy(r);
    return k;
  }
  // a try whose reply said another model answered than the one it asked
  // for: a vendor serving a cheaper model in its place, which only the
  // reply's model field tells (its dated name is the same model)
  function swapTag(tr, short) {
    const k = el("span", "swap", short ? t("served {served}", { served: tr.served })
      : t("requested {sent} · served {served}", { sent: tr.model, served: tr.served }));
    k.title = swapWhy(tr);
    return k;
  }
  // a try that asked a remote magpie for one of its routing groups: the
  // reply names the member the group routed to, which is the group
  // picking, not a swap — shown plain, as a model that answered
  function routedTag(tr) {
    const k = el("span", "routed", t("served {served}", { served: tr.served }));
    k.title = routedWhy(tr);
    return k;
  }
  // the provider an aggregator (OpenRouter …) said answered behind it:
  // DeepInfra, Novita… (leslie_luo on Discord)
  function upstreamTag(tr) {
    const k = el("span", "upstream", t("Upstream: {upstream}", { upstream: tr.upstream }));
    k.title = upstreamWhy(tr);
    return k;
  }
  const upstreamWhy = (tr) => t("The aggregator passed the request on to {upstream}, as its reply says: the provider that actually answered it.", { upstream: tr.upstream });
  // the model set for an agent's subagents in place of the lead's pick,
  // or why the lead's pick stood
  function subagentWhy(r) {
    const agent = agentName(r.agent);
    const said = { agent, model: r.subagent.asked, to: r.subagent.to, why: r.subagent.kept ? t(r.subagent.kept) : "" };
    return r.subagent.kept
      ? t("{agent} requested a subagent on {model} and it stayed there: its subagents are set to {to}, but {why}.", said)
      : t("{agent} requested a subagent on {model}; MegaPie put it on {to}, the model set for its subagents.", said);
  }
  // a request a stand-in of magpie's put on another model than it named
  // (Route.Moved): why, on its row's tag, its title and its story. Neo on
  // Discord read "chatflowsai/claude-opus-5-5 → AgentRouter · gpt-6.1-sol"
  // as magpie swapping the model, where it was Claude Desktop's title, on
  // a model Desktop picked itself, kept on the chat's model
  // Desktop's connection check says where it went in its own story
  // (kindWhy), so its move isn't said again
  function movedSays(r) { return !!r.moved && r.kind !== "connection_check"; }
  function movedWhy(r) {
    const agent = agentName(r.agent), v = { agent, model: r.model, to: r.moved.to };
    switch (r.moved.why) {
      case "desktop-title": return t("{agent} picked {model} by itself for a short request without tools, such as a chat's title; MegaPie served it on {to}, the model of its latest chat turn, so it stays with the provider the chat is on.", v);
      case "desktop-title-first": return t("{agent} picked {model} by itself for a short request without tools, such as a chat's title; MegaPie served it on {to}, the first model it lists, as it has had no chat turn yet.", v);
      case "desktop-gone": return t("{agent} asked for {model}, which MegaPie doesn't serve; MegaPie served it on {to}, the model of its latest chat turn.", v);
      case "desktop-gone-first": return t("{agent} asked for {model}, which MegaPie doesn't serve; MegaPie served it on {to}, the first model it lists.", v);
      case "desktop-tier": return t("Claude Code in {agent} asked for {model}, its own id for a Claude tier; MegaPie served it on {to}, the model picked for that tier.", v);
      case "desktop-search": return t("Claude Code in {agent} asked for {model} for WebSearch; MegaPie served it on {to}, the model picked for haiku.", v);
      case "desktop-beside": return t("Claude Code in {agent} asked for {model} for a call of its own; MegaPie served it on {to}, that tier's model on the provider the chat is on.", v);
      case "desktop-aside": return t("Claude Code in {agent} asked for {model} for a call of its own; MegaPie served it on {to}, the chat's model, so it stays with the provider the chat is on.", v);
      case "t3-thread": return t("{agent} in T3 Code made a call of its own for a thread; MegaPie served it on {to}, the thread's model, so it stays with the provider the thread is on.", v);
      case "classifier": return t("{agent}'s auto mode classifier asked for {model}; MegaPie served it on {to}, the model /model moved its tier to.", v);
      case "claude-tier": return t("{agent} asked for {model} by Claude's full id; MegaPie served it on {to}, the model set for that tier.", v);
      case "dsh-compact": return t("{agent} asked for {model} to compact its conversation; MegaPie served it on {to}, the model set for its compaction.", v);
      default: return t("MegaPie served it on {to} in place of {model}.", v);
    }
  }
  function movedTag(r) {
    const why = r.moved.why;
    const k = el("span", "kind stood", /^desktop-title/.test(why) ? kindName("title") : t("Stand-in"));
    k.title = movedWhy(r);
    return k;
  }
  // the tag a request's row has: what the call was for, else why magpie
  // put it on another model
  const rowTags = (r) => tagKind(r) ? [kindTag(r)] : movedSays(r) ? [movedTag(r)] : [];
  function kindWhy(r) {
    const agent = agentName(r.agent);
    if (purposeOf(tagKind(r)) === "kind:collab_spawn" && r.subagent) return subagentWhy(r);
    if (purposeOf(tagKind(r)) === "kind:collab_spawn") return r.group
      ? t("{agent} requested a subagent; MegaPie selects its model within this routing group.", { agent })
      : t("{agent} requested a subagent on {model}.", { agent, model: r.model });
    if (purposeOf(r.kind) === "kind:ambient_suggestions") return t("{agent} generated suggestions for its home page. You can turn them off in Codex under Settings › Configuration › Homepage suggestions.", { agent });
    if (purposeOf(r.kind) === "kind:composer_predictions") return t("{agent} predicted your next message. You can turn predictions off in Codex under Settings › General › Show predictions.", { agent });
    // Claude Desktop's check that magpie answers names its model itself
    // (cybercaius on Discord: "Desktop requested deepseek-flash" while
    // the chat was on another model)
    if (r.kind === "connection_check") return t("{agent} checked that MegaPie answers, as it does when it starts and from its Test connection. It names this check's model itself, from the names in its model list ({model}), not the model chosen in the conversation, and only reads whether an answer comes back; MegaPie sends it to the model chosen in {agent}'s model menu, or to its first listed model when none is. Not a turn of the conversation.", { agent, model: r.model });
    if (r.kind === "luna_reserve") return t("{agent} sent this turn on Luna Reserve, which it turns to once the plan's own allowance is used up; it picks the model itself.", { agent });
    // why the model was counted as unable to see, and where the user says
    // otherwise or picks the describer (#1287: a DeepSeek model's images
    // went to Codex's GPT, and nothing said why or where to change it)
    // the Image recognition model the user picked is missing: the one
    // magpie picks described in its place, and the row says so
    // the model asked first couldn't describe the image, and this one
    // did in its place: say which and why (kelvinjason11 on X: one
    // describer failing failed every turn with an image)
    if (r.kind === "vision" && r.for?.instead) {
      const f = r.for;
      const whom = f.mcp ? t("{agent}'s call to MegaPie's analyze_image MCP tool", { agent: agentName(f.agent) })
        : f.model ? t("{agent}'s {model}", { agent: agentName(f.agent), model: f.model })
        : t("a model that can't see images");
      const why = f.why || t("it failed");
      return f.picked
        ? t("{failed}, the Image recognition model picked in Settings › Models, couldn't describe an image for {whom}: {why}. So MegaPie had {describer}, the next model it can use that sees, describe it in its place. Not a turn of the conversation.", { failed: f.instead, whom, why, describer: r.model })
        : t("{failed}, the model MegaPie picked to describe images, couldn't describe an image for {whom}: {why}. So MegaPie had {describer}, the next model it can use that sees, describe it in its place. Not a turn of the conversation.", { failed: f.instead, whom, why, describer: r.model });
    }
    // the agent called magpie's image recognition MCP server itself
    if (r.kind === "vision" && r.for?.mcp) return t("{agent} called MegaPie's analyze_image MCP tool: {describer} looked at the image for it. Not a turn of the conversation.", { agent: agentName(r.for.agent), describer: r.model });
    if (r.kind === "vision" && r.for?.missing) return t("{picked}, the Image recognition model picked in Settings, isn't set up any more, so MegaPie had {describer}, its automatic choice, describe an image for {agent}'s {model} in its place. Pick another in Settings › Models › Image recognition. Not a turn of the conversation.", { picked: r.for.missing, agent: agentName(r.for.agent), model: r.for.model, describer: r.model });
    if (r.kind === "vision" && r.for?.unknown) return t("MegaPie had {describer} describe an image for {agent}'s {model}: nothing MegaPie knows says {model} can see images, so it is counted as text-only and given the description in the image's place. If it does see them, tick “Accepts images” for it in its provider's models. Settings › Models › Image recognition picks the model that describes. Not a turn of the conversation.", { agent: agentName(r.for.agent), model: r.for.model, describer: r.model });
    if (r.kind === "vision") return r.for
      ? t("MegaPie had {describer} describe an image for {agent}'s {model}, which its provider's list or its own setting says takes text only: {model} is given the description in the image's place. Settings › Models › Image recognition picks the model that describes. Not a turn of the conversation.", { agent: agentName(r.for.agent), model: r.for.model, describer: r.model })
      : t("MegaPie had {describer} describe an image for a model that can't see images, which is given the description in the image's place. Not a turn of the conversation.", { describer: r.model });
    // magpie's own (a translation of the listings, a group
    // drafted): it picks the model, not the agent, and
    // the row says where (freefcw on X found no setting for a translation)
    const own = window.ownAsk?.(r);
    if (own?.where.length) return t("MegaPie made this call by itself, for {feature}. Not a turn of the conversation; {where} picks its model or turns it off.", { feature: own.name, where: own.where.join(" › ") });
    return t("{agent} made this call itself ({kind}), not as a turn of the conversation, and picks its model itself.", { agent, kind: kindName(r.kind) });
  }

  // how a request that wasn't answered ended: its status and its last
  // try's failure, or that its agent left in the pause before the next
  // try (#1894). When the agent was told an earlier try's failure in the
  // last one's place, the route says that one's kind (fail): an
  // earlier 529 overload read "529 · quota used up" beside the last
  // account's usage limit (danzi002 on Discord)
  const endWord = (r, last) => `${r.status} · ${failWord(last.gone ? "canceled" : r.fail || last.fail, (!r.fail || r.fail === last.fail) && last.rest)}`;

  const waitWord = (r) => t(r.phase === "queue" ? "queued…" : "routing…");

  // who answered a request, or what its agent got
  function outcome(r) {
    if (!r.done) {
      const tr = r.tries[r.tries.length - 1], w = tr && tried(r, tr);
      return [w ? t("{who} is answering…", { who: `${who(w)} · ${w.model}` }) : waitWord(r), "wait", tr];
    }
    const ok = r.tries.find((tr) => tr.done && tryOk(tr)), w = ok && tried(r, ok);
    if (r.status < 400 && (ok || !r.tries.length)) return [w ? `${who(w)} · ${w.model}` : r.provider, r.tries.length > 1 ? "moved" : "ok", ok];
    const last = r.tries[r.tries.length - 1];
    // one its agent canceled (a person stopped it, or sent the next message
    // while it came) was no error it saw: told, but not as a failure
    if (r.canceled) return [last ? endWord(r, last) : `${r.status} · ${failWord("canceled")}`, "gone"];
    // magpie's own 429 at the cap the user set: which window, its use and
    // the cap, first, as a cut row keeps them (zwm_vincent on X)
    const held = !last && capHeldSaid(r.capHeld);
    return [last ? endWord(r, last) : `${r.status || ""} ${held ? held.short : r.error || ""}`.trim(), "bad"];
  }

  // a request that ended with no answer: it failed, or its agent canceled
  // it (a declaration, as rowSpeed, above, reads it)
  function noAnswer(how) {
    return how === "bad" || how === "gone";
  }

  // a request's row's title: the way it went, to the one that took it
  // once it was rerouted — not the provider it resolved to first, which
  // the row no longer says (#337)
  function reqTitle(r, how, tr) {
    const head = `${agentName(r.agent)} · ${r.model} → `;
    // the folder its agent works in, the last two levels of it (#1068),
    // and why it went on another model than it named
    const folder = (movedSays(r) ? "\n" + movedWhy(r) : "") + (r.folder ? "\n" + t("Folder") + ": " + r.folder : "")
      + (r.callerKey ? "\n" + t("Gateway key") + ": " + keyName(r) : "")
      + (r.client ? "\n" + t("Computer") + ": " + (r.clientFwd ? proxyReported(r) : r.clientName ? `${r.clientName} (${r.client})` : r.client) : "");
    const w = !noAnswer(how) && r.tries.length > 1 && tr && tried(r, tr);
    if (!w) return head + r.provider + folder;
    const first = r.tries[0], f = tried(r, first);
    const from = f && seat(f) !== seat(w) ? "\n" + t("rerouted from {from}", { from: `${where(f)} · ${first.model || f.model}` }) : "";
    return head + `${where(w)} · ${tr.model || w.model}` + from + folder;
  }
  // reqBits is that title in parts (setTip): the seat it went to, then the
  // one it was rerouted from
  const reqBits = (r, title, tr) => r.tries.length > 1 && tr ? seatBits(title, tried(r, tr), tried(r, r.tries[0])) : [title];

  // the requests the gateway keeps, newest first: pick one to see how it was routed
  // listed: the requests the list shows, newest first — the gateway's last
  // few, or a day the history keeps
  const allListed = () => (day ? past : [...routes.values()]).slice().sort((a, b) => b.id - a.id);
  // a request's gateway key by its name now, else the one it had then
  const keyName = (r) => !r.callerKey ? t("No gateway key") : callerKeys.find((k) => k.id === r.callerKey)?.name || r.callerKeyName || r.callerKey;
  // the gateway keys, read as the page is shown: By key is offered once
  // there is one
  async function loadCallerKeys() {
    if (featuresOff.has("gateway")) return;
    try {
      const res = await fetch("api/caller-keys");
      if (!res.ok) return;
      const ks = ((await res.json()).keys || []).map((k) => ({ id: k.id, name: k.name }));
      if (JSON.stringify(ks) === JSON.stringify(callerKeys)) return;
      callerKeys = ks;
      steady(renderHist);
    } catch {}
  }
  const matchesPurpose = (r) => !purpose.length || purpose.includes(purposeOf(r.kind));
  const listed = () => allListed().filter(matchesPurpose);
  const failedRoute = (r) => r.done && outcome(r)[1] === "bad";
  function renderStats(rs) {
    const scoped = !!(day || purpose.length), done = rs.filter((r) => r.done);
    const counts = scoped ? {
      requests: done.length,
      rerouted: done.reduce((n, r) => n + r.tries.filter((tr, i) => tr.rest && i < r.tries.length - 1).length, 0),
      errors: done.filter(failedRoute).length,
    } : traceTotals;
    [counts.requests, counts.rerouted, counts.errors].forEach((n, i) => { setText(statB[i], fmtN(n)); setAttr(statB[i], "title", exactN(n)); });
    setAttr(stats, "title", t(scoped ? "Counts for the requests in this list" : "Counts since the gateway started"));
    const failed = rs.some(failedRoute), btn = statB[2].parentElement;
    setAttr(btn, "aria-disabled", String(!failed));
    setAttr(btn, "title", t(failed ? "Show the latest request that failed" : "No failed request in this list"));
  }
  // Follow the newest matching request unless the reader picked one still in
  // this list. Stop old flights before the scope changes, including replays.
  function followListed() {
    if (rp) endReplay(true);
    stopPlays();
    if (pinned && !listed().some((r) => r.id === pinned.id)) pinned = null;
    cur = pinned || newest();
    if (day) pinned = cur;
    capQ = [];
    if (cur) { sync(true); say(toldOf(cur, affWhy(cur, true) || firstWhy(cur))); }
    else empty();
    renderAll();
  }
  const dayName = (d) => {
    const x = new Date(d + "T12:00:00"), n = new Date(), y = new Date(n.getTime() - 864e5);
    return x.toDateString() === n.toDateString() ? t("today") : x.toDateString() === y.toDateString() ? t("yesterday")
      : x.toLocaleDateString(intlLang(), { month: "short", day: "numeric", weekday: "short" });
  };
  async function loadDays(d) {
    try {
      const got = await fetch("api/gateway/history?day=" + encodeURIComponent(d || ""));
      await window.skelHold?.();
      const res = await got.json();
      days = res.days || [];
      if (d && d === day) { past = (res.routes || []).map(whole); pastCut = !!res.cut; }
    } catch {}
    renderHist(); // shown once there are days, though none are live
  }
  async function lookAt(d) {
    if (rp) endReplay(true);
    day = d;
    past = [];
    if (d) await loadDays(d);
    pinned = null;
    followListed();
  }
  function renderDays() {
    const b = (d, label, n) => {
      const x = el("button", "rt-day" + (d === day ? " on" : ""));
      x.append(el("span", "", label), ...(n != null ? [count(n)] : []));
      x.setAttribute("aria-pressed", String(d === day));
      x.onclick = () => { if (d !== day) lookAt(d); };
      return x;
    };
    const key = day + "|" + days.map((d) => d.day + ":" + d.requests).join(",");
    if (dayBar.dataset.key === key) return;
    dayBar.dataset.key = key;
    dayBar.replaceChildren(b("", t("Live")), ...days.map((d) => b(d.day, dayName(d.day), d.requests)));
    dayBar.hidden = !days.length && !day;
    fitDays();
  }
  // the list's head, made once: a trace update redraws the list, and a
  // button made again each time is one WebKit may drop a click on
  const reqLabel = el("span", "label"), replayAll = el("button", "text");
  replayAll.onclick = () => replay(listed(), pinned);
  // every group folded or opened at once (zzzkl on Discord): folds them
  // all while any is open
  const foldAll = el("button", "text rt-fold-all");
  foldAll.type = "button";
  foldAll.onclick = () => {
    if ([...sessionRows.keys()].some((k) => !closedSessions.has(k))) for (const k of sessionRows.keys()) closedSessions.add(k);
    else closedSessions.clear();
    steady(renderHist);
  };
  reqHead.append(reqLabel, el("span", "grow"), reqNote, purposeTools, metricPick, foldAll, replayAll);
  // each request's row, kept while what it says is the same: the list
  // is redrawn on every trace update, and made again whole each time it
  // was most of what a busy gateway cost the page (#308)
  const reqRows = new Map(); // id → { b, sig, r }
  const sessionRows = new Map(); // agent + session → persistent heading
  const closedSessions = new Set();
  // asked about once each: one the list doesn't hold isn't fetched, and
  // asking again for it on every pass would be a fetch a second
  function askUnnamed(rs) {
    if (askSoon) return;
    let ask = false;
    for (const r of rs) {
      const k = ownKey(r), id = !k && r.agent === "codex" && !r.parentMatched ? groupSession(r) : "";
      if (k && !askedTitles.has(k)) { askedTitles.add(k); namesDue.add(k); ask = true; }
      if (id && !codexAsked.has(id)) { codexAsked.add(id); namesDue.add("codex\u0000" + id); ask = true; }
    }
    // one asked while names are being read waits for that read to end,
    // and none is made when a read since (the page's first) took them all
    const go = () => { askSoon = namesBusy ? setTimeout(go, 300) : 0; if (!askSoon && namesDue.size) { namesDue.clear(); refreshSessionNames(); } };
    if (ask) askSoon = setTimeout(go, 300);
  }
  async function refreshOtherNames() {
    const keys = [...new Set(listed().map(ownKey).filter(Boolean))].slice(0, 2000);
    if (!keys.length) return false;
    for (const k of keys) { askedTitles.add(k); namesDue.delete(k); }
    const res = await fetch("api/gateway/session-titles", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ ids: [], routeIds: [], sessions: keys }) });
    if (!res.ok) return false;
    const titles = (await res.json()).titles || {};
    let changed = false;
    for (const k of keys) {
      const name = typeof titles[k] === "string" ? titles[k] : "";
      // an answer without a name is a read that failed or ran late, not a
      // session that lost its name: the one the page has stays (#5365)
      if (name && otherTitles.get(k) !== name) { otherTitles.set(k, name); changed = true; }
    }
    return changed;
  }
  async function refreshSessionNames() {
    if (namesBusy || !shown()) return;
    namesBusy = true;
    let others = false;
    try { others = await refreshOtherNames(); } catch {} finally { namesBusy = false; }
    if (others) { steady(renderHist); render(); renderLog(); }
    if (namesBusy || !shown()) return;
    const rs = listed().filter((r) => r.agent === "codex"), sourceDay = day, routeIDs = new Set(rs.map((r) => r.id));
    if (!rs.some(groupSession)) return;
    namesBusy = true;
    try {
      const result = { names: {}, parents: {}, matched: {}, resetInferred: false };
      // A full history day plus an individually opened older request can exceed
      // the API's 2,000-row limit. Only Codex rows need names or associations.
      for (let i = 0; i < rs.length; i += 2000) {
        const batch = rs.slice(i, i + 2000), ids = [...new Set(batch.map(groupSession).filter(Boolean))];
        for (const id of ids) namesDue.delete("codex\u0000" + id);
        const res = await fetch("api/gateway/session-titles", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ ids, groups: true, routeIds: batch.map((r) => r.id), day: sourceDay }) });
        if (!res.ok) return;
        const part = await res.json();
        if (day !== sourceDay) return;
        Object.assign(result.names, part.names || part);
        Object.assign(result.parents, part.parents);
        Object.assign(result.matched, part.matched);
        result.resetInferred ||= !!part.resetInferred;
      }
      const names = result.names;
      if (day !== sourceDay) return;
      let changed = false;
      for (const r of listed()) {
        if (r.agent !== "codex" || !routeIDs.has(r.id)) continue;
        if (result.resetInferred && r.parentMatched) {
          r.parentSession = ""; r.parentMatched = false; changed = true;
        }
        if (result.parents && Object.hasOwn(result.parents, r.id)) {
          const parent = result.parents[r.id] || "", matched = !!result.matched?.[r.id];
          if ((r.parentSession || "") !== parent || !!r.parentMatched !== matched) {
            r.parentSession = parent; r.parentMatched = matched; changed = true;
          }
        }
        // a reply silent on a session says nothing of it: the title the
        // trace brought stays (an ask for a new row lands between updates)
        const id = groupSession(r);
        if (!id || !Object.hasOwn(names, id)) continue;
        const name = typeof names[id] === "string" ? names[id] : "";
        if ((r.sessionTitle || "") !== name) { r.sessionTitle = name; changed = true; }
        if (!r.parentMatched && (codexNames.get(id) || "") !== name) { if (name) codexNames.set(id, name); else codexNames.delete(id); changed = true; }
      }
      if (changed) { steady(renderHist); render(); renderLog(); }
    } catch {} finally { namesBusy = false; }
  }
  setInterval(refreshSessionNames, 15000);
  window.addEventListener("focus", refreshSessionNames);
  const costNote = () => t("Estimated at effective model prices, including cache reads and writes; subscription billing may differ. Totals cover only the requests listed here.");
  // what the requests cost in their plan's credits, as their replies said
  // (WorkBuddy's usage.credit, as the Usage page says it; jiabubu on
  // Discord): "" when no reply said any
  function routeCredits(rs) {
    let n = 0, said = 0;
    for (const r of rs) for (const u of r.usage || []) if (u.credits != null) { n += u.credits; said++; }
    return said ? ledCredits({ credits: n, credited: said }).textContent : "";
  }
  const creditsNote = () => t("What it cost in its plan's credits, as the reply said");
  function routeCost(r) {
    const credits = routeCredits([r]);
    if (!r.priced) return credits || "—";
    return fmtCost({ cost: r.cost || 0, unpriced: 0 }) + (r.unpriced ? "+" : "") + (credits ? " · " + credits : "");
  }
  // byKey: grouped by the gateway key each came with, one sent with none
  // (from this computer, or kept before routes named their key) a group of
  // its own; else by session
  function groupedRows(rs, rowEls, byKey) {
    if (!byKey) askUnnamed(rs);
    const groups = new Map();
    rs.forEach((r, i) => {
      const key = byKey ? "key:" + (r.callerKey || "") : sessionKey(r);
      if (!groups.has(key)) groups.set(key, { key, r, rows: [], els: [] });
      const g = groups.get(key);
      g.rows.push(r); g.els.push(rowEls[i]);
    });
    const els = [];
    for (const g of groups.values()) {
      let x = sessionRows.get(g.key);
      if (!x) {
        const b = el("button", "rt-session"), name = el("span", "nm"), dir = el("span", "dir"), meta = el("span", "summary"), cost = el("span", "cost"), arrow = el("span", "arrow");
        b.append(arrow, name, dir, meta, cost);
        x = { b, name, dir, meta, cost, arrow };
        b.onclick = () => {
          if (closedSessions.has(g.key)) closedSessions.delete(g.key); else closedSessions.add(g.key);
          steady(renderHist);
        };
        sessionRows.set(g.key, x);
      }
      const open = !closedSessions.has(g.key);
      const total = g.rows.reduce((s, r) => {
        s.tokens += r.tokens || 0;
        if (r.priced) { s.cost += r.cost || 0; s.priced++; }
        if (!r.priced || r.unpriced) s.unpriced++;
        if (!r.done) s.running++;
        else {
          s.completed++;
          const { prompt, read } = promptOf(r);
          if (prompt) { s.prompt += prompt; s.read += read; s.cached++; }
          const d = !noAnswer(outcome(r)[1]) && ledDecode(speedRow(r));
          // the same replies over their whole time too, the wait for the
          // first token and the reasoning in: what a tool that times the
          // whole request reads (@verymoes on X: CC Switch's ≈77 and
          // opencode's 76.7 beside this 142)
          if (d) { s.decodeMs += d.w; s.decodeOut += d.n; s.timed++; s.wholeMs += r.ms; s.wholeOut += r.out; }
        }
        return s;
      }, { cost: 0, tokens: 0, priced: 0, unpriced: 0, running: 0, completed: 0, prompt: 0, read: 0, cached: 0, decodeMs: 0, decodeOut: 0, timed: 0, wholeMs: 0, wholeOut: 0 });
      setText(x.arrow, open ? "▾" : "▸");
      // Background workers have their own IDs. Label groups made entirely
      // for one purpose without renaming a chat that also made helper calls.
      const memory = !byKey && g.r.agent === "codex" && g.rows.every((r) => purposeOf(r.kind) === "kind:memory_consolidation");
      const suggestions = !byKey && g.r.agent === "codex" && g.rows.every((r) => purposeOf(r.kind) === "kind:ambient_suggestions");
      // its title: the agent's own, else its first prompt, on one line
      // (flandern1211_58540 on Discord: a folder and an id told nothing)
      const name = (g.rows.find((r) => r.sessionTitle)?.sessionTitle || otherTitles.get(ownKey(g.r)) || (memory ? t("Background memory task") : suggestions ? t("Background prompt suggestions") : "")).replace(/\s+/g, " ").trim();
      // the folder the session works in, as its latest request said it
      // (#1068): it tells two runs of one agent apart before their titles
      const folder = g.key ? g.rows.find((r) => r.folder)?.folder || "" : "";
      // the title first; the folder after it, quieter, or in its place
      // when there is no title; the id only when there is neither
      // a key's name is the user's own label (own-name), not an account
      // Hide accounts hides (0xBCD18E on X)
      if (x.name.classList.contains("own-name") !== (byKey && !!g.r.callerKey)) x.name.classList.toggle("own-name");
      if (byKey) {
        // the key's name, its agents dim beside it
        const ags = [...new Set(g.rows.map((r) => agentName(r.agent)))].join(", ");
        setText(x.name, keyName(g.r));
        setText(x.dir, ags);
        if (x.dir.hidden) x.dir.hidden = false;
        x.name.title = g.r.callerKey ? t("Gateway key") + ": " + keyName(g.r) + "\n" + ags
          : t("These requests came with no gateway key: from this computer, or from before MegaPie noted the key.") + "\n" + ags;
      } else {
      setText(x.name, g.key ? [agentName(g.r.agent), name || folder || groupSession(g.r)].filter(Boolean).join(" · ") : t("No session ID"));
      setText(x.dir, name && folder ? folder : "");
      if (x.dir.hidden !== !(name && folder)) x.dir.hidden = !(name && folder);
      const purpose = memory ? t("Codex is organizing memories from earlier chats in the background. This can continue after a chat finishes.") + "\n"
        : suggestions ? kindWhy(g.r) + "\n"
        : g.rows.some((r) => r.parentMatched) ? t("Title requests were automatically matched using the prompt and the applied chat title.") + "\n" : "";
      x.name.title = g.key ? (name ? name + "\n" : "") + purpose + (folder ? t("Folder") + ": " + folder + "\n" : "") + t("Session id") + ": " + groupSession(g.r) : t("These requests did not provide a session ID; they are not treated as one conversation.");
      }
      const bits = [t(g.rows.length === 1 ? "{n} request" : "{n} requests", { n: g.rows.length })];
      if (visibleMetrics.includes("tokens") && total.tokens) bits.push(t("{n} tokens", { n: tokens(total.tokens) }));
      if (total.running) bits.push(t("{n} in progress", { n: total.running }));
      const count = el("span", "session-count", bits[0]), tokenHelp = visibleMetrics.includes("tokens") && total.tokens ? tokenBreakdown(g.rows) : "";
      if (tokenHelp) {
        const amount = el("span", "rt-token-total", bits[1]);
        amount.title = tokenHelp;
        count.append(" · ", amount);
      }
      if (total.running) count.append(" · " + bits[bits.length - 1]);
      const meta = [count];
      const coverage = (n) => t("Based on {n} of {total} completed requests", { n, total: total.completed });
      if (g.key && visibleMetrics.includes("cache") && total.prompt) meta.push(metricElement(["cache-hit", "Avg. cache", hitPct(total.read / total.prompt),
        tipLines(hitTip(total.read, total.prompt), t("Total cache reads divided by total prompt tokens; larger prompts carry more weight"), coverage(total.cached))]));
      if (g.key && visibleMetrics.includes("speed") && total.decodeMs) meta.push(metricElement(["speed", "Avg. speed", t("{n} tok/s", { n: Math.round(total.decodeOut * 1000 / total.decodeMs) }),
        tipLines(t("Total output tokens divided by the time from each reply's first token to its end; the wait for the first token, and replies without usable timing, are left out") + ". " + t("Reasoning and tool calls count too, from the first output; a reply whose stream didn't show its reasoning being written is timed from when its request went out"),
          total.wholeMs ? t("Over each request's whole time, the wait for the first token and the reasoning counted: {n} tok/s", { n: Math.round(total.wholeOut * 1000 / total.wholeMs) }) : "", coverage(total.timed))]));
      const metaSig = JSON.stringify([bits, tokenHelp, meta.map((e) => [e.textContent, e.title])]);
      if (x.meta.dataset.sig !== metaSig) { x.meta.replaceChildren(...meta); x.meta.dataset.sig = metaSig; }
      const credits = routeCredits(g.rows);
      setText(x.cost, [total.priced ? fmtCost({ cost: total.cost, unpriced: 0 }) + (total.unpriced ? "+" : "") : "", credits].filter(Boolean).join(" · "));
      x.cost.hidden = !visibleMetrics.includes("cost") || !total.priced && !credits;
      x.cost.title = [total.priced ? costNote() : "", credits ? t("What {n} of these requests cost in their plan's credits, as the replies said", { n: g.rows.filter((r) => routeCredits([r])).length }) : ""].filter(Boolean).join("\n");
      x.b.setAttribute("aria-expanded", String(open));
      els.push(x.b);
      if (open) els.push(...g.els);
    }
    for (const key of sessionRows.keys()) if (!groups.has(key)) { sessionRows.delete(key); closedSessions.delete(key); }
    return els;
  }
  function renderHist() {
    if (!shown()) return; // drawn by resume()'s renderAll, as the stage
    const rs = listed();
    renderStats(rs);
    const all = allListed();
    hist.hidden = !all.length && !day && !days.length && !purpose.length;
    const opts = purposeOptions([...all.map((r) => purposeOf(r.kind)), ...purpose]);
    const selected = opts.filter((o) => purpose.includes(o.v));
    purposeTools.hidden = opts.length < 2 && !purpose.length;
    purposeTools.classList.toggle("set", !!purpose.length);
    purposeClear.hidden = !purpose.length;
    setAttr(purposeClear, "title", t("Clear filter"));
    setAttr(purposeClear, "aria-label", t("Clear filter"));
    const label = purpose.length ? t("Purpose: {name}", { name: selected.map((o) => o.name).join(", ") }) : t("Purpose filter");
    setText(purposeLabel, label);
    setAttr(purposePick, "aria-label", label);
    setAttr(purposePick, "title", t("Filter routing by purpose") + (purpose.length ? "\n" + label : ""));
    setText(metricLabel, t("Metrics"));
    setAttr(metricPick, "title", t("Metrics to show"));
    purposePick.onclick = (e) => {
      e.stopPropagation();
      if (purposePick.classList.contains("open")) return closeProtoMenu();
      // Tick several purposes without closing the menu; an empty list shows all.
      openProtoMenu(purposePick, [{ v: "", name: t("All purposes"), note: "" }, ...opts].map((o) => ({
        ...o, literalName: true, title: o.note || o.v, note: "",
      })), purpose, (keys) => {
        purpose = keys;
        steady(followListed);
        if (!purpose.length) purposePick.focus({ preventScroll: true });
      }, "Purpose", "rt-purpose-menu", "right", true);
    };
    setText(reqLabel, t("Requests"));
    setText(replayAll, t("Replay them all"));
    replayAll.hidden = !(rs.filter((r) => r.done).length > 1 && !rp);
    setText(reqNote, day ? t(pastCut ? "the last {n} of {day}" : "{n} on {day}", { n: rs.length, day: dayName(day) })
      : t("the last {n} the gateway keeps", { n: rs.length }));
    renderDays();
    const by = groupBy === "key" && !callerKeys.length ? "request" : groupBy;
    groupButtons.forEach((b) => {
      setText(b, t(b.dataset.label));
      b.classList.toggle("on", by === b.dataset.by);
      setAttr(b, "aria-pressed", String(by === b.dataset.by));
      if (b.dataset.by === "key") b.hidden = !callerKeys.length;
    });
    groupBar.hidden = !rs.length;
    if (!reqs.style.maxHeight) requestAnimationFrame(fitReqs); // first shown
    const none = !rs.length;
    reqNote.hidden = none;
    reqs.classList.toggle("none", none);
    if (none) {
      const p = el("div", "empty-state");
      p.append(el("b", "", purpose.length ? t("No requests match these filters.") : day ? t("Nothing on {day}", { day: dayName(day) }) : t("No requests since MegaPie started")),
        t("Each request an agent sends through MegaPie shows up here: who answered it, why, and each try."));
      if (!day && days.length) p.append(" " + t("Earlier ones are kept by day, in the bar above."));
      reqs.replaceChildren(p);
      reqs.classList.remove("win");
      listItems = [];
      probes.clear();
      reqRows.clear();
      sessionRows.clear();
      closedSessions.clear();
      foldAll.hidden = true;
      return;
    }
    const ids = new Set(rs.map((r) => r.id));
    for (const id of reqRows.keys()) if (!ids.has(id)) reqRows.delete(id);
    // the requests, with their sessions' heads between them when grouped:
    // a request's row is made only when it is drawn
    const grouped = by === "key" || by === "session" && rs.some((r) => r.session);
    listItems = by === "key" ? groupedRows(rs, rs, true) : grouped ? groupedRows(rs, rs) : rs;
    const folds = grouped && [...sessionRows.keys()].some((k) => !closedSessions.has(k)), fold = t(folds ? "Collapse all" : "Expand all");
    foldAll.hidden = !grouped || sessionRows.size < 2;
    setAttr(foldAll, "title", fold);
    setAttr(foldAll, "aria-label", fold);
    if (foldAll.dataset.on !== String(folds)) { foldAll.dataset.on = folds; foldAll.replaceChildren(svg(folds ? "m5 3 3 3 3-3M5 13l3-3 3 3" : "m5 6 3-3 3 3M5 10l3 3 3-3", 13, 1.6)); }
    rowsMoved = false;
    drawList();
    // measuring the rows' lines forces a layout: only when a row was made
    // anew or the rows moved (a resize measures them through the
    // ResizeObserver)
    if (rowsMoved) { metaFit(); fitSoon(); }
  }
  // rowSays: what a request's row says, worked out once for each route the
  // trace sends. A trace update replaces only the routes that changed
  // (poll's routes.set), yet every update worked out again every row in
  // sight: its outcome, metrics, token breakdown, title and a JSON
  // signature, ~150 MB of garbage a minute at a request a second, which
  // WebKit let pile up to a gigabyte while the window sat on Routing
  // (#1481). Kept by the route object, it is worked out again only for a
  // new route, or when the language, the metrics shown, the agent's name
  // or icon, or the cost's wording changes.
  const rowSaid = new WeakMap(); // route → { lang, shows, name, icon, cost, said, how, tr, ag, meta, metrics, title, sig }
  function rowSays(r) {
    const lang = document.documentElement.lang, shows = visibleMetrics.join();
    const ag = agentOf(r.agent), name = agentName(r.agent), icon = ag?.icon, cost = routeCost(r), hue = hueOf(srcOf(r));
    let s = rowSaid.get(r);
    if (s && s.lang === lang && s.shows === shows && s.name === name && s.icon === icon && s.cost === cost && s.hue === hue) { s.ag = ag; return s; }
    const [said, how, tr] = outcome(r);
    const meta = [];
    if (r.tries.length > 1) meta.push(t("{n} tries", { n: r.tries.length }));
    const metrics = requestMetrics(r, how);
    // all the row says, and its titles
    const title = reqTitle(r, how, tr);
    const sig = JSON.stringify([lang, said, how, title, r.time, r.agent, name, ag?.icon, hue, r.model, r.provider, tagKind(r), r.effort,
      tr?.effort, tr?.fixed, tr?.fast, r.tier, tr?.tier, tr?.tierServed, tr?.done, tr?.entry, tr?.entryWhy, tr?.swapped && tr.done && tryOk(tr) ? [tr.model, tr.served] : 0, tr?.routed && tr.done && tryOk(tr) ? tr.served : 0, tr?.done && tryOk(tr) ? tr.upstream : 0, meta, metrics, cost]);
    s = { lang, shows, name, icon, cost, hue, said, how, tr, ag, meta, metrics, title, sig };
    rowSaid.set(r, s);
    return s;
  }
  // rowOf: a request's row, kept while what it says is the same
  function rowOf(r) {
    const sel = String(pinned ? pinned.id === r.id : cur?.id === r.id);
    const { said, how, tr, ag, meta, metrics, title, sig } = rowSays(r);
    let x = reqRows.get(r.id);
    if (!x) {
      const row = x = { sig, b: reqRow(r, said, how, tr, ag, meta, metrics, title) };
      row.b.onclick = () => pick(row.r); // the request as it is when clicked
      reqRows.set(r.id, x);
      rowsMoved = true;
    } else if (x.sig !== sig) {
      // a request still going says something new on each trace answer,
      // 4 to 8 a second under traffic: its row made again each time put
      // its pulse in afresh, so the list flashed and jumped as long as
      // requests came (#3731, gpboyer2). Patched in place, as Context's
      // card is, only what it says changes.
      x.sig = sig;
      const neu = reqRow(r, said, how, tr, ag, meta, metrics, title);
      neu.setAttribute("aria-pressed", sel);
      morphRow(x.b, neu);
      rowsMoved = true;
    }
    x.r = r;
    // a row is built again only when what it says changes (#3731); the live
    // numbers aren't in its sig, so they are changed in place
    paintLive(x.b, r);
    if (x.b.getAttribute("aria-pressed") !== sel) x.b.setAttribute("aria-pressed", sel);
    return x.b;
  }
  // liveParts: a request in flight's numbers, [value, help], for its row and
  // for the account answering it
  function liveParts(r, now = Date.now()) {
    if (r.done || !r.bytes) return [];
    const parts = [[liveSize(r.bytes), t("How much of this reply has reached the client, framing included")]];
    if (r.estTok) parts.push([liveTokens(r), t("What the words written so far are worth in output tokens, learned per provider and model")]);
    if (r.contentAt) parts.push([liveSince(r, now), t("How long ago the model last wrote something. A quiet reply is not a failed one")]);
    return parts;
  }
  // liveCells: those numbers as the row's cells, unlabelled (each value
  // carries its unit), found again by paintLive by their .recv class
  function liveCells(r, now = Date.now()) {
    return liveParts(r, now).map(([value, help]) => ["recv", "", value, help]);
  }
  // paintLive changes the cells in place, or adds or removes them all when
  // their count changed (a new number, or the request ended)
  function paintLive(button, r) {
    const meta = button.querySelector(".meta");
    if (!meta) return;
    const cells = liveCells(r);
    const had = [...meta.querySelectorAll(".rt-metric.recv")];
    if (had.length !== cells.length) {
      had.forEach((c) => c.remove());
      cells.forEach((c) => meta.append(metricElement(c, true)));
      meta.hidden = !meta.children.length;
      return;
    }
    cells.forEach(([cls, label, value, help], i) => {
      const cell = had[i];
      const v = cell.querySelector(".v");
      if (v && v.textContent !== value) v.textContent = value;
      if (cell.title !== help) cell.title = help;
    });
  }
  // with nothing written, no poll answers and "ago" would stand still: the
  // page's second paints the rows in flight again
  function livePaint() {
    for (const x of reqRows.values()) if (x.r && !x.r.done && x.r.bytes) paintLive(x.b, x.r);
  }
  // A day of history is up to 2,000 requests, and a row is ~20 elements:
  // all of them in the list, a day picked took the page 0.4–0.7s here and
  // seconds on Windows, and the old rows stayed in while the new ones went
  // in among them, twice the rows at once (#2524, UNscientific-9). A list
  // that long draws only the rows in and near its sight, between two gaps
  // as tall as the rows above and below; scrolled, it draws the next ones.
  // A row's height is measured once it was drawn, and one not yet drawn is
  // taken as tall as the average drawn.
  //
  // The columns are as wide as the widest of all the requests, drawn or
  // not: one row of each shape — its time's, model's, kind's and numbers' —
  // is in a hidden grid at the list's foot (a probe in the sizer), which
  // sizes its columns by them, and every row takes the widths it found
  // (fitCols). Digits are as wide as each other there (tabular-nums), so a
  // probe stands for every row of its shape. The rows were a subgrid of
  // the list once, and Safari 16 crashed sizing them (#3731).
  //
  // From 100 rows: at 300, a day of 180 to 298 kept every row in, and
  // each pick of the page laid them all out (#4652). The live list keeps
  // 60, so it is never windowed.
  const WIN_MIN = 100;
  let listItems = [], winKey = "", winAvg = 0, winSoon = 0, rowsMoved = false;
  const heights = new Map(); // a request's id, or a session's head → its height
  const gapAbove = el("div", "rt-gap"), gapBelow = el("div", "rt-gap");
  for (const g of [gapAbove, gapBelow]) g.setAttribute("aria-hidden", "true");
  const probes = new Map(), probeShapes = new WeakMap();
  const sizer = el("div", "rt-sizer");
  sizer.setAttribute("aria-hidden", "true");
  sizer.inert = true;
  // fitCols: the sizer's columns, measured, for the rows to take; each
  // fixed but the one taking what is left (the third of four, else the
  // last), which stays a share so a pixel rounded over never pushes a row
  // wider. Told whenever a probe's cell changes size, as a column moving
  // does: a new width, another layout, a font come in.
  let colsAt = "", inMetaFit = false;
  const fitCols = () => {
    if (!reqs.offsetWidth) return; // out of sight: left as it is, the list untouched
    const c = getComputedStyle(sizer).gridTemplateColumns;
    if (c === colsAt) return;
    colsAt = c;
    const w = c.split(" ");
    if (!w.every((x) => /^[\d.]+px$/.test(x))) reqs.style.removeProperty("--rt-cols"); // no probe: unsized
    else {
      // up to the layout's 1/64px: the width read back is rounded, and a
      // hair narrower than its numbers wraps them (meta-under)
      const px = w.map((x) => Math.ceil(parseFloat(x) * 64) / 64 + "px");
      px[w.length === 4 ? 2 : w.length - 1] = "minmax(0, 1fr)";
      reqs.style.setProperty("--rt-cols", px.join(" "));
    }
    redrawList(); // the rows' heights measured in the columns before are dropped (listKey)
    if (!inMetaFit) { metaFit(); fitSoon(); } // new columns, not metaFit's own: whether the numbers fit asked again
  };
  // told a frame later: the rows taking their columns can move the list's
  // scrollbar and with it the probes, which within the observer's own turn
  // is a loop WebKit reports
  let colsSoon = 0;
  const colsSeen = new ResizeObserver(() => { if (!colsSoon) colsSoon = requestAnimationFrame(() => { colsSoon = 0; fitCols(); }); });
  const isHead = (x) => x instanceof Element;
  const itemKey = (x) => isHead(x) ? x : x.id;
  const itemEl = (x) => isHead(x) ? x : rowOf(x);
  const digits = (s) => String(s).replace(/\d/g, "0");
  let clockFmt = null, clockLang = "";
  const rowClock = (time) => {
    if (clockLang !== intlLang()) { clockLang = intlLang(); clockFmt = new Intl.DateTimeFormat(clockLang, { hour: "2-digit", minute: "2-digit", second: "2-digit" }); }
    // a time not known (none yet, or not a date) reads as none: format
    // throws on it, where toLocaleTimeString said "Invalid Date"
    const d = new Date(time);
    return isNaN(d) ? "" : clockFmt.format(d);
  };
  // what decides a row's width in each column sized by its content: its
  // time, what was asked for, its numbers
  function shapes(r, key) {
    const was = probeShapes.get(r);
    if (was && was.key === key) return was.s;
    const how = outcome(r)[1], meta = r.tries.length > 1 ? t("{n} tries", { n: r.tries.length }) : "";
    // a request in flight's numbers too (60 B, ≈ tokens, ago): measured
    // without them, its column was as wide as no numbers, and they were
    // drawn past the list's edge, cut off (normalcoder_ on X)
    const s = ["t" + digits(rowClock(r.time)), "a" + JSON.stringify([r.model, tagKind(r) ? kindName(tagKind(r)) : ""]),
      "m" + digits(JSON.stringify([meta, requestMetrics(r, how).map((m) => [m[0], m[2]]), liveParts(probeOf(r)).map((p) => p[0])]))];
    probeShapes.set(r, { key, s });
    return s;
  }
  // fillSizer: a probe of each shape the rows have, in the sizer
  // probeOf: a request in flight measured as quiet for 59 min, the widest
  // its "ago" says in the hour: measured as it was then ("3 s ago"), the
  // row's numbers wrapped a line once it said "13 s ago", between two of
  // the gateway's answers, and stayed two lines at any width
  const probeOf = (r) => r.done || !r.contentAt ? r : { ...r, contentAt: Date.now() - 3540e3 };
  function fillSizer(rs) {
    const key = document.documentElement.lang + "|" + visibleMetrics.join(), seen = new Set(), want = new Map();
    for (const r of rs) {
      const s = shapes(r, key);
      if (s.every((x) => seen.has(x))) continue;
      s.forEach((x) => seen.add(x));
      const id = key + JSON.stringify(s);
      if (!want.has(id)) want.set(id, r);
    }
    for (const id of probes.keys()) if (!want.has(id)) probes.delete(id);
    const els = [...want].map(([id, r]) => {
      let p = probes.get(id);
      if (!p) {
        const [said, how, tr] = outcome(r), meta = r.tries.length > 1 ? [t("{n} tries", { n: r.tries.length })] : [];
        const b = reqRow(probeOf(r), said, how, tr, agentOf(r.agent), meta, requestMetrics(r, how), "");
        p = el("div", b.className.replace(/^rt-req /, "rt-probe ") + " probe"); // not a row to anything that asks for one
        p.append(...b.childNodes);
        probes.set(id, p);
      }
      return p;
    });
    // only the probes come and go: their order measures nothing, and the
    // rest are kept in place for a request going on (its numbers' shape
    // changing) not to put every probe in again on each update
    const keep = new Set(els);
    for (const k of [...sizer.children]) if (!keep.has(k)) { for (const c of k.children) colsSeen.unobserve(c); k.remove(); }
    for (const p of els) if (p.parentNode !== sizer) { sizer.append(p); for (const c of p.children) colsSeen.observe(c); }
  }
  // placeRows puts the list's children in order, moving only those out of
  // place: the list scrolls on its own, and WebKit, a row taken out for a
  // moment, would send it back to its top from under the row just picked.
  // A list made mostly anew (another day) is put in at once, not row by
  // row among the old ones. A row going (one made again, its request having
  // moved on) is taken out first: left where it was, every row after it was
  // put in again in front of it, ~40 rows moved and laid out on each of the
  // updates a busy gateway sends a second (#3164).
  //
  // The row the reader is at stays where it is on the screen: a request
  // come in above it (one each time a magpie sets off) moves the rows
  // above, not the one read. Put back to where the list was scrolled, a
  // row the browser's own anchoring had kept still was pushed down one
  // row's height each request, and scrolling the list down through them
  // the rows jumped back against the scroll (@shittosurunano on X: 喜鹊飞
  // 的时候上下滚动，页面来回上下闪烁抽搐). At its top, the list stays at
  // its top, the newest coming in there. A windowed list keeps its own
  // (drawList), measured before its gaps change.
  function placeRows(els, keepRead) {
    const kids = reqs.children;
    if (kids.length === els.length && els.every((e, i) => kids[i] === e)) return;
    rowsMoved = true;
    const listTop = reqs.scrollTop, want = new Set(els);
    let anchor = null, anchorAt = 0;
    if (keepRead && listTop >= 1) {
      const top = reqs.getBoundingClientRect().top;
      for (const e of kids) {
        if (!want.has(e) || e === sizer || e.classList.contains("rt-gap")) continue;
        const r = e.getBoundingClientRect();
        if (r.bottom > top) { anchor = e; anchorAt = r.top; break; }
      }
    }
    let kept = 0;
    for (const e of els) if (e.parentNode === reqs) kept++;
    if (kept * 2 < els.length) reqs.replaceChildren(...els);
    else {
      for (const e of [...kids]) if (!want.has(e)) e.remove();
      let at = reqs.firstElementChild;
      for (const e of els) {
        if (e === at) { at = at.nextElementSibling; continue; }
        reqs.insertBefore(e, at);
      }
      while (at) { const n = at.nextElementSibling; at.remove(); at = n; }
    }
    // written only when the browser hasn't kept it there itself: a write
    // while the reader's scroll plays on fights it
    if (anchor) {
      const by = anchor.getBoundingClientRect().top - anchorAt;
      if (Math.abs(by) >= 0.5) reqs.scrollTop += by;
    } else if (reqs.scrollTop !== listTop) reqs.scrollTop = listTop;
  }
  function drawList() {
    const n = listItems.length;
    fillSizer(listItems.filter((x) => !isHead(x)));
    if (n < WIN_MIN) {
      reqs.classList.remove("win");
      return placeRows([...listItems.map(itemEl), sizer], true);
    }
    reqs.classList.add("win");
    // out of sight (another view, the window hidden) nothing has a height:
    // drawn as last measured, and measured once in sight again. A list
    // already windowed keeps the rows it has: drawn for a 0-high sight
    // they were fewer, and coming back put the rest in and measured every
    // row's numbers again (#4652). In sight, the list's observer draws it
    const live = !!reqs.offsetParent;
    if (!live && winKey && reqs.contains(gapAbove)) return;
    const listKey = [colA.className, reqs.clientWidth, reqs.style.getPropertyValue("--rt-cols"), document.documentElement.lang, visibleMetrics.join()].join("|");
    // other columns (a wider probe come in): the heights measured in the
    // old ones dropped, their average kept for the rows not drawn again
    if (live && listKey !== winKey) { if (winKey.split("|").filter((x, i) => i !== 2).join() !== listKey.split("|").filter((x, i) => i !== 2).join()) winAvg = 0; winKey = listKey; heights.clear(); }
    const pad = parseFloat(getComputedStyle(reqs).paddingTop) || 0;
    // the first row in sight, and where: it stays there
    const box = reqs.getBoundingClientRect();
    let anchor = null, anchorAt = 0;
    for (const e of reqs.children) {
      if (e.classList.contains("rt-gap") || e === sizer) continue;
      const r = e.getBoundingClientRect();
      if (r.bottom > box.top) { anchor = e; anchorAt = r.top - box.top; break; }
    }
    let est = winAvg || 31;
    const off = new Float64Array(n + 1);
    const sum = () => { for (let i = 0; i < n; i++) off[i + 1] = off[i] + (heights.get(itemKey(listItems[i])) ?? est); };
    sum();
    const view = reqs.clientHeight, over = Math.max(view, 300), y = reqs.scrollTop - pad;
    let i0 = 0, i1 = n;
    while (i0 < n - 1 && off[i0 + 1] <= y - over) i0++;
    for (let i = i0; i < n; i++) if (off[i] >= y + view + over) { i1 = i; break; }
    const drawn = listItems.slice(i0, i1).map(itemEl);
    gapAbove.style.height = off[i0] + "px";
    gapBelow.style.height = off[n] - off[i1] + "px";
    placeRows([gapAbove, ...drawn, gapBelow, sizer]);
    if (!live) return;
    // measured as drawn: each one's slot in the grid, its margins with it
    drawn.forEach((e, i) => {
      const s = getComputedStyle(e);
      heights.set(itemKey(listItems[i0 + i]), e.getBoundingClientRect().height + parseFloat(s.marginTop) + parseFloat(s.marginBottom));
    });
    let total = 0;
    // the rows gone from the list leave the average: kept, every row ever
    // measured was summed again on each draw (gpboyer2, #3731)
    if (heights.size > n) { const keep = new Set(listItems.map(itemKey)); for (const k of heights.keys()) if (!keep.has(k)) heights.delete(k); }
    for (const h of heights.values()) total += h;
    winAvg = heights.size ? total / heights.size : 0;
    est = winAvg || 31; // the rows not drawn as tall as those just measured, not as the average before
    sum();
    const above = off[i0] + "px", below = off[n] - off[i1] + "px";
    if (gapAbove.style.height !== above) gapAbove.style.height = above;
    if (gapBelow.style.height !== below) gapBelow.style.height = below;
    if (anchor?.parentNode === reqs) {
      const moved = anchor.getBoundingClientRect().top - reqs.getBoundingClientRect().top - anchorAt;
      if (Math.abs(moved) >= 0.5) reqs.scrollTop += moved;
    }
  }
  // scrolled or resized: the rows now in sight drawn, once a frame
  const redrawList = () => {
    if (winSoon || !reqs.classList.contains("win")) return;
    winSoon = requestAnimationFrame(() => { winSoon = 0; if (reqs.classList.contains("win")) drawList(); });
  };
  reqs.addEventListener("scroll", () => { scrollAt = performance.now(); tuck(); redrawList(); }, { passive: true });
  new ResizeObserver(redrawList).observe(reqs);
  // morphRow makes old what neu is, keeping old's nodes wherever they are
  // of the same kind (context.js's morph); a row's handler is its own,
  // set once on old
  function morphRow(old, neu) {
    if (old.nodeName !== neu.nodeName || (old.nodeType !== 1 && old.nodeType !== 3)) { old.replaceWith(neu); return; }
    if (old.nodeType === 3) { if (old.data !== neu.data) old.data = neu.data; return; }
    for (const a of [...old.attributes]) if (!neu.hasAttribute(a.name)) old.removeAttribute(a.name);
    for (const a of neu.attributes) if (old.getAttribute(a.name) !== a.value) old.setAttribute(a.name, a.value);
    const was = [...old.childNodes], kids = [...neu.childNodes];
    kids.forEach((k, i) => { if (i < was.length) morphRow(was[i], k); else old.append(k); });
    for (let i = kids.length; i < was.length; i++) was[i].remove();
  }
  // rowTier: the service tier a request's row says it went at, in the
  // words its tag takes ("fast", "ultrafast", "flex"), "" for the usual
  // one. The try's own tier once it has gone out (what was sent, a tier
  // its provider drops included), the one asked for while it is on its way.
  const TIER_TAG = { priority: "fast", fast: "fast", ultrafast: "ultrafast", flex: "flex" };
  function rowTier(r, tr) {
    const v = tr?.tier || (tr?.done ? "" : r.tier) || "";
    return TIER_TAG[String(v).toLowerCase()] || "";
  }
  // tierAsked: the tag of the tier the request asked for, once it went
  // out at another (Codex's Ultrafast sent fast, on an account whose plan
  // has no Ultrafast on the model: YsiCing on X, 已经开启了超快，但是
  // magpie 看到还是快速), "" when it went as asked
  function tierAsked(r, tr, tier) {
    const asked = TIER_TAG[String(r.tier || "").toLowerCase()] || "";
    return tr?.done && tier && asked && asked !== tier ? asked : "";
  }
  const tierWord = (tag) => tag === "ultrafast" ? t("Ultrafast") : tag === "flex" ? t("flex") : t("fast");
  function tierNote(r, tr, tier) {
    const word = tr?.tier || r.tier;
    const asked = tierAsked(r, tr, tier);
    const said = asked === "ultrafast" && tier === "fast"
      ? t("Asked for Ultrafast, sent fast (service tier {tier}): the account it went on has no Ultrafast on this model in its plan", { tier: word })
      : tr?.fast ? t(tier === "ultrafast" ? "Sent Ultrafast where the account offers it, as the group says" : "Sent in its vendor's fast mode, as the group says")
      : tier === "flex" ? t("Sent at its vendor's flex tier (service tier {tier}): slower, at a lower price", { tier: word })
      : t("Sent in its vendor's fast mode (service tier {tier}): quicker, at a higher price", { tier: word });
    const served = tr?.tierServed && tr.tierServed !== tr.tier ? t("Its reply said it ran at {tier}.", { tier: tr.tierServed }) : "";
    return served ? `${said}\n${served}` : said;
  }
  function reqRow(r, said, how, tr, ag, meta, metrics, title) {
    const b = el("button", "rt-req " + how);
    const when = el("span", "at", rowClock(r.time));
    const asked = el("span", "asked");
    const sw = el("i", "ag");
    sw.style.setProperty("--agent", hueOf(srcOf(r)));
    asked.append(sw, icon(ag?.icon || "generic"), el("span", "m", r.model));
    const tags = rowTags(r);
    if (tags.length) { asked.classList.add("kinded"); asked.append(...tags); }
    // the reasoning the model was sent at — the turn's pick, or the
    // agent's fitted to the model's levels — after the one the agent
    // asked for when that was another (xhigh → max), so a level the
    // agent didn't pick reads as the agent's or as magpie's at a glance
    // (呆滞 on X: Pi 里面选择是 xhigh 但是 magpie 里面显示的是 max);
    // how it came to be is in its title and the request's story. Short of
    // room, where it went gives way first, then the level asked for, then
    // the one sent, each cut with an ellipsis in its own box (#435,
    // azir12345: 文字重叠 — "medium → low" was drawn over the numbers)
    const to = el("span", "to");
    // who answered, then its model: short of room the account gives way
    // first, so the model that answered stays readable (#1926,
    // hibaliqya-yonma: "ZCode …" was all the row had left of it)
    const sd = el("span", "said"), cut = how === "ok" || how === "moved" ? said.lastIndexOf(" · ") : -1;
    const by = tr && tried(r, tr);
    if (cut > 0) sd.classList.add("split"), sd.append(el("span", "who", ""), el("span", "mdl", said.slice(cut))), sd.firstChild.append(...seatIn(said.slice(0, cut), by));
    else sd.append(...seatIn(said, by));
    // the logo of who answered before its name, as the request's story
    // has it (Jiabubu on Discord)
    to.append(el("i"), ...(by ? [icon(logoOf(by))] : []), sd);
    if (tr?.effort) {
      const ef = el("span", "ef");
      const was = r.effort && r.effort !== tr.effort;
      if (was) ef.append(el("span", "was", r.effort));
      ef.append(el("span", "now", (was ? " → " : "") + tr.effort));
      ef.title = effortNote(r, tr);
      to.append(ef);
    }
    const tier = rowTier(r, tr);
    if (tr?.fast || tier) {
      // sent in its vendor's fast mode, as the group's member is, or at
      // the service tier the request went out at: Codex's /fast asks
      // for priority (Anotiaww on X), Claude's for speed "fast"
      // and, when it went at another than it asked, the one asked for
      // before it, as the effort beside it does (Ultrafast → fast)
      const ft = el("span", "ef tier"), asked = tierAsked(r, tr, tier);
      if (asked) ft.append(el("span", "was", tierWord(asked)), el("span", "now", " → " + tierWord(tier || "fast")));
      else ft.textContent = tierWord(tier || "fast");
      ft.title = tierNote(r, tr, tier);
      to.append(ft);
    }
    if (tr?.entry) {
      // how Claude Code ran it, whose cost to the plan differs (Anotiaww on X)
      const en = el("span", "ef", tr.entry === "tui" ? "TUI" : "-p");
      en.title = entryNote(tr);
      to.append(en);
    }
    if (tr?.swapped && tr.done && tryOk(tr)) to.append(swapTag(tr, true)); // beside the model asked for
    else if (tr?.routed && tr.done && tryOk(tr)) to.append(routedTag(tr));
    if (tr?.upstream && tr.done && tryOk(tr)) { to.append(upstreamTag(tr)); to.classList.add("upstreamed"); }
    const info = el("span", "meta");
    if (meta.length) info.append(el("span", "retry-count", meta.join(" · ")));
    info.append(...metrics.map((m) => metricElement(m, true)));
    // a request in flight: its progress where an ended row's metrics go
    const live = liveCells(r);
    for (const cell of live) info.append(metricElement(cell, true));
    info.hidden = !metrics.length && !meta.length && !live.length;
    b.append(when, asked, to, info);

    setTip(b, reqBits(r, title, tr));
    return b;
  }

  // cardOf: the Usage page's reading of a subscription account the stage
  // or the list shows (#1833): its card by the agent it is signed in to
  // (a plugin's by its provider) and its user, this computer's own; null
  // when there is none, or it holds no windows. Nothing is read for it:
  // the readings are app.js's quotas, as the Usage page has them.
  function cardOf(w) {
    const q = cardFor(w);
    return q && !q.error && q.windows?.length ? q : null;
  }
  // seatCard: cardOf(w) for a seat weighed for its model, with only the
  // windows that count that model and the account's own (chen on
  // Discord: a WorkBuddy AI seat routed minimax-m4 said the
  // deepseek-v4.1-flash day's tokens, which only that model draws on).
  // The card says which of its models (models) each window counts
  // (forModels); one that says none, or a model the card doesn't list,
  // is not known, and shows. Null when no window counts it. The accounts'
  // list, the groups, the Usage page and the provider's editor show
  // every window.
  function seatCard(w) {
    const q = cardOf(w), id = String(w.model || "").toLowerCase(), has = (ks) => ks.some((k) => String(k).toLowerCase() === id);
    if (!q || !id || !q.models?.length || !has(q.models)) return q;
    const ws = q.windows.filter((x) => !x.forModels || has(x.forModels));
    return ws.length === q.windows.length ? q : ws.length ? { ...q, windows: ws } : null;
  }
  // seatFreeModel: w's model costs nothing on its provider, as its card's
  // freeModels (WithModelScope) or /api/groups' model list says. Used when
  // no stopping window counts the model and its card has no window for it
  // either (chen on Discord: WorkBuddy AI's deepseek-v4.1-flash at x0.00
  // before any day's tokens were spent): the seat and its collapsed fold
  // say "free · costs nothing" with no bar instead of a fake 100% left or
  // "what's left not known yet".
  function seatFreeModel(w) {
    const id = String(w.model || "").toLowerCase();
    if (!id) return false;
    const q = cardFor(w);
    if (q?.freeModels?.some((k) => String(k).toLowerCase() === id)) return true;
    const m = w.provider ? modelOf(w.provider + "/" + w.model) : null;
    return !!m?.free;
  }
  function cardFor(w) {
    if (!Array.isArray(quotas)) return null;
    // a key's plan (PlanQuotas: an OpenCode Go or Coding Plan key) by its
    // provider and the key's name as saved, or the one card with no name,
    // (chen on Discord: an
    // OpenCode Go key's bar was its 5 hours used up, its 7 days and month
    // with plenty left)
    if (w.kind === "key" || w.kind === "provider") {
      const mine = quotas.filter((q) => !q.from && !q.kind && q.provider === w.provider && (q.windows?.length || q.error));
      // by the key's fingerprint where the card has it (a rename leaves the
      // card's user and the trace's who apart), else by the name
      const kr = keyRef(w), same = mine.filter((q) => q.key && kr ? q.key === kr : (q.user || "") === (w.who || ""));
      return same.length === 1 ? same[0] : mine.length === 1 && !mine[0].user ? mine[0] : null;
    }
    if (w.kind !== "account") return null;
    // a seat named for what it is (Codex's own sign-in) by whose it is
    // (kdEdw5K1b842289 on X: "what's left not known yet" on Routing, the
    // week's window on Usage)
    const user = (w.user || w.who || "").trim().toLowerCase();
    // this computer's own account cards have no key fingerprint (q.key);
    // their kind may be "" or a plugin's declared "balance"/"plan" (#10794)
    const mine = quotas.filter((q) => !q.from && !q.key && (q.provider === w.agent || q.provider === w.provider));
    return mine.find((q) => (q.user || "").trim().toLowerCase() === user) || (mine.length === 1 && !mine[0].user ? mine[0] : null);
  }
  // cardError: why the Usage page could not read the account, when its
  // card says so (iamforu_ on X: an antigravity-bridge account whose
  // plugin failed to read its usage read "not known yet" on Routing,
  // with no word of why, while Usage had the reason)
  function cardError(w) {
    const q = cardFor(w);
    return q && !cardOf(w) && q.error ? String(q.error) : "";
  }
  // signedOut: an account whose sign-in its vendor refused, as its row
  // under Providers tells it (renderAccounts' unusable and signedOut):
  // a plugin's or Claude's or Copilot's marked lapsed, a plugin's whose
  // card says the sign-in is gone, another's whose mark says so. What it
  // has left can't be read, so its row says sign in again, not a figure
  // (chen on Discord: a Raccoon account refused at its token's refresh)
  function signedOut(w) {
    if (w.kind !== "account") return false;
    const a = providers?.providers?.find((x) => x.id === w.provider)?.account;
    const user = (w.user || w.who || "").trim().toLowerCase();
    const l = a?.logins?.find((l) => String(l.user || "").trim().toLowerCase() === user);
    if (!l) return false;
    const plugin = !!subOf(a.agent)?.plugin;
    if (plugin || a.agent === "claude" || a.agent === "copilot") return !!l.lapsed || plugin && SIGN_IN_GONE.test(cardFor(w)?.error || "");
    return SIGN_IN_GONE.test(l.lapsed || "");
  }
  // cardBalance: the balance an account's card tells with no window to
  // go with it, "" else: a Command Code account on no plan has "$0.00"
  // and nothing more, which is what is left, not "not known yet"
  function cardBalance(w) {
    const q = cardFor(w);
    return q && !q.error && !q.windows?.length && q.balance ? String(q.balance) : "";
  }
  // plansHidden: the groups page's Hide plans was clicked (kept in
  // localStorage, so the groups page opens as it was left)
  function plansHidden() {
    try { return localStorage.getItem("magpie.routingGroupPlans") === "hidden"; } catch { return false; }
  }
  // stopping is q with only the windows that stop its account, as routing
  // goes by them: not one the plugin sets aside, as WorkBuddy does its
  // plan's and extra credits beside the Total credits (chen on Discord:
  // the plan's 0 / 1,000 left was the bar, empty over accounts with 72.1%
  // of their credits left); a pool's window (Antigravity's) stands for its
  // models', which do. q as it is when none of those says how much is
  // left: a share used, or an amount of a limit (a card's credits carry
  // no share until mergeQuotas works one out)
  function stopping(q) {
    const ws = (q.windows || []).filter((w) => !w.aside || isPool(w));
    return ws.some((w) => !w.unlimited && !w.text && (w.limit > 0 || w.used != null)) ? { ...q, windows: ws } : q;
  }
  // planWindow: the window a plan's bar is, of ws that say a share: the
  // longest-running (windowHours: credits, a month, a week), the tightest
  // of those as long. Not a short one used up: chen on Discord, a Command
  // Code account's 5 hours used up left its bar empty over 35.9% of its
  // credits and 39.1% of its week, while its row said in red that it
  // was used up and when it is back. Null with none
  function planWindow(ws) {
    const has = ws.filter((w) => !w.unlimited && !quotaNoShare(w));
    return has.length ? has.reduce((a, b) => {
      const ha = windowHours(a), hb = windowHours(b);
      return hb > ha || (hb === ha && b.used > a.used) ? b : a;
    }) : null;
  }
  // barWindow: the window a member's bar is, planWindow's (its longest)
  // unless the reader picked the shortest in the stage head's Expand menu
  // (barShort): ferock on X (v0.1.5620), a bar went from its 5 hours
  // to its week, which hardly moves a request to the next, while the 5
  // hours had all of it left. The longest stays the
  // default, as the owner decided for chen (one kind of bar a group).
  // The shortest of those that say a share, the fuller of two alike
  function barWindow(ws) {
    if (!barShort) return planWindow(ws);
    const has = ws.filter((w) => !w.unlimited && !quotaNoShare(w));
    return has.length ? has.reduce((a, b) => {
      const ha = windowHours(a), hb = windowHours(b);
      return hb < ha || (hb === ha && b.used > a.used) ? b : a;
    }) : null;
  }
  // leftOf: the share of w left, 0 to 1, of its credits when it has a
  // limit; usedUp: a window with a share that has none left
  function leftOf(w) { return w.limit > 0 ? Math.max(0, w.limit - Math.max(0, w.amount || 0)) / w.limit : 1 - to100(w.used) / 100; }
  function usedUp(w) { return !w.unlimited && !w.text && w.balance == null && (w.limit > 0 || w.used != null) && leftOf(w) <= 0; }
  // spentSay: a window used up, named with when it is back ("5h used up
  // · back in 3 h"), where the bar is the plan's longer window: the bar
  // alone would hide what holds the member now (chen on Discord)
  function spentSay(w, model = "") {
    const at = Date.parse(w.resetsAt || w.firstReset || ""), n = now();
    return shortWindow(modelLed(w.name, w, model) || w.name) + " " + t("used up") + (at > n ? " · " + t("back in {d}", { d: dur(at - n) }) : "");
  }
  // winsSay: windows in one short run, the shortest first, the word said
  // once ("5h 80% · 7d 55% · Month 64% left", chen on Discord): a share
  // as a percentage, credits as an amount of their limit
  function winsSay(ws, left = true) {
    const parts = [...ws].sort((a, b) => windowHours(a) - windowHours(b)).map((w) => {
      if (w.limit > 0) {
        const a = left ? w.limit - Math.max(0, w.amount || 0) : w.amount || 0;
        return (windowHours(w) < Infinity ? shortWindow(w.name) + " " : "") + countFormat.format(Math.max(0, a)) + " / " + countFormat.format(w.limit) + (w.unit ? " " + t(w.unit) : "");
      }
      const p = left ? 100 - to100(w.used) : to100(w.used);
      return shortWindow(w.name) + " " + (Number.isInteger(p) ? p : p.toFixed(1)) + "%";
    });
    return parts.length ? t(left ? "{n} left" : "{n} used", { n: parts.join(" · ") }) : "";
  }
  // leadPart: of a card's windows in parts (winParts), the one a row not
  // weighed says beside its name: its bar's window (barWindow), so the
  // words and the bar under them are one window (chet030714 on X: "Gemini
  // · 5h 98.3% left" over the week's bar, 23.7% of it); the first with
  // no bar. q: the card the parts are of
  function leadPart(parts, q) {
    const x = q && parts.length ? barWindow(familyWindows(stopping(q).windows) || []) : null;
    return (x && parts.find((p) => p.x.name === x.name && (p.x.pool || "") === (x.pool || ""))) || parts[0] || null;
  }
  // planSeat: w as its row's bar and figure say it, the plan's window
  // (planWindow) of what the Usage page read for the account or key that
  // stops it, in place of the fullest one routing weighed it by, so the row's
  // words name the window its bar is. w itself on a kept day, with no card
  // or when the two are one window and the card is no newer than the
  // request that weighed w (since): a card read after it, as Refresh on the
  // Usage page or beside the account reads one, has the newer figure of
  // that window too (噜噜噜~ on Discord: the row said the week's 95% until
  // the next request, the account's card 0%). Routing's order goes by w
  function planSeat(w, since = Infinity) {
    const q = day || w.free || w.balance != null ? null : seatCard(w);
    const ws = q ? familyWindows(stopping(q).windows) || [] : [];
    const x = barWindow(ws);
    if (!x || (!readSince(q, since) && w.known && x.name === (w.usedWindow || (ws.length === 1 ? x.name : "")))) return w;
    return windowSeat(w, q, x);
  }
  // windowSeat: w with the figure of x, a window of its card q, named when
  // the card has more than one or the request's own words named it
  function windowSeat(w, q, x) {
    const count = x.limit > 0 ? { amount: x.amount, limit: x.limit, unit: x.unit } : { amount: undefined, limit: undefined, unit: undefined };
    return { ...w, used: x.used, usedWindow: (familyWindows(q.windows) || []).length > 1 || x.name === w.usedWindow ? x.name : "", ...count, usedRenews: x.resetsAt || "", renews: [] };
  }
  // readSince: the card q was read after since, a request's time. One that
  // shows an older reading, as the last one failed (asOf), was not
  function readSince(q, since) { return !!q && !q.asOf && !!q.readAt && at(q.readAt) > since; }
  // heldSeat: w by its fullest window, the one routing weighed it by, for a
  // row whose words are why it was held back, and the tier (group) that puts
  // it in: both of its card when that was read since. A newer reading only
  // takes a row out of a tier: one it would put in is for routing to say,
  // at the next request
  function heldSeat(w, since) {
    const was = group(w), q = was === "fine" || !w.known || day || w.free || w.balance != null ? null : seatCard(w);
    if (!readSince(q, since)) return { seat: w, tier: was };
    const ws = (familyWindows(stopping(q).windows) || []).filter((x) => !x.unlimited && !quotaNoShare(x));
    if (!ws.length) return { seat: w, tier: was };
    const share = (y) => 100 * (1 - leftOf(y)), x = ws.reduce((a, b) => share(b) > share(a) ? b : a);
    const weekLow = share(x) < 98 && !ws.some((y) => windowHours(y) < 24 && share(y) >= 90);
    const by = group({ used: share(x), weekLow });
    return { seat: windowSeat(w, q, x), tier: by === "spent" ? was : by };
  }
  // foldQuota: what a fold's accounts have left together, from the Usage
  // page's readings (mergeQuotas), as its strip of all of a provider's
  // accounts says it: a window only some of them have is left out
  // (mergeQuotas). An account whose reading failed or isn't in yet is
  // unknown, and one with no window of the model (a Command Code account
  // on no plan, its $0.00 balance all it has) adds none: both are left
  // out and said on hover, as the strip says them, so long as two are
  // read (chen on Discord: one account out of credit, on no plan, took
  // the bar of the other two away). Accounts on different plans have
  // only their counted windows put together, the credits of each, as a
  // share of one plan's window isn't one of another's. The figure and
  // the bar are the plan's window (planWindow) of those that say a share
  // and stop the accounts (stopping), as each account's row has it; the
  // rest, and when the first of them starts again, are on hover. Null
  // when nothing adds up. Hide plans on the groups page
  // (magpie.routingGroupPlans) is that page's own and leaves this alone
  // (#6861, chen2652: clicked once, it took every fold's bar away here
  // for good, with no word of why)
  function foldQuota(ms, model = "") {
    if (ms.length < 2) return null;
    if (ms.every((m) => m.w.free)) return { head: t("free · costs nothing"), wins: [], bar: null, tip: "" };
    if (ms.some((m) => m.w.free)) return null;
    const all = ms.map((m) => cardFor(m.w)).filter(Boolean);
    if (new Set(all).size !== all.length) return null;
    // each as its seat has it, its model's windows (seatCard)
    const cards = [];
    let unknown = 0, bare = 0;
    for (const m of ms) {
      const q = cardFor(m.w), s = cardOf(m.w) && seatCard(m.w);
      if (s) cards.push(s);
      else if (!q || q.error || !q.windows?.length && !q.balance && !q.balanceParts?.length) unknown++;
      else bare++;
    }
    if (cards.length < 2) {
      if (ms.every((m) => !m.w.known && !signedOut(m.w) && !cardError(m.w) && seatFreeModel(m.w))) {
        return { head: t("free · costs nothing"), wins: [], bar: null, tip: "" };
      }
      return null;
    }
    const mixed = new Set(cards.map((q) => q.plan || "")).size > 1;
    if (!window.mergeQuotas) { quotaAllJS().then(renderAll); return null; }
    const alike = (w) => !mixed || w.how === "c";
    const ws = (familyWindows(mergeQuotas(cards).windows) || []).filter(alike);
    if (!ws.length) return null;
    const hasShare = (w) => !w.unlimited && !quotaNoShare(w), shares = ws.filter(hasShare);
    // an account with only its plan's credits (WorkBuddy AI's with no extra
    // ones) has them stop it; with fewer than two such, they aren't added up
    // a window some accounts have no data for (without) is not one that
    // stops them: with what is set aside gone, it is the figure of those
    // it holds alone (WorkBuddy AI's refused deepseek day, #10123); its
    // figure with the estimate's accounts is in ws, and said with them
    const stops = (familyWindows(mergeQuotas(cards.map(stopping)).windows) || []).filter((w) => hasShare(w) && alike(w) && !w.without);
    // the bar is the plan's window of them (planWindow), its credits added
    // up over the accounts, not a 5 hours one of them used up (chen)
    // (nor is the bar one some accounts have no data for)
    const bar = barWindow(stops.length ? stops : shares.filter((w) => !w.without));
    const top = bar || ws[0];
    const same = (w) => w.name === top.name && (w.pool || "") === (top.pool || "");
    // (its figure by the window's short name, as every row: winLine; its
    // whole name on hover)
    const line = (w) => winName(w) + " " + quotaText(w) + noData(w), said = (w) => winShort(w, model) + " " + quotaText(w);
    const soon = ws.map((w) => w.firstReset).filter(Boolean).sort()[0];
    // when the figure's window starts again, the soonest of the accounts',
    // as an account's own row says it
    const back = top.firstReset ? Date.parse(top.firstReset) - now() : 0;
    // the figure used up, a window with some left is said beside it: Kiro's
    // trial credits after its month, which the accounts go on on
    const more = to100(top.used) >= 100 ? shares.filter((w) => !same(w) && to100(w.used) < 100) : [];
    // and the plan's other windows in a short run after it, one used up
    // named with when it is back, as the groups page says them (chen)
    const others = more.length ? [] : (stops.length ? stops : shares).filter((w) => !same(w));
    const gone = others.filter(usedUp);
    // the figure is the fold's status (head), the rest its windows line,
    // laid out as an account's own (winParts): one used up with when it
    // is back, the shortest first (chen on Discord: all of it beside the
    // figure ran to two lines)
    const head = said(top) + (back > 0 ? " · " + t("renews in {d}", { d: dur(back) }) : "");
    const part = (w) => {
      const at = Date.parse(w.firstReset || w.resetsAt || ""), up = usedUp(w), v = up ? t("used up") : quotaText(w);
      const r = !(at > now()) ? "" : up ? t("back in {d}", { d: dur(at - now()) }) : resetInText(new Date(at));
      return { x: w, k: winShort(w, model), v, r, tip: tipLines(winName(w) + " " + v + (r ? " · " + r : ""), w.accounts > 1 && t(w.how === "p" ? "The mean of {n} accounts on one plan" : w.how === "u" ? "Unlimited on each of {n} accounts" : "Added up over {n} accounts", { n: w.accounts }),
        w.without && t("{n} more have no data for it: left out", { n: w.without })) };
    };
    const wins = [...gone, ...more, ...others.filter((w) => !gone.includes(w))].sort((x, y) => windowHours(x) - windowHours(y)).map(part);
    return {
      head, wins, bar,
      tip: tipLines(...ws.map(line),
        t(top.how === "p" ? "The mean of {n} accounts on one plan" : top.how === "u" ? "Unlimited on each of {n} accounts" : "Added up over {n} accounts", { n: top.accounts }),
        soon && t("The first of them starts again {when}", { when: resetClock(new Date(soon)) }),
        bare && t("{n} more have none of these windows: left out", { n: bare }),
        unknown && t("{n} couldn't be read", { n: unknown })),
    };
  }
  // noData: a window's figure some accounts have no data for, as the
  // accounts' strip says it (mergeQuotas, #10123): " · 5 more have no data
  // for it: left out"
  function noData(w) { return w.without ? " · " + t("{n} more have no data for it: left out", { n: w.without }) : ""; }
  // winsOf: each of an account's windows, as the Usage page's card names
  // it, for a tooltip: "5 hours 40% used · resets in 2h"
  function winsOf(w, q) {
    return winParts(w, q).map((p) => p.text);
  }
  // winShort: a window's short name, the one every row on the page names it
  // by (5h, 7d, 7d · Opus), as a weighed row's figure and the windows line
  // under the bar do: a pool's by the pool and its span ("Gemini · 5h"),
  // a group's as the user named it, never shortened or translated (winName).
  // model: the model the row's chip names, left out of the name (modelLed)
  function winShort(x, model = "") {
    if (x.group) return x.name;
    if (x.pool && x.window) return x.pool + " · " + shortWindow(x.window);
    return shortWindow(modelLed(x.name, x, model) || x.name);
  }
  // modelLed: a window's name less the model it starts with, when the row
  // it is said on names that model already in its chip, "" else. chen on
  // Discord: WorkBuddy AI's fold of deepseek-v4.1-flash read
  // "deepseek-v4.1-flash" and then "deepseek-v4.1-flash tokens (est.) …",
  // the model twice on one row; it says "tokens (est.) …" now. A model the
  // window counts (forModels) is the row's too when the row's model is one
  // of them, so a row of its alias (deepseek-v4.1-flash-sg) is the same.
  // The groups page and the Usage page name no model
  // beside the window, and keep its whole name; so does every hover
  function modelLed(name, x, model) {
    const s = String(name || ""), sp = s.indexOf(" ");
    if (!model || sp <= 0) return "";
    const lc = (v) => String(v || "").toLowerCase(), m = lc(model), lead = lc(s.slice(0, sp));
    const counts = (k) => (x?.forModels || []).some((f) => lc(f) === k);
    if (lead !== m && !(counts(m) && counts(lead))) return "";
    return s.slice(sp + 1).replace(/^[\s·:]+/, "");
  }
  // usedShort: the short name of the window a row's figure is of
  // (Weighed.UsedWindow), less the model its chip names: the card's
  // window of that name says which models it counts
  function usedShort(w, model) {
    const x = model ? (cardOf(w)?.windows || []).find((y) => y.name === w.usedWindow) : null;
    return shortWindow(modelLed(w.usedWindow, x, model) || w.usedWindow);
  }
  // winLine: one window of a card in parts: its short name (k), what is
  // used (v), when it resets (r); line as a row says it ("7d 40%
  // used · resets in 2h"; Yi_timeL on X: a remote's ChatGPT said "7 天"
  // under a Claude that said "7d"), text and tip by its whole name, for
  // hover
  function winLine(x, model = "") {
    const at = x.resetsAt ? new Date(x.resetsAt) : null, v = quotaText(x), k = winShort(x, model), r = at ? resetInText(at) : "";
    return { x, k, v, r, line: k + " " + v + (r ? " · " + r : ""),
      text: winName(x) + " " + v + (r ? " · " + r : ""),
      tip: winName(x) + " " + v + (at ? " · " + resetText(at) : "") };
  }
  // q: the card, cardOf(w) unless a seat's (seatCard);
  // model: the one the row's chip names (winShort)
  function winParts(w, q = cardOf(w), model = "") {
    return q ? (familyWindows(q.windows) || []).map((x) => ({ ...winLine(x, model), q })) : [];
  }
  // paceAt: the Usage and Providers pages' tick of how much of a window's
  // time has gone by (app.js elapsedMark, fysly on X) on one of the
  // page's bars, so what is used reads against an even pace (LongC24 on
  // Discord). Kept to a step of the bar: the list is drawn again each
  // second and a row the same as before is kept (patch), and a stage
  // bar is set in place; a tick moved by a hair would draw them anew.
  // None for a window whose start isn't known, as there
  function paceAt(track, w, step) {
    const g = w ? quotaElapsed(w) : null;
    let m = track.querySelector(":scope > .q-elapsed");
    if (g == null) { m?.remove(); track.classList.remove("elapsed"); return; }
    if (!m) { elapsedMark(track, w); m = track.querySelector(":scope > .q-elapsed"); }
    const e = String(+(Math.round(g / step) * step).toFixed(1));
    if (m && m.style.getPropertyValue("--e") !== e) m.style.setProperty("--e", e);
  }
  // winBar: with two or more windows, each has a bar, not only
  // the window the row's bar is (LongC24 on Discord: a ChatGPT Plus
  // seat's week had a bar, its 5 hours only words)
  function winBar(x) {
    const b = el("span", "wb quota-track" + (to100(x.used) >= 90 ? " full" : "")), fi = el("i");
    fi.style.width = quotaFill(x) + "%";
    b.append(fi);
    return b;
  }

  // remoteWinsOf: the windows of the accounts signed in on another
  // computer's magpie (a Remote magpie provider, joined over the network),
  // as the Usage page has read them from there: its cards are app.js's
  // quotas with `from`, their provider id the remote's, a slash, and the
  // card's. The computer that holds the account tells its usage, and the
  // row says which account when the remote has more than one. A model is
  // told the cards of the provider serving it there, by its id's path as
  // routing weighs it (RemoteSeat): "codex/gpt-6.2-sol" ChatGPT's,
  // "relay/strata/m" relay/strata's, else relay's; any subscription,
  // plan or key with windows, a Gemini's, a Kimi's or a GLM's as well as
  // Claude's (Yi_timeL on X: a ChatGPT row said "one key"). A model with
  // no path goes by its name. A remote whose read failed says it is
  // unknown, never 0 or nothing.
  const REMOTE_FAMILY = [[/^claude/i, "claude"], [/^(gpt|codex|o\d)/i, "codex"]];
  function remoteFamily(w, mine) {
    const m = String(w.model || "");
    let i = m.lastIndexOf("/");
    if (i <= 0) {
      const fam = REMOTE_FAMILY.find(([re]) => re.test(m))?.[1];
      return fam ? w.provider + "/" + fam : "";
    }
    const own = w.provider + "/" + m.slice(0, i);
    for (; i > 0; i = m.lastIndexOf("/", i - 1)) {
      const id = w.provider + "/" + m.slice(0, i);
      if (mine.some((q) => q.provider === id)) return id;
    }
    return own;
  }
  function remoteWinsOf(w, model = "") {
    if (w.preset !== "remote-magpie" || w.kind === "account" || !Array.isArray(quotas)) return [];
    const mine = quotas.filter((q) => q.from && (q.provider === w.provider || q.provider.startsWith(w.provider + "/")));
    const fam = remoteFamily(w, mine), ofFam = (q) => q.provider !== w.provider && (fam ? q.provider === fam : q.kind === "subscription");
    const cards = mine.filter((q) => ofFam(q) && !q.error && q.windows?.length);
    if (!cards.length) {
      // the remote's own card, saying why nothing was read from it, or
      // the account's card there saying its read failed (Usage shows it)
      const bad = mine.find((q) => q.provider === w.provider && q.error)
        || mine.find((q) => ofFam(q) && q.error);
      return bad ? [{ text: t("Allowance unavailable — hover for why"), title: bad.error }] : [];
    }
    const out = [];
    for (const q of cards) {
      const who = cards.length > 1 && q.user ? quotaShown(q).text + ": " : "";
      for (const x of familyWindows(q.windows) || []) {
        const p = winLine(x, model);
        out.push({ text: who + p.line, tip: who + p.text });
      }
    }
    return out;
  }

  // renderAll redraws once a frame, however many trace updates and plays
  // asked for it in between (#308), and not at all while nobody sees the
  // page: coming back into sight redraws it (see resume). A draw the
  // gateway's answers ask for (paced) waits, after one that took long,
  // twice as long as it took, so they never take more than a third of the
  // page's time: with many accounts open and requests several a second,
  // every frame drew the whole page again, and scrolling it stuttered
  // (@shittosurunano on X). Any other draw (the reader's, a quota come
  // in) is the next frame's, a paced one waiting included.
  let drawing = 0, painting = 0, pacing = 0, drawnAt = -1e9, drawCost = 0;
  // settling: the draw that brings the page back in sight is on its way, and
  // the wires are to be drawn as they are, not glided to from what they
  // were out of sight (#9455). settleDone ends it, whatever became of that
  // draw.
  let settling = false;
  const settleDone = () => { settling = false; wires.classList.remove("settle"); };
  function renderAll(paced) {
    if (drawing) return;
    const wait = paced ? Math.min(250, drawnAt + 3 * drawCost - performance.now()) : 0;
    if (wait > 8) { if (!pacing) pacing = setTimeout(() => { pacing = 0; renderAll(); }, wait); return; }
    clearTimeout(pacing); pacing = 0;
    drawing = requestAnimationFrame(drawAll);
  }
  // paintNumbers: a reply's running numbers, in its row and on the stage,
  // once a frame; a whole draw on its way paints them too
  function paintNumbers() {
    if (painting || drawing) return;
    painting = requestAnimationFrame(() => {
      painting = 0;
      if (drawing || !shown()) return;
      render();
      // a row holds its route as last drawn: the one sent since, numbers
      // and all, is the one painted (and picked, clicked)
      if (!day) for (const [id, x] of reqRows) { const r = routes.get(id); if (r && x.r && !x.r.done) x.r = r; }
      livePaint();
    });
  }
  function drawAll() {
    drawing = 0;
    if (!shown()) { settleDone(); return; }
    const t0 = performance.now();
    render(); renderLog(); renderHist();
    drawnAt = performance.now();
    drawCost = drawnAt - t0;
    // resume()'s draw is done. The class stays on through this frame — it is
    // what the frame's own style is worked out with — and comes off in the
    // next one, by which the wires are already drawn as they are and only
    // their next change glides.
    if (settling) requestAnimationFrame(settleDone);
  }
  const newest = () => (day ? past : [...routes.values()]).filter(matchesPurpose).reduce((a, b) => (!a || b.id > a.id ? b : a), null);
  // told: the request the live card tells of. Following the newest, with
  // several agents or conversations sending at once, the card jumped from
  // one to the next on every update, and to "not routed yet" for each new
  // one (qiang2040 on Discord: "狂闪"). It stays on the request it tells
  // of until that one is done, and a newer one routing hasn't picked for
  // yet doesn't take it from one that was routed.
  function told() {
    const n = newest(), c = cur && !day && routes.get(cur.id);
    if (!c || !n || c.id === n.id || !matchesPurpose(c)) return n;
    if (!c.done) return c;
    return n.done || n.tries.length || !c.tries.length ? n : c;
  }

  // ---------- playing a request ----------

  const flying = new Map(); // packet → { id: the row it is at, agent }

  // The hub's logo, with its beak at the edge of the 4.5px packet.
  const FLIER = '<g class="rt-lift"><g transform="translate(-4.6 0) scale(.42) translate(-43.6 -12.3)">'
    + '<path class="wing far" d="M21 19Q12 10 2 27Q16 29 21 19Z"/>'
    + '<ellipse class="belly" cx="25" cy="25.6" rx="15.8" ry="13.3"/>'
    + '<use class="body" href="#bird"/>'
    + '<path d="M9 27C15 13 28 12 27.3 19.5Q26 23 9 27Z"/>'
    + '<g class="wing near"><path d="M27.7 19.2C27 12 14 12 4.5 29Q7 28 10 28L6 31Q22 30 27.7 19.2Z"/>'
    + '<path class="bar" d="M10.3 25.6C16 16 27 14 26.3 19Q25 22 10.3 25.6Z"/></g>'
    + "</g></g>";

  // While the reader scrolls, the magpies are tucked away (not drawn,
  // their wings still) and fly on with their dots once the scroll stops:
  // with dozens of requests under way, each one's magpie beat its wings in
  // every frame, and scrolling through the accounts the page stuttered
  // and flashed (@shittosurunano on X: 喜鹊飞出的时候 页面来回闪烁). A
  // request made then gets its magpie all the same: left out, two in three
  // requests made while scrolling never got one (unscientific-9 on
  // Discord: 发出了请求但是没有喜鹊飞出). Tucking only the ones made during
  // the scroll left the ones already up drawn, three times as many with
  // every request given one, and in Edge on Windows the frames over 33ms
  // while scrolling went from 16 and 39 to 127 and 116 (of ~870).
  // With the sky full, the newest request's magpie flies all the same,
  // and the one longest in the air lets go of its dot and flies off: left
  // out, the newest went without, and with requests coming every 90ms
  // the magpies looked to vanish at random (unscientific-9 on Discord).
  // One flying off has let go: it isn't counted.
  const ALOFT = 8, STAGE = 24, SCROLLED = 300;
  const aloft = new Set(); // the magpies carrying, the oldest first
  const leaving = new Set();
  function bird(kind) {
    if (!shown()) return null;
    for (const b of aloft) if (!b.isConnected) aloft.delete(b);
    if (aloft.size >= ALOFT) away(aloft.values().next().value, true);
    // A burst can fill the stage before the oldest fade's timer runs.
    if (aloft.size + leaving.size >= STAGE) {
      const old = leaving.values().next().value;
      leaving.delete(old);
      old.remove();
    }
    const g = document.createElementNS(NS, "g");
    // with motion reduced the magpie doesn't fly or beat its wings: it fades
    // in where the dot is put and fades out (routing.css .calm)
    g.setAttribute("class", "rt-flier " + kind + (still() ? " calm" : ""));
    g.innerHTML = FLIER;
    sky.appendChild(g);
    aloft.add(g);
    return g;
  }
  // tuck hides the magpies as a scroll starts; untuck draws them again
  // once it has stopped for SCROLLED
  let untuckAt = 0;
  function tuck() {
    if (untuckAt) return;
    sky.classList.add("tucked");
    untuckAt = setTimeout(untuck, SCROLLED);
  }
  function untuck() {
    const left = SCROLLED - (performance.now() - scrollAt);
    if (left > 0) { untuckAt = setTimeout(untuck, left); return; }
    untuckAt = 0;
    sky.classList.remove("tucked");
  }
  // off it goes, up and away, once it has let go of the dot
  // (now: making room for a newer one, it goes at once)
  function away(b, now) {
    if (!b || b._off) return; // on its way already
    b._off = true;
    aloft.delete(b);
    if (!b.isConnected) return;
    leaving.add(b);
    // a calm one has been put down, not flown: it stays a while to be seen
    // one not kept is away at once: with its class a frame late, a frame
    // could show more than ALOFT carrying, the ones let go among them
    const wait = b.classList.contains("calm") && !now ? 700 : 0;
    if (wait) setTimeout(() => b.classList.add("away"), wait);
    else b.classList.add("away");
    setTimeout(() => { leaving.delete(b); b.remove(); }, wait + 450);
  }
  function packet() {
    const dot = document.createElementNS(NS, "circle");
    dot.setAttribute("r", 4.5);
    dot.setAttribute("class", "pkt");
    dot.setAttribute("visibility", "hidden"); // until a flight puts it somewhere
    sky.appendChild(dot);
    return dot;
  }

  // play: one magpie carries the request from the agent through magpie to
  // who routing put first, and lets it go there while it answers; another
  // picks up the answer and brings it back — a failure only as far as
  // magpie, where the first takes the request on to the next.
  async function play(id, synced) {
    const routes = src(); // a replay's, if it is one
    let r = routes.get(id);
    const g = gen;
    if (!r) { if (playing.get(id) === g) playing.delete(id); return; } // let go of already
    playing.set(id, g);
    // live, it flies, and the card stays on the request it tells of
    cur = rp ? r : told() || r;
    if (!synced) sync();
    if (cur.id === r.id) {
      say(toldOf(r, affWhy(r, true) || firstWhy(r)));
      const aside = asides(r).find((s) => s);
      if (aside) say(toldOf(r, aside), true);
    }
    renderAll(true);
    const who = srcOf(r);
    let A = agents.get(who);
    // an agent past the stage's four (staged) isn't drawn: its request is
    // listed, not flown
    if (!A) {
      if (playing.get(id) === g) playing.delete(id);
      return;
    }
    const dot = packet();
    dot.style.setProperty("--agent", hueOf(srcOf(r)));
    // from: where in magpie the dot is, once it is — the way it came in
    let carrier = bird("req"), from = null, back = null;
    // rt: the route as the gateway has it now — or, dropped from what it
    // keeps, as it was last, over
    const rt = () => routes.get(id) || { ...r, done: true, tries: r.tries.map((x) => ({ ...x, done: true })) };
    // the agent's node, the seat's row and the wires to them as the stage
    // has them now: one built again (a request picked) has new ones
    const agentNow = () => agents.get(who) || A;
    const legsIn = () => { const a = agents.get(who); return a ? [{ p: a.wire }] : []; };
    const wiresNow = (seat) => { const w = shownRow(seat); return w ? wiresTo(w) : []; };
    try {
      tick(A.node);
      if (!r.tries.length) { // routing hasn't picked yet: to MegaPie, to wait there
        await fly(dot, carrier, [{ p: A.wire }], 620);
        rest(dot, legsIn);
        from = () => { const a = agents.get(who); return a ? tip(a.wire, true)() : null; };
        tick(hub);
      }
      for (let i = 0; g === gen; ) {
        r = rt();
        if (!routes.has(id)) break;
        A = agentNow();
        if (i >= r.tries.length) {
          if (r.done) break;
          await until(() => g !== gen || rt().tries.length > i || rt().done);
          continue;
        }
        const seat = tryseat(r, r.tries[i]);
        let row = shownRow(seat); // a folded key's fold
        if (!row) { i++; continue; }
        flying.set(dot, { id: seat, agent: srcOf(r) });
        if (!carrier) carrier = bird("req");
        if (from) tick(hub);
        const ws = wiresTo(row);
        const out = [via(from || tip(A.wire, true), tip(ws[0], false)), ...ws.map((p) => ({ p }))];
        await fly(dot, carrier, from ? out : [{ p: A.wire }, ...out], from ? 900 : 1400);
        if (g !== gen) break;
        // let go at the account: it waits there while it answers
        away(carrier);
        carrier = null;
        dot.classList.add("held");
        heldG.appendChild(dot);
        holds.add(dot);
        rest(dot, () => wiresNow(seat).map((p) => ({ p })));
        slowMove();
        await until(() => g !== gen || rt().tries[i].done);
        holds.delete(dot);
        sky.appendChild(dot);
        if (g !== gen) break;
        r = rt();
        if (!routes.has(id)) break;
        const tr = r.tries[i];
        dot.classList.remove("held");
        row = shownRow(seat) || row;
        A = agentNow();
        if (tryOk(tr)) {
          // the reply's tokens are counted once the route is done
          await until(() => g !== gen || rt().done);
          if (g !== gen) break;
          r = rt();
          say(answered(r, i), true);
          renderAll(true);
          dot.classList.add("back");
          dot.setAttribute("r", 4);
          back = bird("res");
          row = shownRow(seat) || row; A = agentNow();
          await fly(dot, back, home(row, A), 1400);
          flying.delete(dot);
          away(back);
          tick(A.node);
          break;
        }
        // the tag stands over the row's top edge, so the row is drawn whole
        // (lift, routing.css) while it shows and as it fades: the shake's
        // .hit ends at .45s, and with it the tag's top was cut for the rest
        // of its 1.8s (yuancjun on Discord). A failure again on the row
        // starts the 1.8s over
        rerun(row.li, "hit", "rthit"); row.li.classList.add("tagged", "lift");
        row.tg.textContent = `${tr.status} · ${failWord(tr.fail, tr.rest)}`;
        clearTimeout(tagFor.get(row.li));
        tagFor.set(row.li, setTimeout(() => {
          row.li.classList.remove("tagged");
          tagFor.set(row.li, setTimeout(() => { if (!unlift) return row.li.classList.remove("lift"); unlift.unobserve(row.li); unlift.observe(row.li); }, 300));
        }, 1800));
        say(toldOf(r, tryWhy(r, i), tried(r, r.tries[i])));
        renderAll(true);
        dot.classList.add("back", "err");
        back = bird("res");
        if (!tr.rest && !tr.credits && (!tr.again || tr.gone)) { // that was the answer: the agent gets the error, or has gone
          await fly(dot, back, home(row, A), 1350);
          flying.delete(dot);
          away(back);
          tick(A.node);
          break;
        }
        // back to magpie, which hands the request on to the next: it waits
        // there for it, a minute when the try is put off that long
        await fly(dot, back, [...wiresTo(row)].reverse().map((p) => ({ p, rev: true })), 620);
        flying.delete(dot);
        away(back);
        dot.classList.remove("back", "err");
        rest(dot, () => [...wiresNow(seat)].reverse().map((p) => ({ p, rev: true })));
        from = () => { const w = wiresNow(seat)[0]; return w ? tip(w, false, true)() : null; };
        i++;
      }
    } finally { // however it ended, nothing of it stays behind
      away(carrier);
      away(back);
      flying.delete(dot);
      holds.delete(dot);
      rests.delete(dot);
      dot.remove();
      if (playing.get(id) === g) playing.delete(id);
      renderAll(true);
    }
  }

  // home: from an account back through magpie to the agent
  const home = (row, A) => {
    const ws = wiresTo(row);
    return [...[...ws].reverse().map((p) => ({ p, rev: true })), via(tip(ws[0], false, true), tip(A.wire, true, true)), { p: A.wire, rev: true }];
  };

  // stopPlays ends whatever is flying: each play sees its gen gone and
  // clears up after itself
  function stopPlays() {
    gen++; flying.clear(); holds.clear(); rests.clear(); playing.clear();
    aloft.clear(); leaving.clear();
    for (const p of sky.querySelectorAll(".pkt, .rt-flier")) p.remove();
    wake();
  }

  // ---------- replay ----------

  // replay plays kept requests again as they happened, from the trace the
  // gateway kept: each at its time, each try as long as it took, and the
  // stage — every agent, account, rest and sentence — as it was then. A
  // wait longer than GAP is cut to GAP, so a minute's answer or a quiet
  // hour doesn't hold it up; the clock over the stage still tells the time
  // it is replaying, running fast through what was cut.
  const GAP = 1800, LEAD = 500;
  const ends = (r) => Math.max(at(r.time) + (r.ms || 0), ...r.tries.map((tr) => at(tr.start) + (tr.ms || 0)));
  function replay(list, back) {
    list = list.filter((r) => r.done).sort((a, b) => a.id - b.id);
    if (!list.length) return;
    const all = [];
    for (const r of list) { all.push(at(r.time), ends(r)); for (const tr of r.tries) all.push(at(tr.start), at(tr.start) + (tr.ms || 0)); }
    const ts = [...new Set(all)].sort((a, b) => a - b), vs = [];
    let v = 0;
    ts.forEach((x, i) => { if (i) v += Math.min(x - ts[i - 1], GAP); vs.push(v); });
    const vOf = (x) => vs[ts.indexOf(x)];
    const plan = list.map((r, i) => ({ r, n: i + 1, s: vOf(at(r.time)), e: vOf(ends(r)),
      tries: r.tries.map((tr) => ({ s: vOf(at(tr.start)), e: vOf(at(tr.start) + (tr.ms || 0)) })) }));
    const speed = rp?.speed || 1;
    rp = null; // the old one, if one was playing, stops here
    stopPlays();
    pinned = null;
    rp = { routes: new Map(), plan, ts, vs, v: -LEAD, total: v, speed, back: back || null, t: performance.now(), real: ts[0] - LEAD };
    rTrack.replaceChildren(rHead, ...plan.map((g) => {
      const m = el("i", "rp-mark");
      m.style.left = (g.s / (v || 1)) * 100 + "%";
      m.style.setProperty("--agent", hueOf(srcOf(g.r)));
      m.title = `${clock(g.r.time)} · ${callerName(g.r)} · ${g.r.model}`;
      g.mark = m;
      return m;
    }));
    rbar.hidden = false;
    renderAll();
    requestAnimationFrame(step);
  }
  // ghost is a request as it was v into the replay
  function ghost(g, v) {
    const tries = [];
    g.r.tries.forEach((tr, i) => {
      const x = g.tries[i];
      if (x.s <= v) tries.push(x.e <= v ? tr : { ...tr, done: false, status: 0, rest: null, again: false });
    });
    return { ...g.r, tries, done: g.e <= v };
  }
  // realAt is the time it was v into the replay, and how much faster than
  // time it runs there
  function realAt(p, v) {
    const { ts, vs } = p;
    if (v <= 0) return [ts[0] + v, 1];
    for (let k = 1; k < ts.length; k++) {
      if (v > vs[k]) continue;
      const dv = vs[k] - vs[k - 1], dt = ts[k] - ts[k - 1];
      return [dv ? ts[k - 1] + (v - vs[k - 1]) * dt / dv : ts[k], dv ? dt / dv : 1];
    }
    return [ts[ts.length - 1], 1];
  }
  const same = (a, b) => a.done === b.done && a.tries.length === b.tries.length && a.tries.every((x, i) => x.done === b.tries[i].done);
  function step(ts) {
    const p = rp;
    if (!p) return;
    p.v += Math.min(ts - p.t, 250) * p.speed; // a replay out of sight waits
    p.t = ts;
    let fast;
    [p.real, fast] = realAt(p, p.v);
    let moved = false;
    for (const g of p.plan) {
      if (g.s > p.v) continue;
      const was = p.routes.get(g.r.id), is = ghost(g, p.v);
      if (was && same(was, is)) continue;
      p.routes.set(g.r.id, is);
      moved = true;
      if (!was) play(g.r.id);
    }
    wake();
    // as the gateway's own trace would: a try begun or ended shows at once
    if (moved) { if (cur && p.routes.has(cur.id)) cur = p.routes.get(cur.id); renderAll(); }
    replayBar(p, fast);
    if (p.v > p.total && !playing.size) { endReplay(); return; }
    requestAnimationFrame(step);
  }
  function replayBar(p, fast) {
    const d = new Date(p.real);
    rClock.textContent = d.toLocaleTimeString(intlLang(), { hour: "2-digit", minute: "2-digit", second: "2-digit", ...hourClock() }) + "." + Math.floor(d.getMilliseconds() / 100);
    const day = d.toDateString() === new Date().toDateString() ? t("today") : d.toLocaleDateString(intlLang(), { weekday: "short", month: "short", day: "numeric" });
    setText(rDay, day);
    // a quiet stretch cut short: the clock runs fast through it, whatever
    // the speed picked
    const skip = fast > 1.5 ? t("skipping a quiet stretch · clock {n}×", { n: Math.round(fast) }) : "";
    // written only when it changes: WebKit sends no click to a button whose
    // text was replaced between the press and the release, and this runs
    // every frame, so Stop and the speed did nothing when clicked
    setText(rSkip, skip);
    setText(rSpeed, t("{n}× speed", { n: p.speed }));
    setText(rStop, t("Stop replay"));
    setText(rTop.firstChild, t("Replaying"));
    rHead.style.left = Math.max(0, Math.min(100, (p.v / (p.total || 1)) * 100)) + "%";
    // the requests in flight at this moment of the replay, else the last one
    const on = p.plan.filter((g) => playing.has(g.r.id) || (p.routes.has(g.r.id) && !p.routes.get(g.r.id).done));
    const shown_ = on.length ? on : p.plan.filter((g) => p.routes.has(g.r.id)).slice(-1);
    for (const g of p.plan) g.mark.classList.toggle("on", on.includes(g));
    const key = shown_.map((g) => g.r.id + ":" + p.routes.get(g.r.id)?.tries.length + ":" + p.routes.get(g.r.id)?.done + ":" + hueOf(srcOf(g.r))).join(",") + (shown_.length ? "" : "-");
    if (rWhat.dataset.key === key) return;
    rWhat.dataset.key = key;
    rWhat.replaceChildren(...(shown_.length ? shown_.map((g) => {
      const r = p.routes.get(g.r.id) || g.r, row = el("div", "rp-req" + (on.includes(g) ? " on" : ""));
      const sw = el("i", "ag");
      sw.style.setProperty("--agent", hueOf(srcOf(r)));
      const [said] = outcome(r);
      row.append(el("span", "rp-n", t("request {i} of {n}", { i: g.n, n: p.plan.length })), sw,
        el("b", "", whoText(r, computerOf(r))), el("code", "mdl", r.model), ...rowTags(r), el("span", "rp-to", "→ " + said),
        el("span", "rp-at", t("sent {time}", { time: new Date(r.time).toLocaleTimeString(intlLang(), { hour: "2-digit", minute: "2-digit", second: "2-digit", ...hourClock() }) })));
      row.onclick = () => { cur = r; renderLog(); };
      return row;
    }) : [el("span", "rp-wait", t("starting…"))]));
  }
  // seek plays the replay on from where on its track was clicked
  function seek(frac) {
    const p = rp;
    if (!p) return;
    const v = Math.max(0, Math.min(1, frac)) * p.total;
    stopPlays(); // the flights end; the replay goes on
    p.v = v; p.t = performance.now(); p.routes.clear();
    for (const g of p.plan) if (g.s <= v) p.routes.set(g.r.id, ghost(g, v));
    // one in flight there flies on from where it was; the rest are done
    for (const g of p.plan) if (p.routes.has(g.r.id) && !p.routes.get(g.r.id).done) play(g.r.id);
    const last = [...p.routes.values()].pop();
    if (last) { cur = last; sync(true); }
    rWhat.dataset.key = "";
    renderAll();
  }
  function endReplay(stop) {
    const p = rp;
    if (!p) return;
    rp = null;
    rbar.hidden = true;
    if (stop) stopPlays();
    const b = p.back && (routes.get(p.back.id) || (day && past.find((x) => x.id === p.back.id)));
    pinned = b || null;
    cur = b || newest();
    if (cur) { sync(true); renderAll(); }
    else empty();
  }
  rSpeed.onclick = () => { if (rp) { rp.speed = rp.speed >= 8 ? 1 : rp.speed * 2; replayBar(rp, 1); } };
  rStop.onclick = () => endReplay(true);
  rTrack.onclick = (e) => { const b = rTrack.getBoundingClientRect(); seek((e.clientX - b.left) / b.width); };

  // ---------- the loop ----------

  // pose puts a flight's dot e of the way along, and its magpie with it,
  // heading the way it flies — turned about to fly left, tilted no more
  // than a bird banks
  function pose(tr, e) {
    for (const l of tr.legs) if (l.j) l.j();
    const lens = tr.legs.map((l) => pathLength(l.p));
    const total = lens.reduce((a, b) => a + b, 0);
    const point = (d) => {
      d = Math.max(0, Math.min(total, d));
      let i = 0;
      // a leg not laid out has nowhere to be on: passed over
      while (i < lens.length - 1 && (d > lens[i] || !lens[i])) { d -= lens[i]; i++; }
      const l = tr.legs[i];
      return pointAt(l.p, l.rev ? lens[i] - d : d);
    };
    // nowhere to be (its wires gone from the stage, or not laid out yet):
    // not drawn, rather than left where they were
    if (!total) {
      setAttr(tr.dot, "visibility", "hidden");
      if (tr.bird) setAttr(tr.bird, "visibility", "hidden");
      return;
    }
    // every wire ends at a card, and the sky is under the cards: a flight
    // starts and ends a dot clear of them, so a dot held at its seat or
    // waiting at magpie is seen whole
    const edge = Math.min(6, total / 4), d = edge + e * (total - 2 * edge), pt = point(d);
    setAttr(tr.dot, "cx", String(pt.x));
    setAttr(tr.dot, "cy", String(pt.y));
    tr.dot.removeAttribute("visibility");
    const b = tr.bird;
    if (!b) return;
    b.removeAttribute("visibility");
    const p0 = point(d - 3), p1 = point(d + 3);
    let vx = p1.x - p0.x, vy = p1.y - p0.y;
    if (Math.abs(vx) + Math.abs(vy) < .01) { vx = b._vx ?? (tr.legs[0].rev ? -1 : 1); vy = 0; }
    b._vx = vx;
    const aim = Math.max(-24, Math.min(24, Math.atan2(vy, Math.abs(vx)) * 180 / Math.PI));
    b._a = b._a === undefined || b._flip !== (vx < 0) ? aim : b._a + (aim - b._a) * .12;
    b._flip = vx < 0;
    b.setAttribute("transform", `translate(${pt.x.toFixed(1)} ${pt.y.toFixed(1)}) scale(${b._flip ? -1 : 1} 1) rotate(${b._a.toFixed(1)})`);
  }

  // resume: the page back in sight — another tab left, the window shown
  // again, or frames not drawn for a while (a hidden or covered window
  // draws none, and may not say it is hidden). What was flying then is
  // stale: it ends, the stage is drawn as it is now, and only the requests
  // still under way fly (#302).
  const LIVE = 4;
  const underWay = () => pinned || day ? [] : [...src().values()].filter((r) => !r.done && matchesPurpose(r)).sort((a, b) => a.id - b.id).slice(-LIVE);
  function resume() {
    stopPlays();
    if (!loaded) return;
    if (!pinned && !rp) cur = told();
    // The wires are drawn as they are now, not as they were when the page
    // went out of sight. A wire's rest ends by its time alone and render()
    // runs only in sight, so a rest that ran out meanwhile took its wire's
    // .45 away in the very draw that showed the page again: the wire was
    // painted faded and glided up to full, as if routing had just lit it
    // (#9455: a group's edge faint, then more visible, on each switch to
    // Routing). This draw sets no transition (routing.css .settle) and the
    // class is off again once it is drawn (drawAll), so a change made while
    // the page is in sight still glides.
    settling = true;
    wires.classList.add("settle");
    if (cur) sync("back");
    else empty();
    for (const r of underWay()) play(r.id);
    renderAll();
  }
  // the loop runs only while the page is the one in sight: out of sight it
  // is not scheduled at all, so a hidden Routing page — the window hidden,
  // another view picked, another tab open — asks for no frames forever
  // (#302's other half). Shown again, start() resumes it, and resume()
  // draws the page as it is now. The requests that came meanwhile are
  // listed by the poll, which never stops. In sight, it runs only while
  // the stage is busy, and kick() wakes it (#2827).
  function frame(ts) {
    ticking = 0;
    const vis = shown();
    if (vis && (!seen || ts - lastFrame > 1000)) resume();
    seen = vis;
    lastFrame = ts;
    if (vis) {
      const now_ = trips; trips = [];
      for (const tr of now_) {
        if (tr.g !== gen) { tr.res(); continue; }
        const k = tr.ms ? Math.min(1, Math.max(0, (ts - tr.t0) / tr.ms)) : 1;
        // the sky tucked away while the page scrolls: nothing is drawn, so
        // nothing is measured along the wires either; it flies on in time
        // and is posed where it is by then once the page stops
        if (untuckAt && k < 1) { trips.push(tr); continue; }
        try {
          pose(tr, (1 - Math.cos(Math.PI * k)) / 2); // eased in and out, as a bird glides to land
        } catch { tr.res(); continue; } // one that can't be flown ends, and the rest fly on
        if (k >= 1) tr.res(); else trips.push(tr);
      }
      // rows sliding: the wires follow them by slid(); once they are all
      // where they go, laid out once more for real
      if (slides.size) {
        sliding = true;
        layout(true);
      } else if (sliding) { sliding = false; layout(); }
      if (capQ.length && ts - capAt > capGap()) show(capQ.shift());
    } else pause();
    if (vis && !ticking) {
      if (moving()) ticking = requestAnimationFrame(frame);
      else if (capQ.length) capLater();
    }
  }
  function pause() {
    if (ticking) cancelAnimationFrame(ticking);
    ticking = 0;
    clearTimeout(capTimer); capTimer = 0;
    seen = false;
    endReplay(true);
    leftPick();
    for (const tr of trips) tr.res();
    trips = [];
    // a slide out of sight is over: resume() lays the rows out as they are
    for (const s of [...slides.values()]) s.a.finish();
    slides.clear();
    sliding = false;
    wake();
    if (capQ.length) { show(capQ[capQ.length - 1]); capQ = []; }
  }
  // Visibility events can arrive after the browser has suspended frames, so
  // finish hidden work here too. The first visible frame alone owns resume.
  function start() {
    slowMove();
    const waking = !!sightWait; // the poll waited: it reads what came meanwhile
    inSightAgain();
    countdown();
    if (!shown()) { pause(); return; }
    loadCallerKeys();
    backToPick(!waking);
    kick();
  }
  // A pick holds the stage while the reader is with it (and #1389 lets it
  // go once it has left the list). Gone from the page — another app,
  // another page, the window hidden — and back to requests that came
  // meanwhile, the reader comes back to live, not to a pick they may well
  // have forgotten: a 16:36 request the agent had canceled held the stage
  // at 17:09 while the list under it filled with newer ones (未寒 on
  // Discord, 10-28). Back to none, the pick stays.
  let awayAt = 0, blurred = false; // the newest request when the reader left a pick; 0 while with it
  function leftPick() {
    if (pinned && !day && !rp && !awayAt) awayAt = newest()?.id || 1;
  }
  // backToPick: the reader is back; done, it was the last word on this
  // time away (the poll may still be reading what came meanwhile)
  function backToPick(done) {
    if (!awayAt || blurred || !shown() || !loaded) return;
    const was = awayAt;
    if (done) awayAt = 0;
    if (!pinned || day || rp || !((newest()?.id || 0) > was)) return;
    awayAt = 0;
    pinned = null;
    followListed();
  }
  // in sight again: the view picked, the window shown, another tab left,
  // the window covered and drawing frames once more
  new MutationObserver(start).observe($("#view-routing"), { attributes: true, attributeFilter: ["hidden"] });
  document.addEventListener("visibilitychange", start);
  window.addEventListener("blur", () => { blurred = true; leftPick(); });
  window.addEventListener("focus", () => { blurred = false; start(); });
  // countdowns tick once a second, only while the page is in sight: a
  // tick with nothing to draw wakes the web content process all the same
  // (#3185), so out of sight there is none until start() sees it again
  let second = 0;
  function countdown() {
    if (!shown()) { clearInterval(second); second = 0; return; }
    second ||= setInterval(() => { if (!shown()) return countdown(); if (!pinned && loaded && cur) sync(); render(); livePaint(); }, 1000);
  }
  countdown();

  function offline(msg) {
    off.textContent = msg;
    off.hidden = !msg;
    for (const e of [top, stage, foot, log]) e.hidden = !!msg;
    more.hidden = !!msg;
  }

  function empty() {
    if (!shown()) return; // resume() empties it in sight, as sync
    offline("");
    what.replaceChildren(el("b", "", t(purpose.length || day ? "No requests match these filters." : "Waiting for a request")));
    mode.textContent = t("Send one from any agent routed through MegaPie and it plays here as it happens: who routing put first and why, each try, and what each answered.");
    for (const a of agents.values()) a.wire.remove();
    agents.clear();
    const a = agentNode("");
    a.ic.replaceChildren(icon("generic"));
    a.name.textContent = t("your agent");
    a.sub.textContent = "";
    srcs.replaceChildren(a.node);
    for (const row of rows.values()) row.wire.remove();
    rows = new Map();
    for (const s of subs.values()) s.wire.remove();
    subs.clear();
    for (const f of folds.values()) f.wire.remove();
    folds.clear();
    builtFrom = [];
    chip.hidden = true;
    headOf = null;
    hubText();
    win = null; laid = []; gapOf = new Map();
    list.replaceChildren(el("li", "idle", t(purpose.length || day ? "No requests match these filters." : "No request yet")));
    // the mode line above already says what plays here; a caption saying
    // it again was one more line to read (yujezhang on X, 11-10)
    capQ = [];
    cap.textContent = ""; cap.removeAttribute("title");
    log.hidden = true;
    renderHist(); // none live, but the days the history keeps are still there to look at
    layout();
  }

  // the live dots pulse while a request is under way,
  // and rest when none is: an endless pulse repainted the head every
  // frame, which without a GPU is a renderer's whole core (#2827)
  const anyLive = () => loaded && mine && [...routes.values()].some((r) => !r.done);
  function liveDots() {
    const on = anyLive();
    for (const d of document.querySelectorAll(".rt-livedot")) d.classList.toggle("on", on);
  }

  const inSight = () => !document.hidden && shown();
  let heard = false, sightWait = null, caught = false, restSaid = "";
  function inSightAgain() {
    if (sightWait && inSight()) { const go = sightWait; sightWait = null; go(); }
  }
  async function poll() {
    for (;;) {
      if (heard && !inSight()) {
        await new Promise((r) => { sightWait = r; });
        caught = true;
      }
      try {
        const res = await fetch(`api/gateway/trace?after=${seq}${loaded ? "&wait=1" : ""}${owners === null ? "" : "&owners=" + owners}`);
        const d = await res.json();
        heard = true;
        owners = d.owners ?? null;
        noteLifted(d.lifted);
        skew = at(d.now) - Date.now();
        mine = d.mine;
        // another magpie took the gateway over (#2606): its routes and seq
        // are its own, so the page starts again from its whole trace
        const fromOther = loaded && (d.by?.pid || 0) !== (by?.pid || 0);
        by = d.by || null;
        if (fromOther) { routes.clear(); seq = 0; loaded = false; hubText(); continue; }
        hubText();
        traceTotals = d.totals || traceTotals;
        if (!mine) {
          const gw = providers?.gateway;
          offMsg = !gw?.running ? "The gateway isn't running, so nothing is routed."
            : gw.window ? "Another MegaPie serves the gateway; its routing plays live in that MegaPie's window."
            // magpie serve: its routing isn't shown anywhere
            : "The gateway is served by a MegaPie without a window (megapie serve), so its routing can't be watched. Stop it and let this MegaPie serve the gateway to see routing live.";
          offline(pinned ? "" : t(offMsg));
          loaded = false;
          liveDots();
          await new Promise((r) => setTimeout(r, 5000));
          continue;
        }
        if (d.seq < seq) routes.clear(); // the gateway started over
        // routes sent again (named by a listing come since) are not new
        const was = d.seq < seq ? 0 : seq;
        seq = d.seq;
        const first = !loaded;
        let fresh = [];
        // only the numbers of replies under way moved (liveOnly): what is
        // drawn of them is painted in place, not the page again
        const rest = JSON.stringify([d.totals ?? null, d.lifted ?? null, d.by ?? null]);
        let numbers = !first && !caught && rest === restSaid;
        restSaid = rest;
        const had = routes.size, moved = [];
        for (const r of d.routes) {
          const old = routes.get(r.id);
          if (!old && !first && r.seq > was) fresh.push(r.id);
          routes.set(r.id, whole(r));
          // numbers grown a digit or a unit (999 B, 1.0 KiB) can want their
          // column wider (shapes): the list is measured and drawn again
          if (numbers && (!liveOnly(old, r) || liveShape(old) !== liveShape(r))) moved.push(r.id);
        }
        // one heard of as under way that the gateway has let go of since
        // (finished and trimmed while the page was out of sight) is not
        // under way forever: the gateway lists every id it still keeps
        if (Array.isArray(d.ids)) {
          const kept = new Set(d.ids);
          for (const [id, r] of routes) if (!r.done && !kept.has(id)) routes.delete(id);
        }
        for (const id of [...routes.keys()].sort((a, b) => a - b).slice(0, -60)) routes.delete(id);
        // with more than 60 under way, the oldest are sent again each time
        // and let go of again here at once: neither new nor moved
        fresh = fresh.filter((id) => routes.has(id));
        if (moved.some((id) => routes.has(id))) numbers = false;
        if (routes.size !== had) numbers = false; // one gone: the list is another
        const back = caught;
        caught = false;
        loaded = true;
        offMsg = "";
        liveDots();
        // a request done is a day's count grown: heard of now and then
        if (first || (d.routes.some((r) => r.done) && performance.now() - daysAt > 15e3)) { daysAt = performance.now(); loadDays(); }
        if (first) {
          offline("");
          // the agents' names come with the app's state, which may not be here yet
          for (let i = 0; i < 30 && !state.agents.length; i++) await new Promise((res) => setTimeout(res, 100));
          // the window opened from the tray panel's Routing tab on a request
          const asked = wanted && routes.get(wanted), r = pinned || asked || newest();
          if (wanted) { wanted = 0; params.delete("req"); history.replaceState(null, "", params.size ? "?" + params : location.pathname); }
          if (asked && asked.id !== newest().id) pinned = asked;
          if (r) { cur = r; sync(true); say(toldOf(r, affWhy(r, true) || firstWhy(r))); renderAll(); } else empty();
          // the page's first frame came before the trace did, and found
          // nothing to fly: the requests under way fly now, not never
          if (seen && shown()) for (const u of underWay()) if (!playing.has(u.id)) play(u.id);
        } else {
          if (cur && routes.has(cur.id) && !rp) cur = routes.get(cur.id);
          if (pinned && routes.has(pinned.id)) pinned = routes.get(pinned.id);
          // a request picked (in the list, or the tray panel's row that
          // opened the window) goes back to live once it has left the list,
          // as a filter that leaves it out does: the stage stayed on one
          // provider's request for hours while every request since went to
          // another (#1389, Creat55)
          else if (pinned && !day) {
            pinned = null;
            cur = newest();
            if (cur) { sync(true); say(toldOf(cur, affWhy(cur, true) || firstWhy(cur))); }
          }
          // only replies' numbers moved: those numbers are painted where
          // they are shown, and nothing else is drawn again. With requests
          // under way the gateway answers with every one of them 4 times a
          // second, and the whole page drawn again for each answer grew with
          // how many were going at once (9Unscientific on X: 并发上来卡的要命)
          if (numbers && !back) { wake(); paintNumbers(); continue; }
          // back in sight to requests that came while away: live again
          if (back) backToPick(true);
          // played only in sight: coming back into it plays those still
          // under way, not all that came meanwhile (#302)
          const go = !back && !pinned && !rp && !day && shown() ? fresh.filter((id) => matchesPurpose(routes.get(id))) : [];
          // the stage once for them all (#308), and once an answer: built
          // for the card's request and again for those to fly, each of the
          // gateway's answers read and moved every row twice
          for (const id of go) playing.set(id, gen);
          let synced = false;
          if (!pinned && !rp) {
            cur = told();
            if (cur) { sync(); synced = true; }
            else empty();
          }
          if (go.length && !synced) sync();
          for (const id of go) play(id, true);
          if (back && seen && shown()) for (const u of underWay()) if (!playing.has(u.id)) play(u.id);
          wake();
          renderAll(true);
        }
      } catch {
        await new Promise((r) => setTimeout(r, 3000));
      }
    }
  }

  function hubText() {
    const g = providers?.gateway;
    // which magpie is routing, when it isn't this one (#2606): this page plays
    // that magpie's routing, and its window is the other place it shows. It
    // is named by the trace the page plays, so it goes with a takeover at once
    const who = mine && by?.serves
      ? t("{serves} (pid {pid}) is routing", { serves: by.serves, pid: by.pid }) + " · "
      : "";
    // the address the page's browser reaches it at (gwShown), as Gateway shows it
    setText(hubSub, who + ((g?.url && self.gwShown?.(g) || g?.url || "").replace(/^https?:\/\//, "") || t("gateway")));
    setAttr(hubSub, "title", who ? hubSub.textContent : ""); // whole, where the node cuts it short
  }

  // labels in the page's language, and again when it changes
  function words() {
    for (const s of stats.children) s.lastChild.textContent = t(s.dataset.label);
    hubText();
    // the caption said before, said again in these words: it was set as text
    if (loaded) { if (cur) { sync(true); renderAll(); capQ = []; say(toldOf(cur, affWhy(cur, true) || firstWhy(cur))); } else empty(); }
    renderGroups();
  }
  new MutationObserver(words).observe(document.documentElement, { attributes: true, attributeFilter: ["lang"] });
  document.addEventListener("magpie-costs-changed", () => {
    steady(renderHist);
  });

  function windowHours(w) {
    const hours = { minute: 1 / 60, hour: 1, day: 24, week: 168, month: 720 };
    const m = /^(\d+)\s*(minute|hour|day|week|month)s?\b/i.exec(w.name || "");
    if (m) return m[1] * hours[m[2].toLowerCase()];
    const k = /^(minute|hour|da(?=y|ily)|week|month)/i.exec(w.name || "")?.[1].toLowerCase();
    return k ? hours[k === "da" ? "day" : k] : Infinity;
  }
  const gsec = el("div", "rt-gsec"), gList = el("div", "list rt-groups"), pList = el("div", "list rt-pools");
  let groups = null, expanded = "", played = "", saving = false, generation = 0;
  const groupHead = el("div", "row-head"), poolHead = el("div", "row-head");
  const openedFrom = (node) => {
    if (!node) return;
    const back = el("button", "text sg-back", "‹ " + t("Routing"));
    back.onclick = async () => { if (await window.show("routing")) node.focus(); };
    groupHead.querySelector(".sg-back")?.remove();
    groupHead.prepend(back);
  };
  gsec.append(groupHead, gList, poolHead, pList);
  window.routingGroupsHome = (main) => (main?.querySelector("#rtGroups") || $("#rtGroups"))?.append(gsec);
  window.routingGroupsHome();

  const poolOf = (id) => groups?.pools?.find((p) => p.provider === id);
  const modelOf = (id) => groups?.models?.find((m) => m.id === id);
  const splitMember = (id) => [id || "", "", ""];
  const shortTokens = (n) => n >= 1e6 ? +(n / 1e6).toFixed(2) + "M" : n >= 1000 ? +(n / 1000).toFixed(1) + "K" : String(n);

  // a row replaced between a press and its release gets no click: what is
  // read meanwhile is drawn once the pointer is up. Clicked from another
  // app, the window's focus reads the groups in the middle of that press
  let pressed = null;
  gsec.addEventListener("pointerdown", () => {
    pressed = new Promise((done) => {
      const up = () => {
        window.removeEventListener("pointerup", up);
        window.removeEventListener("pointercancel", up);
        pressed = null;
        setTimeout(done); // after the click
      };
      window.addEventListener("pointerup", up);
      window.addEventListener("pointercancel", up);
    });
  });
  async function loadGroups() {
    if (featuresOff.has("groups") || saving) return;
    const v = ++generation;
    try {
      const data = await api("groups");
      await pressed;
      if (v !== generation) return;
      groups = data;
      renderGroups();
    } catch (err) { if (v === generation) statusErr(err); }
  }
  async function saveSelection(body, { pool = false, toggle } = {}) {
    if (saving) return;
    const refocus = toggle && document.activeElement === toggle;
    saving = true;
    generation++;
    gsec.inert = true;
    try {
      if (pool) {
        await api("provider/route", body);
        groups = await api("groups");
      } else {
        groups = await api("groups/save", body);
        if (toggle && !calm()) {
          const slide = toggle.querySelector("i").getAnimations().find(a => a.transitionProperty === "transform");
          if (slide) await Promise.allSettled([slide.finished]);
        }
      }
    } catch (err) { statusErr(err); }
    finally {
      gsec.inert = false;
      saving = false;
      renderGroups();
      if (refocus && document.activeElement === document.body) {
        gList.querySelector('[data-id="' + CSS.escape(body.id) + '"] [role="switch"]')?.focus(NO_SCROLL);
      }
    }
  }
  function strategy(current, choose) {
    const picker = routingSegs(ROUTINGS.map(([id, name]) => [id, t(name)]), current || "", choose);
    picker.setAttribute("aria-label", t("Routing"));
    return segsSay(picker, ROUTINGS.map((r) => t(r[2])));
  }
  // what a strategy does with a conversation and its cache (affinity.go)
  const GROUP_HOW = {
    "": "A new conversation uses the quota that resets first, then stays on that account to keep its cache. When the quota is nearly used up, the next turn moves on before a request fails. An error or an expired cache moves it too.",
    order: "Always uses the first provider. When none of its accounts can take a request, the next provider takes over, and the turn after it recovers goes back. Changing account or provider may rebuild the cache.",
    rotate: "Every turn goes to the next provider. Tool calls stay within the same turn. Each change may rebuild the cache and use more quota.",
  };
  const POOL_HOW = {
    "": "a conversation keeps its account until its quota runs low, a request fails or the cache expires",
    order: "uses the first, moves on when it fails and goes back once it recovers",
    rotate: "used directly, changes account every turn, which may rebuild the cache",
  };
  const routeName = (routing) => t((ROUTINGS.find(([id]) => id === (routing || "")) || ROUTINGS[0])[1]);
  const poolCount = (p) => t(p.kind === "account" ? "{n} accounts" : "{n} keys", { n: p.count });
  // seatPips: a member's accounts by their number, in their provider's order,
  // with when each one's quota resets where that decides who goes first
  const PIPS = 5;
  function seatPips(g, id, pool) {
    const pips = el("span", "sg-pips"), all = (g.plan || []).filter((s) => s.member === id);
    const byQuota = !g.routing || all.length > 1 && !pool?.routing;
    const seats = all.slice(0, PIPS).map((s) => ({ ...s, resets: byQuota ? s.resets : "" }));
    for (const s of [...seats].sort((a, b) => a.n - b.n)) {
      if (all.length < 2 && !s.resets && !s.state) continue;
      const pip = s.pip = el("span", "sg-pip"), note = el("small");
      if (all.length > 1) pip.append(el("b", "", String(s.n)));
      s.say = (state) => {
        const h = Math.max(1, Math.round((at(s.resets) - Date.now()) / 3600e3));
        note.textContent = state === "spent" ? t("nearly used up") : state === "resting" ? t("resting") : !s.resets ? "" :
          h < 48 ? t("resets in {n}h", { n: h }) : t("resets in {n}d", { n: Math.round(h / 24) });
        pip.classList.toggle("spent", state === "spent" || state === "resting");
        pip.classList.toggle("noted", !!note.textContent);
      };
      s.say(s.state);
      pip.append(note);
      if (s.user || s.key) setTip(pip, [shownOf(id.split("/")[0], s.user, "", s.key)]);
      pips.append(pip);
    }
    if (all.length > PIPS) pips.append(el("small", "sg-more", "+" + (all.length - PIPS)));
    return { pips, seats };
  }
  function routeCard(g, pools) {
    const isOpen = expanded === g.id && !g.incompatible;
    const row = el("div", "rt-group"), top = el("div", "row provider" + (isOpen ? " selected" : ""));
    row.dataset.id = g.id;
    const title = el("button", "sg-title");
    const members = g.members || [], info = new Map((g.memberInfo || []).map((m) => [m.id, m]));
    const selected = members.filter((id) => !g.off?.includes(id));
    const label = (id) => info.get(id)?.name || id.split("/")[0];
    const words = el("span", "who");
    const limits = [g.context && shortTokens(g.context), g.output && t("{n} output", { n: shortTokens(g.output) })].filter(Boolean);
    const note = g.incompatible ? t("Unavailable. Choose a group with the same model.") :
      [...selected.map(label), ...limits].join(" · ");
    words.append(el("span", "name", g.name || g.id), el("span", "sub", note));
    title.append(stackIcon(selected.map((id) => info.get(id)?.icon)), words);
    title.setAttribute("aria-expanded", String(isOpen));
    title.disabled = !!g.incompatible;
    title.onclick = () => {
      expanded = isOpen ? "" : g.id;
      played = "";
      renderGroups();
      gList.querySelector('[data-id="' + CSS.escape(g.id) + '"] .sg-title')?.focus({preventScroll:true});
    };
    const toggle = libSwitch("pswitch", !g.disabled, g.name || g.id);
    toggle.disabled = !!g.incompatible || (g.disabled && !selected.length);
    toggle.onclick = (event) => {
      event.stopPropagation();
      toggle.classList.toggle("on", !!g.disabled);
      saveSelection({id:g.id, on:!!g.disabled}, {toggle});
    };
    top.append(title, toggle);
    if (!g.incompatible) {
      title.append(el("span", "sg-mode", routeName(g.routing)));
      const chev = el("span", "chev");
      chev.append(svg(CHEV_R, 11, 1.7));
      top.append(chev);
      top.onclick = (event) => { if (!title.contains(event.target)) title.click(); };
    }
    row.append(top);
    if (!isOpen || g.incompatible) return row;
    const details = el("div", "sg-details");
    const facts = [g.images && t("Images"), ...(g.inputs || []).filter(x => x !== "image" && x !== "text"), ...(g.offers || [])].filter(Boolean);
    const meta = el("div", "sg-meta");
    meta.append(el("code", "", g.ref || g.id), el("span", "", facts.join(" · ")));
    const rule = el("div", "sg-choice");
    rule.append(strategy(g.routing, (routing) => saveSelection({id:g.id,routing})));
    const flow = el("div", "sg-flow"), hubEl = el("button", "ps-hub"), lines = el("div", "sg-members"), nodes = new Map();
    hubEl.type = "button";
    hubEl.innerHTML = '<svg viewBox="0 0 44 44" aria-hidden="true"><use href="#bird"/></svg>';
    hubEl.title = t("Replay");
    hubEl.setAttribute("aria-label", hubEl.title);
    flow.append(hubEl, lines);
    details.append(meta, rule, el("p", "sg-how", t(GROUP_HOW[g.routing || ""])), flow);
    for (const id of members) {
      const line = el("div", "sg-line"), name = el("label"), check = el("input");
      check.type = "checkbox";
      check.checked = selected.includes(id);
      check.disabled = check.checked && selected.length === 1;
      check.onchange = () => saveSelection({id:g.id, members:members.filter((m) => m === id ? check.checked : selected.includes(m))});
      const pool = pools.get(id.split("/")[0]);
      const who = el("span", "who", label(id));
      if (pool) who.append(el("small", "sub", poolCount(pool) + " · " + routeName(pool.routing)));
      name.append(check, icon(info.get(id)?.icon || "generic"), who);
      const { pips, seats } = seatPips(g, id, pool);
      const node = { label: name, seats, mode: pool?.routing || "", took: el("span", "sg-took"), out: el("span", "sg-out") };
      // one the gateway wouldn't try now has no route to draw: it says why
      const routed = seats.length > 0;
      if (check.checked && routed) nodes.set(id, node);
      else line.classList.add("off");
      if (check.checked && !routed) node.took.textContent = info.get(id)?.off ? t("switched off") : t("unavailable now");
      line.append(name, pips, node.out, node.took);
      for (const d of [-1, 1]) {
        const button = el("button", "text", d < 0 ? "↑" : "↓");
        button.setAttribute("aria-label", t(d < 0 ? "Move up" : "Move down") + " " + label(id));
        const j = selected.indexOf(id);
        button.disabled = j < 0 || j + d < 0 || j + d >= selected.length;
        button.onclick = () => {
          const next = selected.slice();
          [next[j], next[j+d]] = [next[j+d], next[j]];
          saveSelection({id:g.id,members:next});
        };
        line.append(button);
      }
      lines.append(line);
    }
    row.append(details);
    const plan = g.plan || [], first = (id) => plan.findIndex((s) => s.member === id);
    const play = memberFlow(flow, hubEl, g.routing || "", [...nodes].filter(([id]) => first(id) >= 0)
      .sort(([a], [b]) => first(a) - first(b)).map(([, node]) => node));
    hubEl.onclick = () => play(!still());
    // played as the group opens or its routes change, not on each read of them
    const now = JSON.stringify([g.id, g.routing, selected, [...nodes.values()].map((n) => n.mode)]);
    const opening = !played, moving = played !== now && !still();
    played = now;
    queueMicrotask(() => {
      play(moving);
      if (moving && opening) details.animate([{ height: 0, paddingBlock: 0, opacity: 0 }, { height: details.offsetHeight + "px", opacity: 1 }],
        { duration: 220, easing: "cubic-bezier(.2,.8,.2,1)" });
    });
    return row;
  }
  function renderGroups() {
    if (!groups) return;
    const gs = [...(groups.groups || [])].sort((a, b) =>
      (a.name || a.id).localeCompare(b.name || b.id, undefined, {numeric:true}) || a.id.localeCompare(b.id));
    const pools = new Map();
    for (const p of groups.pools || []) {
      const row = pools.get(p.provider);
      if (row) row.count += p.who.length;
      else pools.set(p.provider, { ...p, count: p.who.length });
    }
    const ps = [...pools.values()];
    const back = groupHead.querySelector(".sg-back");
    groupHead.replaceChildren(el("span","label",t("Same model")));
    if (back) groupHead.prepend(back);
    poolHead.replaceChildren(el("span","label",t("Several accounts or keys")));
    gList.replaceChildren(...gs.map((g) => routeCard(g, pools)));
    if (!gs.length) gList.append(el("div","sg-empty",t("Groups appear when two providers offer the same model.")));
    pList.hidden = poolHead.hidden = !ps.length;
    pList.replaceChildren(...ps.map((p) => {
      const row = el("div", "row rt-pool");
      row.dataset.provider = p.provider;
      const who = el("div", "who");
      who.append(el("div", "name", p.name), el("div", "sub", poolCount(p) + " · " + t(POOL_HOW[p.routing || ""])));
      row.append(icon(p.icon || "generic"), who,
        strategy(p.routing, (routing) => saveSelection({id:p.provider,routing}, {pool:true})));
      return row;
    }));
  }
  part.routingOpenGroup = async (id) => {
    if (!(await window.show("groups"))) return;
    expanded = id;
    played = "";
    await loadGroups();
    gList.querySelector('[data-id="' + CSS.escape(id) + '"]')?.scrollIntoView({block:"center"});
  };
  window.routingFind = () => groups;
  part.groupsRead = loadGroups();
  new MutationObserver(() => { if (gShown()) loadGroups(); }).observe(gView(), {attributes:true, attributeFilter:["hidden"]});
  window.addEventListener("focus", () => {if (gShown()) loadGroups();});

  // ---------- where the reader is, as requests come ----------
  // Every request redraws what is above the lists: the stage gains or
  // loses a row, the story a line. The view keeps the lists where they are
  // on the screen while they are in its upper half (keepInView in app.js);
  // with the stage in sight at the top, the view stays as it is. The
  // routing groups sat below them until they had a page of their own.
  const rv = $("#view-routing");
  const reading = () => {
    const mid = rv.getBoundingClientRect().top + rv.clientHeight / 2;
    return hist.offsetParent && hist.getBoundingClientRect().top <= mid ? hist : null;
  };
  keepInView(rv, reading);
  // Kept there, scrolled down to the lists, the page still jumped and
  // flickered (Jiabubu on Discord): each change of height above them moved
  // the scroll to keep them in place, a frame late in WebKit, and at the
  // page's end a list shrinking for a moment pulled the page up to its new
  // end. While the reader is down at the lists, what is above them and the
  // lists' own room are held at the tallest they reach, so nothing on the
  // page moves; they are given back once what is above the lists is out of
  // sight below (scrolled up to the stage), where it shrinks unseen. What
  // the reader does to the lists themselves (a filter, Show more, a fold)
  // takes the room it takes.
  let roomHeld = false;
  const roomOf = (e) => {
    if (e.hidden || !e.offsetParent) return;
    // min-height is the border box's, as every box's size is here
    // (box-sizing: border-box), else the content's
    const cs = getComputedStyle(e);
    let h = e.getBoundingClientRect().height;
    if (cs.boxSizing !== "border-box") {
      h -= (parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0) + (parseFloat(cs.borderTopWidth) || 0) + (parseFloat(cs.borderBottomWidth) || 0);
    }
    if (h > (parseFloat(e.style.minHeight) || 0) + .5) e.style.minHeight = h + "px";
  };
  const giveRoom = (e) => { if (e.style.minHeight) e.style.minHeight = ""; };
  const holdRoom = () => {
    if (!shown()) return;
    if (!roomHeld && reading()) roomHeld = true;
    else if (roomHeld && more.getBoundingClientRect().top >= rv.getBoundingClientRect().bottom) { roomHeld = false; giveRoom(box); giveRoom(more); }
    if (roomHeld) { roomOf(box); roomOf(more); }
  };
  rv.addEventListener("scroll", holdRoom, { passive: true });
  // grown, the room held grows with it: read after the layout, before the
  // paint, so a part shrinking after never shows
  const grown = new ResizeObserver(() => { if (roomHeld) holdRoom(); });
  grown.observe(box);
  grown.observe(more);
  addEventListener("resize", () => { if (roomHeld) { giveRoom(box); giveRoom(more); holdRoom(); } });
  const readerMade = () => {
    if (!roomHeld) return;
    giveRoom(more);
    requestAnimationFrame(() => requestAnimationFrame(holdRoom));
  };
  for (const k of ["click", "input", "change", "keydown"]) more.addEventListener(k, readerMade, { passive: true });

  // Routing's head folds the stage, its story and figures away, to read
  // the requests alone (Jiabubu on Discord), and it stays folded as the
  // reader left it
  const foldRt = $("#rtFold");
  let rtFolded = false;
  try { rtFolded = localStorage.getItem("magpie.routingStageFolded") === "1"; } catch {}
  const showFold = () => {
    if (box.hidden !== rtFolded) box.hidden = rtFolded;
    foldRt.setAttribute("aria-expanded", String(!rtFolded));
    const say = rtFolded ? "Show the live routing" : "Fold the live routing away";
    foldRt.dataset.tt = foldRt.dataset.enTitle = say;
    foldRt.title = t(say);
  };
  if (foldRt) {
    foldRt.append(svg(CHEV_R, 11, 1.6));
    showFold();
    foldRt.onclick = () => {
      rtFolded = !rtFolded;
      try { localStorage.setItem("magpie.routingStageFolded", rtFolded ? "1" : "0"); } catch {}
      roomHeld = false;
      giveRoom(box); giveRoom(more);
      showFold();
      if (!rtFolded) renderAll();
      backToReader(rv);
    };
  }

  // laid out in the next frame, not inside this round of the observers:
  // layout() reads the rows, and with hundreds of keys the rows coming into
  // sight change #rt's height a fraction of a pixel, which WebKit reports
  // as a ResizeObserver loop (#3164)
  let stageAsked = 0;
  // The agents' and magpie's columns are as wide as their words (routing.css),
  // so a new name or address can move the cards while the stage keeps its size
  const stageSeen = new ResizeObserver(() => { if (!stageAsked) stageAsked = requestAnimationFrame(() => { stageAsked = 0; layout(); }); });
  for (const e of [stage, srcs, hub]) stageSeen.observe(e);
  // the list is as tall as leaves the stage in sight above it: the reader
  // scrolls the list, not the page, and a request picked plays in view.
  // Its top stays where it is as it is sized, so a row just clicked does too.
  function fitReqs() {
    const v = $("#view-routing");
    if (v.hidden || !reqs.offsetParent) return;
    const above = reqs.getBoundingClientRect().top - box.getBoundingClientRect().top;
    const room = v.clientHeight - above - 28;
    const budget = Math.round(Math.max(216, room));
    let target = budget;
    // At the top of an overflowing list, snap the height to the seam between
    // two whole rows so the next row's text never peeks out clipped at the
    // bottom edge (chen on Discord).
    if (!reqs.classList.contains("none") && reqs.scrollTop < 1) {
      const cs = getComputedStyle(reqs);
      const bt = parseFloat(cs.borderTopWidth) || 0, bb = parseFloat(cs.borderBottomWidth) || 0;
      if (reqs.scrollHeight > budget - bt - bb + 1) {
        const base = reqs.getBoundingClientRect().top;
        const items = [];
        for (const e of reqs.children) {
          if (e === sizer || e.classList.contains("rt-gap")) continue;
          items.push(e);
        }
        const needMore = reqs.classList.contains("win") && gapBelow.offsetHeight > 0 &&
          items.length > 0 && items[items.length - 1].getBoundingClientRect().bottom - base + bb < budget;
        if (needMore) {
          // Windowed list hasn't mounted rows up to the grown budget yet: let
          // it expand once so drawList mounts them, then snap on the next frame.
          fitSoon();
        } else if (items.length >= 2) {
          let best = 0;
          for (let i = 0; i < items.length - 1; i++) {
            const cut = Math.floor(items[i + 1].getBoundingClientRect().top - base) + bb;
            if (cut <= budget) best = cut;
            else break;
          }
          if (best > 0) target = best;
        }
      }
    }
    const h = target + "px";
    if (reqs.style.maxHeight !== h) reqs.style.maxHeight = h;
  }
  let fitting = 0;
  const fitSoon = () => { if (!fitting) fitting = requestAnimationFrame(() => { fitting = 0; fitReqs(); }); };
  new ResizeObserver(fitSoon).observe($("#view-routing"));
  new ResizeObserver(fitSoon).observe(box);
  words();
  start();
  poll();
}
