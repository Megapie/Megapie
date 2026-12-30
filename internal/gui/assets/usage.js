// The accounts are read one after another (X-Magpie-Reading, asked again by
// loadQuotas): a read the reader asked for is over once they are all in.
async function quotasIn(p) {
  await p;
  while (quotasReading) await (quotasLoading || new Promise((r) => setTimeout(r, 100)));
}
const quotasAll = () => quotasIn(loadQuotas("all"));

// Each account's allowance in a provider's editor (app.js) loads on its own
// and fills the rows in, those not in use after the others: drawn as they
// come, and not held for the loading bird, which has the bars left.
const loginUsage = {}; // agent → { at, data: { user: quota }, loading }
function loginUsageOf(agent) {
  const u = (loginUsage[agent] ||= {});
  if (!u.loading && !(Date.now() - (u.at || 0) < 60000)) {
    u.loading = (async () => {
      // one dropped on the way (signed out, signed in anew) is asked no more
      for (let n = 0, more = true; more && n < 20 && loginUsage[agent] === u; n++) {
        more = false;
        try { u.data = await api("login/usage?agent=" + agent, undefined, (h) => more = h.get("X-Magpie-Reading")) || {}; } catch { u.data ||= {}; }
        if (more) { redrawAccounts(agent); await new Promise((r) => setTimeout(r, 1500)); }
      }
      u.at = Date.now(); u.loading = null;
      redrawAccounts(agent);
    })();
  }
  return u.data;
}

// sharedBalances (keyCards): the keys magpie found to read one account's
// balance (sharedBalance, the first one's name) as one card, the first's,
// with the keys it stands for (sharedKeys): mimi on Discord, a site's three
// keys each showing the account's $8.39 and its curve. The balance is as
// the last of them read it. Keys that read their own, or another account's,
// stay each its own.
function sharedBalances(list) {
  if (!list.some((q) => q.sharedBalance)) return list;
  const same = (a, b) => a.provider === b.provider && (a.from || "") === (b.from || "") && a.sharedBalance === b.sharedBalance;
  // one read now before one kept from earlier (asOf), then the later
  const at = (q) => Date.parse(q.readAt || q.asOf) || 0;
  const newer = (a, b) => !a.asOf === !b.asOf ? at(a) > at(b) : !a.asOf;
  const out = [];
  for (const q of list) {
    if (!q.sharedBalance) { out.push(q); continue; }
    const of = list.filter((x) => x.sharedBalance && same(x, q));
    if (of[0] !== q) continue;
    const { balance, balanceSplit, balanceTrend, asOf, readAt, readError, readDeferred, readWhenAsked } = of.reduce((a, b) => newer(b, a) ? b : a);
    out.push(of.length > 1 ? { ...q, balance, balanceSplit, balanceTrend, asOf, readAt, readError, readDeferred, readWhenAsked, sharedKeys: of.map((x) => x.user) } : q);
  }
  return out;
}
// balanceRepeated: q's balance is what one of these windows has left, the
// same money told twice (FrankYa25198244 on X: a relay's balance beside
// its monthly quota group's left, each with a curve; Copilot's premium
// requests, a GCP promo's credits): a window's limit less its amount, or
// a wallet window's own, at the balance's decimals and in its currency
// when both name one. One told apart (a ChatGPT account's credits, a
// ClinePass or Devin account's beside percentage limits) is no window's.
const SIGN_UNIT = { $: "USD", "¥": "CNY", "€": "EUR", "£": "GBP" };
function balanceRepeated(q, ws = q.windows) {
  const m = !q.error && !q.balanceParts?.length && (q.balance || "").match(/^([^\d-]*)(-?\d[\d,]*)(?:\.(\d+))?(\D*)$/);
  if (!m || /^\s*[kmb万亿]/i.test(m[4])) return false;
  const n = Number(m[2].replace(/,/g, "") + "." + (m[3] || 0)), near = 0.5 / 10 ** (m[3]?.length || 0) + 1e-9;
  const cur = SIGN_UNIT[(m[1] + m[4]).trim()], money = Object.values(SIGN_UNIT);
  return (ws || []).some((w) => {
    // requests left are never money (OpenRouter's free models, #4599)
    if (cur && w.unit === "requests") return false;
    // other money in the same currency: Vercel's Token Pass beside its
    // AI Gateway credits (QuotaWindow.Apart)
    if (w.apart) return false;
    const left = w.balance ?? (w.limit > 0 && !w.text && !w.unlimited ? w.limit - (w.amount || 0) : NaN);
    return Math.abs(left - n) <= near && (!cur || !money.includes(w.unit) || w.unit === cur);
  });
}
// withoutRepeat: the card as drawn less such a balance, its row and its
// curve, its windows saying it; the Overview's, the panel's and the
// table's alike. Only what is shown: routing, keys' sums on Providers and
// the balance's history keep it. repeats keeps the card's kind for its
// hide menu (cardHideKind)
const withoutRepeat = (q, ws) => balanceRepeated(q, ws)
  ? { ...q, windows: q.windows || [], balance: "", balanceSplit: null, balanceTrend: null, repeats: q.balance } : q;
