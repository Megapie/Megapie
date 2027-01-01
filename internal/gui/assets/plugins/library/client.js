// Library: one set of instructions, MCP servers and skills, written into
// every agent that should have them (#29). magpie keeps the library in its
// own folder and writes each agent's files from it; what the user has in
// those files besides stays theirs, and every file is kept aside before
// magpie writes it. Everything shown here comes from /api/library.

function libraryPage(ctx, menu, main) {
  const ui = {
    page: main, lib: null, loading: null, tab: "instructions", modal: null, fits: [],
    nativeView: null, nativeLoading: false, changing: false, installFrom: "",
    picking: "", naming: false, pickFound: "",
  };
  const { sections, enabled, shownTabs, gatewayPage, tabsAgentless, rememberAgentless, LIB_KINDS, emptyLibrary } = menu;
  // every check of the plugin's below is libHidden's; bare { id } checks
  // (Instructions rows) look up covers and sharedBy on lib.agents
  const agentView = (id) => ui.lib?.agents?.find((x) => x.id === id);
  const isHidden = (a) => libHidden(a?.covers || a?.sharedBy ? a : agentView(a?.id) || a);

  let taken = 0;         // how many times lib was set, for a read to tell a newer answer came first
  let wholeAt = 0;       // the last time it was set whole, not a part of it
  const partAt = {};     // when each key was last set by a part of the page
  let shown = "";        // the tab the page last drew, which fades in only when it changes
  let tabPicked = false; // the reader picked the tab, here or before: with no agent the page opens on MCP otherwise
  try { const was = localStorage.getItem("magpie.libTab"); if (sections.includes(was)) { ui.tab = was; tabPicked = true; } else if (was) localStorage.removeItem("magpie.libTab"); } catch {}
  // installFrom: the tab whose Install from address is open, "" none
  function openInstall(kind) {
    if (ui.installFrom && ui.installFrom !== kind) panes[ui.installFrom].cancelInstall();
    ui.installFrom = kind;
    render();
    ui.page.querySelector(kind ? "[data-lib=source], [data-lib=plsource]" : "[data-lib=install-from]")?.focus();
  }
  function installButton(kind) {
    const open = ui.installFrom === kind;
    const b = button(t("Install from address"), "action lib-updall", () => openInstall(open ? "" : kind));
    b.dataset.lib = "install-from";
    b.setAttribute("aria-expanded", String(open));
    return b;
  }
  const hid = new Set(); // the write failures the reader hid, by agent and what (#3745)

  const GLYPH = {
    cmd: "M3 4.5h10v7H3z M5.5 7l1.5 1.2-1.5 1.3 M8.5 9.5h2",
    // a line of activity: the MCP calls row and view
    pulse: "M2 8.5h2.6L6.2 4.5l2.6 7 1.8-4.2.9 1.2H14",
    // a triangle with a mark: a failed call
    warn: "M8 3 13.5 12.5h-11z M8 6.8v2.6 M8 11.1v.1",
    web: "M8 2.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11z M2.5 8h11 M8 2.5c1.6 1.7 2.3 3.5 2.3 5.5S9.6 11.8 8 13.5 M8 2.5C6.4 4.2 5.7 6 5.7 8s.7 3.8 2.3 5.5",
    skill: "M4 2.5h6.5L12 4v9.5H4z M6 6h4 M6 8.5h4 M6 11h2.5",
    // the sidebar's Skills star (navicons.js NAV_SUB_IC.library.skills,
    // loaded later than this may draw): the Skill router row
    skills: "M8 3l1.4 3.6 3.6 1.4-3.6 1.4L8 13 6.6 9.4 3 8l3.6-1.4z",
    doc: "M4 2.5h5.5L12 5v8.5H4z M9.5 2.5V5H12",
    lock: "M5 7.5V5.5a3 3 0 0 1 6 0v2 M3.5 7.5h9v6h-9z",
    unlock: "M5 7.5V5.5a3 3 0 0 1 5.7-1.2 M3.5 7.5h9v6h-9z",
    edit: "M3 13l1.1-3.5L10.6 3a1.4 1.4 0 0 1 2 2L6.1 11.5z",
    link: "M6.2 9.8l3.6-3.6 M5 7.5L3.6 8.9a2.2 2.2 0 0 0 3.1 3.1L8.1 10.6 M11 8.5l1.4-1.4a2.2 2.2 0 0 0-3.1-3.1L7.9 5.4",
    folder: "M2.5 4h4l1.2 1.3h5.8v6.7h-11z",
    up: "M8 12.5v-9 M4.5 7 8 3.5 11.5 7",
    down: "M8 3.5v9 M4.5 9 8 12.5 11.5 9",
    trash: "M3.5 4.5h9 M6.5 4.5V3h3v1.5 M4.5 4.5l.6 8.5h5.8l.6-8.5",
    search: "M7 3a4 4 0 1 0 0 8 4 4 0 0 0 0-8z M10 10l3 3",
    out: "M9.5 3.5h3v3 M12.5 3.5 7.5 8.5 M11 9.5v3H3.5V5h3",
    // a skill going over the skill router, not through it; kept out, the
    // router's ring has its dot. Never out's box and arrow: that opens a page
    past: "M2.5 7.9a5.6 5.6 0 0 1 10.6-1.6 M13.5 3v3.6H9.9 M8 9.1a2.2 2.2 0 1 0 0 4.4 2.2 2.2 0 0 0 0-4.4z",
    pasts: "M2.5 7.9a5.6 5.6 0 0 1 10.6-1.6 M13.5 3v3.6H9.9 M8 9.1a2.2 2.2 0 1 0 0 4.4 2.2 2.2 0 0 0 0-4.4z M8 10.58a.72.72 0 1 0 0 1.44.72.72 0 0 0 0-1.44z",
    key: "M10 2.8a3.2 3.2 0 1 0 0 6.4 3.2 3.2 0 0 0 0-6.4z M7.8 8.2 3 13 M4.5 11.5 6 13",
    person: "M8 3a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5z M3.5 13.5c.6-2.4 2.3-3.6 4.5-3.6s3.9 1.2 4.5 3.6",
    back: "m9.5 4.5-3 3.5 3 3.5",
    power: "M8 2.5v5 M4.7 4.6a4.8 4.8 0 1 0 6.6 0",
    x: "M4.5 4.5l7 7 M11.5 4.5l-7 7",
    // an eye, open and struck through: a section shown again, or hidden
    eye: "M2.3 8s2.1-3.9 5.7-3.9S13.7 8 13.7 8s-2.1 3.9-5.7 3.9S2.3 8 2.3 8z M8 6.5a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3z",
    eyeOff: "M2.3 8s2.1-3.9 5.7-3.9S13.7 8 13.7 8s-2.1 3.9-5.7 3.9S2.3 8 2.3 8z M8 6.5a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3z M3 13 13 3",
    // Reconnect: a server connected to anew
    reconnect: "M12.6 8a4.6 4.6 0 1 1-1.35-3.25 M11.6 2.4v2.6H9",
  };

  const tilde = (p) => (ui.lib?.home && p?.startsWith(ui.lib.home) ? "~" + p.slice(ui.lib.home.length) : p || "");
  // ~/.agents/skills as this computer writes it: with backslashes on
  // Windows, as tilde gives the paths beside it (YujunT46308 on X: a
  // group's "13 in ~/.agents/skills" over a part headed ~\.agents\skills).
  // Every string here that names it goes through t, so t says it so.
  const SHARED_DIR = "~/.agents/skills";
  const sharedDir = (s) => ui.lib?.home?.includes("\\") && typeof s === "string" && s.includes(SHARED_DIR) ? s.replaceAll(SHARED_DIR, "~\\.agents\\skills") : s;
  const t = (s, vars) => sharedDir(globalThis.t(s, vars));
  const agentOf = (id) => ui.lib.agents.find((a) => a.id === id);
  const nameOf = (id) => agentOf(id)?.name || id;
  // An agent with no MCP of its own (Pi) reads its servers through an
  // extension, which each of its chips says.
  // An agent hidden on the Agents page is left out here too (#71): what it
  // already has stays with it, and a new server or skill isn't given to it.
  // One gone from this computer (gone: uninstalled, or its CLI) is listed
  // only on the rows of what it still has (withGone), for that to be taken
  // out: an agent that isn't installed was on every row (@jiahao_jayden).
  const shownAgents = () => gatewayPage() ? [] : ui.lib.agents.filter((a) => !a.gone && !isHidden(a));
  const agentless = () => !!ui.lib && (gatewayPage() || !ui.lib.agents.length);
  const AGENTLESS_TABS = ["instructions", "mcp", "skills"];
  // A gone one is on a row of a kind only while it still holds that kind
  // (holds: what of it is still on disk, windy on Discord: an uninstall
  // that deleted the agent's folder left it on every row).
  const withGone = (all, on, kind) => [...all, ...ui.lib.agents.filter((a) => a.gone && (!a.holds || a.holds.includes(kind)) && (on || []).includes(a.id) && !all.some((x) => x.id === a.id))];
  // Twins read the very same MCP file, or skills folder (Antigravity's
  // app and agy, both in ~/.gemini/config): one can't have a server or a
  // skill without the other, so they are one chip (ggbr on Discord).
  const twinned = (list, key) => list.map((a) => a[key]?.length ? { ...a, twins: a[key] } : a);
  const mcpAgents = () => twinned(shownAgents().filter((a) => a.mcp), "sameMCP")
    .map((a) => a.mcpVia ? { ...a, aside: t("{agent} reads MCP servers through the {ext} extension", { agent: a.name, ext: a.mcpVia }) } : a);
  const skillAgents = () => twinned(shownAgents().filter((a) => a.skills), "sameSkills");
  // A list of one row per agent (By agent, the router's agents) has twins
  // as one row too (xMopf7RF on X: Antigravity and Antigravity CLI were two
  // rows of 6/6 servers over one mcp_config.json): named for all of them,
  // shortest first, as the Instructions page's row is, with that one's icon
  // and id; members are every twin's id, which a switch on the row is for.
  // One gone is a row of its own, as its chip is.
  function twinRows(list, key) {
    const out = [], done = new Set();
    for (const a of list) {
      if (done.has(a.id)) continue;
      done.add(a.id);
      const ms = a.gone ? [a] : [a, ...(a[key] || []).map((id) => list.find((x) => x.id === id)).filter((x) => x && !done.has(x.id) && !x.gone)];
      ms.forEach((m) => done.add(m.id));
      if (ms.length < 2) { out.push(a); continue; }
      const by = [...ms].sort((x, y) => x.name.length - y.name.length);
      out.push({ ...by[0], name: by.map((m) => m.name).join(" · "), members: by.map((m) => m.id), twins: by.slice(1).map((m) => m.id), all: by });
    }
    return out;
  }
  const membersOf = (a) => a.members || [a.id];
  // what a twins' row says of them, over its name
  const twinsTip = (a) => a.all ? t("{agents} read the same files: this one switch is for all of them", { agents: a.all.map((m) => m.name).join(", ") }) : "";
  // its name, with that said over it
  const rowName = (a) => { const n = el("div", "name", a.name); if (a.all) n.title = twinsTip(a); return n; };
  // The agents chosen on the Agents page: those it has in view, not folded
  // under Not set up (Norethcy on X). The Library lists them, and every
  // agent an item is on for; the others wait behind one chip or row that
  // opens them. None while there's no choice: nothing set up yet, or
  // every agent in view.
  let chosenAt = null;
  function chosen() {
    if (typeof state === "undefined" || !state.agents?.length || typeof arrangeAgents !== "function") return null;
    if (chosenAt?.agents !== state.agents || chosenAt.settings !== state.settings) {
      const { all, shown } = arrangeAgents();
      chosenAt = { agents: state.agents, settings: state.settings, listed: new Set(all.map((a) => a.id)),
        ids: shown.length && shown.length < all.length ? new Set(shown.map((a) => a.id)) : null };
    }
    return chosenAt.ids && chosenAt;
  }
  // one the Agents page lists and doesn't have in view. A profile
  // (hermes#coder) goes with its agent, twins with each other, and an
  // entry with the plugin's agent it covers (TRAE CN with trae-local)
  function unchosen(a) {
    const c = chosen();
    if (!c) return false;
    const ids = [a.id, ...(a.twins || []), ...(a.covers || []), ...(a.sharedBy || [])].flatMap((id) => [id, familyOf(id)]);
    return ids.some((id) => c.listed.has(id)) && !ids.some((id) => c.ids.has(id));
  }
  // what a new item starts with: the agents chosen, or all when none is
  const chosenOf = (list) => { const l = list.filter((a) => !unchosen(a)); return l.length ? l : list; };
  // a list of agents' rows: those chosen or on, and the rest, which go
  // behind one row (foldedRow, under the Agents page's Not set up) while
  // three or more do and one stays: two folded into one saved a row and
  // hid two off agents beside an off one shown (ggbr on Discord, Codex and
  // Antigravity folded on Instructions, DeepSeek Harness a row). Once
  // opened (key), a list stays open
  const opened = new Set();
  function splitChosen(rows, key, isOn, agentOf = (r) => r) {
    const rest = opened.has(key) ? [] : rows.filter((r) => !isOn(r) && unchosen(agentOf(r)));
    if (rest.length < 3 || rest.length === rows.length) return [rows, []];
    return [rows.filter((r) => !rest.includes(r)), rest];
  }
  // one row for a list of agents: a couple of names, how many, and why
  // they're folded when it's not plain (why). Its mark sits in the icon
  // column, the size of the icons above it, so the names line up with
  // theirs.
  function foldedRow(list, open, why) {
    const row = el("button", "row lib-row lib-hubfolded");
    row.type = "button";
    const mark = el("span", "ic lib-foldmark");
    mark.append(svg(DOTS, 14, 2));
    const names = list.length > 2
      ? t("{first} and {n} more", { first: list.slice(0, 2).map((a) => a.name).join(", "), n: list.length - 2 })
      : list.map((a) => a.name).join(", ");
    row.append(mark, el("span", "name", names));
    if (why) row.append(el("span", "note lib-foldwhy", why));
    row.append(svg("M6 3.5l4.5 4.5L6 12.5", 12, 1.6));
    row.onclick = (e) => { e.stopPropagation(); open(); };
    return row;
  }
  function glyph(d, cls = "lib-glyph") {
    const g = el("span", cls);
    g.append(svg(d, 16, 1.3));
    return g;
  }
  // A row's mark: the thing's own icon where the market knows it, else a
  // glyph for what it is, or a repository's initial when named
  function mark(url, d, name) {
    if (!url && !name) return glyph(d);
    const box = logo(url, name);
    box.classList.add("lib-logo");
    if (!name) box.querySelector("img").onerror = () => box.replaceWith(glyph(d));
    return box;
  }
  function button(text, cls, onclick) {
    const b = el("button", "text " + (cls || ""), text);
    b.onclick = (e) => { e.stopPropagation(); onclick(e, b); };
    return b;
  }
  // a path shown on the page: a click shows it in the file manager
  function pathLink(p) {
    const b = el("button", "lib-path", tilde(p));
    b.title = t("Show in {fm}", { fm: fileManager() });
    b.onclick = (e) => { e.stopPropagation(); reveal(p); };
    return pathMenu(b, p);
  }
  // a right-click on a path copies it whole, the home folder written out
  // (a user on X: 右键复制路径).
  function pathMenu(node, p) {
    node.oncontextmenu = (e) => {
      e.preventDefault();
      e.stopPropagation();
      const again = agentMenu?.anchor === node;
      closeAgentMenu();
      closeProtoMenu();
      if (again) return;
      const acts = [{ name: t("Copy path"), literal: true, icon: COPY_ICON, tip: p, run: () => copy(p, t("Path")) },
        { name: t("Show in {fm}", { fm: fileManager() }), literal: true, icon: GLYPH.folder, run: () => reveal(p) }];
      openRowMenu(node, acts, { x: e.clientX, y: e.clientY });
    };
    return node;
  }
  function fileManager() { return /^Mac/.test(navigator.platform) ? "Finder" : /^Win/.test(navigator.platform) ? "Explorer" : t("the file manager"); }
  // the app's webview opens no new windows: a link goes to the system browser
  function browse(u) { api("open", { url: u }).catch((e) => status(e.message, "err")); }
  function reveal(p) { api("library/reveal", { path: p }).catch((e) => status(e.message, "err")); }

  // A switch: on or off, nothing between.
  function toggle(on, label, onChange) {
    const s = el("button", "lib-switch" + (on ? " on" : ""));
    s.setAttribute("role", "switch");
    s.setAttribute("aria-checked", on ? "true" : "false");
    s.setAttribute("aria-label", label);
    s.append(el("i"));
    s.onclick = (e) => { e.stopPropagation(); onChange(!on); };
    return s;
  }

  // An agent's icon, made once and copied: a list of hundreds of skills has
  // a chip for each agent on every row, and making each icon afresh (its
  // image, and a probe of whether it loads) was most of drawing the list.
  // One whose picture didn't load is let go, so the next row makes it
  // afresh: kept, its copies would all be empty until the page was loaded
  // again (as Claude Code's were seen to, in the skills list).
  // It's made apart from the Providers page's kept icons, which are its
  // own rows' to take back.
  const icons = new Map();
  function agentIcon(name) {
    let i = icons.get(name);
    if (!i) {
      const kept = keptIcons;
      keptIcons = null;
      try { i = icon(name); } finally { keptIcons = kept; }
      icons.set(name, i);
      const im = i.querySelector(":scope > img");
      if (im) im.onerror = () => { if (icons.get(name) === i) icons.delete(name); };
      greyIcon(i);
    }
    return i.cloneNode(true);
  }
  // A copy already drawn whose picture failed asks for it again, a few
  // times and a little later each time; the grey copy is left to the filter.
  document.addEventListener("error", (e) => {
    const im = e.target;
    if (im.tagName !== "IMG" || im.classList.contains("grey") || !im.parentElement?.classList.contains("ic") || !im.closest("#view-library, #modal.lib")) return;
    const n = +(im.dataset.tries || 0);
    if (n >= 3) return;
    im.dataset.tries = n + 1;
    setTimeout(() => { if (im.isConnected) im.src = srcOf(im) + "?try=" + (n + 1); }, 400 * (n + 1));
  }, true);
  const srcOf = (im) => (im.getAttribute("src") || "").split("?")[0];

  // A chip's icon is grey while its agent hasn't the item. A filter made it
  // so on every paint of every chip — most of what a scroll through
  // hundreds of skills painted — so it's made grey once instead: a picture
  // gets a grey copy (by the filter's own sum), which stands in for
  // it once ready, and an icon drawn in the text's colour takes that colour
  // grey (library.css). Until then, or if it can't be, the filter does it.
  function greyIcon(i) {
    if (i.querySelector(":scope > .mask, :scope > svg")) { i.classList.add("flat"); return; }
    const src = i.querySelector(":scope > img") && srcOf(i.querySelector(":scope > img"));
    if (!src) return;
    greyCopy(src).then((url) => {
      if (!url) return;
      const add = (ic) => {
        if (ic.classList.contains("baked")) return;
        const g = el("img", "grey");
        g.src = url;
        g.alt = "";
        g.draggable = false;
        ic.append(g);
        ic.classList.add("baked");
      };
      add(i);
      for (const x of document.querySelectorAll(".lib-ag > .ic:not(.baked) > img")) if (srcOf(x) === src) add(x.parentElement);
    }, () => {});
  }
  // grayscale(1)'s own sum: each colour's red, green and blue become this
  const lum = (r, g, b) => Math.round(r * .2126 + g * .7152 + b * .0722);
  let tint;
  function greyColour(v) {
    tint ||= document.createElement("canvas").getContext("2d");
    // a colour in any spelling, read back as #rrggbb or rgba(…); anything
    // else (none, url(#…), currentColor) is left as it is
    if (/^\s*(none|currentcolor|inherit|transparent|url\()/i.test(v)) return v;
    tint.fillStyle = "#010203";
    tint.fillStyle = v;
    const c = tint.fillStyle;
    let m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(c);
    if (m) {
      if (c === "#010203" && !/010203/.test(v)) return v;
      const y = lum(parseInt(m[1], 16), parseInt(m[2], 16), parseInt(m[3], 16)).toString(16).padStart(2, "0");
      return "#" + y + y + y;
    }
    m = /^rgba?\(\s*([\d.]+),\s*([\d.]+),\s*([\d.]+)(?:,\s*([\d.]+))?\s*\)$/.exec(c);
    if (!m) return v;
    const y = lum(+m[1], +m[2], +m[3]);
    return `rgba(${y}, ${y}, ${y}, ${m[4] ?? 1})`;
  }
  async function greyCopy(src) {
    const r = await fetch(src);
    if (!r.ok) return null;
    let blob;
    if (/svg/.test(r.headers.get("content-type") || "") || /\.svg$/.test(src)) {
      // the drawing with each of its colours made grey — the same as the
      // filter, which is a sum over each colour (blending and gradients
      // mix colours in sRGB, as the filter does, so they come out the same)
      // and drawn as sharp as the drawing itself
      // (a name inside another, as data-fill, is left: checked by hand, as a
      // lookbehind in the pattern is a syntax error before Safari 16.4, #220)
      const inWord = (s, at) => /[\w-]/.test(s[at - 1] || "");
      const s = (await r.text()).replace(/(fill|stroke|stop-color|flood-color|lighting-color|color)(\s*=\s*)(["'])([^"']*)\3/g, (all, k, eq, q, v, at, s) => inWord(s, at) ? all : k + eq + q + greyColour(v) + q)
        .replace(/(fill|stroke|stop-color|flood-color|lighting-color|color)(\s*:\s*)([^;"'}]+)/g, (all, k, eq, v, at, s) => inWord(s, at) ? all : k + eq + greyColour(v));
      if (/<(image|feColorMatrix|feComponentTransfer|feTurbulence)\b/.test(s)) return null; // a colour the sum can't reach
      blob = new Blob([s], { type: "image/svg+xml" });
    } else {
      // a picture made grey pixel by pixel
      const im = new Image();
      im.src = URL.createObjectURL(await r.blob());
      await im.decode();
      const c = document.createElement("canvas");
      c.width = im.naturalWidth;
      c.height = im.naturalHeight;
      const x = c.getContext("2d");
      x.drawImage(im, 0, 0);
      URL.revokeObjectURL(im.src);
      const d = x.getImageData(0, 0, c.width, c.height), p = d.data;
      for (let k = 0; k < p.length; k += 4) p[k] = p[k + 1] = p[k + 2] = p[k] * .2126 + p[k + 1] * .7152 + p[k + 2] * .0722;
      x.putImageData(d, 0, 0);
      blob = await new Promise((done) => c.toBlob(done));
      if (!blob) return null;
    }
    const url = URL.createObjectURL(blob);
    const t = new Image();
    t.src = url;
    await t.decode(); // ready before it stands in, so nothing blinks
    return url;
  }

  // How far a row's chips close up (#936) follows the row's width: each goes
  // further under the one before so the hand stays in about half the row.
  // It is measured here, rounded to a whole pixel and set only when that
  // changes, not worked out in CSS from 48cqw: a value in container units
  // is worked out again for every chip on every change of the window's
  // width, and with 196 skills of 24 chips each a resize spent ~0.5s a step
  // on it (lexrus on X).
  const handSizes = new ResizeObserver((entries) => {
    for (const e of entries) {
      const row = e.target, box = row._hand;
      if (!row.isConnected || !box || box.parentElement !== row) { handSizes.unobserve(row); continue; }
      const w = e.contentBoxSize?.[0]?.inlineSize ?? e.contentRect.width;
      // a skills list's rows, parts and headings are one width, padded
      // more or less: each hand closes up as a row's (padded 24px) does,
      // so their chips stay in one column
      const b = e.borderBoxSize?.[0]?.inlineSize;
      handWant.delete(row);
      if (!(w > 0)) continue;
      const at = b && box.closest(".lib-groups") ? b - 24 : w;
      // handFirst measures new rows before paint. Never change the gap in
      // a delivery, even for a row just revealed: wrapping its text can
      // change its own height and end WebKit's delivery in a loop (#8833).
      handWant.set(row, at);
    }
    if (handWant.size && !handFrame) handFrame = requestAnimationFrame(() => {
      handFrame = 0;
      for (const [row, w] of handWant) if (row.isConnected && row._hand?.parentElement === row) handGap(row._hand, w);
      handWant.clear();
    });
  });
  const handWant = new Map(), handNew = new Set();
  let handFrame = 0;
  ctx.onDispose(() => { cancelAnimationFrame(handFrame); handWant.clear(); handNew.clear(); });
  // A new hand's gap is set before it is first drawn, outside the
  // observer's delivery (#8833): every new row's width is read, then every
  // gap written, so no write makes the next read lay the page out again.
  // A row not laid out yet (a closed group's) is left to the observer.
  function handFirst() {
    const rows = [...handNew].filter((r) => r.isConnected && r._hand?.parentElement === r);
    handNew.clear();
    const ws = rows.map((r) => {
      if (r._hand.closest(".lib-groups")) return r.offsetWidth - 24;
      const s = getComputedStyle(r);
      return r.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight);
    });
    rows.forEach((r, i) => { if (ws[i] > 0) handGap(r._hand, ws[i]); });
  }
  function handGap(box, w) {
    const setGap = (property, count) => {
      const gap = Math.min(3, Math.max(-19, Math.round((0.48 * w - 60 - count * 24) / Math.max(1, count - 1)))) + "px";
      if (box.style.getPropertyValue(property) !== gap) box.style.setProperty(property, gap);
    };
    // in the skills' list each hand is as wide as the widest can be, so
    // its chips close up as that one's do (drawSkills, --lib-hand-cols)
    setGap("--lib-gap", Math.max(box._n || 1, box.closest(".lib-groups")?._handCols || 0));
    const columns = box.parentElement.parentElement?._mcpAgentCount;
    if (columns) setGap("--lib-mcp-gap", columns);
  }
  function handRoom(row, box, n) {
    box._n = n;
    row._hand = box;
    if (!handNew.size) queueMicrotask(handFirst);
    handNew.add(row);
    handSizes.observe(row);
  }

  // Enter through the chips, leave through the whole row. A live profile
  // menu takes focus outside the row; keep its anchor until the menu closes.
  const focusSelector = CSS.supports("selector(:focus-visible)") ? ":focus-visible" : ":focus";
  function holdHand(row, box) {
    let inside = false;
    function update() {
      const focus = document.activeElement;
      const active = inside || box.querySelector(".profiles.open") || (focus?.parentElement === box && focus.matches(focusSelector));
      box.classList.toggle("fanned", !!active);
      if (!active && box._later) {
        const refresh = box._later;
        box._later = null;
        refresh();
      }
    }
    box.onmouseenter = () => { inside = true; update(); };
    row.onmouseleave = () => { inside = false; update(); };
    box.addEventListener("focusin", update);
    box.addEventListener("focusout", () => queueMicrotask(update));
    for (const c of box.querySelectorAll(".profiles")) {
      new MutationObserver(update).observe(c, { attributes: true, attributeFilter: ["aria-expanded"] });
    }
    if (box.matches(":hover")) box.onmouseenter();
    else update();
  }

  // Agent chips for a server or a skill: each agent that could have it, lit
  // when it does. A chip whose agent couldn't be given it says why. One that
  // has it whatever is ticked (opts.always: a skill kept in ~/.agents/skills,
  // which the agent reads itself, #595) is lit, can't be clicked, and says
  // why; it is left out of what a click sends, and keeps what it had.
  function agentChips(all, on, onChange, opts = {}) {
    on ||= [];
    const box = el("div", "lib-agents");
    // a row's profiles of one agent (hermes#coder, omp#work…) are one chip
    // that opens a menu of them, not one icon each (Yanzhongixuy on X: 20
    // Hermes glyphs in a row)
    const shown = handOf(all, onChange.rows ? profileFamilies(all) : new Map());
    // agents not chosen on the Agents page that haven't it wait behind one
    // chip, +n, while two or more do and one stays; once opened, a row
    // stays open (opts.key, or its change's)
    const key = opts.key || onChange.key;
    box._binding = onChange.binding;
    box._key = key;
    // an agent on for any item of the row's list waits on none of its
    // rows: a server turned off or a source no agent has gets the chips
    // and All the rows that have them get, not one chip and +n (ggbr on
    // Discord)
    const used = opts.used || onChange.used?.();
    const asleep = (g) => (g.a ? [g.a] : g.twins || g.members).every((a) => unchosen(a) && !on.includes(a.id) && !used?.has(a.id) && !opts.has?.(a) && !opts.always?.(a) && !a.gone);
    let folded = (key ? opened.has(key) : onChange.opened) ? [] : shown.filter(asleep);
    if (folded.length < 2 || folded.length === shown.length) folded = [];
    const near = opts.layout?.near || shown.filter((g) => !folded.includes(g));
    if (opts.layout) folded = opts.layout.folded;
    const count = near.length + (folded.length ? 1 : 0);
    box._layout = { near, folded, all };
    box._pinned = (layout) => agentChips(layout.all, on, onChange, { ...opts, layout });
    box.style.setProperty("--lib-agent-count", count);
    // the row it is put in says so (.with-agents), for its name's room:
    // Safari before 15.4 has no :has(). Every caller appends it at once.
    queueMicrotask(() => {
      const row = box.parentElement;
      // A row made just to refresh another one's buttons never goes live.
      if (!row?.isConnected || !row.classList.contains("lib-row")) return;
      row.classList.add("with-agents");
      handRoom(row, box, count);
      holdHand(row, box);
    });
    for (const [i, g] of near.entries()) {
      if (g.family) { box.append(profileChip(g, i, near.length, all, on, onChange, opts)); continue; }
      if (g.twins) { box.append(twinChip(g.twins, i, near.length, all, on, onChange, opts)); continue; }
      const a = g.a;
      const always = opts.always?.(a) || "";
      const has = on.includes(a.id) || !!always;
      const c = el("button", "lib-ag" + (has ? " on" : "") + (always ? " always" : ""));
      c.dataset.agent = a.id;
      // how many chips are to its right, how far it slides into the hand
      c.style.setProperty("--k", near.length - 1 - i);
      c.append(agentIcon(a.icon));
      if (opts.names) c.append(el("span", "n", a.name));
      const problem = !always && opts.problems?.[a.id];
      const blocked = always || opts.blocked?.(a);
      const via = !has && opts.via?.(a);
      let tip = has ? t("{agent} has it — click to take it away", { agent: a.name }) : t("Give it to {agent}", { agent: a.name });
      if (via) { c.classList.add("via"); tip = t("{agent} reads it through {other} — click to give it its own", { agent: a.name, other: via }); }
      if (problem) { c.classList.add("warn"); tip = a.name + ": " + problem; }
      // not disabled: a disabled button tells nothing on a click, and
      // WebKit shows it no tooltip either — 蓝猫 clicked Claude Desktop's
      // grey chip for a remote server and nothing said why
      if (blocked) { c.classList.add("blocked"); c.setAttribute("aria-disabled", "true"); tip = blocked; }
      if (a.gone) { c.classList.add("gone"); tip = t("{agent} isn't installed here — click to take it away", { agent: a.name }); }
      c.title = a.aside && !problem && !blocked ? tip + "\n" + a.aside : tip;
      c.setAttribute("aria-pressed", has ? "true" : "false");
      // What's lit is read off the chips clicked, not the list they were
      // drawn with: a row's chips change in place, several clicks before
      // magpie has answered the first, and take on the handlers of chips
      // drawn for them (morphChips). An agent not shown keeps what it has.
      c.onclick = (e) => {
        e.stopPropagation();
        const me = e.currentTarget;
        if (cannot(me)) { status(me.title, "warn", 8000); return; }
        const lit = litOf(me.parentElement);
        const kept = keptOf(me.parentElement, all, on);
        onChange([...kept, ...(lit.includes(a.id) ? lit.filter((x) => x !== a.id) : [...lit, a.id])], me);
      };
      box.append(c);
    }
    if (folded.length) {
      const m = el("button", "lib-ag more", "+" + folded.length);
      m.dataset.more = String(folded.length);
      m.title = t("Show {n} more", { n: folded.length });
      m.setAttribute("aria-label", m.title);
      m.onclick = (e) => {
        e.stopPropagation();
        const was = e.currentTarget.parentElement;
        if (key) opened.add(key); else onChange.opened = true;
        const fresh = agentChips(all, [...keptOf(was, all, on), ...litOf(was)], onChange, { ...opts, layout: null });
        was.replaceWith(fresh);
        const first = (folded[0].a || (folded[0].twins || folded[0].members)[0]).id;
        [...fresh.children].find((x) => idsOf(x).includes(first))?.focus();
      };
      box.append(m);
    }
    if (opts.all) allChip(box, all, on, onChange, opts);
    opts.dress?.(box);
    return box;
  }

  // the agents any item of a list is on for, read once a take
  let usedAt = -1;
  const usedBy = new Map();
  function usedIn(key, of) {
    if (usedAt !== taken) { usedAt = taken; usedBy.clear(); }
    if (!usedBy.has(key)) usedBy.set(key, new Set(of()));
    return usedBy.get(key);
  }
  const listUsed = (list) => usedIn(list, () => (ui.lib[list] || []).flatMap((x) => x.agents || []));
  // A sheet's agent pick (adding a server or skills, editing one) has the
  // chips and All its list's rows have: an agent on for any item of the
  // list is shown, not one chip and +n (ggbr on Discord, Magpie Image's
  // sheet). The box keeps its one change, so a +n opened stays open as the
  // chips are drawn again on each click.
  function sheetPick(box, list, set) {
    if (!box._pick) {
      box._pick = (next) => set(next);
      box._pick.used = () => listUsed(list);
    }
    return box._pick;
  }

  // a hand's chips before any waits behind +n: one an agent, or its twins,
  // or its profiles (fams)
  function handOf(all, fams) {
    const shown = [], made = new Set(), twins = twinGroups(all);
    for (const a of all) {
      const f = familyOf(a.id), tw = twins.get(a.id);
      if (tw) { if (!made.has(tw)) { made.add(tw); shown.push({ twins: tw }); } }
      else if (!fams.has(f)) shown.push({ a });
      else if (!made.has(f)) { made.add(f); shown.push({ family: f, members: fams.get(f) }); }
    }
    return shown;
  }

  // Twins shown together, each a group of all its twins: not one
  // gone, whose chip says so on its own.
  function twinGroups(all) {
    const by = new Map();
    for (const a of all) {
      if (!a.twins?.length || by.has(a.id) || a.gone) continue;
      const g = [a, ...a.twins.map((id) => all.find((x) => x.id === id)).filter((x) => x && !x.gone && !by.has(x.id))];
      if (g.length > 1) for (const x of g) by.set(x.id, g);
    }
    return by;
  }
  // Twins' one chip, named for the shortest of their names (Antigravity,
  // not Antigravity CLI): a click gives the item to all of them, or takes
  // it from all of them.
  function twinChip(ms, i, count, all, on, onChange, opts) {
    const main = ms.reduce((m, a) => (a.name.length < m.name.length ? a : m));
    const ids = ms.map((a) => a.id);
    const always = ms.map((a) => opts.always?.(a)).find(Boolean) || "";
    const c = el("button", "lib-ag twins" + (always ? " always" : ""));
    c.dataset.members = ids.join("\t");
    c.dataset.fixed = always ? c.dataset.members : "";
    c.style.setProperty("--k", count - 1 - i);
    c.append(agentIcon(main.icon));
    if (opts.names) c.append(el("span", "n", main.name));
    paintProfiles(c, always ? [] : ids.filter((id) => on.includes(id)));
    const has = c.classList.contains("on");
    const problem = !always && ms.map((a) => opts.problems?.[a.id]).find(Boolean);
    const blocked = always || ms.map((a) => opts.blocked?.(a)).find(Boolean);
    let tip = has ? t("{agent} has it — click to take it away", { agent: main.name }) : t("Give it to {agent}", { agent: main.name });
    if (problem) { c.classList.add("warn"); tip = main.name + ": " + problem; }
    if (blocked) { c.classList.add("blocked"); c.setAttribute("aria-disabled", "true"); tip = blocked; }
    c.title = tip + "\n" + t("{agents} read the same files: this one switch is for all of them", { agents: ms.map((a) => a.name).join(", ") });
    c.onclick = (e) => {
      e.stopPropagation();
      const me = e.currentTarget;
      if (cannot(me)) { status(me.title, "warn", 8000); return; }
      const lit = litOf(me.parentElement);
      const kept = keptOf(me.parentElement, all, on);
      const off = memberOn(me).length > 0;
      onChange([...kept, ...(off ? lit.filter((x) => !ids.includes(x)) : [...new Set([...lit, ...ids])])], me);
    };
    return c;
  }

  // The agent a profile belongs to: hermes#coder and hermes are Hermes,
  // omp#work and omp are omp.
  const familyOf = (id) => id.replace(/#.*/, "");
  // Three or more of an agent's own and its profiles are one chip; fewer
  // fit the row as they are.
  function profileFamilies(all) {
    const by = new Map();
    for (const a of all) {
      const f = familyOf(a.id);
      if (!by.has(f)) by.set(f, []);
      by.get(f).push(a);
    }
    for (const [f, ms] of [...by]) if (ms.length < 3 || !ms.some((a) => a.id !== f)) by.delete(f);
    return by;
  }
  // The agents a chip stands for: its own, or the profiles of a group.
  const idsOf = (x) => x.dataset.members ? x.dataset.members.split("\t") : x.dataset.agent ? [x.dataset.agent] : [];
  const isChip = (x) => !!(x.dataset.agent || x.dataset.members);
  const memberOn = (x) => x.dataset.members ? (x.dataset.lit ? x.dataset.lit.split("\t") : []) : x.getAttribute("aria-pressed") === "true" ? [x.dataset.agent] : [];
  // A group's chip: lit when any profile has the item, dashed while only
  // some do, with how many in the corner.
  function paintProfiles(c, lit) {
    const n = lit.length, total = idsOf(c).length - (c.dataset.fixed ? c.dataset.fixed.split("\t").length : 0);
    c.dataset.lit = lit.join("\t");
    const has = n > 0 || !!c.dataset.fixed;
    c.classList.toggle("on", has);
    c.classList.toggle("some", n > 0 && n < total);
    c.setAttribute("aria-pressed", has ? "true" : "false");
    const k = c.querySelector(":scope > .cnt");
    if (k) k.textContent = n + (c.dataset.fixed ? c.dataset.fixed.split("\t").length : 0) || "";
  }
  function profileChip(g, i, count, all, on, onChange, opts) {
    const ms = g.members, main = ms.find((a) => a.id === g.family) || ms[0];
    const always = new Map(ms.map((a) => [a.id, opts.always?.(a) || ""]).filter(([, w]) => w));
    const fixed = ms.filter((a) => always.has(a.id)).map((a) => a.id);
    const lit = ms.filter((a) => on.includes(a.id) && !fixed.includes(a.id)).map((a) => a.id);
    const name = main.id === g.family ? main.name : main.name.split(" · ")[0];
    const c = el("button", "lib-ag profiles");
    c.dataset.members = ms.map((a) => a.id).join("\t");
    c.dataset.fixed = fixed.join("\t");
    c.style.setProperty("--k", count - 1 - i);
    c.append(agentIcon(main.icon));
    if (opts.names) c.append(el("span", "n", name));
    c.append(el("span", "cnt"));
    paintProfiles(c, lit);
    const problems = ms.filter((a) => opts.problems?.[a.id]);
    if (problems.length) c.classList.add("warn");
    c.setAttribute("aria-haspopup", "menu");
    c.setAttribute("aria-expanded", "false");
    // The menu can outlive a reply. Its second click must compare with
    // the current group, not with the group that opened the menu.
    c._choose = (me) => onChange([...keptOf(me.parentElement, all, on), ...litOf(me.parentElement)], me);
    c.title = problems.length ? name + ": " + problems.map((a) => a.name + ": " + opts.problems[a.id]).join("\n") : name;
    c.onclick = (e) => {
      e.stopPropagation();
      const me = e.currentTarget;
      const pick = ms.filter((a) => !fixed.includes(a.id) && !opts.blocked?.(a));
      const stuck = ms.filter((a) => !fixed.includes(a.id) && opts.blocked?.(a) && memberOn(me).includes(a.id)).map((a) => a.id);
      const menu = [{ v: "\x00" + g.family, group: pick.map((a) => a.id), name, literalName: true, note: "" },
        ...pick.map((a) => ({ v: a.id, name: a.name, literalName: true, note: "", title: opts.problems?.[a.id] || "" }))];
      openProtoMenu(me, menu, memberOn(me).filter((id) => !stuck.includes(id)), (next) => {
        const now = [...stuck, ...next.filter((id) => pick.some((a) => a.id === id))];
        paintProfiles(me, now);
        me._choose(me);
      }, name, "", "left", true);
    };
    return c;
  }

  // cannot says a chip's agent can't be given the item, or has it whatever
  // is ticked: a click says why rather than switching it
  const cannot = (c) => c.getAttribute("aria-disabled") === "true";

  // The agents a row's chips have lit by a click: not one lit because it
  // has the item whatever is ticked.
  function litOf(box) {
    return [...box.children].filter((x) => isChip(x) && !x.classList.contains("always")).flatMap(memberOn);
  }
  // What a click leaves as it was: an agent not shown, and one that has the
  // item whatever is ticked, whose chip can't be clicked.
  function keptOf(box, all, on) {
    const fixed = [...box.children].filter((x) => x.classList.contains("always")).map((x) => x.dataset.agent)
      .concat([...box.children].flatMap((x) => x.dataset.fixed ? x.dataset.fixed.split("\t") : []));
    return on.filter((id) => !all.some((x) => x.id === id) || fixed.includes(id));
  }

  // All, ahead of a row's chips: one click gives the item to every agent
  // shown that can take it (not those a chip is greyed out for: no SSE, no
  // remote server), and when they all have it, takes it from every one.
  // An agent not shown keeps what it has, as with a chip. The pickers that
  // choose the agents before an item is added (installing skills, adding or
  // bringing in servers) have it too (#1531): most start with every agent
  // lit, and one agent alone was a click on each of the others.
  function allChip(box, all, on, onChange, opts = {}) {
    const can = [...box.children].filter((c) => isChip(c) && !cannot(c) && !c.classList.contains("gone")).flatMap((c) => c.dataset.members ? idsOf(c).filter((id) => !c.dataset.fixed?.split("\t").includes(id) && !opts.blocked?.(all.find((a) => a.id === id))) : [c.dataset.agent]);
    if (can.length < 2) return;
    const c = el("button", "lib-ag all", t("All"));
    c.dataset.all = "1";
    c._can = can;
    c.onclick = (e) => {
      e.stopPropagation();
      const me = e.currentTarget;
      const lit = litOf(me.parentElement);
      const kept = keptOf(me.parentElement, all, on);
      onChange(can.every((id) => lit.includes(id)) ? kept : [...new Set([...kept, ...lit, ...can])], me);
    };
    box.prepend(c);
    paintAll(box);
  }
  // the All chip shows whether every agent that can take the item has it
  function paintAll(box) {
    const c = box.querySelector(":scope > .lib-ag.all");
    if (!c) return;
    const can = [...box.children].filter((x) => x.dataset.agent && !cannot(x) && !x.classList.contains("gone"));
    const groups = [...box.children].filter((x) => x.dataset.members);
    const n = can.length + groups.reduce((k, g) => k + idsOf(g).length - (g.dataset.fixed ? g.dataset.fixed.split("\t").length : 0), 0);
    const full = can.every((x) => x.getAttribute("aria-pressed") === "true") && groups.every((g) => g.dataset.lit.split("\t").filter(Boolean).length === idsOf(g).length - (g.dataset.fixed ? g.dataset.fixed.split("\t").length : 0));
    c.classList.toggle("on", full);
    c.setAttribute("aria-pressed", full ? "true" : "false");
    c.title = full ? t("Every agent that can take it has it — click to take it from all {n}", { n }) : t("Give it to all {n} agents that can take it", { n });
  }

  // A group and one of its rows can write the same skill. Send clicks in
  // order, replaying only the unanswered ones over the last saved view.
  // A row POST replaces its entire list, but a click only changes some ids.
  // Rebuild the list from the confirmed choices when the POST reaches the front.
  const chipWrites = [];
  let savedView = null, refused = 0;
  function chipView() {
    ui.lib = savedView;
    if (!chipWrites.length) return;
    ui.lib = { ...savedView };
    for (const { list, names, body, apply } of chipWrites) {
      ui.lib[list] = ui.lib[list].map((x) => {
        if (body.dir) return x.dir === body.dir ? apply(x) : x;
        return names.has(x.name) ? { ...x, agents: apply(x) } : x;
      });
    }
  }

  function writeRow(job, c, next, read, update) {
    const item = (view) => view[job.list].find((x) => job.body.dir ? x.dir === job.body.dir : x.name === job.body.name);
    const before = read(item(ui.lib)) || [];
    const changes = new Map();
    // All acts on its eligible set. A menu click only changes the profiles
    // it toggled, not the others that were lit when the menu opened.
    for (const id of c._can || idsOf(c)) {
      const on = next.includes(id);
      if (!c.classList.contains("profiles") || before.includes(id) !== on) changes.set(id, on);
    }
    function agents(x) {
      const on = new Set(read(x));
      for (const [id, lit] of changes) {
        if (lit) on.add(id); else on.delete(id);
      }
      return [...on];
    }
    job.changes = changes;
    job.apply = (x) => update ? update(x, agents(x)) : agents(x);
    job.resolve = () => agents(item(savedView));
    return writeChips(job);
  }

  function writeChips(job) {
    // Never edit the request on the wire, or merge across an intervening
    // click on a parent/child. A row sends its final set. In a group the
    // last on/off for each agent wins, independently of the others.
    for (let i = chipWrites.length - 1; i > 0 && chipWrites[i].key === job.key; i--) {
      const prev = chipWrites[i].body;
      if (job.changes) {
        for (const [id, on] of chipWrites[i].changes) if (!job.changes.has(id)) job.changes.set(id, on);
      } else if (prev.on === job.body.on) {
        job.body.agents = [...new Set([...prev.agents, ...job.body.agents])];
      } else {
        prev.agents = prev.agents.filter((id) => !job.body.agents.includes(id));
        if (prev.agents.length) continue;
      }
      chipWrites.splice(i, 1);
    }
    chipWrites.push(job);
    chipView();
    taken++;
    refreshChips(job);
    if (chipWrites.length === 1) return flushChips();
  }

  async function flushChips() {
    while (chipWrites.length) {
      const job = chipWrites[0];
      let v, recovered;
      try {
        if (job.resolve) job.body.agents = job.resolve();
        v = await api("library/" + job.path, job.body);
      } catch (e) {
        refused = Date.now();
        // The server may have committed before the reply failed. Keep the
        // queue blocked until we know which choices the next click builds on.
        if (job.anchor?.classList.contains("open")) closeProtoMenu();
        try { recovered = await api("library"); status(e.message, "err", 6000); }
        catch (readError) {
          status(e.message + " — " + readError.message, "err", 8000);
          const pending = chipWrites.splice(0);
          chipView();
          taken++;
          for (const j of pending) refreshChips(j, true);
          return;
        }
      }
      chipWrites.shift();
      take(v || recovered);
      const next = chipWrites[0];
      if (v && next?.key === job.key && next.body.on === job.body.on) {
        // A double reversal while saving came back to the sent choice.
        const sent = new Set(job.body.agents);
        if (next.body.names) {
          next.body.agents = next.body.agents.filter((id) => !sent.has(id));
          if (!next.body.agents.length) chipWrites.shift();
        } else {
          const ids = next.resolve();
          if (sent.size === ids.length && ids.every((id) => sent.has(id))) chipWrites.shift();
        }
        chipView();
      }
      refreshChips(job, true);
      syncProblems();
      if (v && Date.now() - refused > 6000 && !chipWrites.length) job.done(v, job.body.agents);
    }
  }

  function chipsChange(path, name, list, rowOf) {
    const go = (next, c) => {
      const box = c.parentElement;
      return writeRow({ path, key: go.key, list, names: new Set([name]), body: { name }, anchor: c,
        done: (v, want) => c.dataset.all ? reportAll(v, { list, name, want, box }) : report(v.result, null, want) },
      c, next, (x) => x?.agents);
    };
    go.rows = true;
    go.key = path + "\n" + name;
    go.used = () => listUsed(list);
    go.binding = { list, name, rowOf };
    return go;
  }

  // Only painted rows need work. Virtual rows read the new state when
  // scrolled into view. Keep the current filter's membership until redraw.
  function refreshChips(job, settled = false) {
    const { list, names, body } = job;
    if (body.dir) return refreshProject(job, settled);
    const items = new Map(ui.lib[list].map((x) => [x.name, x]));
    for (const box of ui.page.querySelectorAll(".lib-row > .lib-agents")) {
      const b = box._binding;
      if (b?.list !== list) continue;
      if (b.names) {
        if (!b.names.some((name) => names.has(name))) continue;
        const members = b.names.map((name) => items.get(name)).filter(Boolean);
        patchChips(box, groupChips(members, b.all, b.repo, list, b.key));
      } else if (names.has(b.name)) {
        const x = items.get(b.name);
        if (!x) continue;
        if (settled && !x.hidden && box.closest(".lib-server.off")) { render(); return; }
        const fresh = list === "skills" ? panes.skills.skillChips(x, b.all) : b.rowOf(x).querySelector(":scope > .lib-agents");
        if (fresh) patchChips(box, fresh);
      }
    }
    if (list === "skills" && ui.tab === "skills") panes.skills.refreshProjectSkills(names, settled);
  }

  // What All did, said of the item: on for how many of the agents it went
  // to, and which of them couldn't be given it, and why.
  function reportAll(v, me) {
    const what = ({ servers: "mcp:" }[me.list] || "skill:") + me.name;
    const shown = [...me.box.children].filter((x) => isChip(x) && !cannot(x)).flatMap((x) => idsOf(x).filter((id) => !x.dataset.fixed?.split("\t").includes(id)));
    const n = shown.filter((id) => me.want.includes(id)).length;
    const bad = (v.result?.problems || []).filter((p) => p.what === what && shown.includes(p.agent));
    const own = replacedSaid(v.result);
    if (!bad.length) {
      if (own) status(own, "warn", 12000);
      else status(n ? t("{name} is on for all {n} agents", { name: me.name, n }) : t("{name} is off for every agent", { name: me.name }), "ok");
      return;
    }
    const p = bad[0];
    status((n ? t("{name} is on for {ok} of {n} agents", { name: me.name, ok: n - bad.length, n }) : t("{name} couldn't be taken from every agent", { name: me.name })) + " — "
      + t("{agent}: {error}", { agent: nameOf(p.agent), error: p.error }) + (bad.length > 1 ? " " + t("(and {n} more)", { n: bad.length - 1 }) : "")
      + (own && " · " + own), "warn", own ? 12000 : 8000);
  }
  // The agents' own servers that the library's of the same name took the
  // place of (own_entries.go), or "" for a change that met none.
  function replacedSaid(res) {
    const by = res?.replaced || {}, agents = [...new Set(Object.values(by).flat())];
    return agents.length ? t("The library's {names} replaced {agents}'s own server of the same name — turn it off there to get that one back",
      { names: Object.keys(by).join(", "), agents: agents.map(nameOf).join(", ") }) : "";
  }

  // take is the page as magpie answered it, with the rows still being
  // written kept as they were last clicked. A server or skill added,
  // removed or renamed changes what the market calls added (#300): one gone
  // from the library loses its mark at once, and the market is asked again.
  // What a change to the MCP servers alone answers with (library.ReadMCP):
  // reading the whole page again went through every agent's skill folders,
  // seconds of each Save on Windows (zysicyj on X). Every field of the MCP
  // tab's own is taken from it: the telemetry switch answers with this part
  // alone, and kept the page's old mcpNoTrack, so it never moved (ggbr on
  // Discord).
  const MCP_PART = ["agents", "servers", "foundServers", "plugins", "mcpHub", "mcpNoTrack",
    "hubPath", "hubNote", "hubName", "hubAllTools", "hubCode", "hubFindsItself", "hubOnDemandOver", "hubOnDemandQuery", "iconsDue"];
  function take(v) {
    // a rule renamed or removed, here or elsewhere, moves its share: the
    // tags ask again when next drawn. A change to the MCP servers alone
    // moves none
    if (v.part !== "mcp") panes.instructions?.invalidate();
    // A part of the page: the rest stays as last saved, not as previewed.
    if (v.part) {
      const keys = v.part === "mcp" ? MCP_PART : ["instructions"], from = v.part === "mcp" ? v.mcp : v;
      const p = { ...savedView, problems: v.problems, result: v.result };
      for (const k of [...keys, "problems"]) {
        if (k !== "problems") p[k] = from[k];
        partAt[k] = taken + 1;
      }
      v = p;
    } else if (v !== ui.lib) wholeAt = taken + 1; // lib taken again is no newer than it was
    // What the reader hid stays hidden while it still fails and nothing
    // else does: every change writes every agent again, so a file magpie
    // can't stat fails at each one (#3745). A failure not hidden brings the
    // card back whole, and an item written meanwhile is new when it fails
    // again. v.problems is everything that stands, whatever answered.
    const failing = new Set((v.problems || []).filter(failure).map(problemKey));
    for (const k of hid) if (!failing.has(k)) hid.delete(k);
    if ([...failing].some((k) => !hid.has(k))) hid.clear();
    const was = ui.lib && shelf();
    savedView = v;
    chipView();
    taken++;
    active?.awaitIcons?.(v.iconsDue);
    rememberAgentless(agentless());
    if (!was || shelf() === was) return;
    for (const [kind, list] of [["mcp", ui.lib.servers], ["skills", ui.lib.skills]]) {
      const m = market[kind];
      if (!m.items || !enabled(kind)) continue;
      const names = new Set((list || []).map((x) => x.name));
      for (const x of m.items) if (x.have && !names.has(x.have)) x.have = "";
      drawMarket(kind);
      fetchMarket(kind);
    }
  }
  function patchChips(box, fresh) {
    box._later = null;
    if (morphChips(box, fresh)) return;
    if (!box.classList.contains("fanned")) { box.replaceWith(fresh); return; }
    // A gone agent or a change behind +n must not move any target until
    // the reader leaves. Keep even the old All button's set of agents.
    morphChips(box, fresh._pinned(box._layout));
    box._later = () => {
      const row = box.parentElement;
      if (!row || !box.isConnected) return;
      box.replaceWith(fresh);
      handRoom(row, fresh, Number(fresh.style.getPropertyValue("--lib-agent-count")));
      holdHand(row, fresh);
    };
  }
  function morphChips(box, fresh) {
    const was = [...box.children], now = [...fresh.children];
    const key = (c) => c.dataset.agent || c.dataset.members || c.dataset.more;
    if (was.length !== now.length || was.some((c, i) => key(c) !== key(now[i]))) return false;
    box._binding = fresh._binding;
    box._layout = fresh._layout;
    was.forEach((c, i) => {
      const n = now[i];
      if (n.dataset.members) {
        c.dataset.lit = n.dataset.lit;
        c.dataset.fixed = n.dataset.fixed;
        const count = c.querySelector(":scope > .cnt");
        if (count) count.textContent = n.querySelector(":scope > .cnt").textContent;
      }
      c.className = n.className + (c.classList.contains("open") ? " open" : "");
      c.title = n.title;
      if (cannot(n)) c.setAttribute("aria-disabled", "true"); else c.removeAttribute("aria-disabled");
      if (n.hasAttribute("aria-pressed")) c.setAttribute("aria-pressed", n.getAttribute("aria-pressed"));
      c.onclick = n.onclick;
      c._choose = n._choose;
      c._can = n._can;
    });
    return true;
  }

  // ---------- loading and changing ----------

  let reads = new AbortController();

  // quiet is a read on coming back to the window: the page is drawn again
  // only when the library changed meanwhile, so a click that brings the
  // window forward doesn't redraw what it clicked on.
  // With Skills on, the first read is a glance, skipping skills the agents
  // have of their own and which copies are out of date, which take reading
  // their skill folders through, and on a machine with many big skills
  // that took minutes before anything showed (0day404, #541). It is drawn
  // at once, and the whole page after it; only the Skills tab shows what
  // the glance left out, so the others aren't drawn again for it.
  async function load(quiet) {
    if (!shownTabs().length) return emptyLibrary();
    const { signal } = reads;
    if (!ui.lib) renderLoading();
    try {
      let glanced = false;
      if (!ui.lib && enabled("skills")) {
        const at = taken;
        const g = await api("library?glance=1", undefined, null, signal);
        if (!ui.lib && taken === at) {
          take(g);
          glanced = true;
          await render();
        }
      }
      const at = taken;
      const v = await api("library", undefined, null, signal);
      // a change answered meanwhile, with the library as it is after it;
      // one answered with a part of it, newer than this read in that part
      if (taken !== at) {
        if (wholeAt > at) return;
        for (const k of Object.keys(partAt)) if (partAt[k] > at) v[k] = savedView[k];
      }
      const was = ui.lib && seen(ui.lib);
      take(v);
      if (glanced && ui.tab !== "skills") return;
      if ((quiet === true || glanced) && seen(ui.lib) === was) return;
      // opening the page (its nav clicked, while on it too) draws it again
      // only for a change: a page
      // drawn over again replaced the row under the reader's pointer (#3099)
      if (quiet === "open" && seen(ui.lib) === was && ui.page.querySelector(":scope > .lib-body:not(.lib-skel)")) return activate(panes[ui.tab]);
      await render();
    } catch (err) {
      if (signal.aborted) return;
      if (ui.lib) statusErr(err);
      else ctx.broke("library", err);
    }
  }
  // the library as the page shows it: what a change did is said once, not shown
  const seen = (v) => JSON.stringify({ ...v, result: undefined, iconsDue: undefined });

  // Every change answers with the page as it is after it, and what it did;
  // one to the instructions with them alone, the rest kept as it is (#1624).
  // One change is on its way at a time: while it is, the page's buttons
  // can't be pressed and the one pressed says it is saving, so a second
  // click doesn't make or remove a set twice (Hipple, #1624: a minute a
  // click with nothing to show for it).
  // what a change says while it is on its way, on the button pressed and in
  // the status: what it does, Saving… only for the rest (yuu_xin04 on X: a
  // skill's Remove said Saving…). word is a caller's own, for a path that
  // does more than one thing.
  function doing(path) {
    const [what, verb = ""] = path.split("/");
    if (verb.startsWith("remove")) return t("Removing…");
    if (verb === "import" || path === "instructions/from-market") return t("Importing…");
    if (verb === "install") return t("Installing…");
    if (what === "market" || verb === "add-new") return t("Adding…");
    if (verb === "update" || verb === "upgrade" || path === "all/sync") return t("Updating…");
    return t("Saving…");
  }
  // what fetches something and installs it: one with warnings no list
  // showed isn't installed until they were (library.UnseenError)
  const INSTALLS = ["plugins/install", "skills/install", "skills/add-calls", "market/skill"];
  async function change(path, body, done, settled, word) {
    const ok = await makeChange(path, body, done, settled, word);
    const held = ok && INSTALLS.includes(path) && ui.lib.result?.warned;
    if (!held?.length) return ok;
    if (!await askInstall(held)) return false;
    // what was seen before stays seen: the next answer has the others only
    const seen = [body.seen, ...held.map((h) => h.seen)].filter(Boolean).join(",");
    return change(path, { ...body, seen, job: undefined }, done, settled, word);
  }

  // The warnings of what an install fetched that nobody was shown (#11227):
  // a plugin of the Claude market, one its marketplace keeps in another
  // repository, a list left open till its download was gone. Asked over the
  // sheet Install was pressed in, which stays as it is on Cancel.
  async function askInstall(held) {
    const k = await loadCheck();
    if (!k) { status(t("Couldn't check it: {error}", { error: "skillcheck.js" }), "err", 6000); return false; }
    const ask = el("dialog", "action-confirm lib-installask");
    ask.setAttribute("aria-labelledby", "libInstallAsk");
    const head = el("h2", "", held.length === 1 ? t("Install {name}?", { name: held[0].name }) : t("Install {n} with warnings?", { n: held.length }));
    head.id = "libInstallAsk";
    ask.append(head);
    held.forEach((h, i) => {
      const box = el("div", "lib-scanbox");
      box.append(k.section(h.report, { title: held.length > 1 ? h.name : "", plain: i > 0 }));
      ask.append(box);
    });
    const from = document.activeElement;
    return new Promise((resolve) => {
      const end = (yes) => {
        ask.close();
        ask.remove();
        if (from?.isConnected) from.focus({ preventScroll: true });
        resolve(yes);
      };
      const bar = el("div", "bar"), cancel = button(t("Cancel"), "", () => end(false));
      bar.append(el("span", "grow"), cancel, button(t("Install"), "primary", () => end(true)));
      ask.append(bar);
      ask.addEventListener("cancel", (e) => { e.preventDefault(); end(false); });
      // the sheet under it doesn't see its keys
      ask.addEventListener("keydown", (e) => e.stopPropagation());
      document.body.append(ask);
      ask.showModal();
      cancel.focus({ preventScroll: true });
    });
  }

  async function makeChange(path, body, done, settled, word) {
    if (ui.changing) return false;
    ui.changing = true;
    const ev = window.event;
    const pressed = ev?.type === "click" && ev.target?.closest?.("button:not(.lib-switch):not(.lib-route)");
    // a download's × stays: it stops what is fetched beside the change
    const held = [...document.querySelectorAll("#view-library button, #modal.lib button")].filter((b) => !b.disabled && !b.closest(".lib-dl"));
    for (const b of held) b.disabled = true;
    ui.page.setAttribute("aria-busy", "true");
    word ||= doing(path);
    if (pressed && pressed.textContent.trim()) saving(pressed, word);
    status(word, "", 120000);
    let ok = false;
    try {
      const v = await api("library/" + path, body);
      take(v);
      status(""); // what it did, said next, or nothing for one that says nothing
      // one skill's or plugin's update refused for its new warnings: who
      // asked for it shows them (confirmUpdate), as change does an install's
      if (![...INSTALLS, "skills/update", "plugins/update", "plugins/upgrade"].includes(path) || !ui.lib.result?.warned?.length) report(v.result, done, null, settled);
      ok = true;
      return true;
    } catch (e) {
      status(e.message, "err", 6000);
      return false;
    } finally {
      ui.changing = false;
      ui.page.removeAttribute("aria-busy");
      for (const b of held) b.disabled = false;
      if (pressed) doneSaving(pressed);
      if (ok) render();
    }
  }
  // given, for a row's agent chips, is the agents that have it now: an
  // agent written that isn't one of them had it taken out (#332).
  // settled, for the warning's own skills, is the agents settled: the
  // others' own skills, still in the warning, aren't said again in place
  // of what was done (zysicyj on X: each of ten clicks told of the rest)
  function report(res, done, given, settled) {
    if (!res) return;
    // an update that found its source without the skill: said so, not
    // as done or failed (スライム on Discord)
    if (res.gone?.length) {
      status(goneSaid(res.gone), "warn", 10000);
      return;
    }
    // updates left for their new warnings, and new skills not taken in for
    // theirs (Hexguu on X), beside what was done
    if (res.warned?.length) {
      const n = res.installed?.length || 0, parts = [updatedSaid(res)];
      if (n) parts.push(n === 1 ? t("1 skill installed") : t("{n} skills installed", { n }));
      withCheck((k) => status([...parts, k.heldSaid(res.warned)].filter(Boolean).join(" · "), "warn", 10000));
      return;
    }
    // skills installed together (lc on Discord): those the library had
    // already, and those left out because another by that name is in the
    // way, are named, beside how many were installed. What a plugin has
    // that no agent is given is named in done (plugins/client.js).
    const had = res.had || [], skipped = (res.skipped || []).filter((p) => !p.what.startsWith("plugin:")), linked = res.linked || [];
    if (had.length || skipped.length || linked.length) {
      const n = res.installed?.length || 0, parts = [];
      if (n) parts.push(n === 1 ? t("1 skill installed") : t("{n} skills installed", { n }));
      // a skill from a folder, linked to the one installed (skill_link.go)
      if (linked.length) parts.push(t("updates from GitHub now: {names}", { names: linked.join(", ") }));
      if (res.linkedKept?.length) parts.push(t("files of their own kept with the backups: {names}", { names: res.linkedKept.join(", ") }));
      if (had.length) parts.push(t("already in the library: {names}", { names: had.join(", ") }));
      for (const p of skipped) parts.push(t("{name} skipped: {error}", { name: p.what.replace(/^skill:/, ""), error: p.error }));
      status(parts.join(" · "), skipped.length ? "warn" : "ok", skipped.length ? 12000 : 6000);
      return;
    }
    const told = written(res.problems).filter((p) => !settled || failure(p) || settled.includes(p.agent));
    const own = replacedSaid(res);
    if (told.length) {
      const p = told[0];
      status(t("{agent}: {error}", { agent: tilde(nameOf(p.agent)), error: p.error }) + (told.length > 1 ? " " + t("(and {n} more)", { n: told.length - 1 }) : "")
        + (own && " · " + own), "warn", own ? 12000 : 8000);
      return;
    }
    if (own) {
      status(own, "warn", 12000);
      return;
    }
    const n = res.changed?.length || 0;
    const out = given ? (res.changed || []).filter((id) => !given.includes(id)).length : 0;
    if (done) status(typeof done === "function" ? done(res) : done, ...(res.skipped?.length ? ["warn", 12000] : ["ok"]));
    else if (out && out === n) status(n === 1 ? t("Removed from {agent}", { agent: nameOf(res.changed[0]) }) : t("Removed from {n} agents", { n }), "ok");
    else if (out) status(t("{n} agents updated", { n }), "ok");
    else if (n) status(n === 1 ? t("Written to {agent}", { agent: nameOf(res.changed[0]) }) : t("Written to {n} agents", { n }), "ok");
    else status(t("Saved — the agents already had it"), "ok");
  }

  // What the last change couldn't write, whole: a chip's amber dot holds
  // only its own item's, so an agent's instructions, its MCP file, a
  // project or a skill that wouldn't update were said once in a toast
  // ("see Library") and shown nowhere.
  // Each is listed on the tab it is about; another tab says only how many
  // wait where, with a button to go there: Claude Desktop's own skills
  // listed one by one on the MCP servers tab read as duplicated servers
  // (#1896). An agent's own skills in the library's way are one row for
  // the agent, settled together, not a write that failed: Try again, which
  // can't change them, is offered only beside a write that did fail.
  function problemsCard() {
    // the write failures the reader hid are left out while they are all
    // that fails; an agent's own skills, still to settle, stay
    const all = written(ui.lib.problems);
    const quiet = all.some(failure) && all.filter(failure).every((p) => hid.has(problemKey(p)));
    const list = quiet ? all.filter((p) => !failure(p)) : all;
    if (!list.length) return null;
    const here = list.filter((p) => !problemTab(p.what) || problemTab(p.what) === ui.tab);
    const away = {};
    for (const p of list) if (!here.includes(p)) away[problemTab(p.what)] = (away[problemTab(p.what)] || 0) + 1;
    const owns = new Map(); // agent → its own skills by the library's names
    const rest = [];
    for (const p of here) {
      if (!failure(p)) {
        if (!owns.has(p.agent)) owns.set(p.agent, []);
        owns.get(p.agent).push(p.what.slice("skill:".length));
      } else rest.push(p);
    }
    const card = el("div", "lib-problems");
    card.setAttribute("role", "status");
    const ttl = el("div", "lib-problems-head");
    const failed = rest.length || list.some((p) => !here.includes(p) && failure(p));
    ttl.append(el("span", "lib-problems-dot"), el("b", "", failed ? t("Some of the Library couldn't be written") : t("Some agents have skills of their own by the library's names")));
    if (failed) {
      const again = button(t("Try again"), "action", () => change("all/sync", {}));
      again.title = t("Writes the library into every agent again");
      // the reader who can't mend it here, or won't now, puts it away; a
      // change's toast still says what failed, and something new that
      // can't be written brings it back (#3745)
      const hide = button("", "lib-x", () => hideFailed(card));
      hide.append(svg("M4.5 4.5l7 7M11.5 4.5l-7 7", 11, 1.6));
      hide.title = t("Hide until something new can't be written");
      ttl.append(again, hide);
    } else if (owns.size > 1) {
      // every agent's settled the same way at once, one write for them all
      // (zysicyj on X: ten agents of forty each, a click each); Claude
      // Desktop's own are only ever kept. Two buttons, as on each agent's
      // line: behind a menu called All agents they read as a filter
      // (aromxLee on X)
      const own = Object.fromEntries(owns);
      const ids = [...owns.keys()], taking = ids.filter((id) => id !== "claude-desktop");
      const all = el("div", "lib-problems-all");
      if (taking.length) all.append(button(t("Use the library's for all"), "action", () => change("skills/use-library-all", { own }, t("Every agent listed has the library's skills now; their own are kept with the backups"), taking)));
      all.append(button(t("Keep each agent's own"), "action", () => change("skills/keep-own-all", { own }, t("Every agent listed keeps its own skills"), ids)));
      for (const b of all.children) b.title = t("For every agent listed");
      ttl.append(all);
    }
    card.append(ttl);
    const ul = el("ul");
    for (const p of rest) {
      const li = el("li");
      const who = p.what.startsWith("project:") ? tilde(p.agent) : p.agent ? nameOf(p.agent) : "";
      if (who) li.append(el("b", "", who), el("span", "lib-problems-sep", " · "));
      li.append(el("span", "", problemWhat(p.what)), el("span", "lib-problems-err", p.error));
      ul.append(li);
    }
    // an agent's own skills in the library's way are settled right here:
    // the library's in their place (the agent's kept aside), or the agent's
    for (const [id, names] of owns) {
      const li = el("li", "lib-problems-own");
      const who = nameOf(id), name = names.join(", ");
      const one = names.length === 1;
      li.append(el("b", "", who), el("span", "lib-problems-sep", " · "), el("span", "", one ? t("Skill {name}", { name }) : t("Skills {names}", { names: name })));
      // Claude Desktop's are Anthropic's built in or made in Desktop, listed
      // in its manifest: kept, never put aside for the library's
      const desktop = id === "claude-desktop";
      li.append(el("span", "lib-problems-err", desktop
        ? (one ? t("Claude Desktop has its own {name}, so it doesn't get the library's", { name }) : t("Claude Desktop has its own of these, so it doesn't get the library's"))
        : (one ? t("{agent} has a skill of its own called {name}, not the same as the library's", { agent: who, name }) : t("{agent} has skills of its own by these names, not the same as the library's", { agent: who }))));
      const body = one ? { name: names[0], agent: id } : { names, agent: id };
      const fix = el("div", "lib-problems-fix");
      if (!desktop) {
        const use = button(t("Use the library's"), "action", () => change("skills/use-library", body, one ? t("{agent} has the library's {name} now; its own is kept with the backups", { agent: who, name }) : t("{agent} has the library's {names} now; its own are kept with the backups", { agent: who, names: name }), [id]));
        use.title = one ? t("Sets {agent}'s own {name} aside with the backups and gives it the library's in its place", { agent: who, name }) : t("Sets {agent}'s own {names} aside with the backups and gives it the library's in their place", { agent: who, names: name });
        fix.append(use);
      }
      const keep = button(t("Keep {agent}'s", { agent: who }), "action", () => change("skills/keep-own", body, one ? t("{agent} keeps its own {name}", { agent: who, name }) : t("{agent} keeps its own {names}", { agent: who, names: name }), [id]));
      keep.title = one ? t("{agent} keeps its own {name}, and the library no longer gives it this skill", { agent: who, name }) : t("{agent} keeps its own {names}, and the library no longer gives it these skills", { agent: who, names: name });
      fix.append(keep);
      li.append(fix);
      ul.append(li);
    }
    if (ul.childElementCount) card.append(ul);
    const tabNames = { instructions: t("Instructions"), mcp: t("MCP servers"), skills: t("Skills"), plugins: t("Claude plugins") };
    const others = Object.keys(away).filter((k) => k in tabNames && shownTabs().some(([id]) => id === k));
    if (others.length) {
      const more = el("div", "lib-problems-away");
      for (const k of others) {
        const go = button(t("{tab}: {n} more", { n: away[k], tab: tabNames[k] }), "action", () => openTab(k));
        go.dataset.tab = k;
        more.append(go);
      }
      card.append(more);
    }
    return card;
  }
  // a write that failed, as against an agent's own skill in the library's
  // way, which is the agent's to settle
  function failure(p) {
    return !p.unfit && !(p.own && p.what.startsWith("skill:") && p.agent);
  }
  // what a change couldn't write, without the agents that can't take an
  // item by what they are (library.Problem.Unfit): Claude Desktop off
  // magpie's gateway ticked on a remote server is said on the server's
  // row, not listed as a failure (WaiooT on X)
  function written(ps) {
    return (ps || []).filter((p) => !p.unfit);
  }
  // a failure is the same from one sync to the next by its agent and its
  // item: the error can name a temp file new at each write (edit.WriteAtomic)
  function problemKey(p) {
    return p.agent + "\n" + p.what;
  }
  function hideFailed(card) {
    const focused = card.contains(document.activeElement);
    for (const p of ui.lib.problems || []) if (failure(p)) hid.add(problemKey(p));
    // the view keeps its scroll, as render keeps it for Try again:
    // Chromium's scroll anchoring would move it as the card goes
    const top = ui.page.scrollTop;
    syncProblems();
    ui.page.scrollTop = top;
    // the keyboard's place: the card's next button, or the tab open
    if (focused) (ui.page.querySelector(":scope > .lib-problems button") || ui.page.querySelector(".lib-tabs .opt.on"))?.focus({ preventScroll: true });
  }
  // the tab a problem is about; "" is one shown on every tab
  function problemTab(what) {
    return { instructions: "instructions", mcp: "mcp", skill: "skills", skills: "skills", project: "skills", plugin: "plugins" }[what.split(":")[0]] || "";
  }
  function problemWhat(what) {
    const [kind, ...rest] = what.split(":");
    const name = rest.join(":");
    if (kind === "instructions") return t("Instructions");
    if (kind === "mcp") return name ? t("MCP server {name}", { name }) : t("MCP servers");
    if (kind === "skill") return t("Skill {name}", { name });
    if (kind === "project") return name ? t("Skill {name}", { name }) : t("The project");
    return what;
  }
  const fileProblem = (agent, what) => (ui.lib.problems || []).filter((p) => p.agent === agent && p.what === what).map((p) => p.error).join("\n");
  function fileMark(problem) {
    const mark = el("span", "lib-filemark");
    mark.title = problem;
    mark.setAttribute("role", "img");
    mark.setAttribute("aria-label", t("Not written") + ": " + problem);
    return mark;
  }
  // a chip's write changes the list without drawing the page again: the
  // card is put right in place (the chip clicked is held where it is on the
  // screen by app.js, as for any click)
  function syncProblems() {
    panes.mcp?.syncProblems();
    const was = ui.page.querySelector(":scope > .lib-problems");
    const card = problemsCard();
    if (!was && !card) return;
    if (was && card && was.textContent === card.textContent) return;
    if (was && card) was.replaceWith(card);
    else if (was) was.remove();
    else ui.page.querySelector(":scope > .lib-head")?.after(card);
  }

  // Until the library comes, the page is drawn as it will be: the real tabs
  // (one can be picked already) and, for the tab open, its rows in outline,
  // so nothing moves when they're filled in. The outline shows only if the
  // wait is long enough to see it.
  function renderLoading(selected) {
    ui.page.replaceChildren();
    shown = "";
    // on the tab render will open (it opens on MCP with no agent), which
    // isn't kept: the library may have an agent now
    let on = selected || (enabled("mcp") && tabsAgentless() && (!tabPicked || !AGENTLESS_TABS.includes(ui.tab)) ? "mcp" : "");
    if (!on) { shownTab(); on = ui.tab; }
    ui.page.append(libHead(null, on), skeleton(on));
  }

  function skeleton(which) {
    const box = el("div", "lib-body lib-skel");
    box.setAttribute("aria-busy", "true");
    const bar = (w, h, cls = "") => {
      const b = el("span", "skeleton " + cls);
      b.style.cssText = `width:${w};height:${h}px`;
      return b;
    };
    // name and path lengths vary, as they will
    const widths = [[34, 46], [22, 40], [30, 52], [26, 38], [38, 44], [20, 36], [28, 48]];
    const rows = (n, sw) => {
      const list = el("div", "list lib-list");
      for (let i = 0; i < n; i++) {
        const [a, b] = widths[i % widths.length];
        const row = el("div", "row lib-row");
        const who = el("div", "who");
        who.append(bar(a + "%", 10), bar(b + "%", 8));
        row.append(bar("26px", 26, "lib-sk-icon"), who, el("span", "grow"));
        if (sw) row.append(bar("34px", 20, "lib-sk-switch"));
        list.append(row);
      }
      return list;
    };
    const head = (w) => {
      const rh = el("div", "row-head");
      rh.append(bar(w, 8));
      return rh;
    };
    if (which === "instructions") {
      const card = el("div", "list lib-list");
      const ch = el("div", "row lib-row");
      ch.append(bar("26px", 26, "lib-sk-icon"), bar("150px", 11));
      card.append(ch, rows(1, false).firstChild);
      box.append(card, head("60px"), rows(6, true));
    } else {
      box.append(rows(5, true));
    }
    return box;
  }

  function selectTab(id) {
    ui.tab = id;
    tabPicked = true;
    try { localStorage.setItem("magpie.libTab", id); } catch {}
  }
  function openTab(id) {
    if (!enabled(id)) return;
    selectTab(id);
    // the plugins and packages the agents installed themselves too
    if (NATIVE_TABS.includes(id) && ui.nativeView) loadNative();
    if (!ui.lib) return ui.page.querySelector(":scope > .lib-skel")?.replaceWith(skeleton(id));
    return render();
  }

  // the tab open is one the page shows, or the first it does; the pick
  // is kept for when its tab shows again
  function shownTab() {
    const shown = shownTabs();
    if (!shown.some(([id]) => id === ui.tab)) ui.tab = shown[0]?.[0] || "";
  }

  // the tabs and the Library folder; without the library yet (lib is null
  // while it loads) the tabs have no counts and the folder waits
  // the one drawn last is the one watched for its height (headRoom, #8669)
  let heldHead;
  function libHead(counts, on = ui.tab) {
    const head = el("div", "lib-head");
    if (heldHead) headRoom.unobserve(heldHead);
    headRoom.observe(heldHead = head);
    const n = (k) => (counts?.[k] ? " · " + counts[k] : "");
    const tabs = segs(shownTabs(n), on, openTab);
    tabs.classList.add("lib-tabs");

    head.append(tabs);
    // the buttons keep together at the end, on a line of their own when the
    // window is too narrow for the tabs and them
    const acts = el("span", "lib-headacts");
    const more = button("", "lib-more", () => ui.lib && reveal(ui.lib.dir));
    more.append(glyph(GLYPH.folder, "lib-mini"), el("span", "", t("Library folder")));
    more.setAttribute("aria-label", t("Library folder"));
    if (ui.lib) more.title = tilde(ui.lib.dir);
    else more.disabled = true;
    acts.append(more);
    head.append(acts);
    return head;
  }

  // ---------- the page ----------

  function render() {
    if (!ui.lib || (ui.page.hidden && !ui.page.childElementCount)) return;
    if (enabled("mcp") && agentless() && (!tabPicked || !AGENTLESS_TABS.includes(ui.tab))) ui.tab = "mcp";
    shownTab();
    if (!ui.tab) return;
    const pane = panes[ui.tab];
    if (!pane) {
      if (ui.page.hidden) return;
      activate(null);
      const id = ui.tab;
      renderLoading(id);
      return section(id).then(part => {
        if (part && !ui.page.hidden && ui.tab === id) render();
      }).catch(err => ctx.broke("library", err));
    }
    if (!ui.page.hidden) activate(pane);
    const top = ui.page.scrollTop;
    // a pick list (Find skills' or a plugin's) where the
    // reader scrolled it: drawn anew it started at its top on each Select
    // all, poll or return to the window (cool_zjy on X)
    const picks = [...ui.page.querySelectorAll(".lib-picks")].map((l) => l.scrollTop), picksIn = shown;
    const focus = document.activeElement?.dataset?.lib; // keep the caret where the reader is typing
    const caret = focus ? [document.activeElement.selectionStart, document.activeElement.selectionEnd] : null;
    // an editor open before is open still, not opened again: drawn anew
    // it would fade and slide in on every render, which a poll's made a
    // jitter every 2s (Nietzsche_Li on X)
    const had = new Set([...ui.page.querySelectorAll(".lib-detail[data-detail]")].map((d) => d.dataset.detail));
    const next = ui.page;
    ui.page.replaceChildren();
    ui.fits = [];
    const head = libHead({ mcp: ui.lib.servers.length, skills: ui.lib.skills.length, plugins: (ui.lib.plugins || []).length });
    next.append(head);
    head.classList.toggle("stuck", top > 0);
    // what changed in a tab is drawn in place: only another tab (or the
    // first one after the skeleton) fades in
    const problems = problemsCard();
    if (problems) next.append(problems);
    let body = el("div", "lib-body" + (shown !== ui.tab ? " enter" : ""));
    shown = ui.tab;
    pane.render(body);
    next.append(body);
    for (const n of body.querySelectorAll(".row-head .note")) if (!n.closest(".fold")) n.title = n.textContent;
    for (const d of ui.page.querySelectorAll(".lib-detail[data-detail]")) if (had.has(d.dataset.detail)) d.classList.add("kept");
    for (const f of ui.fits.splice(0)) f();
    ui.page.scrollTop = top;
    if (ui.tab === picksIn) ui.page.querySelectorAll(".lib-picks").forEach((l, i) => { if (picks[i]) l.scrollTop = picks[i]; });
    pane.syncLists?.(); // a long list's rows where the view is, before it's painted
    if (focus) {
      const e = ui.page.querySelector(`[data-lib="${CSS.escape(focus)}"]`);
      if (e && e !== document.activeElement) { e.focus({ preventScroll: true }); if (caret && e.setSelectionRange) e.setSelectionRange(caret[0], caret[1]); }
    }
  }

  function empty(title, text, action) {
    const box = el("div", "lib-empty");
    box.append(el("b", "", title), el("p", "", text));
    if (action) box.append(action);
    return box;
  }

  function intro(text) { return el("p", "lib-intro", text); }
  function menuButton(text, cls, onclick) {
    const b = el("button", "sess-pick lib-menu " + cls);
    b.type = "button";
    b.setAttribute("aria-haspopup", "menu");
    b.append(el("span", "", text), svg(CHEV, 11, 1.6));
    b.onclick = (e) => { e.stopPropagation(); onclick(e); };
    return b;
  }
  let checkLoad = null;
  const loadCheck = () => window.skillCheck ? Promise.resolve(window.skillCheck)
    : (checkLoad ||= import(new URL("skillcheck.js", document.baseURI).href).then(() => window.skillCheck, () => { checkLoad = null; return null; }));
  function withCheck(f) {
    if (window.skillCheck) return f(window.skillCheck);
    loadCheck().then((c) => c && f(c));
  }
  // What plugins Codex and packages Pi installed themselves declare (#7244,
  // jinpwng): listed once beside the library's own, with where each came
  // from. Read only: the agent loads them, magpie copies, links and
  // registers nothing, and whether a session loads one isn't known from
  // its files. Asked for when a tab that lists them is drawn, not part of
  // /api/library, which is polled.
  const NATIVE_TABS = ["skills", "mcp", "plugins"];
  async function loadNative() {
    if (ui.nativeLoading) return;
    ui.nativeLoading = true;
    const { signal } = reads;
    try {
      // a reply that is not a list (an older magpie, a stand-in) lists
      // nothing; iterating it threw and left the whole tab undrawn
      const r = await api("library/native", undefined, null, signal);
      ui.nativeView = Array.isArray(r) ? r : [];
    } catch (err) {
      if (signal.aborted) return;
      statusErr(err);
    }
    ui.nativeLoading = false;
    if (ui.nativeView && NATIVE_TABS.includes(ui.tab)) render();
  }
  // a plugin or package's name in a row's origin shows only what it
  // declares, under the same bar as an imported plugin's "In" tag (#7280)
  // with Show all; per tab, in memory only, cleared once it lists none
  const nativeOnly = {};
  const nativeKey = (p) => p.agent + " " + p.name;
  // what the check found in one, in its own sheet: magpie doesn't take
  // out what an agent installed, so it only says where
  function openNativeCheck(key, name) {
    const dirs = [...new Set((ui.nativeView || []).filter((p) => nativeKey(p) === key).map((p) => p.dir).filter(Boolean))];
    openFoundCheck(name, [{ key, path: dirs[0] }], "foundPlugins");
  }
  function nativeSection(kind) {
    if (agentless()) return [];
    if (!ui.nativeView) { if (!ui.nativeLoading) loadNative(); return []; }
    const shown = (p) => (p.parts || []).some((x) => x.kind === kind) && !isHidden({ id: p.agent });
    if (nativeOnly[kind] && !ui.nativeView.some((p) => nativeKey(p) === nativeOnly[kind] && shown(p))) delete nativeOnly[kind];
    const only = nativeOnly[kind];
    const rows = [];
    // a plugin's tag is on its first row, beside its name and not a
    // part's: once, however many parts it has here
    const firsts = [];
    for (const p of ui.nativeView) {
      if (only && nativeKey(p) !== only) continue;
      for (const x of p.parts || []) {
        if (x.kind !== kind || isHidden({ id: p.agent })) continue;
        const row = el("div", "row lib-row lib-native");
        row.dataset.native = p.agent + " " + p.name + " " + x.name;
        const who = el("div", "who");
        who.append(el("div", "name mono", x.name));
        if (x.detail) who.append(el("div", "sub", x.detail));
        const origin = el("div", "lib-src");
        const pick = el("button", "lib-srcpick", p.name + (p.version ? " " + p.version : ""));
        pick.dataset.native = nativeKey(p);
        pick.title = t("Show only what {plugin} brings", { plugin: p.name });
        pick.onclick = (e) => { e.stopPropagation(); nativeOnly[kind] = nativeKey(p); render(); };
        const bits = el("span", "lib-srcbits");
        bits.append(p.agentName + " · ", pick, " · " + (p.scope === "project" ? t("project scope") : t("user scope")));
        origin.append(bits);
        if (p.project) origin.append(pathLink(p.project));
        origin.title = p.source || "";
        const key = nativeKey(p), first = !firsts.includes(key);
        firsts.push(first ? key : "");
        if (first) withCheck((c) => c.foundPlugins.rowTag(key, ui.nativeView, origin, () => openNativeCheck(key, p.name)));
        who.append(origin);
        row.append(glyph(GLYPH[{ mcp: "web" }[kind] || "skill"]), who);
        if (p.enabled === false) row.append(tag(t("Off in {agent}", { agent: p.agentName }), "warn", t("{agent}'s own settings turn this plugin off", { agent: p.agentName })));
        // a project's .codex/config.toml turning it on or off (#7244),
        // which Codex applies once the project is trusted; loading stays
        // unknown
        for (const pr of p.inProjects || []) {
          const project = pr.dir.split(/[\\/]/).filter(Boolean).pop() || pr.dir;
          const on = pr.effective === true;
          const why = pr.trusted ? t("Set in {project}'s .codex/config.toml. Whether a session loaded it is unknown.", { project })
            : pr.set ? t("{project}'s .codex/config.toml turns it on, used once Codex trusts the project.", { project })
            : t("{project}'s .codex/config.toml turns it off, used once Codex trusts the project.", { project });
          const x = tag(on ? t("On in {project}", { project }) : t("Off in {project}", { project }), on ? "" : "warn", why);
          x.classList.add("lib-nativeproj");
          x.dataset.project = pr.dir;
          row.append(x);
        }
        if (kind === "mcp") row.append(panes.mcp.nativeServerMore(p, x));
        rows.push(row);
      }
    }
    if (!rows.length) return [];
    const box = el("section", "lib-nativebox");
    const rh = el("div", "row-head");
    rh.append(el("span", "label", t("Installed in the agents themselves")), el("span", "grow"));
    box.append(rh);
    if (only) {
      const bar = el("div", "row-head lib-bundleonly lib-nativeonly");
      bar.append(el("span", "label", t("Only what {plugin} brings", { plugin: only.slice(only.indexOf(" ") + 1) })), el("span", "grow"),
        button(t("Show all"), "lib-bundleall", () => { delete nativeOnly[kind]; render(); }));
      box.append(bar);
    }
    const scanHint = el("div", "lib-scanlisthint-wrap");
    scanHint.hidden = true;
    box.append(scanHint);
    withCheck((c) => c.foundPlugins.listHint(ui.nativeView, scanHint, firsts));
    // folded like a long "In your agents" list; one plugin's own, picked
    // from a row, is shown whole
    box.append(foldedFound("native-" + kind, rows, !!only, firsts, "foundPlugins", ui.nativeView));
    return [box];
  }

  function tokens(n) {
    if (n >= 1e6) return (n / 1e6).toFixed(1) + "M";
    if (n >= 1e3) return (n / 1e3).toFixed(1) + "k";
    return String(n);
  }

  // ---------- instructions ----------

  // Measured at height auto, the textarea is short for a moment. What holds
  // it is held at its height meanwhile, so the page never is: a page gone
  // short has its view's scroll clamped by the browser, which no height put
  // back undoes, and an input method's every keystroke is an input (#2636:
  // the page jumped while a word was composed).
  function autosize(ta, min) {
    const fit = () => {
      const box = ta.parentElement, was = box?.style.minHeight;
      if (box) box.style.minHeight = box.offsetHeight + "px";
      ta.style.height = "auto";
      ta.style.height = Math.max(min, ta.scrollHeight + 2) + "px";
      if (box) box.style.minHeight = was;
    };
    ta.addEventListener("input", fit);
    // fitted once it's on the page, before it's painted, so what's under it
    // doesn't move a frame later
    ui.fits.push(fit);
    requestAnimationFrame(fit); // and one drawn outside render()
  }

  function tag(text, kind, title) {
    const s = el("span", "lib-tag " + (kind || ""), text);
    if (title) s.title = title;
    return s;
  }
  // a part a Claude plugin brought: its agents follow the plugin's when
  // those change (library/plugin.go givePlugin)
  // On Skills the tag shows only what that
  // plugin brought, the rest back with the bar's Show all (#7280, jinpwng)
  const withPlugin = (nm, x, kind) => {
    if (!x.bundle) return nm;
    const b = tag(t("In {plugin}", { plugin: x.bundle }), "lib-bundle",
      t("Comes with the Claude plugin {plugin}. Changing the plugin's agents, or turning it off and on, gives this to the plugin's agents again.", { plugin: x.bundle }));
    if (kind) {
      b.classList.add("link");
      b.dataset.bundle = x.bundle;
      b.onclick = (e) => { e.stopPropagation(); bundleOnly[kind] = x.bundle; render(); };
    }
    nm.append(b);
    return nm;
  };
  // what a tab shows of a plugin's, picked from its tag: nothing once the
  // plugin brings none of the tab's items any more
  const bundleOnly = {};
  const onlyBundle = (kind, items) => {
    const b = bundleOnly[kind];
    if (b && !items.some((x) => x.bundle === b)) delete bundleOnly[kind];
    return bundleOnly[kind] ? items.filter((x) => x.bundle === bundleOnly[kind]) : items;
  };
  function bundleBar(kind) {
    const b = bundleOnly[kind];
    if (!b) return [];
    const bar = el("div", "row-head lib-bundleonly");
    bar.append(el("span", "label", t("Only what {plugin} brings", { plugin: b })), el("span", "grow"),
      button(t("Show all"), "lib-bundleall", () => { delete bundleOnly[kind]; render(); }));
    return [bar];
  }

  function sseBlocked(s) {
    return (a) => {
      if (remote(s) && a.commandsOnly) return t("{agent} runs only a server it starts as a command: it keeps remote ones in its own database, which MegaPie doesn't write", { agent: a.name });
      if (remote(s) && a.noRemote) return t("{agent} takes a remote server only while it is on MegaPie's gateway", { agent: a.name });
      // through the router the agent's own file holds nothing of the
      // server: magpie dials it and expands the variable itself
      if (throughHub(s, a)) return "";
      if (hubBlocked(s, a)) return a.name + ": " + hubBlocked(s, a);
      if (s.transport === "sse" && a.noSSE) return t("{agent} can't reach a server over SSE — only a command or streamable HTTP", { agent: a.name });
      // #1250: written there as it is, the agent would send the text
      // itself; written with the value, the token would be in its file
      return envRefs(s) && a.noEnvRefs ? t("{agent} can't read {ref} from its settings — given this server, the token would be written there as plain text", { agent: a.name, ref: "${NAME}" }) : "";
    };
  }
  // envRefs says whether the server's headers (remote) or environment
  // (command) reference a variable: ${NAME}, as the library writes one
  const envRef = /\$\{[A-Za-z_][A-Za-z0-9_]*\}/;
  const envRefs = (s) => Object.values((remote(s) ? s.headers : s.env) || {}).some((v) => envRef.test(v));
  // remote says whether the server is a URL
  const remote = (s) => s.transport === "http" || s.transport === "sse";
  // The router dials the server and expands references itself, so only
  // the router's HTTP entry has to fit the agent's own file
  const directReach = (s, a) => !(remote(s) && a.noRemote) && !(s.transport === "sse" && a.noSSE) && !(envRefs(s) && a.noEnvRefs);
  const hubBlocked = (s, a) => {
    if (!a || directReach(s, a) || !ui.lib.mcpHub || !inHub(s) || a.noRemote || !a.hub || a.hub === "on") return "";
    return { own: t("It has a server called MegaPie of its own, which MegaPie leaves as it is"), taken: t("A server in the library is called MegaPie: give it another name to connect"), unreadable: t("The MCP config could not be read") }[a.hub] || t("It keeps each server's own entry");
  };
  const throughHub = (s, a) => !!ui.lib.mcpHub && inHub(s) && !a.noRemote && (!a.hub || a.hub === "on");
  const reaches = (s) => (a) => !a || throughHub(s, a) || directReach(s, a);
  // The MCP servers and Skills tabs in parts (the owner, 12-20: the
  // router's settings, the library's list, the agents' own and the market
  // were one long page), each a segment over it: the router with the
  // tab's settings first (the owner), the library's list, what the agents
  // have that the library doesn't (only while there is some), and
  // Discover, the market. The part picked is kept for each tab; one with
  // nothing to show falls back to the library's list, the pick kept for
  // when it has.
  const PARTS = { mcp: ["router", "servers", "found"], skills: ["router", "library", "found"] };
  const PART_KEY = { mcp: "magpie.mcpPart", skills: "magpie.skillPart" };
  const partOf = { mcp: "router", skills: "router" };
  for (const k in PARTS) try { const p = localStorage.getItem(PART_KEY[k]); if (PARTS[k].includes(p)) partOf[k] = p; } catch {}
  function openPart(of, k) {
    if (!PARTS[of]?.includes(k)) return;
    partOf[of] = k;
    try { localStorage.setItem(PART_KEY[of], k); } catch {}
    // a Select is the part's own: another part ends it
    if (ui.picking) { ui.picking = ""; picked.clear(); pickErrs.clear(); pickAnchor = null; ui.naming = false; }
    if (ui.pickFound) endFoundPick();
    if (ui.lib && ui.tab === of) render();
  }
  const partCount = (n) => (n ? " · " + n : "");
  const PART_IC = {
    router: ["0 0 20 20", 1.8, [["", "M3 10h5l4-5h5"], ["", "M8 10l4 5h5"], ["r-hd", "M14.5 3l2.5 2-2.5 2"], ["r-hd r-h2", "M14.5 13l2.5 2-2.5 2"], ["r-dot", "M1.3 10a1.7 1.7 0 1 0 3.4 0 1.7 1.7 0 1 0-3.4 0z", 0, "f"], ["r-dot r-d2", "M1.3 10a1.7 1.7 0 1 0 3.4 0 1.7 1.7 0 1 0-3.4 0z", 0, "f"]]],
    library: ["0 0 20 20", 1.8, [["", "M15.5 13.2H6.3a1.8 1.8 0 0 0 0 3.6h9.2V3.2H6.3A1.8 1.8 0 0 0 4.5 5v10"], ["l-pg", "M4.5 5a1.8 1.8 0 0 1 1.8-1.8h9.2v10H6.3A1.8 1.8 0 0 0 4.5 15", 0], ["l-pg l-pg2", "M4.5 5a1.8 1.8 0 0 1 1.8-1.8h9.2v10H6.3A1.8 1.8 0 0 0 4.5 15", 0]]],
    found: ["0 0 16 16", 1.4, [["ag-lid", "M4 4h8v5.5H4z"], ["ag-kb", "M2.5 11.75h11"], ["ag-ln dr", "M6.25 6.75h3.5", 0]]],
    discover: ["0 0 16 16", 1.4, [["", "M8 2.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11z"], ["ds-n", "M10.2 5.8 9 9 5.8 10.2 7 7z"]]],
  };
  PART_IC.servers = PART_IC.library;
  function partIcon(k) {
    const ic = PART_IC[k];
    if (!ic) return null;
    const [vb, sw, parts] = ic;
    const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    s.setAttribute("viewBox", vb);
    s.setAttribute("width", "14");
    s.setAttribute("height", "14");
    s.setAttribute("aria-hidden", "true");
    s.classList.add("lib-partic");
    s.innerHTML = parts.map(([cls, d, shown, fill]) => `<path${cls ? ` class="${cls}"` : ""} d="${d}"${fill ? ' fill="currentColor"' : ` fill="none" stroke="currentColor" stroke-width="${sw}" stroke-linecap="round" stroke-linejoin="round"`}${/\bdr\b/.test(cls) ? ' pathLength="1"' : ""}${shown === 0 ? ' opacity="0"' : ""}/>`).join("");
    return s;
  }
  let motionAsked = false;
  const partsMotion = () => {
    if (motionAsked) return;
    motionAsked = true;
    import(new URL("navmotion.js", document.baseURI).href).catch(() => { motionAsked = false; });
  };
  // how far each tab's segment is scrolled sideways, kept over a redraw
  const partsScroll = {};
  // the part each tab's segment last brought into sight
  const partsSeen = {};
  // the segment over a tab's parts; gives back the part shown
  function partsBar(body, of, parts, fallback) {
    const part = parts.some(([k]) => k === partOf[of]) ? partOf[of] : fallback;
    const bar = segs(parts, part, (k) => openPart(of, k));
    bar.classList.add("lib-parts", of === "mcp" ? "lib-mcpparts" : "lib-skillparts");
    // each option its mark, then its words in a span of their own (a
    // flex box doesn't trim a bare text's line to its ink, app.css .opt)
    for (const b of bar.querySelectorAll(".opt")) {
      const ic = partIcon(b.dataset.seg);
      if (!ic) continue;
      const words = el("span", "", b.textContent);
      b.replaceChildren(ic, words);
    }
    bar.addEventListener("pointerover", partsMotion, { passive: true });
    body.append(bar);
    // a narrow window scrolls the segment sideways. A redraw keeps where
    // the reader left it (a click never moves the page), and only a part
    // newly shown and out of sight is brought into it (the bar alone,
    // never the page): a redraw of the same part, its font in by then and
    // the part a little wider, leaves the bar where it was
    const was = partsScroll[of] || 0;
    // the render builds its body off the page and puts it in after this:
    // restored once it is in, before it is painted
    if (was) ui.fits.push(() => { bar.scrollLeft = was; });
    // a scroll is heard a frame late: by then a redraw may have put another
    // bar in this one's place, and one off the page is at 0
    const keep = () => { if (bar.isConnected) partsScroll[of] = bar.scrollLeft; };
    bar.addEventListener("scroll", keep, { passive: true });
    requestAnimationFrame(() => {
      if (!bar.isConnected) return;
      if (was && bar.scrollLeft !== was) bar.scrollLeft = was;
      if (partsSeen[of] === part) return;
      partsSeen[of] = part;
      const on = bar.querySelector(".opt.on");
      if (!on || bar.scrollWidth <= bar.clientWidth) return;
      const b = bar.getBoundingClientRect(), r = on.getBoundingClientRect();
      if (r.right > b.right) bar.scrollLeft += r.right - b.right + 8;
      else if (r.left < b.left) bar.scrollLeft -= b.left - r.left + 8;
      keep();
    });
    return part;
  }
  // a part's tools on the segment's line, on one of their own only where
  // that has no room
  function onPartsLine(body, tools) {
    const line = el("div", "lib-partline"), bar = body.querySelector(":scope > .lib-parts");
    bar.replaceWith(line);
    line.append(bar, tools);
  }
  // A direct server stays in its agent's file (inHub in the library)
  const inHub = (s) => s.hub !== "direct";

  // a row's line under its name: the user's note when there is one, in
  // the place of what it would say (a skill's description, a server's
  // command), which its tooltip then gives after the note. A row keeps its
  // height either way
  function noteSub(note, sub, said) {
    if (!note) return sub;
    const n = el("div", "sub lib-subnote", note);
    n.title = said ? note + "\n\n" + said : note;
    return n;
  }

  function aboutSub(sub, s) {
    if (!s.note) sub.textContent = s.description || "";
    sub.title = [s.note, s.description].filter(Boolean).join("\n\n");
    return sub;
  }

  // A few agents' names and the rest counted, for a found row's tag: a
  // server that differs in a dozen agents named them all, and the tag
  // took the row's width from its name and its Bring in (Hank on
  // Discord). Its title names them all.
  function fewNames(ids) {
    const names = ids.map(nameOf);
    return names.length > 3 ? t("{first} and {n} more", { first: names.slice(0, 2).join(", "), n: names.length - 2 }) : names.join(", ");
  }

  // the servers of the agents' own that are theirs to bring in: one the
  // agent's app puts there itself (Codex's node_repl) is left as it is
  function foundServersShown() { return agentless() ? [] : ui.lib.foundServers.filter((f) => !f.own); }
  function field2(value, placeholder, onInput) {
    const i = el("input");
    i.type = "text";
    i.value = value || "";
    i.placeholder = placeholder || "";
    i.spellcheck = false;
    i.autocomplete = "off";
    i.oninput = () => onInput(i.value);
    // an Enter or Escape that ends an input method's composition (a
    // Chinese description, #2011) is the IME's, not a save or a close
    i.onkeydown = (e) => { e.stopPropagation(); if (e.isComposing || e.keyCode === 229) return; if (e.key === "Escape") closeLibModal(); else if (e.key === "Enter" && ui.modal?.save) { e.preventDefault(); ui.modal.save(); } };
    return i;
  }

  // noteBox is the user's note on a server or a skill (youyo.p on Discord:
  // with many, which is which and when to use it). One line of at most 200
  // characters, the library alone keeps
  // it, and no agent is given it.
  const NOTE_MAX = 200;
  function noteBox(value, placeholder, onInput) {
    const ta = el("textarea", "lib-text small lib-notein");
    ta.rows = 1;
    ta.value = value || "";
    ta.placeholder = placeholder;
    ta.maxLength = NOTE_MAX;
    ta.oninput = () => onInput(ta.value);
    ta.onkeydown = (e) => { e.stopPropagation(); if (e.isComposing || e.keyCode === 229) return; if (e.key === "Escape") closeLibModal(); else if (e.key === "Enter" && ui.modal?.save) { e.preventDefault(); ui.modal.save(); } };
    autosize(ta, 27);
    return ta;
  }
  const noteHint = () => t("Optional: what it's for and when to use it, in any language. Only the library keeps it; no agent is given it");

  // Market order is by use this week,
  // the most new users and likes this week, the most liked, the newest
  const MKT_SORTS = [["top", "Most used"], ["hot", "Most popular"], ["liked", "Most liked"], ["new", "Newest"]];
  // a skill's installs, a repository's its skills' together
  const installsOf = (e) => (e.skills ? e.skills.reduce((n, x) => n + (x.installs || 0), 0) : e.installs || 0);
  // mktSort is the market's order, picked from a menu as the Plugins
  // page's Sort is: four don't fit a narrow window side by side
  function mktSort(now, pick, sorts = MKT_SORTS) {
    const b = el("button", "pm-pop mk-sort");
    b.type = "button";
    b.setAttribute("aria-haspopup", "menu");
    b.setAttribute("aria-expanded", "false");
    const cur = el("b");
    const show = () => {
      cur.textContent = t((sorts.find(([v]) => v === now) || sorts[0])[1]);
      b.setAttribute("aria-label", t("Sort") + ": " + cur.textContent);
    };
    show();
    b.append(cur, svg(CHEV, 10, 1.8));
    b.onclick = (e) => {
      e.stopPropagation();
      openProtoMenu(b, sorts.map(([v, name]) => ({ v, name, note: "" })), now, (v) => {
        if (v === now) return;
        now = v;
        show();
        pick(v);
      }, "Sort", "pm-sortmenu", "right");
    };
    return b;
  }

  async function toLibrary(kind) {
    if (enabled(kind) && await show("library", kind)) await ui.loading;
  }

  // forAll: what a market shows of a thing to anyone (who made it, what it is
  // for, its text) is no account's to hide, though a word in it is an
  // account's name (chen on Discord); what is asked of the user beside it is
  // hidden as anywhere, and so is what stands in a card's foot (the user's
  // own name for it, the agents that have it)
  function forAll(...es) { for (const e of es) e.dataset.noPii = ""; return es[0]; }

  // ---------- the library's skills, by where they came from ----------

  // Hundreds of skills were one list of rows, every one of them drawn with
  // a chip for each agent — thousands of icons laid out and painted on each
  // redraw, scroll and hover. They're grouped by the GitHub repository they
  // came from (the ones on this computer together), a big group again by
  // the folder they sit in there (or the start of their names), and a
  // group's rows are a window on its list: only those near the view are
  // drawn, the rest is room kept for them, so a scroll through a thousand
  // skills draws a few rows now and then instead of laying out and painting
  // each as it comes into view.
  const picked = new Set();    // the names picked
  const pickErrs = new Map();  // name → why Remove left it, as the bar's Remove said (#1852)
  // the skills "In your agents" have a Select of their own, to take several
  // out of the agents at once (wongxy on Discord): never with the library's.
  // It brings several in too, and the servers' has the same (@jtbbtnt54249
  // on X: bringing in one agent's and giving them to the others was a
  // click for each). "skills" or "servers", the list picking
  // the row a shift-click picks from: { set, name }
  let pickAnchor = null;
  const foundPicked = new Set();
  const foundErrs = new Map();
  // the repository a skill from another git host (kind "git") came from,
  // as the page names it: its address, without https:// or a folder in it
  const gitRepoOf = (s) => (s.kind === "git" ? (s.source || "").replace(/^https?:\/\//, "").replace(/\/-\/tree\/.*$/, "") : "");

  // Collapse all / Expand all (#1862, WardLu): every group the list shows
  // folded, or opened, at once. Only how the list looks changes, never what
  // an agent has. Not filtering, it is the groups' kept folds, as a click
  // on each heading would leave them; while filtering, it folds or opens
  // the groups the filter shows, till the filter changes, as a heading's
  // click does then. A part inside a group keeps its own fold.
  // The ⋯ at a list's heading (ryanpascal on Discord): the actions used
  // now and then, the app's own row menu. Each is [button, icon], a button
  // made as the bar's own would be, so its name, title and whether it can
  // be used are read when the menu opens; null is a line between them, and
  // a hidden button, or a false one (not there), is left out. The menu's item keeps the
  // button's lib-* names, which the tests click.
  function barMore(entries) {
    const b = el("button", "text action lib-updall lib-barmore");
    b.type = "button";
    b.title = t("More");
    b.setAttribute("aria-label", t("More"));
    b.setAttribute("aria-haspopup", "menu");
    b.append(svg(DOTS, 14, 2));
    b.hidden = !entries.some(Boolean);
    b.onclick = (e) => {
      e.stopPropagation();
      if (b.classList.contains("open")) return closeAgentMenu();
      const acts = [], cls = [];
      let sep = false;
      for (const x of entries) {
        if (x === null) { sep = acts.length > 0; continue; }
        if (!x) continue;
        const [btn, icon] = x;
        if (btn.hidden) continue;
        acts.push({ name: btn.textContent, literal: true, icon: typeof icon === "function" ? icon() : icon, off: btn.disabled, tip: btn.title, sep, run: (ev) => btn.onclick(ev) });
        cls.push([...btn.classList].filter((c) => c.startsWith("lib-") && c !== "lib-updall"));
        sep = false;
      }
      if (!acts.length) return;
      openRowMenu(b, acts);
      agentMenu?.box.querySelectorAll(".rm-item").forEach((it, i) => it.classList.add(...cls[i]));
    };
    return b;
  }

  // the skill as magpie last said, for a row drawn after the list was:
  // a row scrolled away and back is drawn from what the page has now
  let named = null;
  function skillNamed(name) {
    if (named?.lib !== ui.lib) named = { lib: ui.lib, by: new Map(ui.lib.skills.map((s) => [s.name, s])) };
    return named.by.get(name);
  }

  // A group's chips: which agents have its skills, all of them or some,
  // and a click gives an agent every one of them or takes them all (#787,
  // mintonight: a repository's skills were on or off one row at a time).
  // A chip is lit when its agent has them all; one with some is half lit,
  // and a click gives it the rest. All gives them to every agent shown.
  // A part's chips (#791, mintonight: the lark-* skills of Feishu's pack
  // on or off together) and a pick's are the same, said of so many skills
  // rather than of a repository.
  // Servers picked (#1027) are the same, counted of those an agent can
  // reach: one given every server it can reach of them has them all, and
  // one that can reach none of them can't be given them.
  // A skill kept in ~/.agents/skills is had by an agent that reads that
  // folder itself whatever is ticked (alwaysFor): a group's chips count, and
  // give or take, only the skills magpie decides for each agent (#1862,
  // WardLu: the group's chip went off and its rows stayed lit). An agent
  // that reads every one of them itself is lit and locked, as a row's chip
  // is; one that reads some says how many, before the click and after it.
  function groupChips(skills, all, repo, kind = "skills", key = null) {
    if (kind === "skills") skills = skills.map((s) => skillNamed(s.name) || s);
    const servers = kind === "servers";
    const n = skills.length, names = skills.map((s) => s.name);
    const own = (s, a) => !s.always?.includes(a.id);
    const can = (s, a) => (servers ? !!reaches(s)(a) : own(s, a));
    const reach = (a) => skills.filter((s) => can(s, a)).length;
    const count = (a) => skills.filter((s) => can(s, a) && s.agents?.includes(a.id)).length;
    const itself = (a) => (servers ? 0 : skills.filter((s) => !own(s, a)).length);
    const full = all.filter((a) => reach(a) && count(a) === reach(a)).map((a) => a.id);
    // each agent is sent the names it can be given: a skill it reads
    // itself is left as it is, so a group's agents may go in more than one
    function send(ids, on, anchor) {
      const by = new Map();
      for (const id of ids) {
        const a = all.find((x) => x.id === id);
        const ns = servers || !a ? names : skills.filter((s) => own(s, a)).map((s) => s.name);
        const k = ns.join("\n");
        if (!by.has(k)) by.set(k, { names: ns, agents: [], on });
        by.get(k).agents.push(id);
      }
      for (const body of by.values()) {
        const path = kind + "/agents-some";
        writeChips({ path, key: path + "\n" + body.names.join("\n"), list: kind, names: new Set(body.names), body, anchor,
          apply: (x) => {
            const agents = new Set(x.agents);
            for (const id of body.agents) {
              if (!on) agents.delete(id);
              else if (can(x, all.find((a) => a.id === id))) agents.add(id);
            }
            return [...agents];
          },
          done: (v) => say(v, on ? body.agents : [], on ? [] : body.agents) });
      }
    }
    const change = (next, anchor) => {
      send(next.filter((id) => !full.includes(id)), true, anchor);
      send(full.filter((id) => !next.includes(id)), false, anchor);
    };
    function say(v, on, off) {
      const who = (ids) => ids.map(nameOf).join(", ");
      // taken from an agent that still reads some of them itself: said so
      const still = off.map((id) => all.find((x) => x.id === id)).filter((a) => a && itself(a));
      const kept = still.length ? " — " + t("{agent} still reads {n} of them from ~/.agents/skills itself", { agent: still[0].name, n: itself(still[0]) })
        + (still.length > 1 ? " " + t("(and {n} more)", { n: still.length - 1 }) : "") : "";
      report(v.result, (repo != null
        ? (on.length ? t("{repo}'s skills are on for {agents}", { repo, agents: who(on) }) : t("{repo}'s skills are off for {agents}", { repo, agents: who(off) }))
        : n === 1 ? (on.length ? t("{name} is on for {agents}", { name: names[0], agents: who(on) }) : t("{name} is off for {agents}", { name: names[0], agents: who(off) }))
        : servers ? (on.length ? t("{n} servers are on for {agents}", { n, agents: who(on) }) : t("{n} servers are off for {agents}", { n, agents: who(off) }))
        : on.length ? t("{n} skills are on for {agents}", { n, agents: who(on) }) : t("{n} skills are off for {agents}", { n, agents: who(off) })) + kept);
    }
    key ||= "group\n" + kind + "\n" + names.join("\n");
    change.key = key;
    change.binding = { list: kind, names, all, repo, key };
    // an agent's profiles are one chip here too (Yanzhongixuy on X: a
    // repository's heading drew an icon for each of twenty Hermes profiles)
    change.rows = true;
    const box = agentChips(all, full, change, { all: true, blocked: servers ? (a) => (reach(a) ? "" : n === 1 ? sseBlocked(skills[0])(a) : t("{agent} can reach none of these servers", { agent: a.name }))
      : null,
    always: servers || !n ? null : (a) => (reach(a) ? "" : n === 1 ? alwaysFor(skills[0])(a)
      : t("{agent} reads ~/.agents/skills itself, where all of these are kept — it has them whatever is ticked here", { agent: a.name })),
    has: (a) => count(a) > 0, used: listUsed(servers ? "servers" : "skills"), dress });
    return box;
    function dress(box) {
      box.classList.add("lib-groupchips");
      // a profiles chip is half lit when a profile of it has some of the skills
      for (const c of box.querySelectorAll(".lib-ag[data-members]")) {
        const ms = idsOf(c).map((id) => all.find((x) => x.id === id)).filter((a) => a && reach(a));
        if (ms.some((a) => count(a) && count(a) < reach(a)) || (ms.some((a) => count(a)) && !c.classList.contains("on"))) c.classList.add("some");
      }
      for (const c of box.querySelectorAll(".lib-ag[data-agent]")) {
        const a = all.find((x) => x.id === c.dataset.agent), k = count(a), m = reach(a);
        if (!m) continue;
        if (k && k < m) c.classList.add("some");
        c.title = servers
          ? (k === m ? t("{agent} has all of these servers — click to take them away", { agent: a.name })
            : k ? t("{agent} has {n} of these servers — click to give it the rest", { agent: a.name, n: k })
            : t("Give {agent} all of these servers", { agent: a.name }))
          : (k === m ? t("{agent} has all of them — click to take them away", { agent: a.name })
            : k ? t("{agent} has {n} of them — click to give it the rest", { agent: a.name, n: k })
            : t("Give {agent} all of them", { agent: a.name }))
            + (m < n ? "\n" + t("It reads {n} of them from ~/.agents/skills itself: a click here leaves those as they are", { n: n - m }) : "");
        if (m < n) c.classList.add("partly");
      }
      const every = box.querySelector(".lib-ag.all");
      if (every) every.title = every.classList.contains("on")
        ? (servers ? t("Every agent has all of these servers — click to take them from every one") : t("Every agent has all of them — click to take them from every one"))
        : servers ? t("Give all of these servers to every agent") : t("Give all of them to every agent");
    }
  }

  // ---------- some skills, picked, on or off at once ----------

  // Select puts a box on each skill's row, and on each heading for the
  // skills under it, and a bar under the list turns the ones picked on or
  // off for an agent at once (#791, mintonight: 能不能支持多选来开启或关闭):
  // its chips work as a group's do. Done takes the boxes away.
  // The servers' page has the same (#1027, emo172), one box on each row.
  function pickButton(kind) {
    const b = button(ui.picking ? t("Done") : t("Select"), "action lib-updall lib-select", () => {
      ui.picking = ui.picking ? "" : kind;
      picked.clear();
      pickErrs.clear();
      pickAnchor = null;
      render();
    });
    b.dataset.alt = ui.picking ? t("Select") : t("Done"); // as wide as the other, see library.css
    const skills = kind === "skills";
    b.title = ui.picking ? (skills ? t("Stop picking skills") : t("Stop picking servers"))
      : skills ? t("Pick some skills and turn them on or off together") : t("Pick some servers and turn them on or off together");
    // one Select at a time, the found skills' Select's other side: ending
    // it from here would take its bar away, scrolling the page
    if (ui.pickFound && ui.pickFound === kind && !ui.picking) {
      b.disabled = true;
      b.title = skills ? t("Done picking the skills in your agents first") : t("Done picking the servers in your agents first");
    }
    return b;
  }

  // what's picked is a page's own: another page, or a list too short to
  // pick from, ends it, and a name no longer in the list isn't picked
  function pickingFor(kind, items) {
    if (ui.picking && (ui.picking !== kind || items.length < 2)) { ui.picking = ""; picked.clear(); pickErrs.clear(); }
    if (ui.pickFound && ui.pickFound !== kind) endFoundPick();
    for (const n of picked) if (!items.some((x) => x.name === n)) picked.delete(n);
    for (const n of pickErrs.keys()) if (!items.some((x) => x.name === n)) pickErrs.delete(n);
  }

  // a row with a box, which its click ticks rather than opening it
  function pickRow(row, name) {
    const box = pickBox([name]);
    row.prepend(box);
    row.classList.toggle("picked", picked.has(name));
    row.onclick = (e) => box.onclick(e);
    row.onmousedown = noShiftSelect;
    row.title = t("Select {name}", { name });
    // one the bar's Remove couldn't take out says why, under its name, in
    // place of its line (a row's height is held, so it takes no more room)
    const why = pickErrs.get(name), sub = why && row.querySelector(":scope > .who > .sub");
    if (sub) {
      row.classList.add("lib-pickfailed");
      sub.className = "sub lib-pickerr";
      sub.textContent = sub.title = t("Not removed: {error}", { error: why });
    }
    return row;
  }

  // A box for some skills: ticked when they're all picked, half when some
  // are; a click picks them all, or none when they all were.
  // The found skills' boxes are the same, on their own set (set, sync).
  function pickBox(names, set = picked, sync = syncPicks) {
    const box = el("input", "lib-pickbox");
    box.type = "checkbox";
    box._names = names;
    box._set = set;
    paintPick(box);
    box.onclick = (e) => {
      e.stopPropagation();
      // one row's box: shift picks every row from the last one clicked
      // to this, as a list in Finder does
      const one = names.length === 1 ? names[0] : "";
      if (one && e.shiftKey && pickRange(set, one)) return void sync();
      const every = names.length && names.every((n) => set.has(n));
      for (const n of names) if (every) set.delete(n); else set.add(n);
      if (one) pickAnchor = { set, name: one };
      sync();
    };
    return box;
  }
  const pickAll = (skills) => pickBox(skills.map((s) => s.name));

  // the rows from the anchor to this one, as they are in sight now, all
  // picked; false with no anchor in this list, for a plain tick
  function pickRange(set, name) {
    if (pickAnchor?.set !== set || pickAnchor.name === name) return false;
    const order = set === picked && ui.picking === "skills" ? panes.skills.skillOrder()
      : [...ui.page.querySelectorAll(".lib-pickbox")].filter((b) => b._set === set && b._names.length === 1 && !b.closest(".lib-pickbar") && b.parentElement?.classList.contains("lib-row")).map((b) => b._names[0]);
    const a = order.indexOf(pickAnchor.name), b = order.indexOf(name);
    if (a < 0 || b < 0) return false;
    for (const n of order.slice(Math.min(a, b), Math.max(a, b) + 1)) set.add(n);
    pickAnchor = { set, name };
    return true;
  }
  // a shift-click picks; it doesn't select the rows' text
  const noShiftSelect = (e) => { if (e.shiftKey) e.preventDefault(); };

  // ⌘-click (Ctrl-click elsewhere) on a row starts its list's Select with
  // the row picked, as Finder's does: no Select to find first. Never for a
  // click on a row's own button or chip, nor a list too short to pick from
  function modPick(e, kind, name, found) {
    if (!(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey || e.target.closest?.("button, a, input, label, .lib-agents")) return false;
    e.preventDefault();
    if (found) {
      // one Select at a time: ending the library's would take its bar away
      // above this row, moving it from under the pointer
      if (ui.picking === kind) {
        status(doneLibraryFirst(kind), "warn", 4000);
        return true;
      }
      endFoundPick();
      ui.pickFound = kind;
      foundPicked.add(name);
      pickAnchor = { set: foundPicked, name };
    } else {
      if (ui.pickFound === kind) endFoundPick();
      ui.picking = kind;
      picked.clear();
      pickErrs.clear();
      picked.add(name);
      pickAnchor = { set: picked, name };
    }
    render();
    return true;
  }
  function paintPick(box) {
    const k = box._names.filter((n) => box._set.has(n)).length;
    box.checked = k > 0 && k === box._names.length;
    box.indeterminate = k > 0 && k < box._names.length;
    const row = box.parentElement;
    if (row?.classList.contains("lib-skill") || row?.classList.contains("lib-server") || row?.classList.contains("lib-found") || row?.classList.contains("lib-foundserver")) row.classList.toggle("picked", box.checked);
  }
  // every box drawn, and the bar, as the picks are now
  function syncPicks() {
    if (!picked.size) ui.naming = false;
    for (const b of ui.page.querySelectorAll(".lib-pickbox")) paintPick(b);
    const bar = ui.page.querySelector(".lib-pickbar:not(.lib-foundbar)");
    if (bar) bar.replaceWith(pickBar(ui.picking === "servers" ? mcpAgents() : skillAgents()));
  }

  // the servers' bar is the same, with no filter or groups (#1027)
  function pickBar(all) {
    const bar = el("div", "row lib-row lib-pickbar");
    const servers = ui.picking === "servers";
    const own = servers ? ui.lib.servers : ui.lib.skills;
    const shown = servers ? own : panes.skills.shownSkills();
    const q = !servers && panes.skills.filtering();
    const every = el("label", "lib-pickall");
    every.append(pickAll(shown), el("span", "", q ? t("All {n} that match", { n: shown.length }) : t("All {n}", { n: shown.length })));
    every.onclick = (e) => e.stopPropagation();
    const skills = own.filter((s) => picked.has(s.name));
    const n = skills.length;
    bar.append(every, el("span", "lib-pickn" + (n ? "" : " none"), n ? t("{n} selected", { n })
      : servers ? t("Pick servers to turn them on or off together") : t("Pick skills to turn them on or off together")), el("span", "grow"));
    if (n && !servers && ui.naming) return panes.skills.nameBar(bar, skills);
    if (n) {
      bar.append(groupChips(skills, all, null, ui.picking || "skills"));
      if (!servers) panes.skills.groupButtons(bar);
      if (servers && projectMCPAgents().length) bar.append(copyConfigButton(skills.map((x) => x.name)));
      // the ones picked out of the library (#1852): asked first, as Remove
      // all asks, and each taken out as its own row's Remove would. Its
      // label holds still as the count changes (the count is beside it, and
      // in the sheet), so a pick never rewraps the bar under the pointer
      const rm = button(t("Remove…"), "action danger lib-updall lib-pickrm", () => servers ? confirmRemoveEveryServer(skills) : confirmRemoveEverySkill(skills));
      rm.title = servers ? t("Take the servers picked out of the library") : t("Take the skills picked out of the library");
      bar.append(rm);
      const c = button(t("Clear"), "lib-updall lib-pickclear", () => { picked.clear(); syncPicks(); });
      c.title = t("Unpick them all");
      bar.append(c);
    }
    bar.append(button(t("Done"), "action lib-updall lib-pickdone", () => { ui.picking = ""; picked.clear(); pickErrs.clear(); render(); }));
    return bar;
  }

  // Copy config… (#1478, xiaozhu1337): the servers named as an agent's
  // project file has them — what magpie would write into a project it
  // keeps — on the clipboard, for a project the user adds them to by hand.
  // A server the agent can't take that way is left out, and said.
  function copyConfigButton(names) {
    const b = button(t("Copy config…"), "lib-updall lib-copyconfig", () => {
      const opts = projectMCPAgents().map((a) => ({ v: a.id, name: a.name, literalName: true, note: a.projectMCP }));
      openProtoMenu(b, opts, "", async (id) => {
        const a = projectMCPAgents().find((x) => x.id === id);
        if (!a) return;
        try {
          const c = await api("library/mcp/config", { agent: id, names });
          const out = (c.skipped || []).join(", ");
          if (!c.text) return status(t("{agent} can't take {names} from a project's file", { agent: a.name, names: out }), "err", 6000);
          await copy(c.text, "", b, out
            ? t("Copied for {agent}, to paste into {file} in your project. Left out, as {agent} can't take them there: {names}", { agent: a.name, file: c.file, names: out })
            : t("Copied for {agent}, to paste into {file} in your project", { agent: a.name, file: c.file }));
        } catch (e) {
          status(e.message, "err", 6000);
        }
      }, "Copy as an agent's project file", "", "right");
    });
    b.title = names.length === 1 ? t("Copy {name} as an agent's project file has it, to paste into a project yourself", { name: names[0] })
      : t("Copy these servers as an agent's project file has them, to paste into a project yourself");
    return b;
  }

  // ---------- projects ----------

  // A project is a folder of the user's whose agents get some of the
  // library's skills there, as the project's own: linked (or copied) into
  // the folder each agent reads a project's skills from, and kept out of
  // git in the project's .gitignore. Only what magpie placed is taken away.
  let addingProject = null;       // the folder being added: { dir, error, busy }
  const openProjects = new Set(); // projects whose skills are shown
  const projectSkillBlocked = (p, a) => p.dshRoot && a.id.split("@")[0] === "dsh"
    ? t("DeepSeek Harness reads project skills at {root}, not in this subfolder", { root: p.dshRoot }) : "";
  // An old local choice can still be removed, but never added back while
  // dsh reads from an ancestor. Other chips leave that choice as it was
  function projectSkillRemoval(p, on, chips) {
    for (const c of chips.children) {
      const id = c.dataset.agent;
      const why = id && projectSkillBlocked(p, { id });
      if (!why || !on.includes(id) || !c.classList.contains("blocked") || c.classList.contains("always")) continue;
      c.removeAttribute("aria-disabled");
      c.title = why + "\n" + t("{agent} has it — click to take it away", { agent: nameOf(id) });
      const remove = c.onclick;
      c.onclick = (e) => {
        remove(e);
        const me = e.currentTarget;
        if (me.getAttribute("aria-pressed") === "false") {
          me.setAttribute("aria-disabled", "true");
          me.title = why;
        }
      };
    }
    return chips;
  }
  const projectMCPAgents = () => projectTwinned(shownAgents().filter((a) => a.projectMCP), "sameMCP", "projectMCP");
  // twins in a project too when they read one folder or file there
  function projectTwinned(list, key, where) {
    return twinned(list, key).map((a) => {
      if (!a.twins) return a;
      const twins = a.twins.filter((id) => list.find((x) => x.id === id)?.[where] === a[where]);
      return twins.length ? { ...a, twins } : { ...a, twins: undefined };
    });
  }

  function renderProjects(body, kind) {
    const rh = el("div", "row-head");
    rh.append(el("span", "label", kind === "skills" ? t("Project skills") : kind === "plugins" ? t("Project plugins") : t("Project instructions")), el("span", "grow"));
    if (!addingProject) rh.append(button(t("Add a project"), "action lib-updall", () => { addingProject = { dir: "" }; render(); }));
    body.append(rh);
    if (addingProject) body.append(addProjectCard(kind));
    if (!ui.lib.projects.length && !addingProject) {
      body.append(el("p", "lib-aside", kind === "instructions"
        ? t("Give a project instructions of its own: MegaPie writes them into the AGENTS.md, CLAUDE.md or the like each agent reads there, leaving the rest of each file as it is.")
        : kind === "plugins"
        ? t("Give a project a whole plugin: MegaPie writes each part where its agents read the project's own, and taking the plugin out takes out only what it wrote.")
        : t("Give a project's agents some of these skills as the project's own: MegaPie links them into its .claude/skills and .agents/skills and keeps them out of git.")));
      return;
    }
    for (const p of ui.lib.projects) body.append(projectCard(p, kind));
  }

  function addProjectCard(kind) {
    const a = addingProject;
    const card = el("div", "list lib-card lib-install");
    const line = el("div", "lib-find");
    const inp = el("input");
    inp.type = "text";
    inp.dataset.lib = "project";
    inp.placeholder = t("The project's folder, like ~/code/app");
    inp.spellcheck = false;
    inp.autocomplete = "off";
    inp.value = a.dir;
    inp.oninput = () => { a.dir = inp.value; };
    inp.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") add(); else if (e.key === "Escape") { addingProject = null; render(); } };
    line.append(glyph(GLYPH.folder, "lib-mini"), inp);
    // the app has the system's folder picker; a browser tab only the path
    if (!web) {
      line.append(button(t("Choose…"), "", async () => {
        try {
          const r = await api("library/projects/choose", {});
          if (r.dir) { a.dir = r.dir; a.error = ""; render(); }
        } catch (e) { status(e.message, "err", 6000); }
      }));
    }
    const go = button(a.busy ? t("Adding…") : t("Add"), "action", () => add());
    go.disabled = !!a.busy;
    line.append(go, button(t("Cancel"), "", () => { addingProject = null; render(); }));
    card.append(line);
    if (a.error) card.append(el("div", "lib-err", a.error));
    async function add() {
      const dir = a.dir.trim();
      if (!dir || a.busy) return;
      a.busy = true;
      render();
      const was = new Set(ui.lib.projects.map((x) => x.dir));
      try {
        take(await api("library/projects/add", { dir }));
        addingProject = null;
        const p = ui.lib.projects.find((x) => !was.has(x.dir));
        if (p) openProjects.add(p.dir);
        status(kind === "instructions" ? t("{name} added — write its instructions", { name: p?.name || dir }) : kind === "plugins" ? t("{name} added — pick the plugins it gets", { name: p?.name || dir }) : t("{name} added — pick the skills it gets", { name: p?.name || dir }), "ok");
      } catch (e) {
        a.busy = false;
        a.error = e.message;
      }
      render();
    }
    return card;
  }

  function projectCard(p, kind) {
    const ins = kind === "instructions", plg = kind === "plugins";
    const card = el("div", "list lib-card lib-project" + (p.missing ? " missing" : ""));
    const isOpen = openProjects.has(p.dir);
    const head = el("div", "row lib-row click lib-projhead" + (isOpen ? " open" : ""));
    const who = el("div", "who");
    const nm = el("div", "name", p.name);
    if (p.missing) nm.append(tag(t("Folder is gone"), "warn"));
    else if (p.copy && !ins && !plg) nm.append(tag(t("Copies"), ""));
    // closed, the card carries the tag of its own skill that warns
    if (!isOpen) panes[kind].projectCheck?.(p, nm);
    who.append(nm);
    const src = el("div", "lib-src");
    src.append(pathLink(p.dir));
    who.append(src);
    const names = Object.keys((plg ? p.plugins : p.skills) || {}).sort();
    const pills = el("div", "lib-tags");
    if (!isOpen && ins) {
      panes.instructions.projectSummary(p, pills);
    } else if (!isOpen) {
      for (const n of names.slice(0, 4)) pills.append(tag(n, "lib-dot"));
      if (names.length > 4) pills.append(tag("+" + (names.length - 4), ""));
      if (!names.length) pills.append(tag(plg ? t("No Claude plugins yet") : t("No skills yet"), "lib-unchecked"));
    }
    const acts = el("div", "lib-rowacts");
    const rm = button("", "lib-icon danger", () => confirmRemoveProject(p));
    rm.append(svg(GLYPH.trash, 13, 1.4));
    rm.title = t("Remove the project");
    acts.append(rm);
    const chev = el("span", "chev");
    chev.append(svg(CHEV_R, 11, 1.7));
    head.append(glyph(GLYPH.folder), who, pills, acts, chev);
    head.onclick = () => { isOpen ? openProjects.delete(p.dir) : openProjects.add(p.dir); panes.skills?.clearProject(p.dir); render(); };
    head.title = ins ? (isOpen ? t("Hide its instructions") : t("Write its instructions")) : plg ? (isOpen ? t("Hide its plugins") : t("Pick the plugins it gets")) : isOpen ? t("Hide its skills") : t("Pick the skills it gets");
    card.append(head);
    if (p.problems?.[""]) card.append(el("div", "lib-err", p.problems[""]));
    if (!isOpen) return card;
    card.dataset.dir = p.dir;
    projectMainOnly(p, card);

    return panes[kind].project(p, card);
  }

  function refreshProject({ path, body: { dir }, names, box }, settled) {
    if (path === "projects/skill" || path === "projects/skill-off") return panes.skills?.refreshProjectSkills(names, settled, dir);
    if (!box.isConnected) return;
    const p = ui.lib.projects.find((x) => x.dir === dir);
    if (!p) return;
    // Keep the instructions editor, its draft and its caret in place.
    const card = box.closest(".lib-project");
    const fresh = path === "projects/instructions" ? panes.instructions.projectInstructionRow(p) : projectCard(p, ui.tab);
    const row = [...fresh.querySelectorAll(".lib-agents")].find((b) => b._key === box._key);
    if (!row) return;
    if (settled) box.parentElement.querySelector(".who").replaceWith(row.parentElement.querySelector(".who"));
    patchChips(box, row);
  }

  const projectFields = { skill: "skills", "skill-off": "skillsOff", plugin: "plugins" };
  function projectChange(path, dir, name, done) {
    const kind = path.slice("projects/".length), field = projectFields[kind] || kind;
    const read = (p) => {
      if (!p) return [];
      if (kind === "instructions") return p.instrAgents;
      if (kind === "claude-plugin") return p.claudePlugins?.includes(name) ? ["claude"] : [];
      return p[field]?.[name];
    };
    const update = (p, next) => {
      if (kind === "instructions") return { ...p, instrAgents: next };
      if (kind === "claude-plugin") {
        const installed = new Set(p.claudePlugins);
        if (next.length) installed.add(name); else installed.delete(name);
        return { ...p, claudePlugins: [...installed] };
      }
      const items = { ...p[field] };
      if (next.length) items[name] = next; else delete items[name];
      return { ...p, [field]: items };
    };
    const go = (next, c) => writeRow({ path, key: go.key, list: "projects", names: new Set([name]),
      body: { dir, name }, box: c.parentElement, anchor: c, done: (v, ids) => report(v.result, done(ids)) }, c, next, read, update);
    go.key = path + "\n" + dir + "\n" + name;
    return go;
  }

  // A project is the Library's global set with its own added and some of
  // the global ones turned off there. A row's chip is lit for an agent
  // that has the item in the project: given it in the Library (and not
  // turned off here), or by the project. A click on an agent that has it
  // from the Library turns it off, or back on, in this project alone; an
  // agent that can't have one turned off for a project keeps it lit, and
  // says so.
  function scopedChips(p, item, all, opts = {}) {
    const global = (id) => (item.agents || []).includes(id) && !item.hidden;
    const canOff = (a) => a.projectSkillOff && !opts.cantOff?.(a, item);
    const offs = (p.skillsOff || {})[item.name] || [];
    const own = (p.skills || {})[item.name] || [];
    const on = all.filter((a) => (global(a.id) ? !offs.includes(a.id) : own.includes(a.id))).map((a) => a.id);
    const path = "projects/skill";
    const say = (next) => next.length
      ? t("{skill} is in {name} for {agents}", { skill: item.name, name: p.name, agents: next.map(nameOf).join(", ") })
      : t("{skill} is out of {name}", { skill: item.name, name: p.name });
    const add = projectChange(path, p.dir, item.name, say);
    const off = projectChange(path + "-off", p.dir, item.name, (next) => next.length
      ? t("{item} is off in {name} for {agents}", { item: item.name, name: p.name, agents: next.map(nameOf).join(", ") })
      : t("{item} is back on in {name}", { item: item.name, name: p.name }));
    const change = (next, c) => {
      if (c.dataset.all) {
        const canIds = c._can || [];
        const nextOwn = [...new Set([...own.filter((id) => !canIds.includes(id)), ...next.filter((id) => !global(id))])];
        const nextOff = all.filter((a) => global(a.id) && canOff(a) && !next.includes(a.id)).map((a) => a.id);
        const same = (x, y) => x.length === y.length && x.every((id) => y.includes(id));
        if (!same(nextOwn, own)) add(nextOwn, c);
        if (!same(nextOff, offs)) off(nextOff, c);
        return;
      }
      if (!global(c.dataset.agent || idsOf(c)[0])) return add(next.filter((id) => !global(id)), c);
      return off(all.filter((a) => global(a.id) && canOff(a) && !next.includes(a.id)).map((a) => a.id), c);
    };
    const always = (a) => global(a.id) && !canOff(a) ? opts.cantOff?.(a, item) || t("{agent} has it from the Library, and can't have it turned off in one project", { agent: a.name }) : "";
    const used = usedIn(path + "\n" + p.dir, () => ui.lib.skills.flatMap((x) => [
      ...(x.hidden ? [] : (x.agents || []).filter((id) => !(p.skillsOff || {})[x.name]?.includes(id))),
      ...((p.skills || {})[x.name] || [])]));
    return agentChips(all, on, change, { ...opts, always, used, key: path + "\n" + p.dir + "\n" + item.name });
  }

  // A project in a git repository with other worktrees: they follow it,
  // unless it is kept to this checkout (#7252). Shown on every tab, since
  // it holds for everything the project has.
  function projectMainOnly(p, card) {
    const n = p.trees?.length || 0;
    if (!n && !p.mainOnly) return;
    const opts = el("div", "lib-projopts lib-projmain");
    const say = t("Only this checkout");
    const sw = toggle(!!p.mainOnly, say, (on) =>
      change("projects/main-only", { dir: p.dir, on }, on ? t("{name} is kept to this checkout", { name: p.name }) : t("{name}'s worktrees follow it again", { name: p.name })));
    const lab = el("label", "lib-projcopy");
    const words = el("span", "", say);
    words.onclick = (e) => { e.preventDefault(); sw.click(); };
    lab.append(sw, words);
    opts.append(lab, el("span", "note", p.mainOnly
      ? t("The repository's other worktrees get none of what this project has.")
      : n === 1 ? t("The repository's other worktree gets what this project has.") : t("The repository's {n} other worktrees get what this project has.", { n })));
    card.append(opts);
  }

  function confirmRemoveProject(p) {
    const ed = el("div", "editor lib-editor");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.trash), el("b", "", t("Remove {name}?", { name: p.name })));
    ed.append(head);
    const say = el("p", "lib-confirm");
    ed.append(say);
    // #514: skills given to a project once are often to stay
    // there; magpie can forget the project and leave them as they are
    const keep = el("input");
    keep.type = "checkbox";
    const tell = () => {
      say.textContent = keep.checked
        ? t("MegaPie forgets the project. The project files it put in the folder stay there as they are, kept out of git, and are yours from then on; a linked skill still follows the library's.")
        : t("The project files MegaPie put in it are taken away. Nothing else in the folder is touched.");
    };
    keep.onchange = tell;
    if (p.holds) {
      const r = el("label", "lib-pick lib-keep");
      const w = el("span", "who");
      w.append(el("span", "name", t("Keep its project files")), el("span", "sub", t("Remove the project from MegaPie only, leaving what MegaPie wrote into it")));
      r.append(keep, w);
      ed.append(r);
    }
    tell();
    const bar = el("div", "bar");
    const go = button(t("Remove"), "primary danger-fill", async () => {
      const body = keep.checked ? { dir: p.dir, keep: true } : { dir: p.dir };
      if (await change("projects/remove", body, t(keep.checked ? "{name} removed, its project files kept" : "{name} removed", { name: p.name }))) { openProjects.delete(p.dir); closeLibModal(true); }
    });
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click() };
    openLib(ed);
  }

  // Updates by themselves (0xYaCo on X): with the switch on, magpie checks
  // the skills from GitHub and git repositories as this page does and
  // fetches again each one changed there; one changed here keeps its
  // Update button (skill_autoupdate.go). The switch is under every list of
  // skills, off too (TrongChen, #8487): hidden while off, it couldn't be
  // found again once switched off.
  // the skills an update by themselves fetched again, "" for none
  function updatedSaid(res) {
    const up = res?.updated || [];
    return up.length === 1 ? t("{name} is updated", { name: up[0] }) : up.length ? t("updated: {names}", { names: up.join(", ") }) : "";
  }

  // Every skill, or every server (#1027), on or off for every agent shown
  // at once; an agent not shown keeps what it has, and a server goes only
  // to the agents that can reach it, as its All chip gives it.
  function everyButtons(kind, all) {
    const ids = all.map((a) => a.id), n = all.length, skills = kind === "skills";
    const items = skills ? ui.lib.skills : ui.lib.servers;
    const can = (x, a) => skills || reaches(x)(a);
    const on = button(t("Turn all on"), "action lib-updall lib-everyon", () => everyOf(kind, ids, true));
    on.title = skills ? t("Give every skill to all {n} agents that can take skills", { n }) : t("Give every server to all {n} agents, each the ones it can reach", { n });
    on.disabled = items.every((x) => all.every((a) => !can(x, a) || x.agents?.includes(a.id)));
    const off = button(t("Turn all off"), "action lib-updall lib-everyoff", () => confirmEveryOff(kind, ids));
    off.title = skills ? t("Take every skill from all {n} agents", { n }) : t("Take every server from all {n} agents", { n });
    off.disabled = !items.some((x) => ids.some((id) => x.agents?.includes(id)));
    return [on, off];
  }

  function confirmEveryOff(kind, ids) {
    const skills = kind === "skills", n = (skills ? ui.lib.skills : ui.lib.servers).length, agents = ids.map(nameOf).join(", ");
    const ed = el("div", "editor lib-editor");
    const head = el("div", "ehead");
    head.append(glyph(skills ? GLYPH.skill : GLYPH.cmd), el("b", "", skills ? t("Turn off all {n} skills?", { n }) : t("Turn off all {n} servers?", { n })));
    ed.append(head);
    ed.append(el("p", "lib-confirm", skills
      ? t("Every skill is taken out of {agents}. They stay in the library, to turn on again.", { agents })
      : t("Every server is taken out of {agents}. They stay in the library, to turn on again.", { agents })));
    const bar = el("div", "bar");
    const go = button(t("Turn all off"), "primary danger-fill", async () => { go.disabled = true; if (await everyOf(kind, ids, false)) closeLibModal(true); else go.disabled = false; });
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click() };
    openLib(ed);
  }

  async function everyOf(kind, ids, on) {
    try {
      const v = await api("library/" + kind + "/agents-all", { agents: ids, on });
      take(v);
      const m = ids.length;
      if (kind === "skills") {
        const n = ui.lib.skills.length;
        report(v.result, on ? t("{n} skills are on for all {m} agents", { n, m }) : t("{n} skills are off for all {m} agents", { n, m }));
      } else {
        const n = ui.lib.servers.length;
        report(v.result, on ? t("{n} servers are on for all {m} agents", { n, m }) : t("{n} servers are off for all {m} agents", { n, m }));
      }
      render();
      return true;
    } catch (e) {
      status(e.message, "err", 6000);
      return false;
    }
  }

  // One agent's skills, servers or subagents on or off at once (#475;
  // subagents, chenxiang on Discord), rather than a chip on every row: the
  // agents that can take them, each with how many it has, a button that
  // gives it every one it can take and one that takes every one from it. Every other agent keeps what it has. An agent hidden
  // on the Agents page (#71) has no chips, so it's listed here while it has
  // any, to take them out of it; it isn't given more.
  function byAgentButton(kind) {
    const b = button(t("By agent"), "action lib-updall lib-byagent", () => openByAgent(kind));
    b.title = kind === "skills" ? t("Turn every skill on or off for one agent") : t("Turn every server on or off for one agent");
    return b;
  }

  // a sheet of rows, each with a menu of its own to pick in
  function pickSheet(cls, mark, title, rows, line) {
    const ed = el("div", "editor lib-editor lib-byagent-sheet " + cls);
    const head = el("div", "ehead");
    head.append(glyph(mark), el("b", "", title));
    ed.append(head);
    const list = el("div", "list lib-list lib-byagent-list");
    function draw() { if (ed.isConnected || !list.childElementCount) list.replaceChildren(...rows().map((x) => line(x, draw))); }
    draw();
    ed.append(list);
    const bar = el("div", "bar");
    const done = button(t("Done"), "primary", closeLibModal);
    bar.append(el("span", "grow"), done);
    ed.append(bar);
    ui.modal = { save: () => done.click() };
    openLib(ed);
  }

  // kept: agents listed when the sheet opened, which stay listed in it once
  // a hidden one has nothing left
  function byAgentRows(kind, kept) {

    const items = kind === "skills" ? ui.lib.skills : ui.lib.servers;
    const can = kind === "skills" ? () => true : ((s, a) => reaches(s)(a));
    const takes = (a) => kind === "skills" ? a.skills : a.mcp;
    // in gateway mode this computer's agents aren't shown (shownAgents),
    // here neither
    // twins, which read one skills folder or MCP file, are one row: an
    // item is theirs when the file has it, given to either
    const listed = ui.lib.agents.filter((a) => takes(a) && !gatewayPage());
    return (kind === "skills" ? twinRows(listed, "sameSkills") : twinRows(listed, "sameMCP")).map((a) => {
      const ms = a.all || [a], on = (x) => ms.some((m) => x.agents?.includes(m.id));
      const has = items.filter(on).length;
      const missing = items.filter((x) => ms.some((m) => can(x, m) && !x.agents?.includes(m.id))).length;
      return { a, has, missing, hidden: ms.every(isHidden), gone: !!a.gone };
    }).filter((r) => !r.hidden && !r.gone || r.has || membersOf(r.a).some((id) => kept?.has(id)));
  }

  function openByAgent(kind) {
    const skills = kind === "skills", items = () => skills ? ui.lib.skills : ui.lib.servers;
    const ed = el("div", "editor lib-editor lib-byagent-sheet");
    const head = el("div", "ehead");
    head.append(glyph(skills ? GLYPH.skill : GLYPH.cmd), el("b", "", skills ? t("Skills by agent") : t("MCP servers by agent")));
    ed.append(head);
    ed.append(el("p", "lib-confirm", skills
      ? t("Every skill on or off for one agent; the others keep theirs. Turned off, they stay in the library.")
      : t("Every server on or off for one agent; the others keep theirs. Turned off, they stay in the library.")));
    const list = el("div", "list lib-list lib-byagent-list");
    let busy = false;
    const listed = new Set(byAgentRows(kind).flatMap((r) => membersOf(r.a)));
    // the agents not chosen on the Agents page that have none: one row
    const draw = () => {
      const [near, far] = splitChosen(byAgentRows(kind, listed), "byagent", (r) => r.has, (r) => r.a);
      list.replaceChildren(...near.map(({ a, has, missing, hidden: shy, gone }) => agentLine(a, has, missing, shy, gone)),
        ...(far.length ? [foldedRow(far.map((r) => r.a), () => { opened.add("byagent"); draw(); }, t("Not set up"))] : []));
    };
    const agentLine = (a, has, missing, shy, gone) => {
      const row = el("div", "row lib-row lib-byagent-row");
      row.dataset.agent = a.id;
      if (a.members) row.dataset.members = a.members.join("\t");
      const who = el("div", "who");
      const name = rowName(a);
      // one gone from this computer is listed while it has some, for them
      // to be taken out, as one hidden is
      const hidden = shy || gone;
      if (gone) name.append(tag(t("Not installed here"), "", t("Not installed here: it isn't given anything new, and what it has can be taken out here")));
      else if (hidden) name.append(tag(t("Hidden"), "", t("Hidden on the Agents page: it isn't given anything new, and what it has can be taken out here")));
      who.append(name, el("div", "sub", skills ? t("{n} of {m} skills", { n: has, m: items().length }) : t("{n} of {m} servers", { n: has, m: items().length })));
      const on = button(t("Turn all on"), "action lib-updall lib-agenton", (e, b) => everyFor(a, true, b));
      on.disabled = busy || hidden || !missing;
      const off = button(t("Turn all off"), "action lib-updall lib-agentoff", (e, b) => everyFor(a, false, b));
      off.disabled = busy || !has;
      on.title = skills ? t("Give {agent} every skill", { agent: a.name }) : t("Give {agent} every server it can reach", { agent: a.name });
      off.title = skills ? t("Take every skill from {agent}", { agent: a.name }) : t("Take every server from {agent}", { agent: a.name });
      row.append(agentIcon(a.icon), who, on, off);
      return row;
    };
    // what each button wrote is what the list then shows; the page under
    // it is drawn again too, its chips with it
    async function everyFor(a, on, b) {
      busy = true;
      for (const x of list.querySelectorAll("button")) x.disabled = true;
      b.classList.add("busy");
      try {
        const ids = membersOf(a);
        const v = await api("library/" + kind + "/agents-all", { agents: ids, on });
        take(v);
        const n = items().filter((x) => ids.some((id) => x.agents?.includes(id))).length;
        report(v.result, skills
          ? (on ? t(n === 1 ? "1 skill is on for {agent}" : "{n} skills are on for {agent}", { n, agent: a.name }) : t("Every skill is off for {agent}", { agent: a.name }))
          : on ? t(n === 1 ? "1 server is on for {agent}" : "{n} servers are on for {agent}", { n, agent: a.name }) : t("Every server is off for {agent}", { agent: a.name }));
        render();
      } catch (e) {
        status(e.message, "err", 6000);
      }
      busy = false;
      if (list.isConnected) draw();
    }
    draw();
    ed.append(list);
    const bar = el("div", "bar");
    const done = button(t("Done"), "primary", closeLibModal);
    bar.append(el("span", "grow"), done);
    ed.append(bar);
    ui.modal = { save: () => done.click() };
    openLib(ed);
  }

  // Every skill out of the library at once (#449), each as a row's Remove
  // takes it: out of every agent and project, its folder moved to magpie's
  // backups, or for one linked from a folder of the user's only the link
  // taken away. Every server leaves its agents and loses its sign-in.
  // Agents' own servers stay. It asks first, in the page, saying who loses what.
  function removeEveryButton(kind) {
    const skills = kind === "skills";
    const b = button(t("Remove all"), "action danger lib-updall lib-everyrm", () => skills ? confirmRemoveEverySkill() : confirmRemoveEveryServer());
    b.title = skills ? t("Take all {n} skills out of the library", { n: ui.lib.skills.length })
      : t("Take all {n} servers out of the library", { n: ui.lib.servers.length });
    return b;
  }

  // What a sheet removing skills says, and below it a box keeping their
  // folders in magpie's backups: ticked, as every removal did before;
  // unticked, the folders are deleted (Eternalfate__ on X: a skill removed
  // is to be gone, not kept somewhere on disk). say(keep) gives the lines,
  // as many either way, said again as the box changes. The reader's last
  // choice is the next sheet's. With nothing of magpie's to keep (a skill
  // linked from a folder of the reader's, only unlinked) there's no box.
  // Answers whether to keep, for the sheet's Remove to ask.
  function keepLines(ed, say, box) {
    let keep = true;
    try { keep = localStorage.getItem("magpie.libSkillBackup") !== "off"; } catch {}
    if (!box) keep = true;
    const ps = say(keep).filter(Boolean).map((l) => ed.appendChild(el("p", "lib-confirm", l)));
    if (!box) return () => true;
    const lab = el("label", "tick lib-keepbox");
    const c = el("input");
    c.type = "checkbox";
    c.checked = keep;
    c.onchange = () => {
      keep = c.checked;
      try { localStorage.setItem("magpie.libSkillBackup", keep ? "on" : "off"); } catch {}
      say(keep).filter(Boolean).forEach((l, i) => { if (ps[i]) ps[i].textContent = l; });
    };
    lab.append(c, el("span", "", t("Keep a copy in MegaPie's backups")));
    ed.append(lab);
    return () => keep;
  }

  // the sheet asking first: its head and what it says, then Remove all n,
  // or Remove n when they are the ones picked (some); skills' sheets give
  // say and box, for keepLines
  function confirmRemoveEvery(kind, names, title, lines, some, say, box) {
    const ed = el("div", "editor lib-editor");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.trash), el("b", "", title));
    ed.append(head);
    for (const l of lines) if (l) ed.append(el("p", "lib-confirm", l));
    const keep = say ? keepLines(ed, say, box) : () => true;
    const bar = el("div", "bar");
    const label = !some ? t("Remove all {n}", { n: names.length }) : names.length === 1 ? t("Remove") : t("Remove {n}", { n: names.length });
    const go = button(label, "primary danger-fill", async () => { go.disabled = true; if (await removeEvery(kind, names, some, !keep())) closeLibModal(true); else go.disabled = false; });
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click(), dirty: () => false }; // the keep box is a choice, not an edit to lose
    openLib(ed);
  }
  const takenFrom = (items) => {
    const agents = [...new Set(items.flatMap((s) => s.agents || []))];
    return agents.length
      ? t("They are taken out of the library and out of {agents}.", { agents: agents.map(nameOf).join(", ") })
      : t("They are taken out of the library; no agent has any of them.");
  };

  // every skill, or those picked (#1852), or a group's (group names it)
  function confirmRemoveEverySkill(some, group) {
    const skills = (some || ui.lib.skills).slice(), names = skills.map((s) => s.name), n = names.length;
    // brought in from the agents: they go back to them (putBack), nothing
    // of theirs kept or deleted, so they count for neither, nor the tick
    const back = skills.filter((s) => s.back?.length).length;
    const linked = skills.filter((s) => s.kind === "folder" && !s.back?.length).length, kept = n - linked - back;
    const projects = (ui.lib.projects || []).filter((p) => names.some((x) => p.skills?.[x]?.length)).length;
    const where = (keep) => {
      const w = [];
      if (back) w.push(t("{n} go back to the agents they were brought in from, as they were.", { n: back }));
      if (kept) w.push(keep ? t("{n} folders are moved to MegaPie's backups (Backups, at the top of the Library), not deleted.", { n: kept })
        : t("{n} folders are deleted, with no copy kept.", { n: kept }));
      if (linked) w.push(t("{n} linked from folders of your own are only unlinked: those folders stay where they are.", { n: linked }));
      return [w.join(" ")];
    };
    const title = !some ? t("Remove all {n} skills?", { n })
      : group ? (n === 1 ? t("Remove the 1 skill in {group}?", { group }) : t("Remove the {n} skills in {group}?", { n, group }))
      : n === 1 ? t("Remove {name}?", { name: names[0] }) : t("Remove {n} skills?", { n });
    confirmRemoveEvery("skills", names, title, [
      takenFrom(skills),
      projects && t("The skills MegaPie placed in {n} projects are taken away too.", { n: projects }),
    ], !!some, where, kept > 0);
  }

  function confirmRemoveEveryServer(some) {
    const servers = (some || ui.lib.servers).slice(), names = servers.map((s) => s.name), n = names.length;
    const signed = servers.filter((s) => s.signIn?.signedIn).length;
    confirmRemoveEvery("servers", names, !some ? t("Remove all {n} servers?", { n }) : n === 1 ? t("Remove {name}?", { name: names[0] }) : t("Remove {n} servers?", { n }), [
      takenFrom(servers),
      signed && t("MegaPie's sign-in to {n} of them is forgotten too.", { n: signed }),
      t("Servers your agents have that aren't in the library stay as they are."),
    ], !!some);
  }

  // Those picked (some, #1852): the ones taken out leave the list and the
  // picks; one that couldn't be stays picked and says why on its row, and
  // only those gone are counted as removed. Nothing removed at all (the
  // change refused) leaves every one picked, the sheet open with why.
  async function removeEvery(kind, names, some, noBackup) {
    const what = (p) => p.what.replace(/^(skill|mcp):/, "");
    try {
      const v = await api("library/" + kind + "/remove-all", noBackup ? { names, noBackup } : { names });
      take(v);
      const res = v.result || {}, no = res.unremoved || [];
      if (some) {
        pickErrs.clear();
        for (const p of no) pickErrs.set(what(p), p.error);
        const gone = names.filter((x) => !pickErrs.has(x));
        for (const x of gone) picked.delete(x);
        const done = gone.length === 1 ? t("{name} removed", { name: gone[0] })
          : kind === "skills" ? t("{n} skills removed", { n: gone.length }) : t("{n} servers removed", { n: gone.length });
        if (no.length) status((gone.length ? done + " · " : "") + t("{name} wasn't removed: {error}", { name: what(no[0]), error: no[0].error }) + (no.length > 1 ? " " + t("(and {n} more)", { n: no.length - 1 }) : ""), "warn", 10000);
        else report(res, done);
        render();
        return true;
      }
      if (no.length) {
        const p = no[0];
        status(t("{name} wasn't removed: {error}", { name: what(p), error: p.error }) + (no.length > 1 ? " " + t("(and {n} more)", { n: no.length - 1 }) : ""), "warn", 8000);
      } else report(res, kind === "skills" ? t("{n} skills removed", { n: names.length }) : t("{n} servers removed", { n: names.length }));
      render();
      return true;
    } catch (e) {
      status(e.message, "err", 6000);
      // none went: every one stays picked, and one alone says why on its
      // row too (the change names only the first reason of several)
      if (some) {
        pickErrs.clear();
        if (names.length === 1) pickErrs.set(names[0], e.message);
        render();
      }
      return false;
    }
  }

  // what a check found of a skill, for a tooltip: the last commit to it
  function checkLine(c) {
    const when = c.date ? new Date(c.date).toLocaleDateString(intlLang()) : "";
    return [c.message, [when, c.commit?.slice(0, 7)].filter(Boolean).join(" · ")].filter(Boolean).join("\n");
  }

  // Claude Code's skills are OpenCode's and Crush's too: a chip for one of
  // those says so while it has none of its own.
  // the agents that have a skill kept in ~/.agents/skills whatever is
  // ticked: they read that folder themselves (#595)
  function alwaysFor(s) {
    return (a) => s.always?.includes(a.id) ? t("{agent} reads ~/.agents/skills itself, where this skill is kept — it has it whatever is ticked here", { agent: a.name }) : "";
  }
  function goneSaid(names) {
    return names.length === 1 ? t("{name} was removed from its source", { name: names[0] })
      : t("{n} skills were removed from their sources: {names}", { n: names.length, names: names.join(", ") });
  }

  // the tag of a skill or plugin whose update waits for its new warnings
  // to be seen: a click shows them
  function heldTag(title, show) {
    const b = tag(t("Update has new warnings"), "warn link lib-held", title);
    b.setAttribute("role", "button");
    b.tabIndex = 0;
    b.onclick = (e) => { e.stopPropagation(); show(); };
    b.onkeydown = (e) => {
      if (e.key !== "Enter" && e.key !== " ") return;
      e.preventDefault(); e.stopPropagation(); b.click();
    };
    return b;
  }

  // An update that asks first. One of a skill changed here replaces the
  // change (#1449): the version replaced is kept with the backups. One with
  // warnings the version here doesn't have (held, library.HeldUpdate)
  // shows them (Hexguu on X). Others found since are shown in turn. A
  // plugin's comes with make, which updates it with the warnings seen
  // (updatePlugin).
  function confirmUpdate(s, held, make) {
    const ed = el("div", "editor lib-editor lib-update-ask" + (s.edited ? " lib-update-edited" : ""));
    const head = el("div", "ehead");
    const repo = gitRepoOf(s);
    head.append(glyph(GLYPH.up), el("b", "", !s.edited ? s.name : repo ? t("Replace your changes to {name} with the version in {repo}?", { name: s.name, repo }) : t("Replace your changes to {name}?", { name: s.name })));
    ed.append(head);
    const c = s.check;
    if (held && c?.url) {
      const a = el("a", "lib-srclink", checkLine(c).replace(/\n/g, " · "));
      a.href = c.url;
      a.onclick = (e) => { e.preventDefault(); browse(c.url); };
      const src = el("div", "lib-src");
      src.append(a);
      ed.append(src);
    }
    if (s.edited) ed.append(el("p", "lib-confirm", repo
      ? t("You changed {name} here since it was fetched from {repo}. Updating puts the version there in its place. Yours is kept in MegaPie's backups (Backups, at the top of the Library).", { name: s.name, repo })
      : t("You changed {name} here since it was fetched from GitHub. Updating puts GitHub's version in its place. Yours is kept in MegaPie's backups (Backups, at the top of the Library).", { name: s.name })));
    if (held) {
      const found = el("div", "lib-scanbox");
      withCheck((k) => found.append(k.section(held.report, { title: t("Update has new warnings") })));
      ed.append(found);
    }
    const bar = el("div", "bar");
    const go = button(t("Update"), "primary", async () => {
      go.disabled = true;
      const ok = make ? await make(held.seen) : await change("skills/update", { name: s.name, replace: !!s.edited, seen: held?.seen },
        s.edited ? t("{name} is up to date; your version is in the backups", { name: s.name }) : t("{name} is updated", { name: s.name }));
      const more = ok && ui.lib.result?.warned?.[0];
      if (more) confirmUpdate(s, more, make);
      else if (ok) closeLibModal(true);
      else go.disabled = false;
    });
    bar.append(el("span", "grow"), button(s.edited ? t("Keep mine") : t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click() };
    openLib(ed);
  }

  // What the agents have and the library doesn't is a list to go through,
  // not the page: a long one shows its first few rows and how many more
  // there are, so it doesn't push everything under it a screen down
  const FOUND_SHOWN = 5;
  const foundOpen = new Set(); // "skills", "mcp": shown whole, for this session
  // checks: each row's name in the skill check (of's, read for key), for
  // the fold to carry the tag of a row that warns under it (Hexguu on X)
  function foldedFound(kind, rows, whole, checks, of = "found", key = ui.lib) {
    const list = el("div", "list lib-list");
    // two or fewer hidden aren't worth a click
    const folds = !whole && rows.length > FOUND_SHOWN + 2;
    const open = !folds || foundOpen.has(kind);
    list.append(...(open ? rows : rows.slice(0, FOUND_SHOWN)));
    if (!folds) return list;
    const more = el("button", "lib-foundmore");
    more.type = "button";
    const chev = el("span", "chev");
    chev.append(svg(CHEV, 10, 1.8));
    more.append(el("span", "", open ? t("Show less") : t("Show {n} more", { n: rows.length - FOUND_SHOWN })), chev);
    if (checks && !open) withCheck((c) => c[of].anyTag(checks.slice(FOUND_SHOWN), key, more));
    more.classList.toggle("open", open);
    more.setAttribute("aria-expanded", String(open));
    more.onclick = () => {
      if (open) foundOpen.delete(kind); else foundOpen.add(kind);
      render();
    };
    list.append(more);
    return list;
  }

  // The icons of the agents a row's item is in: twins, which read one
  // skills folder or one MCP file (key: sameSkills or sameMCP; Antigravity's
  // app and agy), are one icon, as they are one chip (ggbr on Discord), its
  // title their names, shortest first. What the row does still names each.
  function haveIcons(have, ids, key, { title = (name) => name, make = agentIcon } = {}) {
    const done = new Set();
    for (const id of ids) {
      const a = agentOf(id);
      if (!a || done.has(id)) continue;
      const g = [a, ...(a[key] || []).filter((x) => x !== id && ids.includes(x) && !done.has(x)).map(agentOf).filter(Boolean)]
        .sort((x, y) => x.name.length - y.name.length);
      for (const x of g) done.add(x.id);
      const i = make(g[0].icon);
      i.title = title(g.map((x) => x.name).join(" · "), g.map((x) => x.id));
      have.append(i);
    }
  }
  function openFoundCheck(title, list, of = "found") {
    const server = of === "foundServers";
    const ed = el("div", "editor lib-editor lib-reader lib-foundcheck");
    const head = el("div", "ehead");
    head.append(glyph(server ? GLYPH.cmd : of === "foundPlugins" ? GLYPH.folder : GLYPH.skills), el("b", "", title));
    ed.append(head);
    const body = el("div", "lib-foundchecks");
    const many = list.length > 1;
    list.forEach((f, i) => {
      const src = el("div", "lib-src");
      if (server) src.append(el("span", "mono", f.line)); else if (f.path) src.append(pathLink(f.path));
      if (f.rel) src.append(el("span", "mono", f.rel));
      const box = el("div", "lib-scanbox");
      if (!many) body.append(src);
      body.append(box);
      // of several, each is titled by its name, its place under that
      withCheck((c) => c[of].viewSection(f.key, box, { remove: f.remove, title: server ? t("Found in its settings and code") : many ? f.name : "", plain: i > 0 })
        .then(() => many && box.querySelector(".lib-scantitle")?.after(src)));
    });
    const bar = el("div", "bar");
    bar.append(el("span", "grow"), button(t("Close"), "", closeLibModal));
    ed.append(body, bar);
    ui.modal = { save: () => {} };
    openLib(ed);
  }

  // ---------- some found skills, picked, out of the agents at once ----------

  function doneLibraryFirst(kind) {
    return kind === "skills" ? t("Done picking the library's skills first") : t("Done picking the library's servers first");
  }

  function endFoundPick() { ui.pickFound = ""; foundPicked.clear(); foundErrs.clear(); if (pickAnchor?.set === foundPicked) pickAnchor = null; }

  function foundPickButton(kind) {
    const skills = kind === "skills", on = ui.pickFound === kind;
    const b = button(on ? t("Done") : t("Select"), "action lib-updall lib-select lib-foundselect", () => {
      endFoundPick();
      ui.pickFound = on ? "" : kind;
      render();
    });
    b.dataset.alt = on ? t("Select") : t("Done");
    b.title = on ? (skills ? t("Stop picking skills") : t("Stop picking servers"))
      : skills ? t("Pick some of these skills to bring them in or take them out of your agents together") : t("Pick some of these servers to bring them in together");
    // one Select at a time: ending the library's from here would take its
    // bar away above this button, moving it from under the pointer
    if (ui.picking === kind && !on) {
      b.disabled = true;
      b.title = doneLibraryFirst(kind);
    }
    return b;
  }

  function foundPickRow(row, name, label = name, said = "Not removed: {error}") {
    const box = pickBox([name], foundPicked, syncFoundPicks);
    row.prepend(box);
    row.classList.toggle("picked", foundPicked.has(name));
    row.onclick = (e) => box.onclick(e);
    row.onmousedown = noShiftSelect;
    row.title = t("Select {name}", { name: label });
    const why = foundErrs.get(name);
    if (why && !row.classList.contains("lib-pickfailed")) failedRow(row, t(said, { error: why }));
    return row;
  }

  // a row whose last action couldn't be done, its line saying why
  function failedRow(row, text) {
    const sub = row.querySelector(":scope > .who > .sub");
    if (!sub) return;
    row.classList.add("lib-pickfailed");
    sub.className = "sub lib-pickerr";
    sub.textContent = sub.title = text;
  }

  function syncFoundPicks() {
    for (const b of ui.page.querySelectorAll(".lib-found .lib-pickbox, .lib-foundserver .lib-pickbox, .lib-foundbar .lib-pickbox")) paintPick(b);
    const bar = ui.page.querySelector(".lib-foundbar");
    if (bar) bar.replaceWith(foundPickBar());
  }

  // its bar: all of them, how many are picked, Bring in, Remove… (the
  // skills'), Clear and Done
  function foundPickBar(kind = ui.pickFound) {
    const skills = kind === "skills";
    const bar = el("div", "row lib-row lib-pickbar lib-foundbar");
    const all = skills ? panes.skills.foundShown().map((f) => f.name) : foundServersShown().map((f) => f.server.name);
    const some = all.filter((x) => foundPicked.has(x)), n = some.length;
    const every = el("label", "lib-pickall");
    every.append(pickBox(all, foundPicked, syncFoundPicks), el("span", "", t("All {n}", { n: all.length })));
    every.onclick = (e) => e.stopPropagation();
    bar.append(every, el("span", "lib-pickn" + (n ? "" : " none"), n ? t("{n} selected", { n })
      : skills ? t("Pick skills to bring them in or take them out of your agents together") : t("Pick servers to bring them in together")), el("span", "grow"));
    if (n) {
      const bring = button(t("Bring in"), "action lib-updall lib-pickimport", () => bringInMenu(bring, kind, (skills ? panes.skills.foundShown() : foundServersShown()).filter((f) => foundPicked.has(skills ? f.name : f.server.name))));
      bar.append(bring);
      if (skills) {
        const rm = button(t("Remove…"), "action danger lib-updall lib-pickrm", () => panes.skills.confirmRemoveFoundSome(panes.skills.foundShown().filter((f) => foundPicked.has(f.name))));
        rm.title = t("Take the skills picked out of your agents");
        bar.append(rm);
      }
      const c = button(t("Clear"), "lib-updall lib-pickclear", () => { foundPicked.clear(); syncFoundPicks(); });
      c.title = t("Unpick them all");
      bar.append(c);
    }
    bar.append(button(t("Done"), "action lib-updall lib-pickdone", () => { endFoundPick(); render(); }));
    return bar;
  }

  // Bring in, the agents to give them to ticked in the same step
  // (@jtbbtnt54249 on X: "导入资源库然后又给agent,太复杂", and they picked
  // ticking them as they are brought in): the app menu of the agents that
  // can take them, Bring in at its foot. One that has every one of them
  // already is ticked and stays so: bringing in leaves it what it had, and
  // nothing is taken from an agent here. The others start unticked, as a
  // plain Bring in gave them nothing; a tick gives every one of them to it.
  // Twins (one skills folder or MCP file) are one line, named as their
  // chip is; an agent not chosen on the Agents page is listed only when
  // it has them, or no agent is chosen. A click outside brings in nothing.
  function bringInMenu(b, kind, found) {
    if (ui.changing || !found.length) return;
    const skills = kind === "skills", items = skills ? found : found.map((f) => f.server);
    const has = (it) => skills ? [...it.agents, ...(it.copies || [])] : (it.agents || []);
    const all = skills ? skillAgents() : mcpAgents(), seen = new Set(), opts = [], add = [];
    for (const a of all) {
      if (seen.has(a.id)) continue;
      const ids = [a.id, ...(a.twins || []).filter((id) => all.some((x) => x.id === id))];
      for (const id of ids) seen.add(id);
      if (!skills && !items.some((s) => reaches(s)(a))) continue;
      const name = ids.map(nameOf).reduce((m, x) => (x.length < m.length ? x : m));

      if (items.every((it) => ids.some((id) => has(it).includes(id)))) opts.push({ v: "\x00", ticked: true, name, literalName: true, note: "" });
      else add.push({ a, o: { v: a.id, ids, name, literalName: true, note: "" } });
    }
    const listed = chosenOf(add.map((x) => x.a));
    opts.push(...add.filter((x) => listed.includes(x.a)).map((x) => x.o));
    opts.push({ v: "\x02", go: true, always: true, name: t("Bring in"), literalName: true, note: "" });
    openProtoMenu(b, opts, [], (ids) => bringIn(kind, items.map((x) => x.name), ids.flatMap((v) => opts.find((o) => o.v === v).ids), opts.filter((o) => o.ticked || ids.includes(o.v)).map((o) => o.name), b),
      "Agents", "", "right", false, opts.length > 9 ? "Find an agent" : "");
  }

  // brought into the library, then given to the agents ticked, each agent
  // the ones it can be (a skill it reads itself from ~/.agents/skills is
  // left as it is).
  async function bringIn(kind, names, agents, who, b) {
    if (ui.changing) return;
    const skills = kind === "skills", one = names.length === 1;
    ui.changing = true;
    b.disabled = true;
    saving(b, t("Bringing in…"));
    try {
      let v = await api("library/" + kind + "/" + (one ? "import" : skills ? "import-all" : "import-some"), one ? { name: names[0] } : { names });
      take(v);
      const first = v.result || {}, no = first.unimported || [];
      const what = (p) => p.what.replace(/^(skill|mcp):/, "");
      const whyOf = (p) => p.error;
      const failed = new Set(no.map(what));
      const brought = names.filter((x) => !failed.has(x));
      const by = new Map();
      for (const id of agents) {
        const ns = skills ? brought.filter((n) => !ui.lib.skills.find((s) => s.name === n)?.always?.includes(id)) : brought;
        const k = ns.join("\n");
        if (!ns.length) continue;
        if (!by.has(k)) by.set(k, { names: ns, agents: [] });
        by.get(k).agents.push(id);
      }
      for (const g of by.values()) take(v = await api("library/" + kind + "/agents-some", { names: g.names, agents: g.agents, on: true }));
      if (ui.pickFound === kind) endFoundPick();

      const n = brought.length, agentsSaid = who.join(", "), named = agents.length;
      const done = n === 1 ? (named ? t("{name} is in the library now, for {agents}", { name: brought[0], agents: agentsSaid }) : t("{name} is in the library now", { name: brought[0] }))
        : skills ? (named ? t("{n} skills are in the library now, for {agents}", { n, agents: agentsSaid }) : t("{n} skills are in the library now", { n }))
        : named ? t("{n} servers are in the library now, for {agents}", { n, agents: agentsSaid }) : t("{n} servers are in the library now", { n });
      const own = replacedSaid(v.result);
      if (no.length) status(done + (own && " · " + own) + " · " + t("{name} wasn't brought in: {error}", { name: what(no[0]), error: whyOf(no[0]) }) + (no.length > 1 ? " " + t("(and {n} more)", { n: no.length - 1 }) : ""), "warn", 10000);
      // what either step met (an agent's file it couldn't write) is said
      else report(v.result === first ? first : { ...v.result, problems: [...first.problems || [], ...v.result?.problems || []] }, done);
    } catch (e) {
      status(e.message, "err", 6000);
    } finally {
      ui.changing = false;
      b.disabled = false;
      doneSaving(b);
    }
    render();
  }

  // ---------- the market ----------

  // What the market offers: popular and featured ones until the reader
  // searches. Kept across renders; asked for the first time a tab shows it.
  const market = {
    mcp: { q: "", items: null, error: "", loading: false, seq: 0, timer: 0, custom: null, shown: 0 },
    skills: { q: "", items: null, error: "", loading: false, seq: 0, timer: 0, shown: 0 },
    claude: { q: "", items: null, error: "", loading: false, seq: 0, timer: 0, shown: 0 },
  };
  // how many cards a list shows at first, and each Show more adds
  const MARKET_PAGE = 60;

  async function fetchMarket(kind) {
    const pane = marketPane(kind);
    if (!pane) return;
    const m = market[kind];
    const seq = ++m.seq;
    m.loading = true;
    drawMarket(kind);
    // the counts are asked beside the list, and waited for only briefly:
    // a list already drawn is never reordered under the reader
    const users = pane.users?.();
    try {
      const r = await api("library/market/" + ({ mcp: "servers", skills: "skills", claude: "claude" })[kind] + "?q=" + encodeURIComponent(m.q.trim()));
      if (users) await Promise.race([users, new Promise((ok) => setTimeout(ok, 1000))]);
      if (seq !== m.seq) return;
      m.items = r.items || [];
      pane.sortMarket?.(m);
      m.shown = MARKET_PAGE;
      m.error = r.error || "";
      // the source that didn't answer when the rest did (#1589)
      m.failed = r.failed ? { source: r.failed, cause: r.cause || "" } : null;
      // a search that is an address nothing listed is at: the server
      // there, to add by hand
      m.custom = r.custom || null;
    } catch (e) {
      if (seq !== m.seq) return;
      m.items = m.items || [];
      m.custom = null;
      m.failed = null;
      m.error = e.message;
    }
    m.loading = false;
    drawMarket(kind);
    pane.describe?.();
    if (kind === "claude") return;
    // The market reads the library as it is now; one it calls added that
    // this page doesn't list was added elsewhere — another window, the CLI.
    const mine = new Set((kind === "mcp" ? ui.lib?.servers : ui.lib?.skills)?.map((x) => x.name) || []);
    if (ui.lib && m.items.some((x) => x.have && !mine.has(x.have))) quietLoad();
  }

  function discover(kind) {
    const m = market[kind];
    const box = el("section", "mk");
    box.dataset.market = kind;
    const rh = el("div", "row-head");
    rh.append(el("span", "label", t("Discover")), el("span", "grow"));
    const note = el("span", "note mk-note");
    rh.append(note);
    marketPane(kind).sortButton?.(rh, box);
    box.append(rh);
    const find = el("div", "mk-find");
    const inp = el("input");
    inp.type = "search";
    inp.dataset.lib = "market-" + kind;
    inp.placeholder = kind === "mcp" ? t("Search MCP servers — GitHub, Postgres, Figma…") : kind === "claude" ? t("Search Claude plugins — GitHub, Figma, testing…") : t("Search skills on skills.sh — react, pdf, testing…");
    inp.spellcheck = false;
    inp.autocomplete = "off";
    inp.value = m.q;
    inp.oninput = () => {
      m.q = inp.value;
      clearTimeout(m.timer);
      const q = m.q.trim();
      // the Claude plugins' search finds the installed ones too
      if (kind !== "mcp" && kind !== "claude" && q.length === 1) return;
      m.timer = setTimeout(() => fetchMarket(kind), 320);
    };
    inp.onkeydown = (e) => {
      e.stopPropagation();
      if (e.key === "Escape" && inp.value) { e.preventDefault(); inp.value = ""; inp.oninput(); }
      else if (e.key === "Enter") { clearTimeout(m.timer); fetchMarket(kind); }
    };
    find.append(glyph(GLYPH.search, "lib-mini"), inp, el("span", "mk-spin"));
    box.append(find);
    box.append(el("div", "mk-grid"));
    drawMarket(kind, box); // now, so the page keeps its scroll across a render
    if (!m.items && !m.loading) queueMicrotask(() => fetchMarket(kind));
    return box;
  }

  function drawMarket(kind, box = document.querySelector(`.mk[data-market="${kind}"]`)) {
    if (!box || !marketPane(kind)) return;
    const m = market[kind];
    const q = m.q.trim();
    box.classList.toggle("loading", m.loading);
    const note = box.querySelector(".mk-note");
    note.textContent = q && m.items ? (m.items.length === 1 ? t("1 result") : t("{n} results", { n: m.items.length }))
      : kind === "mcp" ? (m.byUse ? t("Most used first, then featured and the MCP Registry") : t("Featured, and the official MCP Registry")) : kind === "claude" ? t("Claude Code's official marketplace") : t("Popular on skills.sh");
    const grid = box.querySelector(".mk-grid");
    grid.replaceChildren();
    if (!m.items) {
      for (let i = 0; i < 6; i++) {
        const c = el("div", "mk-card mk-skel");
        const top = el("div", "mk-top");
        const lines = el("div", "mk-who");
        const a = el("span", "skeleton"); a.style.cssText = "width:55%;height:10px";
        const b = el("span", "skeleton"); b.style.cssText = "width:35%;height:8px";
        lines.append(a, b);
        top.append(el("span", "mk-icon skeleton"), lines);
        const d = el("span", "skeleton"); d.style.cssText = "width:90%;height:8px;margin-top:4px";
        c.append(top, d);
        grid.append(c);
      }
      return;
    }
    // one source not answering while the others did is a short list, not
    // a failed search: it says which one, over what the rest found (#1589)
    if (m.error && m.failed && m.items.length) {
      grid.append(el("div", "mk-msg mk-partial", kind === "mcp"
        ? t("The MCP Registry didn't answer ({error}), so these are only MegaPie's featured servers that match.", { error: m.failed.cause })
        : t("skills.sh's search didn't answer ({error}), so these are only the matches among MegaPie's picks and the most installed skills.", { error: m.failed.cause })));
    } else if (m.error) grid.append(el("div", "mk-msg err", m.error));
    if (kind === "mcp" && q && m.custom) grid.append(marketPane(kind).customAt(q, m.custom, m.items.length));
    else if (!m.items.length && !m.error) {
      grid.append(el("div", "mk-msg", q ? t("Nothing matches “{q}”.", { q }) : t("Nothing to show.")));
      return;
    }
    for (const x of marketEntries(kind).slice(0, m.shown)) grid.append(cardOf(kind, x));
    moreCards(kind, grid);
  }

  const marketPane = kind => panes[kind === "claude" ? "plugins" : kind];
  const marketEntries = kind => kind === "skills" ? panes.skills.entriesOf(kind) : market[kind].items;
  const cardOf = (kind, x) => marketPane(kind).card(x);

  // The rest of a long list, a page at a time: the cards added under the
  // ones shown, which stay where they are.
  function moreCards(kind, grid) {
    const m = market[kind];
    const all = marketEntries(kind);
    const left = all.length - m.shown;
    if (left <= 0) return;
    const more = button(t("Show more ({n} left)", { n: left.toLocaleString(intlLang()) }), "mk-more", () => {
      const from = m.shown;
      m.shown += MARKET_PAGE;
      more.before(...all.slice(from, m.shown).map((x) => cardOf(kind, x)));
      more.remove();
      moreCards(kind, grid);
      marketPane(kind).describe?.();
    });
    grid.append(more);
  }

  // A real picture: the project's own logo or its owner's, through magpie so
  // it's cached; its initial on a tile when there's none.
  function logo(url, name) {
    const box = el("span", "mk-icon");
    const fallback = () => { box.replaceChildren(el("span", "mk-mono", (name || "?").replace(/^[^a-z0-9]+/i, "").charAt(0).toUpperCase() || "?")); box.classList.add("mono"); };
    if (!url) { fallback(); return box; }
    const img = el("img");
    img.alt = "";
    img.decoding = "async";
    img.loading = "lazy";
    img.referrerPolicy = "no-referrer";
    // a server's own icon, picked here (library/server_icon.go)
    const own = url.startsWith("own:");
    img.src = own ? "api/library/mcp-icon/" + encodeURIComponent(url.slice(4))
      : url.startsWith("file:") ? "api/icons/" + encodeURIComponent(url.slice(5))
      : "api/library/icon?u=" + encodeURIComponent(url);
    if (/\.svg(\?|$)/i.test(url)) box.classList.add("svg");
    // a first fetch from GitHub can fail once (magpie-community's avatar
    // showed an M on the user's first look), so it's asked once more
    img.onerror = () => {
      if (own || img.dataset.again) return fallback();
      img.dataset.again = "1";
      setTimeout(() => { if (img.isConnected) img.src = "api/library/icon?again=1&u=" + encodeURIComponent(url); }, 2000);
    };
    box.append(img);
    return box;
  }

  function compact(n) {
    if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e7 ? 0 : 1).replace(/\.0$/, "") + "M";
    if (n >= 1e3) return (n / 1e3).toFixed(n >= 1e4 ? 0 : 1).replace(/\.0$/, "") + "K";
    return String(n);
  }

  function runsLabel(x) {
    if (x.transport !== "stdio") return x.signIn ? t("Remote · sign-in") : t("Remote");
    return x.runs || t("Local");
  }
  // the featured servers' words are magpie's own, so they're translated
  const about = (x) => (x.featured ? t(x.description) : x.description) || "";
  // a paragraph of x's description in the GUI's language: magpie's own
  // words through t(), the market's through aboutIn (abouts.js), which
  // asks for their translation once they're seen
  const aboutIn = (p, name, text, title) => { p.textContent = text || ""; if (title) p.title = text || ""; return p; };
  function descIn(cls, x, title) {
    const p = el("p", cls);
    const own = x.featured ? t(x.description || "") : "";
    if (!own || own === x.description) return aboutIn(p, x.title || x.name, x.description || "", title);
    p.textContent = own;
    if (title) p.title = own;
    return p;
  }

  function addButton(x, onAdd) {
    if (x.have) {
      const b = el("span", "mk-have");
      b.append(svg(CHECK, 11, 2), el("span", "", t("Added")));
      b.title = x.have === x.name ? t("In the library") : t("In the library as {name}", { name: x.have });
      return b;
    }
    const b = button(t("Add"), "action mk-add", async (e, btn) => {
      btn.disabled = true;
      btn.classList.add("busy");
      btn.textContent = t("Adding…");
      const ok = await onAdd();
      if (!ok && btn.isConnected) { btn.disabled = false; btn.classList.remove("busy"); btn.textContent = t("Add"); }
    });
    return b;
  }

  function extLink(href, text) {
    const a = el("a", "mk-ext");
    a.href = href;
    a.append(el("span", "", text), svg(GLYPH.out, 11, 1.5));
    a.onclick = (e) => { e.preventDefault(); e.stopPropagation(); browse(href); };
    return a;
  }

  // ---------- the dialog ----------

  function openLib(content) {
    const box = $("#modal");
    const replacing = !box.hidden && !box.classList.contains("out") && !box.contains(content);
    openModal(content);
    box.classList.add("lib");
    if (replacing) markModalSaved();
  }
  async function closeLibModal(saved = false) {
    if (saved !== true && (ui.modal?.dirty?.() ?? modalFormDirty()) && !(await confirmDiscard())) return false;
    ui.modal = null;
    closeModal().then(() => { if (!ui.modal) $("#modal").classList.remove("lib"); });
    return true;
  }
  // Back to the window, the library is read again — it may have changed
  // in another window or through the CLI meanwhile. Not over an open dialog,
  // unsaved text, or a lookup under way.
  // What changed there changes what the market calls added, too: take asks it again.
  async function quietLoad() {
    if (ui.page.hidden || ui.modal || dirty() || panes.skills?.probing()) return;
    await load(true);
  }
  const shelf = () => JSON.stringify([ui.lib?.servers?.map((x) => x.name), ui.lib?.skills?.map((x) => x.name)]);

  let askedLibLink = params.get("libshared");
  if (askedLibLink) {
    params.delete("libshared");
    history.replaceState(history.state, "", "?" + params + location.hash);
  }

  const panes = {};
  const prepare = Object.fromEntries(sections.map(id => [id, magpie.pageAssets("plugins/library/" + id + "/client.js")]));
  const create = {
    instructions: () => libraryInstructions(shared),
    skills: () => librarySkills(shared),
    mcp: () => libraryMCP(shared),
    plugins: () => libraryClaudePlugins(shared),
  };
  async function section(id) {
    if (!enabled(id)) return;
    await prepare[id]();
    if (enabled(id)) return panes[id] ||= create[id]();
  }

  let active;
  function activate(pane) {
    if (ui.page.hidden) pane = null;
    if (active === pane) return;
    active?.leave?.();
    active = pane;
    active?.enter?.();
  }
  const dirty = () => !!panes.instructions?.dirty();

  const shared = {
    ui, GLYPH, LIB_KINDS, MARKET_PAGE, SHARED_DIR, aboutIn, aboutSub, addButton, agentChips, agentIcon,
    agentOf, agentView, agentless, alwaysFor, autosize, barMore, bringInMenu, browse,
    bundleBar, bundleOnly, button, byAgentButton, byAgentRows, change, checkLine, chipsChange, chosenOf,
    closeLibModal, compact, confirmRemoveEveryServer, confirmRemoveEverySkill, confirmUpdate,
    copyConfigButton, descIn, drawMarket, empty, enabled, endFoundPick, everyButtons, extLink, fetchMarket,
    fewNames, field2, fileMark, fileProblem, foldedFound, foldedRow, forAll, foundErrs, foundPickBar,
    foundPickButton, foundPickRow, foundPicked, foundServersShown, gatewayPage, gitRepoOf, glyph, goneSaid,
    groupChips, handOf, haveIcons, heldTag, idsOf, inHub, installButton, installsOf, intro, isHidden,
    keepLines, litOf, loadCheck, loadNative, logo, mark, market, mcpAgents, membersOf, menuButton, mktSort,
    modPick, nameOf, nativeSection, noteBox, noteHint, noteSub, onPartsLine, onlyBundle, openFoundCheck,
    openInstall, openLib, openNativeCheck, openPart, opened, partCount, partIcon, partsBar, patchChips,
    pathLink, pathMenu, pickAll, pickBar, pickButton, pickRow, pickSheet, picked, pickingFor,
    profileFamilies, projectChange, projectMCPAgents, projectSkillBlocked, projectSkillRemoval,
    projectTwinned, quietLoad, reaches, removeEveryButton, render, renderProjects, replacedSaid, report, rowName,
    runsLabel, scopedChips, sharedDir, sheetPick, shownAgents, skillAgents, skillNamed, splitChosen,
    sseBlocked, syncPicks, t, tag, take, takenFrom, tilde, toLibrary, toggle, twinRows, twinned,
    updatedSaid, usedIn, withCheck, withGone, withPlugin,
  };

  // The dialog is the providers page's; while the library has it, its
  // backdrop and Escape close it here.
  $("#modal").addEventListener("click", (e) => {
    if (ui.modal && modalBackdrop(e)) { e.stopImmediatePropagation(); closeLibModal(); }
  }, true);
  document.addEventListener("keydown", (e) => {
    if (!confirmationPending && ui.modal && e.key === "Escape") { e.preventDefault(); e.stopImmediatePropagation(); closeLibModal(); }
  }, true);
  // leaving the page with the shared text not saved asks first
  window.addEventListener("beforeunload", (e) => { if (ui.lib && dirty()) e.preventDefault(); });
  ui.page.addEventListener("scroll", () => ui.page.querySelector(".lib-head")?.classList.toggle("stuck", ui.page.scrollTop > 0), { passive: true });
  document.addEventListener("visibilitychange", () => { if (!document.hidden) quietLoad(); });
  window.addEventListener("focus", quietLoad);

  return {
    agents: () => ui.lib?.agents,
    reconfigure() {
      reads.abort();
      reads = new AbortController();
      ui.nativeLoading = false;
      for (const [id, pane] of Object.entries(panes)) {
        if (enabled(id)) continue;
        if (pane === active) activate(null);
        if (ui.installFrom === id) ui.installFrom = "";
        pane.dispose?.();
        delete panes[id];
        const m = market[id === "plugins" ? "claude" : id];
        if (m) {
          clearTimeout(m.timer);
          m.seq++;
          m.items = null;
          m.loading = false;
        }
      }
      ui.nativeView = null;
      ui.page.replaceChildren();
      if (!ui.page.hidden) ui.loading = load("open");
    },
    async discover(host, key, available) {
      const pane = await section(key === "claude" ? "plugins" : key);
      if (!pane || !host.isConnected || !available()) return;
      if (!ui.lib) {
        const glance = await api("library?glance=1");
        if (!host.isConnected || !available()) return;
        if (!ui.lib) take(glance);
      }
      if (pane.discover) pane.discover(host, key);
      else host.replaceChildren(discover(key));
    },
    open(tab) {
      if (enabled(tab)) {
        selectTab(tab);
        if (shown && shown !== tab) renderLoading(tab);
      }
      ui.loading = load("open");
      if (askedLibLink) {
        const v = askedLibLink;
        askedLibLink = "";
        section("instructions").then(pane => pane?.openLibLink(v)).catch(statusErr);
      }
      return ui.loading;
    },
    leave() {
      activate(null);
    },
    relang: () => load(),
    async server(name) {
      await ui.loading;
      if (ui.page.hidden || ui.tab !== "mcp") return;
      if (partOf.mcp !== "servers") openPart("mcp", "servers");
      await panes.mcp?.server(name);
    },
    async mcpCalls(period) {
      await ui.loading;
      if (!ui.page.hidden && ui.tab === "mcp") panes.mcp?.calls(period);
    },
    // drawn again as it is: the agents hidden are known only from the state,
    // which can come after the page was drawn (it counted them, and Turn all
    // on gave them the servers)
    redraw: () => { if (ui.lib) render(); },
    // the reader leaving the page: its dialog closed, and what isn't saved
    close: () => { if (ui.modal) closeLibModal(true); else closeModal(); },
    // whether its open dialog has changes to lose, as its own Cancel asks
    modalDirty: () => !!(ui.modal?.dirty?.() ?? modalFormDirty()),
    dirty: () => !!ui.lib && dirty(),
    discard: () => panes.instructions?.discard(true),
  };
}
