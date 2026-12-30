window.trayNumberPref = function trayNumberPref(s, keep, ids, mac) {
  // a menu bar is the Mac's: Windows and Linux call it the tray
  if (!mac) for (const e of document.querySelectorAll("#setPage-usage [data-t]")) {
    const w = TRAY_WORDS[e.dataset.en];
    if (w) { e.dataset.en = w; e.textContent = t(w); }
  }
  // Windows' tray shows no text: the first card's figure is its icon, or
  // the bird (Benjaminliang_1 on X)
  $("#trayNumberRow").hidden = !ids.length || !document.documentElement.classList.contains("win");
  $("#trayNumberSegs").replaceChildren(segs([["off", t("Off")], ["on", t("On")]], s.trayNoNumber ? "off" : "on",
    (v) => savePrefs({ ...keep, trayNoNumber: v === "off" })));
};

// Windows of a subscription are shared by all of its accounts. Show one set
// of choices below its last account in the content menu.
window.trayContentMenu = function trayContentMenu(pill, opts, ids, saved, choose) {
  let windows = saved;
  const last = new Map();
  for (const o of opts) if (o.v && trayVendor(o.v)) last.set(o.v.split("|")[0], o);
  const rows = [];
  for (const o of opts) {
    rows.push(o);
    const pid = o.v.split("|")[0];
    if (last.get(pid) !== o) continue;
    const q = (quotas || []).find((q) => q.provider === pid);
    const ws = [];
    for (const w of q?.windows || []) {
      if (!w.trayKind || ws.some((x) => x.v === w.trayKind)) continue;
      const name = w.pool && !w.family ? w.pool + " · " + t(w.name) : t(w.name);
      ws.push({ v: w.trayKind, raw: w.name, name, extra: !!w.trayExtra });
    }
    if (ws.length < 2) continue;
    ws.sort((a, b) => a.extra - b.extra);
    const usual = ws.filter((w) => !w.extra);
    const visible = (picked) => picked.some((id) => id.split("|")[0] === pid);
    const kindNow = (k) => ws.some((w) => w.v === k) ? k : ws.find((w) => k === "name:" + String(w.raw).trim().toLowerCase())?.v;
    let on = (windows[pid] || []).map(kindNow).filter(Boolean);
    for (const w of [{ v: "", name: t("All windows") }, ...ws]) {
      rows.push({
        name: w.name, literalName: true, note: "", visible,
        get ticked() { return w.v ? on.includes(w.v) : !on.length; },
        toggle() {
          on = !w.v ? [] : on.includes(w.v) ? on.filter((v) => v !== w.v) : [...on, w.v];
          if (on.length === usual.length && usual.every((w) => on.includes(w.v))) on = [];
          windows = { ...windows };
          if (on.length) windows[pid] = on;
          else delete windows[pid];
        },
      });
    }
  }
  openProtoMenu(pill, rows, ids, (picked) => choose(picked, windows), "Display content", "tray-content", "left", true);
};

// trayVendor: a menu bar pick a vendor is asked for, not one of magpie's
// own totals ("usage:") or a spend cap or budget ("spend:", spendcaps.go)
const trayVendor = (id) => !/^(usage|spend):/.test(id);

// trayUsageOpts are Settings' menu bar picks: the Usage page's cards
// (keyCards, #1658), one row an id, not one whose windows are all text,
// with no figure to draw (LuckymanJC); the spend caps and budgets set
// (spendcaps.js, Goodwu on Discord); magpie's own totals; and one ticked
// that isn't there now, to be unticked
window.trayUsageOpts = async function trayUsageOpts(ids) {
  const cards = keyCards((quotas || []).filter((q) => !q.error && (q.windows?.some((w) => !w.text) || q.balance)))
    .filter((q, i, all) => all.findIndex((c) => trayCardID(c) === trayCardID(q)) === i);
  const opts = [{ v: "", name: "Off", note: "" }];
  for (const q of cards) {
    // a subscription with several accounts: the one in use, whichever
    // it is now, before each by name
    if (q.user && !opts.some((o) => o.v === q.provider + IN_USE) && (ids.includes(q.provider + IN_USE) || cards.filter((c) => c.provider === q.provider).length > 1))
      opts.push({ v: q.provider + IN_USE, name: q.name, note: "Account in use" });
    opts.push({ v: trayCardID(q), name: q.name, note: [planName(q.plan), ...new Set([quotaShown(q).text, q.alias, q.user])].filter(Boolean).join(" · ") });
  }
  await import("./spendcaps.js");
  await spendCapsLoad();
  for (const c of spendCaps || []) opts.push({ v: c.id, name: spendCapName(c), literalName: true, note: spendCapNote(c) });
  // magpie's own count of every agent's requests, as the Usage page's
  // Overview has it: tokens over cost (#1984)
  for (const [v, name] of TRAY_TOTALS) opts.push({ v, name, note: "Calls through MegaPie or not, as Usage › Requests counts them" });
  for (const id of ids) if (!opts.some((o) => o.v === id)) {
    const q = (quotas || []).find((q) => trayCardID(q) === id || q.provider + IN_USE === id);
    opts.push({ v: id, name: q?.name || id.replace(/^spend:/, "").split("|")[0], note: id.endsWith(IN_USE) ? "Account in use" : id.startsWith("spend:") ? "" : id.split("|")[1] || "" });
  }
  if (!cards.length && !spendCaps?.length) opts.push({ v: "\x00", name: "No subscriptions yet", note: "Sign in to one, or add a plan's key, and it shows on the Usage page" });
  return opts;
};

const TRAY_WORDS = {
  "Menu bar": "Tray",
  "What MegaPie's requests cost, beside their tokens in the menu bar and its tooltip; off, the tokens alone": "What MegaPie's requests cost, beside their tokens in the tray and its tooltip; off, the tokens alone",
};