// aqBalance: the Agents page's account line's balance (accountQuota),
// none when one of its windows tells it as its left
function aqBalance(q) {
  if (!q.balance || balanceRepeated(q)) return [];
  const balance = el("span", "aq-w aq-balance");
  balance.title = t("What is left on the account besides its windows");
  balance.append(el("span", "aq-n", t("Balance")), el("b", "", q.balance));
  return [balance];
}
// keyCards (renderQuotas, the panel's and the table's) puts a key's balance on its plan's card (#1658); a failed one
// keeps its own. balanceCard is its id, for the menu bar.
function keyCards(list) {
  list = sharedBalances(list);
  const plan = (q) => q.windows?.length && !q.balance && !q.error;
  const bal = (q) => q.balance && !q.windows?.length && !q.plan;
  const merged = new Map(), gone = new Set();
  for (const p of list) {
    if (!plan(p)) continue;
    const of = list.filter((b) => b.provider === p.provider && (b.from || "") === (p.from || "") && bal(b));
    // a key's by its fingerprint: two keys can be named alike (#9103)
    const b = of.find((x) => p.user && (p.key && x.key ? x.key === p.key : x.user === p.user))
      || (!p.user && of.length === 1 && list.filter((x) => x.provider === p.provider && plan(x)).length === 1 ? of[0] : null);
    if (!b || b.error || b.asOf || gone.has(b)) continue;
    gone.add(b);
    merged.set(p, { ...p, balance: b.balance, balanceParts: b.balanceParts, balanceSplit: b.balanceSplit, balanceTrend: b.balanceTrend, balanceCard: trayCardID(b) });
  }
  return (gone.size ? list.filter((q) => !gone.has(q)).map((q) => merged.get(q) || q) : list).map((q) => withoutRepeat(q));
}

const cardHideKind = (q) => q.spend ? "spend" : (q.balance || q.repeats) && !q.windows?.length && !q.plan ? "balance" : "plan";
const cardHideKey = (q) => trayCardID(q) + "|" + cardHideKind(q);

// trayCardWas: a key's card as a magpie before kept it, by the key's name
// (provider.QuotaCardWas, #9103)
const trayCardWas = (q) => q.key && q.user ? q.provider + "|" + q.user : "";
// the keys kept, a key's card kept by its name before read as its
// fingerprint's too; was gets those names
function hiddenCards(was) {
  const hid = new Set(state.settings?.usageCardsHidden || []);
  if (hid.size) for (const q of quotas || []) for (const kind of ["plan", "balance"]) {
    const w = trayCardWas(q) && trayCardWas(q) + "|" + kind;
    if (w && hid.has(w)) { hid.add(trayCardID(q) + "|" + kind); was?.add(w); }
  }
  // An older version could hide the balance alone on a visible plan.
  if (hid.size) for (const q of keyCards(quotas || [])) {
    if (q.balanceCard && !hid.has(cardHideKey(q))) hid.delete(q.balanceCard + "|balance");
  }
  return hid;
}

// knownProviders: the providers magpie has, the Providers page's list or
// the one read in the background since the start (prefetchProviders), the
// page not opened yet; null until one is in
const knownProviders = () => (providers || providersEarly?.got)?.providers || null;
// usageBoundTo: the provider q's card goes on, or "": one bound to itself,
// to one bound on, or to one magpie no longer has is shown on its own
function usageBoundTo(q) {
  const on = state.settings?.usageBound || {}, to = !q.spend && on[q.provider], list = knownProviders();
  return to && to !== q.provider && !on[to] && (!list || list.some((p) => p.id === to) || quotas?.some((x) => x.provider === to)) ? to : "";
}

// fromName: a remote's card named on its computer's card, less that
// computer's name, which the card's head says ("Codex · magpie1" of
// "Codex · magpie1 · magpie2" on magpie2's); any other, quotaName's
function fromName(q) {
  if (!q.from) return quotaName(q);
  if (isKeyCard(q)) return t("Gateway keys");
  if (/\/~groups$/.test(q.provider || "")) return t("Routing groups");
  const end = " · " + q.from;
  return q.name.endsWith(end) ? q.name.slice(0, -end.length) : q.name;
}

