// Each tab's mark in the sidebar's list, by the page and the tab's id (segs'
// data-seg, Settings' data-set). app.js imports this with the first list it
// draws, so it weighs nothing on the core; a tab with none (a plugin's) keeps
// its place in line all the same.
// a tab's mark in its row: a glyph, or an agent's logo drawn as one, a
// mask in the row's ink (a colour logo too: the owner, 11-23, a coloured
// mark stood out among the glyphs), as high as a glyph’s strokes reach.
window.navSubIc = (v, b) => {
  const ic = window.NAV_SUB_IC[v]?.[b.dataset.seg || b.dataset.set];
  if (Array.isArray(ic)) return partsSvg(ic);
  if (!ic?.icon) return ic && svg(ic, 14, 1.4);
  const e = el("i", "nav-s-ic"), s = el("span", "ic");
  s.dataset.icon = ic.icon;
  s.append(ic.parts ? logoSvg(ic) : maskSpan(`icons/${ic.icon}.svg`));
  e.append(s);
  return e;
};
// a logo in parts, filled in the row's ink as its mask was ([class, path,
// 0 when it only shows while it plays], as partsSvg's)
const logoSvg = ({ vb, parts }) => {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("viewBox", vb);
  s.setAttribute("aria-hidden", "true");
  s.classList.add("logo");
  s.innerHTML = parts.map(([cls, d, shown]) => `<path class="${cls}" d="${d}" fill="currentColor" fill-rule="evenodd"${shown === 0 ? ' opacity="0"' : ""}/>`).join("");
  return s;
};
const partsSvg = (parts) => {
  const s = svg("", 14, 1.4);
  const p = (cls, d, shown) => `<path class="${cls}" d="${d}"${/\b(dr|m-ck)\b/.test(cls) ? ' pathLength="1"' : ""}${shown === 0 ? ' opacity="0"' : ""}/>`;
  s.innerHTML = `<g fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round">${parts.map((x) => p(...x)).join("")}</g>`;
  // Built-in's piece falls into its box from above the mark
  if (parts.some(([cls]) => cls === "bi-in")) s.style.overflow = "visible";
  return s;
};
// The open page's row folds its list and unfolds it, as a Mac sidebar's
// disclosure (hkwok06 on X: Settings' list unrolled, and only another page
// put it away). Its chevron turns to the list while the list shows; a list
// folded stays folded, per page, until it is opened again.
window.navFoldRows = (at, folds, shut) => {
  for (const r of document.querySelectorAll("#nav button[data-view], #prefs")) {
    const on = !!folds && r === at;
    r.classList.toggle("can-fold", on);
    if (!on) { r.removeAttribute("aria-expanded"); continue; }
    if (!r.querySelector(":scope > .nav-fold")) {
      const m = el("i", "nav-fold");
      m.setAttribute("aria-hidden", "true");
      m.append(svg("m6.5 4.5 3.5 3.5-3.5 3.5", 12, 1.5));
      r.append(m);
    }
    r.setAttribute("aria-expanded", String(!shut));
  }
};
// the list's rows changed while it unrolls: it unrolls on to their height
// now, not the one it had when it began. Library's tabs drop from a dozen
// to three once the library is read with no agent here, and the list held
// the dozen's height, empty, until it was done (chen on Discord). Rows gone
// fold it at once, so no frame of it is taller than its rows. Watched here,
// since the lists are drawn again (app.js navSubs) once this file has come
const navSubOpening = (a) => a.playState === "running" && (a.id === "nav-sub-open" || a.effect?.getKeyframes()[0]?.height === "0px");
window.navSubRefit = (box) => {
  const a = box.getAnimations().find(navSubOpening);
  if (!a) return;
  const cs = getComputedStyle(box), keys = a.effect.getKeyframes();
  const from = { height: box.getBoundingClientRect().height + "px", marginTop: cs.marginTop, marginBottom: cs.marginBottom, opacity: cs.opacity };
  const d = a.effect.getComputedTiming().duration || 0, at = a.currentTime || 0;
  a.cancel();
  const end = getComputedStyle(box), h = box.offsetHeight;
  if (h <= parseFloat(from.height) || d - at < 16) { box.classList.remove("moving"); return; }
  // the same rows' height: it goes on as it was; else on from here to theirs
  const same = keys.at(-1)?.height === h + "px";
  const n = same ? box.animate(keys, { id: "nav-sub-open", duration: d, easing: NAV_EASE })
    : box.animate([from, { height: h + "px", marginTop: end.marginTop, marginBottom: end.marginBottom, opacity: 1 }], { id: "nav-sub-open", duration: d - at, easing: NAV_EASE });
  if (same) n.currentTime = at;
  n.finished.then(() => box.classList.remove("moving"), () => {});
};
{
  const side = document.getElementById("side");
  if (side) new MutationObserver((recs) => {
    for (const box of new Set(recs.map((r) => r.target).filter((x) => x.classList?.contains("nav-sub") && !x.classList.contains("leaving")))) window.navSubRefit(box);
  }).observe(side, { childList: true, subtree: true });
}
// v's row clicked: folded or unfolded when its list is the one there, else false
window.navFold = (v) => {
  const r = v === "settings" ? $("#prefs") : $(`#nav button[data-view="${v}"]`);
  if (v !== view || !r?.classList.contains("can-fold")) return false;
  const f = navList("Folded").filter((x) => x !== v);
  if (r.getAttribute("aria-expanded") === "true") f.push(v);
  try { localStorage.setItem("magpie.navFolded", JSON.stringify(f)); } catch { /* this time only */ }
  navSubs();
  return true;
};
window.NAV_SUB_IC = {
  // a laptop, and two screens: this computer, the others. The laptop's lid
  // opens and a line is written on its screen; the other screen comes out
  // from behind the first
  agents: {
    here: [["ag-lid", "M4 4h8v5.5H4z"], ["ag-kb", "M2.5 11.75h11"], ["ag-ln dr", "M6.25 6.75h3.5", 0]],
    others: [["ag-fr", "M2.5 3h7v5h-7z M4 12.5h3"], ["ag-bk", "M6.5 8v2.5h7v-5h-4"]],
  },
  library: {
    instructions: [["", "M4 2.5h5.5L12 5v8.5H4z"], ["", "M9.5 2.5V5H12"], ["i-ln dr", "M6 8h4"], ["i-ln i-ln2 dr", "M6 10.5h3"]],
    mcp: [["mc-pr", "M6 2.5v3"], ["mc-pr", "M10 2.5v3"], ["mc-p", "M4.5 5.5h7v2a3.5 3.5 0 0 1-7 0z"], ["mc-c", "M8 11v2.5"], ["mc-s", "M4.8 2.6h6.4", 0]],
    skills: [["sk", "M8 3l1.4 3.6 3.6 1.4-3.6 1.4L8 13 6.6 9.4 3 8l3.6-1.4z"], ["sk-g", "M12.6 1.8v2.4 M11.4 3h2.4", 0]],
    // Claude Code's own logo, as its row on Agents has it, in one ink. Drawn in parts, its
    // file's shapes cut where they move (each part runs .5 into the one it
    // meets, so no seam shows): at rest it is the file's picture, and
    // nav-sub-agent-logos.test.cjs holds it to that (Claude Code's box is
    // .5 lower, so its picture, 5 to 20 high, sits in the middle). Claude
    // Code's walks a step on each pair of legs and blinks
    plugins: { icon: "claudecode-color", vb: "0 .5 24 24", parts: [
      ["cc-b", "M3 5h18v12.079H3z M6 8.102h1.488v2.847H6z M16.51 8.102H18v2.847h-1.49z"],
      ["cc-a", "M0 10.95h3.5v3.1H0z M20.5 10.949H24v3.102h-3.5z"],
      ["cc-l1", "M4.487 16.6H6V20H4.487z M15 16.6h1.513V20H15z"],
      ["cc-l2", "M7.488 16.6H9V20H7.488z M18 16.6h1.513V20H18z"],
      ["cc-e", "M6 8.102h1.488v2.847H6z M16.51 8.102H18v2.847h-1.49z", 0],
    ] },
  },
  usage: {
    usage: [["u-bar", "M3.5 12.25V8.25"], ["u-bar u2", "M6.5 12.25V3.75"], ["u-bar u3", "M9.5 12.25v-3"], ["u-bar u4", "M12.5 12.25V6.25"]],
    requests: [["rq-1", "M3 5.5h9.5 M10.5 3.5l2 2-2 2"], ["rq-2", "M13 10.5H3.5 M5.5 8.5l-2 2 2 2"]],
    sessions: [["s-bub", "M4.25 3h7.5A1.25 1.25 0 0 1 13 4.25v5a1.25 1.25 0 0 1-1.25 1.25H6L3 13V4.25A1.25 1.25 0 0 1 4.25 3z"], ["s-dot", "M5.9 6.75h.01", 0], ["s-dot s-d2", "M8 6.75h.01", 0], ["s-dot s-d3", "M10.1 6.75h.01", 0]],
    context: [["ct ct1", "M8 2.25l5.5 3L8 8.25l-5.5-3z"], ["ct ct2", "M2.5 8.25 8 11.25l5.5-3"], ["ct", "M2.5 10.75 8 13.75l5.5-3"]],
  },
  plugins: {
    builtin: [["bi", "M8 2.5l5 2.5v6L8 13.5 3 11V5z M3 5l5 2.5L13 5 M8 7.5v6"], ["bi-in", "M6.7 4.3L8 3.65l1.3.65L8 4.95z", 0]],
    discover: [["", "M8 2.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11z"], ["ds-n", "M10.2 5.8 9 9 5.8 10.2 7 7z"]],
    installed: [["in-a", "M8 2.75v7 M5.5 7.25 8 9.75 10.5 7.25"], ["in-t", "M3 10.25v3h10v-3"]],
  },
  settings: {
    general: [["", "M3 5h10 M3 11h10"], ["ge-1", "M6 3.5v3"], ["ge-2", "M10 9.5v3"]],
    usage: [["", "M2.5 10.75a5.5 5.5 0 1 1 11 0"], ["al-n", "M8 10.75l2.5-3"]],
    network: [["", "M8 2.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11z M2.5 8h11"], ["nw-m", "M8 2.5c1.6 1.7 2.3 3.5 2.3 5.5S9.6 11.8 8 13.5 M8 2.5C6.4 4.2 5.7 6 5.7 8s.7 3.8 2.3 5.5"]],
    models: [["md-c", "M4.5 4.5h7v7h-7z"], ["md-t", "M6.5 2.5v2 M9.5 2.5v2"], ["md-b", "M6.5 11.5v2 M9.5 11.5v2"], ["md-l", "M2.5 6.5h2 M2.5 9.5h2"], ["md-r", "M11.5 6.5h2 M11.5 9.5h2"], ["md-d", "M7 7h2v2H7z", 0]],
    privacy: [["pv-sh", "M8 2.5l4.5 1.8V8c0 2.8-2 4.6-4.5 5.5C5.5 12.6 3.5 10.8 3.5 8V4.3z"], ["m-ck", "M6 8l1.4 1.4L10.1 6.6", 0]],
    otel: [["ot dr", "M2.5 8.5h2.5l1.5-4 3 7 1.5-3h2.5"]],
    sync: [["sy-a", "M3.2 8.3a4.8 4.8 0 1 0 1.4-3.4 M2.8 2.9v2.4h2.4"], ["sy-h", "M8 5.6V8.3l1.9 1.2"]],
    plugins: [["p-slot", "M6.5 3h3v2a1.2 1.2 0 0 0 2.4 0V3h1.1v10.5H3.5v-3.2h2a1.2 1.2 0 0 0 0-2.4h-2V3z", 0], ["p-pc", "M6.5 3h3v2a1.2 1.2 0 0 0 2.4 0V3h1.1v10.5H3.5v-3.2h2a1.2 1.2 0 0 0 0-2.4h-2V3z"]],
    about: [["", "M8 2.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11z"], ["ab-s", "M8 7.5v3.5"], ["ab-d", "M8 5h.01"]],
  },
};