// quotaSilent: an account with no figure to draw and no error: its reading
// told no window and no balance, or only windows left out (modelsOff)
const quotaSilent = (q) => !q.error && !q.balance && !q.spend && (q.windows || []).every((w) => w.modelsOff);
// besideShown: list less its silent accounts with no other account of
// their provider in it that is told. Beside one, every account keeps its
// line, one with nothing to show too (BKDL888 on X: three WorkBuddy AI
// accounts, two on the Overview, the third gone with its Credits, which
// count none of the free models he picked, while the others had the free
// model's own window; nothing said so, and refreshing brought nothing
// back). Alone, or beside accounts the user hid, it brings no card. A key
// whose balance is a card of its own has its line there.
function besideShown(list, silent, told) {
  const same = (q, x) => x.provider === q.provider;
  const own = (q, x) => x.balance && (q.key && x.key ? q.key === x.key : q.user === x.user);
  return list.filter((q) => !silent(q) || list.some((x) => same(q, x) && told(x)) && !list.some((x) => same(q, x) && own(q, x)));
}
function withoutModelsOff(q) {
  if (!q.windows?.some((w) => w.modelsOff)) return q;
  const ws = q.windows.filter((w) => !w.modelsOff);
  const pools = [q.daily, ...(q.moreDaily || [])].filter((d) => d && (ws.some((w) => w.name === d.window) || !q.windows.some((w) => w.name === d.window)));
  return { ...q, windows: ws, modelsOffWindows: q.windows.filter((w) => w.modelsOff), daily: pools[0], moreDaily: pools.slice(1) };
}

// logUnread is what the page says while magpie can't read its log to the
// end (another program holds the file, #11204): calls may be missing, not
// that there were none.
function logUnread(file) {
  return t("Couldn't read {file}, so calls may be missing here. MegaPie keeps trying.", { file });
}

// One read of the ledger at a time (Vantiboo1ean, ~750k requests): the page
// asked again while it is read (the refresh button, the timer) waits for
// that read, and another page or filter cancels it. Each pick and press
// used to send one more, and a long history's reads, all still running,
// took the browser's few connections to magpie, so the page never came.
// flight: { want, ctl, p }
const ledFlights = { page: null, heat: null };
function ledRead(kind, path, want) {
  const was = ledFlights[kind];
  if (was?.want === want) return was.p;
  was?.ctl.abort();
  const ctl = new AbortController();
  const f = { want, ctl, p: api(path + want, undefined, undefined, ctl.signal) };
  ledFlights[kind] = f;
  const done = () => { if (ledFlights[kind] === f) ledFlights[kind] = null; };
  f.p.then(done, done);
  return f.p;
}
const ledAborted = (e) => e?.name === "AbortError";

function readHeat(want) {
  return ledRead("heat", "usage/heatmap?", want);
}
function heatError(e) {
  if (!ledAborted(e)) statusErr(e);
}

const sessISO = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;

// sessLevels grades values 0 (none) to 4 by the quartiles of those above 0,
// as a calendar of contributions does. Under eight such values a quartile
// is one value or none, so two days 2% apart could be two shades apart and
// one twice another the same (#1921): a few are graded by their share of the
// busiest instead.
function sessLevels(values) {
  const nz = values.filter((v) => v > 0).sort((a, b) => a - b);
  if (!nz.length) return () => 0;
  if (nz.length < 8) {
    const most = nz[nz.length - 1];
    return (v) => v <= 0 ? 0 : Math.min(4, Math.max(1, Math.ceil(4 * v / most - 1e-9)));
  }
  const q = (p) => nz[Math.min(nz.length - 1, Math.floor(p * nz.length))];
  const [a, b, c, top] = [q(0.25), q(0.5), q(0.75), nz[nz.length - 1]];
  return (v) => v <= 0 ? 0 : v >= top ? 4 : v <= a ? 1 : v <= b ? 2 : v <= c ? 3 : 4;
}
function sessLegend() {
  const l = el("span", "sess-legend");
  l.append(el("span", "", t("Less")));
  for (let i = 0; i <= 4; i++) l.append(el("i", "l" + i));
  l.append(el("span", "", t("More")));
  return l;
}
// the short names of the days of the week, Monday first
function sessWeekdays() {
  const loc = intlLang();
  return Array.from({ length: 7 }, (_, i) => new Date(2024, 0, 1 + i).toLocaleDateString(loc, { weekday: "short" }));
}

const ledHeatDate = (s) => { const [y, m, d] = String(s).split("-").map(Number); return new Date(y, m - 1, d); };
// metric: what the heatmap is coloured by, shown first; provider: the one
// the heatmap is of, whose currency its costs are in, or none
function ledHeatTip(x, metric) {
  const loc = intlLang();
  const tip = el("div");
  tip.append(el("b", "", x.day.toLocaleDateString(loc, { year: "numeric", month: "short", day: "numeric", weekday: "short" })));
  if (!x.calls) {
    tip.append(el("span", "", t("No requests")));
    return tip;
  }
  const parts = [t("{n} tokens", { n: fmtN(x.tokens) }), t(x.calls === 1 ? "{n} request" : "{n} requests", { n: ledNum(x.calls) })];
  const c = fmtCost(x);
  if (c) parts.push(c);
  const order = { tokens: 0, calls: 1, cost: 2 }[metric];
  if (order && parts[order]) parts.unshift(...parts.splice(order, 1)); // the metric shown first
  tip.append(el("span", "", parts.join(" · ")));
  return tip;
}
// Grade the full period before cropping it to the weeks that fit in the panel.
function heatDays(h, metric) {
  if (!h?.from || !h.to || !h.days?.some((d) => d.calls > 0)) return [];
  const at = new Map(h.days.map((d) => [d.date, d]));
  const grade = sessLevels(h.days.map((d) => d[metric]));
  const days = [], last = ledHeatDate(h.to);
  for (let d = ledHeatDate(h.from); d <= last; d.setDate(d.getDate() + 1)) {
    const x = at.get(sessISO(d)) || { calls: 0, tokens: 0, cost: 0 };
    days.push({ ...x, day: new Date(d), level: grade(x[metric] || 0) });
  }
  return days;
}
function paintHeatGrid(grid, days) {
  grid.setAttribute("aria-label", t("Usage heatmap"));
  grid.querySelectorAll("i").forEach((cell, i) => {
    cell.className = "l" + days[i].level;
    cell.day = days[i];
  });
}

// heatGridOf lays days, a Monday first, out as weeks of days, Monday on
// top: the weekdays named every other row at the edge, a month over the
// week it begins in, and a cell a day (its date in data-date), to colour
const heatGridOf = (days) => {
  const grid = el("div", "heat-grid");
  grid.setAttribute("role", "img");
  const names = sessWeekdays();
  // every row has its place at the edge, named every other day
  for (let i = 0; i < 7; i++) {
    const l = el("span", "wd", i % 2 ? "" : names[i]);
    l.style.gridArea = `${i + 2} / 1`;
    grid.append(l);
  }
  const loc = intlLang();
  const weeks = Math.ceil(days.length / 7), labels = [];
  grid.style.setProperty("--wk", weeks);
  let month = -1;
  days.forEach((x, i) => {
    const w = Math.floor(i / 7), wd = i % 7;
    if (wd === 0 && x.day.getMonth() !== month) {
      month = x.day.getMonth();
      // a month mostly gone in the first week is left unnamed, so as not
      // to crowd out the next one's name, and so is one begun in the last
      // week, with no room for its name
      if ((!labels.length || w - labels.at(-1).w >= 3) && !(w === 0 && x.day.getDate() > 14) && w < weeks - 1) {
        const m = el("span", "mo", x.day.toLocaleDateString(loc, { month: "short" }));
        labels.push({ m, w });
        grid.append(m);
      }
    }
    const c = el("i");
    c.dataset.date = sessISO(x.day);
    c.style.gridArea = `${wd + 2} / ${w + 2}`;
    grid.append(c);
  });
  // a month's name spans its weeks up to the next name, cut there, so a
  // long one never widens the grid past its last week
  labels.forEach(({ m, w }, i) => { m.style.gridArea = `1 / ${w + 2} / 2 / ${(labels[i + 1]?.w ?? weeks) + 2}`; });
  return grid;
};

// the tip over a day, above it, kept inside the card
function ledHeatShow(cell, box, tip, metric) {
  if (!cell.day) return;
  tip.replaceChildren(...ledHeatTip(cell.day, metric).children); // the date over the figures
  tip.cell = cell;
  tip.hidden = false;
  const b = box.getBoundingClientRect(), c = cell.getBoundingClientRect();
  const w = tip.offsetWidth, hgt = tip.offsetHeight;
  const left = Math.max(6, Math.min(b.width - w - 6, c.left - b.left + c.width / 2 - w / 2));
  let top = c.top - b.top - hgt - 6;
  if (top < 4) top = c.bottom - b.top + 6;
  tip.style.left = left + "px";
  tip.style.top = top + "px";
}
