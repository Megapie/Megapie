function libraryInstructions(shared) {
  const {
    ui, GLYPH, LIB_KINDS, agentChips, agentIcon, agentOf, agentView, agentless, autosize,
    button, change, chosenOf, closeLibModal, compact, enabled, extLink, fileMark, fileProblem, foldedRow,
    forAll, glyph, isHidden, menuButton, mktSort, nameOf, openLib, opened, pathLink, pathMenu, pickSheet,
    projectChange, render, renderProjects, shownAgents, splitChosen, t, tag, tilde, toLibrary, toggle,
    usedIn, withCheck,
  } = shared;

  function projectSummary(p, pills) {
    const first = (projTexts[p.dir] ?? p.instr ?? "").split("\n").find((l) => l.trim())?.replace(/^#+\s*/, "") || "";
    if (!first) pills.append(tag(t("No instructions yet"), "lib-unchecked"));
    else {
      pills.append(tag(first.length > 40 ? first.slice(0, 39) + "…" : first, "lib-dot"));
      if (!(p.instrAgents || []).length) pills.append(tag(t("For no agent"), "lib-unchecked"));
      if (projTexts[p.dir] !== undefined && projTexts[p.dir] !== (p.instr || "")) pills.append(tag(t("Not saved yet"), "warn"));
    }
  }
  const texts = {};      // set → its shared instructions as typed, while not saved
  let openSet = null;    // the set of instructions opened to edit
  let addingSet = false; // a new set being named
  let removingSet = null; // a set whose Remove was clicked once
  // a set's sub-rules (library/instr_pack.go): each its own file beside the
  // agent's, linked from the main rule (噜噜噜~ on Discord)
  const subDrafts = {};  // set → { sub-rule's path → its text as typed, while not saved }
  const subTab = {};     // set → the sub-rule open in its editor, "" the main rule
  let addingSub = null;  // the set a sub-rule is being named for
  let removingSub = null; // "set\npath" of the sub-rule whose Remove was clicked once
  const previews = {};   // agent → what saving would write, as last asked
  const extras = {};     // agent → its own additions as typed, while not saved
  const projTexts = {};  // project dir → its own instructions as typed, while not saved
  const open = new Set(); // agents whose instructions row is open

  function iv() { return ui.lib.instructions; }
  // the agents switched on to read the shared instructions, as chips take them
  const readers = () => (ui.lib.instructions?.agents || []).filter((a) => a.on).map((a) => ({ id: a.agent, name: a.name, icon: a.icon}));
  const setOf = (id) => ui.lib.instructions.sets.find((x) => x.id === id);
  const setName = (x) => x.name || t("Default");
  // setGives is whether the set on is read by the agent: one for every
  // agent, or given to it (library.InstrSet.gives)
  const setGives = (x, agent) => x.agents?.includes(agent) || !x.picked && !x.agents?.length;
  // the agents switched on that read a set on, all of them for one that is
  // for every agent
  const setReaders = (x) => readers().map((a) => a.id).filter((id) => setGives(x, id));
  function unsavedTexts() {
    const out = {};
    for (const [id, v] of Object.entries(texts)) if (setOf(id) && v !== setOf(id).text) out[id] = v;
    return out;
  }
  function unsavedSubs() {
    const out = {};
    for (const [id, m] of Object.entries(subDrafts)) {
      const x = setOf(id);
      for (const [n, v] of Object.entries(m)) {
        const sub = x?.subs?.find((s) => s.name === n);
        if (sub && v !== sub.text) (out[id] ||= {})[n] = v;
      }
    }
    return out;
  }
  const setUnsaved = (x) => (texts[x.id] ?? x.text) !== x.text || !!unsavedSubs()[x.id];
  // what a change of the sub-rules takes with it: every text not saved, so
  // a link a move rewrites is the one typed
  function withDrafts(c) {
    const tx = unsavedTexts(), st = unsavedSubs();
    if (Object.keys(tx).length) c.texts = tx;
    if (Object.keys(st).length) c.subTexts = st;
    return c;
  }
  function dropDrafts() {
    for (const k of Object.keys(texts)) delete texts[k];
    for (const k of Object.keys(subDrafts)) delete subDrafts[k];
    for (const k of Object.keys(previews)) delete previews[k];
  }
  function unsavedProjects() {
    return Object.entries(projTexts).filter(([dir, v]) => { const p = ui.lib.projects.find((x) => x.dir === dir); return p && v !== (p.instr || ""); });
  }
  function dirty() {
    if (!enabled("instructions")) return false;
    if (Object.keys(unsavedTexts()).length || Object.keys(unsavedSubs()).length || unsavedProjects().length) return true;
    return Object.entries(extras).some(([id, v]) => v !== (ui.lib.instructions.agents.find((a) => a.agent === id)?.extra || ""));
  }

  async function saveInstructions() {
    const c = withDrafts({});
    const ex = {};
    for (const [id, v] of Object.entries(extras)) if (v !== (ui.lib.instructions.agents.find((a) => a.agent === id)?.extra || "")) ex[id] = v;
    if (Object.keys(ex).length) c.extra = ex;
    const projs = unsavedProjects();
    if (!Object.keys(c).length && !projs.length) return;
    if (Object.keys(c).length && await change("instructions/save", c)) {
      dropDrafts();
      for (const k of Object.keys(extras)) delete extras[k];
      render();
    }
    // a project's own: its first text goes to the agents the shared
    // instructions are on for, as a project's first skill does
    const sent = new Set();
    for (const [dir, v] of projs) {
      const p = ui.lib.projects.find((x) => x.dir === dir);
      if (!p) continue;
      // the projects sharing a text are saved by the first of them
      if (sent.has(dir)) { delete projTexts[dir]; render(); continue; }
      for (const d of p.instrWith || []) if (projTexts[d] === v) sent.add(d);
      const body = { dir, instr: v };
      let agents = p.instrAgents || [];
      if (!agents.length && v.trim()) agents = body.agents = projectInstrDefaults();
      const done = !v.trim() ? t("{name}'s instructions are taken out of its files", { name: p.name })
        : agents.length ? t("{name}'s instructions are in its files for {agents}", { name: p.name, agents: agents.map(nameOf).join(", ") })
        : t("{name}'s instructions are saved — pick the agents that read them", { name: p.name });
      if (await change("projects/instructions", body, done)) { delete projTexts[dir]; render(); }
    }
  }
  async function discard(force = false) {
    if (force !== true && dirty() && !(await confirmDiscard())) return;
    dropDrafts();
    for (const k of Object.keys(extras)) delete extras[k];
    for (const k of Object.keys(projTexts)) delete projTexts[k];
    render();
  }

  function renderInstructions(body) {
    const iv = ui.lib.instructions;
    // the sets of shared instructions, each on or off and for the agents
    // it is given to, read in this order (FremontDango on Discord, as
    // skills are); a set opens to be edited (#106)
    const card = el("div", "list lib-list lib-sets");
    const ttl = el("div", "lib-cardhead");
    ttl.append(glyph(GLYPH.doc), el("b", "", t("Shared instructions")), el("span", "grow"), ...(iv.sets.length > 1 && readers().length ? [setsByAgentButton()] : []), el("span", "note", "Markdown · " + (/^Mac/.test(navigator.platform) ? "⌘S" : "Ctrl+S")));
    card.append(ttl);
    for (const x of iv.sets) card.append(...setRow(x));
    if (addingSet) card.append(newSetRow());
    else {
      const add = el("div", "lib-acts lib-setadd");
      add.append(button("+ " + t("New set"), "action", () => { addingSet = true; render(); }));
      card.append(add);
    }
    const bar = el("div", "lib-savebar");
    bar.append(el("span", "note", t("Not saved yet")), el("span", "grow"), button(t("Discard"), "", discard), button(t("Save"), "primary", saveInstructions));
    bar.hidden = !dirty();
    body.append(card);
    // no agent here: the sets alone, for the magpies that take them
    if (agentless()) { body.append(bar); return; }

    const rh = el("div", "row-head");
    // which sets the agents switched on read, said where they're switched
    // on (Fate: a set made and written was read by none, the Default being
    // the one in use)
    const onSets = (iv.sets || []).filter((x) => x.on);
    rh.append(el("span", "label", t("Agents")));
    if (!onSets.length) rh.append(el("span", "note lib-reads", t("Every set is off")));
    else rh.append(el("span", "note lib-reads", t("They read {name}", { name: onSets.map(setName).join(", ") }) + (onSets.some((x) => (x.text || "").trim()) ? "" : " · " + t("Empty"))));
    body.append(rh);
    const list = el("div", "list lib-list");
    // a hidden agent still reading them is listed, to switch it off (#475);
    // a row of agents reading one file (same) is hidden with all of them
    const rows = iv.agents.filter((a) => !rowHidden(a) || a.on);
    const [near, far] = splitChosen(rows, "instructions", (a) => a.on, (a) => ({ id: a.agent, twins: a.same, sharedBy: a.sharedBy || agentView(a.agent)?.sharedBy }));
    for (const a of near) list.append(...instructionsRow(a));
    if (far.length) list.append(foldedRow(far, () => { opened.add("instructions"); render(); }, t("Not set up")));
    if (!rows.length) list.append(el("div", "lib-none", t("None of your agents reads a user-wide instructions file MegaPie knows.")));
    body.append(list);
    const skip = shownAgents().filter((a) => !a.instructions);
    if (skip.length) body.append(el("p", "lib-aside", t(skip.length > 1 ? "{agents} keep no user-wide instructions file." : "{agents} keeps no user-wide instructions file.", { agents: skip.map((a) => a.name).join(", ") })));
    // a project's own, so the shared ones keep what holds everywhere
    // (VictorHong1022 on X), as a project has skills of its own
    renderProjects(body, "instructions");
    body.append(bar);
  }

  // a set given to the agents lit; none lit switches it off. Its key keeps
  // the set's +n open once opened, in its row and its detail alike
  const giveSet = (x) => {
    const go = (next) => {
      const c = next.length ? { setAgents: { [x.id]: next } } : { setsOn: { [x.id]: false } };
      change("instructions/save", c, next.length ? t("{name} is for {agents}", { name: setName(x), agents: next.map(nameOf).join(", ") }) : t("No agent reads {name} now", { name: setName(x) }));
    };
    go.key = "instructions set\n" + x.id;
    go.used = () => usedIn("sets", () => (ui.lib.instructions?.sets || []).flatMap((s) => s.agents || []));
    return go;
  };
  // An agent's sets (wwmmoossyy on X), as By project has a project's
  // skills: each agent switched on, the sets it reads and a menu of all of
  // them. What it writes is what its chip on each set's row does, so only a
  // set ticked or unticked is written.
  function setsByAgentButton() {
    const b = button(t("By agent"), "action lib-updall lib-byagent", openSetsByAgent);
    b.title = t("Pick the sets each agent reads");
    return b;
  }
  function openSetsByAgent() {
    pickSheet("lib-setsbyagent-sheet", GLYPH.doc, t("Instructions by agent"), readers, (a, draw) => {
      const row = el("div", "row lib-row lib-byagent-row");
      row.dataset.agent = a.id;
      const reads = () => iv().sets.filter((x) => x.on && setGives(x, a.id));
      const who = el("div", "who"), sub = el("div", "sub", reads().map(setName).join(", ") || t("Reads no set"));
      sub.title = sub.textContent;
      who.append(el("div", "name", a.name), sub);
      const pick = menuButton(t("Instructions"), "lib-projpick", () => {
        const now = reads().map((x) => x.id);
        openProtoMenu(pick, iv().sets.map((x) => ({ v: x.id, name: setName(x), literalName: true, note: "" })), now, async (next) => {
          const c = {};
          for (const x of iv().sets) {
            const on = next.includes(x.id);
            if (on === now.includes(x.id)) continue;
            // one switched off is switched on for this agent alone
            const to = [...(x.on ? setReaders(x) : []).filter((id) => id !== a.id), ...(on ? [a.id] : [])];
            if (to.length) (c.setAgents ||= {})[x.id] = to;
            if (!x.on || !to.length) (c.setsOn ||= {})[x.id] = on;
          }
          const name = next.map((id) => setName(setOf(id))).join(", ");
          await change("instructions/save", c, name ? t("{agent} reads {name}", { agent: a.name, name }) : t("{agent} reads no set now", { agent: a.name }));
          draw();
        }, "Shared instructions", "", "right");
      });
      pick.setAttribute("aria-expanded", "false");
      row.append(agentIcon(a.icon), who, pick);
      return row;
    });
  }
  function setRow(x) {
    const isOpen = openSet === x.id;
    const text = texts[x.id] ?? x.text;
    const row = el("div", "row lib-row click lib-set" + (isOpen ? " open" : "") + (x.on ? " on" : ""));
    const sw = toggle(!!x.on, t("The agents read {name}", { name: setName(x) }), (on) => {
      const c = withDrafts({ setsOn: { [x.id]: on } });
      change("instructions/save", c, on ? t("{name} is on", { name: setName(x) }) : t("No agent reads {name} now", { name: setName(x) })).then((ok) => { if (ok) { dropDrafts(); renderSaveBars(); } });
    });
    const who = el("div", "who");
    who.append(el("div", "name", setName(x)));
    const first = text.split("\n").find((l) => l.trim()) || "";
    who.append(el("div", "sub", first ? first.replace(/^#+\s*/, "") : t("Empty")));
    // the agents it is given to, as an MCP server's row shows them: their
    // icons, each name on its chip's tooltip, not a line of names that
    // took the row's width (CyberCaius on Discord)
    // every set on shows them, one no agent reads (switched on beside
    // another, it is for none until given some: CyberCaius) and one every
    // agent reads (wwmmoossyy on X) included, All ahead of them, as every
    // other row's chips have (xMopf7RF on X)
    const agents = x.on && readers().length ? [agentChips(readers(), setReaders(x), giveSet(x), { all: true })] : [];
    if (agents.length) agents[0].classList.add("lib-setfor");
    const tags = el("div", "lib-tags");
    if (x.file) tags.append(tag(t("Your file"), "", t("Kept in {path}, not in the library: edits there reach the agents, and Save writes there", { path: tilde(x.file) })));
    if (setUnsaved(x)) tags.append(tag(t("Not saved yet"), "warn"));
    else if (x.issues?.length) tags.append(tag(x.issues.length === 1 ? t("1 broken link") : t("{n} broken links", { n: x.issues.length }), "warn", x.issues.map((i) => (i.file || "AGENTS.md") + " → " + i.target).join("\n")));
    const sh = sharedOf("instructions", x.id);
    if (sh) tags.append(tag(t(sh.public ? "In the market" : "Shared"), "", sh.url));
    const removeSet = () => {
      removingSet = null;
      delete texts[x.id];
      if (openSet === x.id) openSet = null;
      change("instructions/save", { remove: x.id }, t("{name} removed", { name: setName(x) }));
    };
    const quickRm = [];
    if (x.id !== "default") {
      if (removingSet === x.id) {
        const sure = button(t("Remove"), "primary danger-fill lib-set-sure", removeSet);
        sure.title = x.file ? t("Remove {name} — the file stays", { name: setName(x) }) : t("Remove {name} and its text", { name: setName(x) });
        const cancel = button(t("Cancel"), "action lib-set-cancel", () => { removingSet = null; render(); });
        quickRm.push(sure, cancel);
      } else {
        const acts = el("div", "lib-rowacts");
        const rm = button("", "lib-icon danger lib-rm lib-set-rm", () => { removingSet = x.id; render(); });
        rm.append(svg(GLYPH.trash, 13, 1.4));
        rm.title = t("Remove {name}", { name: setName(x) });
        rm.setAttribute("aria-label", rm.title);
        acts.append(rm);
        quickRm.push(acts);
      }
    } else if (iv().sets.length > 1) quickRm.push(el("div", "lib-rowacts"));
    const chev = el("span", "chev");
    chev.append(svg(CHEV_R, 11, 1.7));
    row.append(who, tags, ...agents, ...quickRm, sw, chev);
    row.onclick = () => { openSet = isOpen ? null : x.id; removingSet = null; render(); };
    if (!isOpen) return [row];

    const det = el("div", "lib-detail");
    det.dataset.detail = "set:" + x.id;
    const nm = input(setName(x), t("Name"));
    nm.dataset.lib = "setname:" + x.id;
    nm.className = "lib-setname";
    const rename = () => {
      const v = nm.value.trim();
      if (!v || v === setName(x)) { nm.value = setName(x); return; }
      change("instructions/save", { rename: { id: x.id, name: v } }, t("Renamed to {name}", { name: v }));
    };
    nm.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") nm.blur(); else if (e.key === "Escape") { nm.value = setName(x); nm.blur(); } };
    nm.onblur = rename;
    const subs = x.subs || [];
    let cur = subTab[x.id] || "";
    if (cur && !subs.some((s) => s.name === cur)) cur = subTab[x.id] = "";
    const sub = cur && subs.find((s) => s.name === cur);
    const ta = el("textarea", "lib-text small");
    ta.dataset.lib = "set:" + x.id + (cur ? ":" + cur : "");
    ta.spellcheck = false;
    ta.value = sub ? subDrafts[x.id]?.[cur] ?? sub.text : text;
    ta.placeholder = sub ? t("What the agent reads when it follows a link here") : t("What every agent should know — how you like code written, the stack you work in, the commands that run your tests…");
    ta.oninput = () => {
      if (sub) {
        (subDrafts[x.id] ||= {})[cur] = ta.value;
        det.querySelector(`.lib-subtab[data-sub="${CSS.escape(cur)}"]`)?.classList.toggle("unsaved", ta.value !== sub.text);
      } else texts[x.id] = ta.value;
      renderSaveBars();
    };
    ta.onkeydown = (e) => { e.stopPropagation(); if ((e.metaKey || e.ctrlKey) && e.key === "s") { e.preventDefault(); saveInstructions(); } };
    autosize(ta, sub ? 120 : 150);
    det.append(nm);
    if (x.file) {
      // a set kept in a file of the user's own (~/.agents/AGENTS.md): what
      // the page shows is that file, and Save writes to it
      const where = el("div", "note lib-setfile");
      where.append(t("Kept in") + " ", pathLink(x.file));
      det.append(where);
      // Droid and omp read ~/.agents/AGENTS.md themselves: given it by
      // magpie too, they'd read it twice
      const twice = /[\\/]\.agents[\\/]AGENTS\.md$/.test(x.file) ? ui.lib.instructions.agents.filter((a) => a.on && ["droid", "omp"].includes(a.agent)) : [];
      if (twice.length) det.append(el("p", "lib-aside lib-twice", t(twice.length > 1 ? "{agents} read this file themselves too: switch them off below so they don't read it twice." : "{agents} reads this file itself too: switch it off below so it doesn't read it twice.", { agents: twice.map((a) => a.name).join(", ") })));
    }
    if (subs.length || addingSub === x.id) {
      // Sticky strip over the editor so long rules keep the tab hierarchy and
      // quick-link button within reach while scrolling (噜噜噜~ on Discord).
      const sticky = el("div", "lib-subbar");
      sticky.append(subStrip(x, subs, cur));
      if (subs.length) {
        const linkLabel = !cur ? t("Link sub-rule") : subs.length > 1 ? t("Link main / sub-rule") : t("Link main rule");
        const ln = button("", "action lib-sublink", () => insertSubLink(x, subs, cur, ta, ln));
        ln.append(svg(GLYPH.link, 12, 1.6), el("span", "", linkLabel));
        ln.setAttribute("aria-haspopup", "menu");
        // Keep textarea selection and scroll position when clicking the sticky button.
        ln.onmousedown = (e) => e.preventDefault();
        sticky.append(ln);
      }
      det.append(sticky);
    }
    if (sub) det.append(subNameRow(x, sub));
    det.append(ta);
    const issues = (x.issues || []).filter((i) => (i.file || "") === cur);
    if (issues.length && !setUnsaved(x)) {
      const w = el("div", "lib-linkissues");
      for (const i of issues) w.append(tag(i.target, "warn", i.why === "absolute" ? t("A full path works on this computer only: link a sub-rule by its relative path") : t("No sub-rule at this path")));
      det.append(w);
    }
    // on, it is for the agents lit here, out of those switched on below;
    // none lit switches it off
    if (x.on && readers().length) {
      const r = el("div", "row lib-row lib-setagents");
      r.append(el("div", "who"));
      r.append(agentChips(readers(), setReaders(x), giveSet(x), { all: true }));
      det.append(r);
    }
    const acts = el("div", "lib-acts");
    if (!subs.length && addingSub !== x.id) acts.append(button("+ " + t("Sub-rule"), "action lib-subadd", () => { addingSub = x.id; render(); }));
    if (sub) {
      const key = x.id + "\n" + cur, sure = removingSub === key;
      const rmBtn = button(sure ? t("Remove {name} and its text", { name: subLabel(cur) }) : t("Remove sub-rule"), sure ? "primary danger-fill lib-subrm" : "action danger lib-subrm", () => {
        if (!sure) { removingSub = key; render(); return; }
        removingSub = null;
        subTab[x.id] = "";
        if (subDrafts[x.id]) delete subDrafts[x.id][cur];
        change("instructions/save", withDrafts({ subRemove: { set: x.id, name: cur } }), t("{name} removed", { name: subLabel(cur) })).then((ok) => { if (ok) dropDrafts(); });
      });
      acts.append(rmBtn);
      if (sure) acts.append(button(t("Cancel"), "", () => { removingSub = null; render(); }));
    } else if (x.id !== "default") {
      // its text goes with it, so a second click says so and does it
      const sure = removingSet === x.id;
      const rm = button(sure ? (x.file ? t("Remove {name} — the file stays", { name: setName(x) }) : t("Remove {name} and its text", { name: setName(x) })) : t("Remove"), sure ? "primary danger-fill" : "action danger", () => {
        if (!sure) { removingSet = x.id; render(); return; }
        removingSet = null;
        delete texts[x.id];
        openSet = null;
        change("instructions/save", { remove: x.id }, t("{name} removed", { name: setName(x) }));
      });
      acts.append(rm);
      if (sure) acts.append(button(t("Cancel"), "", () => { removingSet = null; render(); }));
    }
    // its text at a link on usemagpie.ai, as saved
    if ((x.text || "").trim()) {
      const share = button(t("Share…"), "action lib-setshare", () => {
        const subDirty = subs.some((s) => subDrafts[x.id]?.[s.name] !== undefined && subDrafts[x.id][s.name] !== s.text);
        if ((texts[x.id] !== undefined && texts[x.id] !== x.text) || subDirty) return status(t("Save it first: what is shared is the set as saved"), "err");
        shareLib("instructions", x.id, setName(x));
      });
      acts.prepend(share);
    }
    if (acts.childElementCount) det.append(acts);
    det.onclick = (e) => e.stopPropagation();
    return [row, det];
  }

  // a sub-rule by its name, .md left out
  const subLabel = (n) => n.replace(/\.md$/i, "");
  // the link from the file at from (a path in the set, "" the main rule,
  // which is AGENTS.md at the set's top) to the one at to
  function relLink(from, to) {
    const a = from ? from.split("/").slice(0, -1) : [], b = to.split("/");
    let i = 0;
    while (i < a.length && i < b.length - 1 && a[i] === b[i]) i++;
    return [...a.slice(i).map(() => ".."), ...b.slice(i)].map(encodeURI).join("/");
  }
  async function removeSubConfirm(x, name) {
    const ok = await confirmAction(
      t("Remove {name}?", { name: subLabel(name) }),
      t("This removes the sub-rule and its text from this set. A copy stays in MegaPie's backups."),
      t("Remove"),
    );
    if (!ok) return;
    removingSub = null;
    if (subTab[x.id] === name) subTab[x.id] = "";
    if (subDrafts[x.id]) delete subDrafts[x.id][name];
    change("instructions/save", withDrafts({ subRemove: { set: x.id, name } }), t("{name} removed", { name: subLabel(name) })).then((done) => { if (done) dropDrafts(); });
  }
  function moveSubOrder(x, subs, from, to) {
    if (from === to || from < 0 || to < 0 || to >= subs.length) return;
    const order = subs.map((s) => s.name);
    const [picked] = order.splice(from, 1);
    order.splice(to, 0, picked);
    change("instructions/save", withDrafts({ subOrder: { set: x.id, order } }), t("Sub-rules reordered")).then((ok) => { if (ok) dropDrafts(); });
  }
  // Horizontal pointer drag to reorder sub-rule tabs within their child group.
  function dragSubTab(e, tab, kids, x, subs) {
    if (e.button !== 0 || e.isPrimary === false || subs.length < 2) return;
    const tabs = [...kids.querySelectorAll(":scope > .lib-subtab-child")];
    const from = tabs.indexOf(tab);
    if (from < 0) return;
    const x0 = e.clientX, y0 = e.clientY, pointer = e.pointerId;
    let dragging = false, to = from, dropSide = "";
    const clearDrop = () => { for (const n of tabs) n.removeAttribute("data-drop"); };
    const updateDrop = (cx) => {
      clearDrop();
      to = from;
      dropSide = "";
      for (let i = 0; i < tabs.length; i++) {
        if (i === from) continue;
        const r = tabs[i].getBoundingClientRect();
        const mid = r.left + r.width / 2;
        if (i > from && cx >= mid) { to = i; dropSide = "after"; }
        else if (i < from && cx <= mid && to === from) { to = i; dropSide = "before"; }
      }
      if (to !== from) tabs[to].dataset.drop = dropSide;
    };
    const move = (ev) => {
      if (ev.pointerId !== pointer) return;
      if (!dragging) {
        const dx = ev.clientX - x0, dy = ev.clientY - y0;
        if (Math.hypot(dx, dy) < 5) return;
        if (Math.abs(dy) > Math.abs(dx) * 1.5) return stop(false);
        dragging = true;
        tab.dataset.dragged = "1";
        tab.classList.add("dragging");
        kids.classList.add("sorting");
        getSelection()?.removeAllRanges();
        try { tab.setPointerCapture(pointer); } catch {}
      }
      ev.preventDefault();
      updateDrop(ev.clientX);
    };
    const stop = (commit, ev) => {
      if (ev?.pointerId != null && ev.pointerId !== pointer) return;
      document.removeEventListener("pointermove", move, true);
      document.removeEventListener("pointerup", up, true);
      document.removeEventListener("pointercancel", cancel, true);
      if (tab.hasPointerCapture?.(pointer)) try { tab.releasePointerCapture(pointer); } catch {}
      clearDrop();
      tab.classList.remove("dragging");
      kids.classList.remove("sorting");
      if (dragging) {
        if (commit && to !== from) moveSubOrder(x, subs, from, to);
        setTimeout(() => delete tab.dataset.dragged, 0);
      }
    };
    const up = (ev) => stop(true, ev);
    const cancel = (ev) => stop(false, ev);
    document.addEventListener("pointermove", move, true);
    document.addEventListener("pointerup", up, true);
    document.addEventListener("pointercancel", cancel, true);
  }
  // the main rule and its child sub-rules, visually tiered; + names a new one
  function subStrip(x, subs, cur) {
    const bar = el("div", "lib-subtabs");
    bar.setAttribute("role", "tablist");
    const tabBtn = (name, label, subEntry = null) => {
      const cls = "lib-subtab" + (name ? " lib-subtab-child" : " lib-subtab-main") + (name === cur ? " on" : "");
      const b = button("", cls, () => {
        if (b.dataset.dragged) return;
        subTab[x.id] = name;
        removingSub = null;
        render();
      });
      b.setAttribute("role", "tab");
      b.setAttribute("aria-selected", String(name === cur));
      b.dataset.sub = name;
      if (!name) b.append(svg(GLYPH.doc, 12, 1.6));
      b.append(el("span", "", label));
      if (name && subDrafts[x.id]?.[name] !== undefined && subDrafts[x.id][name] !== subEntry?.text) b.classList.add("unsaved");
      b.title = name ? name + " · " + t("Drag to reorder sub-rules · right-click to rename or remove") : "AGENTS.md";
      return b;
    };
    bar.append(tabBtn("", t("Main rule")));
    // Hierarchy connector separating the root main rule from its child sub-rules.
    const sep = el("span", "lib-subsep");
    sep.setAttribute("aria-hidden", "true");
    sep.append(svg("M6 4.5 9.5 8 6 11.5", 11, 1.6));
    bar.append(sep);
    const kids = el("div", "lib-subchildren");
    subs.forEach((s) => {
      const b = tabBtn(s.name, subLabel(s.name), s);
      b.addEventListener("pointerdown", (e) => dragSubTab(e, b, kids, x, subs));
      b.oncontextmenu = (e) => {
        e.preventDefault();
        e.stopPropagation();
        const again = agentMenu?.anchor === b;
        closeAgentMenu();
        closeProtoMenu();
        if (again) return;
        openRowMenu(b, [
          {
            name: t("Rename"), literal: true, icon: GLYPH.edit,
            run: () => {
              subTab[x.id] = s.name;
              removingSub = null;
              render();
              queueMicrotask(() => { const inp = ui.page.querySelector(`input.lib-subname[data-lib="subname:${CSS.escape(x.id)}:${CSS.escape(s.name)}"]`); inp?.focus(); inp?.select(); });
            },
          },
          {
            name: t("Remove sub-rule"), literal: true, icon: GLYPH.trash, sep: true,
            run: () => removeSubConfirm(x, s.name),
          },
        ], { x: e.clientX, y: e.clientY });
      };
      kids.append(b);
    });
    if (addingSub === x.id) {
      const wrap = el("span", "lib-subnew-wrap");
      wrap.append(el("span", "lib-subnew-lbl", t("New sub-rule")));
      const nm = input("", t("Name, e.g. testing"));
      nm.dataset.lib = "newsub:" + x.id;
      nm.className = "lib-setname lib-subnew";
      let done = false;
      const cancel = () => {
        if (done) return;
        done = true;
        addingSub = null;
        render();
      };
      const add = async () => {
        if (done) return;
        const name = nm.value.trim();
        if (!name) { cancel(); return; }
        done = true;
        const had = new Set(subs.map((s) => s.name));
        if (await change("instructions/save", withDrafts({ subAdd: { set: x.id, name, text: "" } }), t("{name} added — link it from the main rule", { name: subLabel(name) }))) {
          dropDrafts();
          addingSub = null;
          const made = (setOf(x.id)?.subs || []).find((s) => !had.has(s.name));
          if (made) subTab[x.id] = made.name;
          render();
        } else {
          done = false;
          if (nm.isConnected) nm.focus();
        }
      };
      const okBtn = button(t("Add"), "primary lib-subnew-ok", add);
      okBtn.onmousedown = (e) => e.preventDefault();
      const cancelBtn = button(t("Cancel"), "action lib-subnew-cancel", cancel);
      cancelBtn.onmousedown = (e) => e.preventDefault();
      nm.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") { e.preventDefault(); add(); } else if (e.key === "Escape") { e.preventDefault(); cancel(); } };
      nm.onblur = () => {
        if (done || addingSub !== x.id) return;
        if (nm.value.trim()) add();
        else cancel();
      };
      queueMicrotask(() => nm.focus());
      wrap.append(nm, okBtn, cancelBtn);
      kids.append(wrap);
    } else {
      const plus = button("+", "lib-subtab lib-subplus", () => { addingSub = x.id; render(); });
      plus.title = t("New sub-rule");
      plus.setAttribute("aria-label", plus.title);
      kids.append(plus);
    }
    bar.append(kids);
    return bar;
  }
  // a sub-rule's path, renamed or moved into a folder where it is typed:
  // the links to it follow
  function subNameRow(x, sub) {
    const cur = sub.name;
    const row = el("div", "lib-subnamerow");
    const nm = input(cur, t("Name"));
    nm.dataset.lib = "subname:" + x.id + ":" + cur;
    nm.className = "lib-setname lib-subname";
    nm.title = t("Renaming it, or moving it into a folder with /, rewrites the links to it");
    const move = async () => {
      const v = nm.value.trim();
      if (!v || v === cur || v + ".md" === cur) { nm.value = cur; return; }
      const had = new Set((x.subs || []).map((s) => s.name));
      if (await change("instructions/save", withDrafts({ subMove: { set: x.id, name: cur, to: v } }), t("Moved to {path} — the links to it follow", { path: v }))) {
        dropDrafts();
        const made = (setOf(x.id)?.subs || []).find((s) => !had.has(s.name));
        if (made) subTab[x.id] = made.name;
        render();
      } else nm.value = cur;
    };
    nm.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") nm.blur(); else if (e.key === "Escape") { nm.value = cur; nm.blur(); } };
    nm.onblur = move;
    row.append(nm);
    return row;
  }
  // a link to another file of the set, at the cursor: the text selected is
  // what it reads, else the file's name
  function insertSubLink(x, subs, cur, ta, anchor) {
    const at = [ta.selectionStart, ta.selectionEnd];
    const opts = [];
    if (cur) opts.push({ v: "", name: t("Main rule"), literalName: true, note: "AGENTS.md (auto-adapts per agent)" });
    for (const s of subs) if (s.name !== cur) opts.push({ v: s.name, name: subLabel(s.name), literalName: true, note: "" });
    if (!opts.length) return;
    const title = !cur ? "Link sub-rule" : subs.length > 1 ? "Link main / sub-rule" : "Link main rule";
    openProtoMenu(anchor, opts, null, (v) => {
      const target = v ? relLink(cur, v) : relLink(cur, "AGENTS.md");
      const sel = ta.value.slice(at[0], at[1]);
      const label = sel || (v ? subLabel(v).split("/").pop() : t("Main rule"));
      ta.focus();
      ta.setRangeText("[" + label + "](" + target + ")", at[0], at[1], "end");
      ta.dispatchEvent(new Event("input"));
    }, title);
  }

  function newSetRow() {
    const row = el("div", "row lib-row lib-set lib-setnew");
    const nm = input("", t("Name, e.g. Work"));
    nm.dataset.lib = "newset";
    nm.className = "lib-setname grow";
    const create = async () => {
      const name = nm.value.trim();
      if (!name) return;
      const id = "s" + Date.now().toString(36);
      // no set on with text, the new one is read from then on (as the
      // library does it)
      const read = (iv().sets || []).some((x) => x.on && (x.text || "").trim());
      const said = read ? t("{name} added — switch it on when it's ready", { name }) : t("{name} added — the agents read it", { name });
      const create = { id, name };
      if (file && file.value.trim()) create.file = file.value.trim();
      if (await change("instructions/save", { create }, said)) {
        addingSet = false;
        openSet = id;
        render();
      }
    };
    const cancel = () => { addingSet = false; render(); };
    nm.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") create(); else if (e.key === "Escape") cancel(); };
    queueMicrotask(() => nm.focus());
    // a set can be kept in a file of the user's own instead, one that other
    // tools keep or read too: ~/.agents/AGENTS.md (新v学员 on Discord)
    let file = null;
    const link = button(t("Keep in a file…"), "action lib-setlink", () => {
      file = input("~/.agents/AGENTS.md", t("Full path of a Markdown file"));
      file.value = "~/.agents/AGENTS.md";
      file.dataset.lib = "newsetfile";
      file.className = "lib-setname lib-setfile-in grow";
      file.onkeydown = nm.onkeydown;
      if (!nm.value.trim()) nm.value = "AGENTS.md";
      link.replaceWith(file);
      file.focus();
    });
    row.append(nm, link, button(t("Cancel"), "", cancel), button(t("Add"), "primary", create));
    return row;
  }

  // the agents an instructions row is for: its own, and those reading the
  // same file (Antigravity's app and agy), shown as one row
  const rowAgents = (a) => [a.agent, ...(a.same || [])];
  const rowHidden = (a) => rowAgents(a).every((id) => isHidden(id === a.agent && a.sharedBy ? { id, sharedBy: a.sharedBy } : { id }));
  function instructionsRow(a) {
    const isOpen = open.has(a.agent);
    const row = el("div", "row lib-row click" + (isOpen ? " open" : ""));
    const who = el("div", "who");
    const name = el("div", "name", a.name);
    const problem = fileProblem(a.agent, "instructions");
    if (problem) name.append(fileMark(problem));
    who.append(name);
    const sub = el("div", "sub");
    sub.append(pathLink(a.path));
    who.append(sub);
    const tags = el("div", "lib-tags");
    const extra = extras[a.agent] ?? a.extra;
    if (rowHidden(a)) tags.append(tag(t("Hidden"), "", t("Hidden on the Agents page: switch it off here to take the shared instructions out of its file")));
    if (a.on && extra) tags.append(tag(t("+ its own"), "", t("{agent} gets something of its own after the shared text", { agent: a.name })));
    if (a.edited) tags.append(tag(t("edited in the file"), "warn", t("MegaPie's part of this file was changed there; MegaPie leaves it until the library's text changes")));
    if (a.own) tags.append(tag(a.own === 1 ? t("1 line of its own") : t("{n} lines of its own", { n: a.own }), "", t("The file has instructions besides MegaPie's part — they stay, and the agent reads both")));
    const chev = el("span", "chev");
    chev.append(svg(CHEV_R, 11, 1.7));
    const sw = toggle(a.on, t("{agent} reads the shared instructions", { agent: a.name }), (on) => {
      const agents = ui.lib.instructions.agents.filter((x) => (x.agent === a.agent ? on : x.on)).map((x) => x.agent);
      let done = t("Taken out of {agent}'s file", { agent: a.name });
      if (on && dirty()) done = t("{agent} is on — save to write the new text into its file", { agent: a.name });
      else if (on && !(a.extra || "").trim()) {
        const sets = iv().sets || [];
        const reads = sets.filter((x) => x.on && setGives(x, a.agent));
        if (!reads.some((x) => (x.text || "").trim())) done = sets.some((x) => (x.text || "").trim())
          ? t("{agent} is on, but the sets it reads are empty — switch on the one it should read", { agent: a.name })
          : t("{agent} is on — it gets the shared instructions once there are some", { agent: a.name });
        else done = t("{agent} reads the shared instructions now", { agent: a.name });
      }
      else if (on) done = t("{agent} reads the shared instructions now", { agent: a.name });
      // of two sets on or more, it reads the one picked, not each set for
      // every agent; one on that isn't for it is the one it reads
      // (CyberCaius on Discord)
      const onSets = on ? (iv().sets || []).filter((x) => x.on) : [];
      const join = (x) => change("instructions/save", { agents, join: { [a.agent]: x.id } }, t("{agent} reads {name}", { agent: a.name, name: setName(x) }));
      if (onSets.length > 1) {
        openProtoMenu(sw, onSets.map((x) => ({ v: x.id, name: setName(x), literalName: true, note: "" })), "", (v) => join(onSets.find((x) => x.id === v)), "Shared instructions", "", "right");
        return;
      }
      if (onSets.length === 1 && !setGives(onSets[0], a.agent)) { join(onSets[0]); return; }
      change("instructions/save", { agents }, done);
    });
    row.append(icon(a.icon), who, tags, sw, chev);
    row.onclick = () => { if (isOpen) open.delete(a.agent); else open.add(a.agent); render(); };
    if (!isOpen) return [row];

    const det = el("div", "lib-detail");
    det.dataset.detail = "agent:" + a.agent;
    if (a.override) {
      const w = el("div", "lib-warn");
      w.append(el("span", "", t("{agent} reads {file} instead of this file while it has anything in it.", { agent: a.name, file: tilde(a.override) }) + " "), pathLink(a.override));
      det.append(w);
    }
    if (a.agent === "opencode" || a.agent === "mimocode" || a.agent === "deveco") det.append(el("p", "lib-aside", t("{agent} reads Claude Code's CLAUDE.md when it has no AGENTS.md of its own.", { agent: a.name })));
    // Cursor reads ~/.cursor/rules through the folders above a project:
    // one outside the home folder never reaches it (targets.go)
    if (a.agent === "cursor") det.append(el("p", "lib-aside", t("Cursor reads this file only in projects inside your home folder.")));
    if (a.agent === "cindy") det.append(el("p", "lib-aside lib-cindy", t("This is Pi's own file, which Cindy's Pi reads. Cindy's Codex and Claude Code read Codex's and Claude Code's files: switch those on for them.")));
    if (a.profile) det.append(el("p", "lib-aside", t("This file is {agent}'s profile of you: MegaPie adds its part after yours and leaves your own lines in it. A USER.md in a workspace is read instead of this one.", { agent: a.name })));
    const lab = el("label", "lib-lab", t("Only for {agent}, after the shared text", { agent: a.name }));
    const ta = el("textarea", "lib-text small");
    ta.dataset.lib = "extra:" + a.agent;
    ta.spellcheck = false;
    ta.value = extra;
    ta.placeholder = t("Anything only {agent} should be told", { agent: a.name });
    ta.oninput = () => { extras[a.agent] = ta.value; renderSaveBars(); };
    ta.onkeydown = (e) => { e.stopPropagation(); if ((e.metaKey || e.ctrlKey) && e.key === "s") { e.preventDefault(); saveInstructions(); } };
    autosize(ta, 64);
    det.append(lab, ta);
    if (!a.on && extra) det.append(el("p", "lib-aside", t("Switch {agent} on for it to read this.", { agent: a.name })));
    const acts = el("div", "lib-acts");
    if (a.own && !a.profile) {
      // into a set on, or a new one of its own named after it (CyberCaius
      // on Discord); with every set off, the first
      const b = button(t("Move its own into the shared text"), "action", () => {
        const sets = iv().sets || [];
        const into = sets.some((x) => x.on) ? sets.filter((x) => x.on) : sets.slice(0, 1);
        openProtoMenu(b, [...into.map((x) => ({ v: x.id, name: setName(x), literalName: true, note: "" })), { v: "\x01new", name: "New set", note: a.name }], "", (v) => {
          const x = into.find((x) => x.id === v);
          const said = (name) => t("Moved into {name} — {agent} reads the same as before", { name, agent: a.name });
          if (x) change("instructions/import", { name: a.agent, set: x.id }, said(setName(x)));
          else change("instructions/import", { name: a.agent, newSet: a.name }, said(a.name));
        }, "Move into");
      });
      b.setAttribute("aria-haspopup", "menu");
      b.title = t("Takes the {n} lines out of the file, adds them to the shared text, and switches {agent} on — so it reads what it read before, and the other agents can too", { n: a.own, agent: a.name });
      acts.append(b);
    }
    if (a.edited) {
      const b = button(t("Write the library's text again"), "action", () => change("instructions/save", { rewrite: [a.agent] }, t("{agent}'s file has the library's text again", { agent: a.name })));
      b.title = t("Replaces what was changed in MegaPie's part of the file; the file is kept aside first");
      acts.append(b);
    }
    // what a save writes into its file and beside it, the page's text not
    // saved yet with it; nothing is written
    if (!a.asleep) {
      const shown = previews[a.agent];
      const pv = button(shown ? t("Hide preview") : t("Preview"), "action lib-instrprev", async () => {
        if (previews[a.agent]) { delete previews[a.agent]; render(); return; }
        try {
          previews[a.agent] = await api("library/instr-preview", { agent: a.agent, texts: unsavedTexts(), subTexts: unsavedSubs() });
        } catch (e) { status(e.message, "err", 6000); return; }
        render();
      });
      pv.title = t("What saving writes into {agent}'s file, and the sub-rules' files beside it", { agent: a.name });
      acts.append(pv);
    }
    if (acts.childElementCount) det.append(acts);
    if (previews[a.agent]) det.append(previewOf(previews[a.agent]));
    det.onclick = (e) => e.stopPropagation();
    return [row, det];
  }

  function previewOf(v) {
    const said = { new: t("New file"), update: t("Changed"), same: t("Same as now"), remove: t("Taken out"), theirs: t("Yours, left as it is"), none: t("Nothing written") };
    const box = el("div", "lib-preview");
    const file = (path, status, text) => {
      const d = el("details", "lib-prevfile");
      const sm = el("summary");
      sm.append(el("span", "lib-path", tilde(path)), tag(said[status] || status, status === "theirs" ? "warn" : ""));
      d.append(sm);
      const pre = el("pre", "lib-prevtext", text || "");
      d.append(pre);
      return d;
    };
    const main = file(v.path, v.status, v.part);
    main.open = true;
    box.append(main);
    for (const f of v.files || []) box.append(file(f.path, f.status, f.text));
    if (v.inline && !(v.files || []).length && (iv().sets || []).some((x) => x.subs?.length)) box.append(el("p", "lib-aside", t("This file has no folder beside it for files of its own: the sub-rules follow the main rule in it.")));
    return box;
  }

  function renderSaveBars() {
    const bar = ui.page.querySelector(".lib-savebar");
    if (bar) bar.hidden = !dirty();
  }

  // ---------- the instructions market ----------

  // The sets of instructions others shared on usemagpie.ai
  const libMkt = {};
  for (const k of Object.keys(LIB_KINDS)) libMkt[k] = { sort: "top", q: "", page: 0, list: null, more: false, busy: null, err: "", at: 0 };
  let libShared = null, libSharedAsked = false; // what is shared from here (libshare.Now), asked once
  const libKey = (kind, name) => kind + ":" + name;
  async function askLibShared() {
    const was = JSON.stringify(libShared);
    try { libShared = await api("library/share/state"); } catch { libShared = libShared || { shared: {}, from: {}, liked: [] }; }
    if (JSON.stringify(libShared) !== was && ui.page && !ui.page.hidden && ui.lib && LIB_KINDS[ui.tab]) render();
  }
  // the share of a rule or set, once known: asked for the first time its
  // tab is drawn
  function sharedOf(kind, name) {
    if (!libSharedAsked) { libSharedAsked = true; queueMicrotask(askLibShared); }
    return libShared?.shared?.[libKey(kind, name)] || null;
  }
  const marketName = (kind) => t("Instructions market");
  // libShareButton is Share… in a market's head: a menu of the user's
  // sets of instructions with text, each one's share sheet
  // (shareLib) as its own Share… opens it; none when there is nothing
  // to share
  function libShareButton(kind) {
    const mine = (ui.lib.instructions?.sets || []).filter((x) => (x.text || "").trim()).map((x) => ({ v: x.id, name: setName(x) }));
    if (!mine.length) return null;
    const b = el("button", "pm-pop lib-mktshare", t("Share…"));
    b.type = "button";
    b.onclick = (e) => {
      e.stopPropagation();
      const items = mine.map((o) => {
        const on = sharedOf(kind, o.v);
        return { ...o, literalName: true, note: on ? t(on.public ? "In the market" : "Shared") : "" };
      });
      openProtoMenu(b, items, null, (v) => {
        const o = mine.find((x) => x.v === v);
        if (kind === "instructions" && texts[v] !== undefined && texts[v] !== ui.lib.instructions.sets.find((x) => x.id === v)?.text) return status(t("Save it first: what is shared is the set as saved"), "err");
        shareLib(kind, o.v, o.name);
      }, "Share", "lib-sharemenu", "right");
    };
    b.setAttribute("aria-haspopup", "menu");
    b.setAttribute("aria-expanded", "false");
    return b;
  }

  async function askLibMarket(kind, pg) {
    if (!enabled(kind)) return;
    const m = libMkt[kind], ask = { kind, sort: m.sort, q: m.q, page: pg };
    m.busy = ask;
    drawLibMarket(kind);
    try {
      const r = await api("library/share/list", ask);
      if (m.busy !== ask) return; // a newer search went out
      // a later page read at another time can repeat one the pages before
      // moved down: shown once
      const had = new Set(pg ? (m.list || []).map((c) => c.id) : []);
      m.list = [...(pg ? m.list || [] : []), ...(r.items || []).filter((c) => !had.has(c.id))];
      m.more = !!r.more;
      m.page = pg;
      m.of = ask.sort + "\n" + ask.q;
      m.err = "";
      m.at = Date.now();
    } catch (e) {
      if (m.busy !== ask) return;
      m.err = e.message;
      // a search's first page that failed: what is shown is another
      // search's, and its error is said in its place (as the groups'
      // gallery, #9122), not "Nothing matches"; the same search read
      // again keeps what it had
      if (!pg && m.of !== ask.sort + "\n" + ask.q) {
        m.list = null;
        m.at = 0;
      }
    }
    m.busy = null;
    drawLibMarket(kind);
  }

  function renderLibMarket(body, kind) {
    const m = libMkt[kind];
    const box = el("section", "mk lib-mkt");
    box.dataset.libmkt = kind;
    const head = el("div", "lib-mkthead");
    const back = button("", "text lib-mktback", () => toLibrary(kind));
    back.append("‹ ", el("span", "", t("Instructions")));
    head.append(back, el("b", "lib-mkttitle", marketName(kind)), el("span", "grow"));
    let timer = 0;
    head.append(mktSort(m.sort, (s) => { m.sort = s; askLibMarket(kind, 0); }));
    const share = libShareButton(kind);
    if (share) head.append(share);
    box.append(head);
    const find = el("div", "mk-find");
    const q = el("input", "lib-mktq");
    q.type = "search";
    q.dataset.lib = "libmkt-" + kind;
    q.placeholder = t("Search shared instructions");
    q.setAttribute("aria-label", q.placeholder);
    q.spellcheck = false;
    q.autocomplete = "off";
    q.value = m.q;
    q.oninput = () => { clearTimeout(timer); timer = setTimeout(() => { if (q.isConnected) { m.q = q.value.trim(); askLibMarket(kind, 0); } }, 300); };
    q.onkeydown = (e) => {
      e.stopPropagation();
      if (e.key === "Escape") { e.preventDefault(); if (q.value) { q.value = ""; q.oninput(); } else q.blur(); }
      else if (e.key === "Enter") { clearTimeout(timer); m.q = q.value.trim(); askLibMarket(kind, 0); }
    };
    find.append(glyph(GLYPH.search, "lib-mini"), q, el("span", "mk-spin"));
    box.append(find, el("div", "mk-grid"));
    body.append(box);
    drawLibMarket(kind, box);
    if (!m.busy && (!m.list || Date.now() - m.at > 60e3)) askLibMarket(kind, 0);
    if (matchMedia("(pointer: fine)").matches) q.focus({ preventScroll: true });
  }

  function drawLibMarket(kind, box = document.querySelector(`.lib-mkt[data-libmkt="${kind}"]`)) {
    if (!box) return;
    const m = libMkt[kind];
    const later = !!m.busy?.page;
    box.classList.toggle("loading", !!m.busy && !later);
    const grid = box.querySelector(".mk-grid");
    grid.replaceChildren();
    const msg = (s, cls = "") => grid.append(el("div", "mk-msg " + cls, s));
    if (m.err && !m.list) return msg(t("Couldn't reach usemagpie.ai: {error}", { error: m.err }), "err");
    if (!m.list) {
      for (let i = 0; i < 6; i++) {
        const c = el("div", "mk-card mk-skel");
        const top = el("div", "mk-top"), lines = el("div", "mk-who");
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
    if (!m.list.length) return msg(m.q ? t("Nothing matches “{q}”.", { q: m.q }) : t("No set of instructions is shared yet"));
    for (const c of m.list) grid.append(libCard(kind, c));
    if (m.err) msg(t("Couldn't reach usemagpie.ai: {error}", { error: m.err }), "err");
    if (m.more) {
      const more = button(later ? t("Loading…") : t("Load more"), "mk-more", () => { if (!m.busy) askLibMarket(kind, m.page + 1); });
      if (later) more.classList.add("busy");
      grid.append(more);
    }
  }

  // ♥ and how many like it; a click likes it or takes the like back
  function libLike(kind, c) {
    const like = el("button", "lib-like" + (c.liked ? " on" : ""));
    like.type = "button";
    like.setAttribute("aria-pressed", String(!!c.liked));
    like.setAttribute("aria-label", t("Like"));
    like.append(svg(HEART, 12, 1.5), el("span", "", String(c.likes || 0)));
    like.onclick = async (e) => {
      e.stopPropagation();
      like.disabled = true;
      try {
        const r = await api("library/share/like", { kind, id: c.id, on: !c.liked });
        c.liked = !c.liked;
        c.likes = r.likes;
        like.classList.toggle("on", c.liked);
        like.setAttribute("aria-pressed", String(c.liked));
        like.lastChild.textContent = String(c.likes || 0);
      } catch (err) { status(err.message, "err"); }
      like.disabled = false;
    };
    return like;
  }

  // what a card or the sheet says of an item here: Yours, or the name it
  // was imported as while that is still in the library
  function libHere(kind, c) {
    if (c.mine) return t("Yours");
    if (!c.imported) return "";
    const name = c.imported.slice(kind.length + 1);

    const s = (ui.lib.instructions?.sets || []).find((x) => x.id === name);
    return s ? t("Imported as {name}", { name: setName(s) }) : "";
  }

  function libCard(kind, c) {
    const here = libHere(kind, c);
    const card = el("div", "mk-card click lib-mktcard" + (here ? " have" : ""));
    card.dataset.id = c.id;
    card.tabIndex = 0;
    card.setAttribute("role", "button");
    const top = el("div", "mk-top");
    const who = el("div", "mk-who");
    const nm = el("div", "mk-name");
    nm.append(el("span", "mk-title", c.title));
    who.append(nm);
    const meta = el("div", "mk-meta");
    meta.append(el("span", "mk-pub", c.author ? t("by {name}", { name: c.author }) : t("Anonymous")));

    who.append(meta);
    const ic = el("span", "mk-icon mono");
    ic.append(svg(GLYPH.doc, 18, 1.4));
    top.append(ic, who);
    const d = el("p", "mk-desc", c.description || c.excerpt || "");
    forAll(who, d);
    const foot = el("div", "mk-foot");
    if (c.uses) {
      const n = el("span", "mk-installs");
      n.append(svg(GLYPH.person, 11, 1.5), el("span", "", compact(c.uses)));
      n.title = t(c.uses === 1 ? "used by 1" : "used by {n}", { n: c.uses });
      foot.append(n);
    }
    foot.append(libLike(kind, c), el("span", "grow"));
    if (here) foot.append(el("span", "mk-have", here));
    else {
      const add = button(t("Import"), "action mk-add", async (e, btn) => {
        e?.stopPropagation?.();
        btn.disabled = true;
        btn.classList.add("busy");
        // its text warns (the skill check, libshare.Item.Check): the sheet
        // with what was found, whose Import takes it
        let p = null;
        try { p = await libPage(kind, c); } catch {}
        if (p?.scan?.findings?.some((f) => f.level === "warn")) {
          btn.disabled = false;
          btn.classList.remove("busy");
          return openLibItem(kind, c);
        }
        // a rule waits in its editor, which Cancel can close
        const ok = await importShared(kind, c);
        if (!ok && btn.isConnected) { btn.disabled = false; btn.classList.remove("busy"); }
      });
      foot.append(add);
    }
    card.append(top, d, foot);
    card.onclick = () => openLibItem(kind, c);
    card.onkeydown = (e) => { if (e.target === card && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); openLibItem(kind, c); } };
    return card;
  }

  // the item as its page on usemagpie.ai has it (libshare.Fetch), its
  // text with it; kept on the card once read
  async function libPage(kind, c) {
    if (c.page) return c.page;
    const p = await api("library/share/get", { kind, id: c.id });
    c.page = p;
    return p;
  }

  // An item up close: what it is, who shared it, its text, and Import.
  async function openLibItem(kind, c) {
    const ed = el("div", "editor lib-editor mk-sheet lib-mktsheet");
    const head = el("div", "mk-sheethead");
    const ic = el("span", "mk-icon mono");
    ic.append(svg(GLYPH.doc, 22, 1.4));
    const who = forAll(el("div", "mk-who"));
    who.append(el("div", "mk-name big", c.title));
    const meta = el("div", "mk-meta");
    meta.append(el("span", "mk-pub", c.author ? t("by {name}", { name: c.author }) : t("Anonymous")));
    if (c.uses) meta.append(el("span", "mk-badge", t(c.uses === 1 ? "used by 1" : "used by {n}", { n: c.uses })));
    who.append(meta);
    head.append(ic, who, libLike(kind, c));
    ed.append(head);
    if (c.description) ed.append(forAll(el("p", "mk-about", c.description)));
    // what the skill check found in its text (gandli on X)
    const check = el("div", "lib-scanbox");
    ed.append(check);
    const body = forAll(el("div", "lib-mktbody"));
    const text = el("pre", "lib-mkttext", "…");
    body.append(text);

    ed.append(...field(t("Instructions"), body));
    // the text as it reads, its markdown drawn (headings, lists, bold), with
    // anything that looks like HTML kept as words; as written where the
    // renderer isn't loaded
    const renderDoc = (s) => {
      if (!s) return el("div", "note lib-mkttext lib-mktempty", t("Empty"));
      if (!window.pluginMarkdown) return el("pre", "lib-mkttext", s);
      const md = window.mdRender(s, { literal: true });
      md.classList.add("lib-mkttext", "lib-mktmd");
      return md;
    };
    const shown = (s) => body.replaceChildren(renderDoc(s));
    const shownPack = (ins) => {
      const subs = Array.isArray(ins.subs) ? ins.subs : [];
      if (!subs.length) { shown(ins.text); return; }
      let cur = "";
      const strip = el("div", "lib-subtabs lib-mktsubs");
      strip.setAttribute("role", "tablist");
      const pane = el("div", "lib-mktpane");
      const btns = [];
      const pick = (name, doc) => {
        cur = name;
        for (const [n, b] of btns) {
          const on = n === cur;
          b.classList.toggle("on", on);
          b.setAttribute("aria-selected", String(on));
        }
        pane.replaceChildren(renderDoc(doc));
      };
      const mkTab = (name, label, doc) => {
        const b = button("", "lib-subtab " + (name ? "lib-subtab-child" : "lib-subtab-main"), () => pick(name, doc));
        b.setAttribute("role", "tab");
        b.dataset.sub = name;
        if (name) b.title = name;
        b.append(el("span", "", label));
        btns.push([name, b]);
        return b;
      };
      strip.append(mkTab("", t("Main rule"), ins.text));
      const sep = el("span", "lib-subsep");
      sep.setAttribute("aria-hidden", "true");
      sep.append(svg("M6 4.5 9.5 8 6 11.5", 11, 1.6));
      strip.append(sep);
      const kids = el("div", "lib-subchildren");
      for (const s of subs) kids.append(mkTab(s.name, subLabel(s.name), s.text));
      strip.append(kids);
      pick("", ins.text);
      body.replaceChildren(strip, pane);
    };
    const src = el("div", "mk-hint");
    src.append(el("span", "", t("From")), extLink(c.url, c.url.replace(/^https?:\/\//, "")));
    ed.append(src);
    const bar = el("div", "bar");
    const here = libHere(kind, c);
    bar.append(el("span", "grow"), button(t(here ? "Close" : "Cancel"), "", closeLibModal));
    let save = () => {};
    if (here) bar.prepend(el("span", "mk-have", here));
    else {
      const go = button(t("Import"), "primary", async () => {
        go.disabled = true;
        if (!await importShared(kind, c)) go.disabled = false;
      });
      bar.append(go);
      save = () => go.click();
    }
    ed.append(bar);
    ui.modal = { save };
    openLib(ed);
    try {
      const p = await libPage(kind, c);
      shownPack(p.item.instructions);
      if (p.scan) withCheck((k) => { const x = k.section(p.scan); if (x && check.isConnected) check.replaceChildren(x); });
    } catch (e) { text.textContent = e.message; }
  }

  // Import: a rule into the rule editor as a new one, under a name the
  // library doesn't have (libshare's Free), saved with where it came from;
  // a set of instructions added as a set of its own, opened on its tab.
  async function importShared(kind, c) {
    let p;
    try { p = await libPage(kind, c); } catch (e) { status(e.message, "err"); return false; }

    const before = new Set((ui.lib.instructions?.sets || []).map((x) => x.id));
    const read = (ui.lib.instructions?.sets || []).some((x) => x.on && (x.text || "").trim());
    const name = p.item.instructions.name || p.title;
    const ok = await change("instructions/from-market", { id: c.id }, read ? t("{name} added — switch it on when it's ready", { name }) : t("{name} added — the agents read it", { name }));
    if (!ok) return false;
    const made = (ui.lib.instructions?.sets || []).find((x) => !before.has(x.id));
    if (made) c.imported = libKey("instructions", made.id);
    if (ui.modal) await closeLibModal(true);
    await toLibrary("instructions");
    openSet = made?.id || openSet;
    render();
    ui.page.querySelector(".lib-set.open")?.scrollIntoView({ block: "nearest" });
    return true;
  }

  // Share…: a rule or a set at a link on usemagpie.ai, in the market or
  // only for who has the link. Shared, the sheet has the link, Update for
  // it as it is now, and Stop sharing. What goes out is under Advanced:
  // the name and text alone, never the agents it is given to; one with
  // what looks like a key is refused (libshare.Public).
  async function shareLib(kind, name, label) {
    if (!libShared) await askLibShared();
    const mine = sharedOf(kind, name);
    const ed = el("div", "editor lib-editor lib-share");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.doc), el("b", "", t(mine ? "{name} is shared" : "Share {name}", { name: label })));
    ed.append(head);
    const title = el("input");
    title.value = mine?.title || label;
    title.maxLength = 80;
    const about = el("textarea");
    about.rows = 3;
    about.maxLength = 500;
    about.value = mine?.description || "";
    about.placeholder = t("What these instructions are for");
    const by = el("input");
    by.maxLength = 40;
    by.value = mine?.author || "";
    by.placeholder = t("Anonymous");
    const [ptk, pcb] = window.tick(t("List it on usemagpie.ai/instructions"), mine ? !!mine.public : true);
    for (const i of [title, about, by]) i.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Escape") closeLibModal(true); };
    ed.append(...field(t("Title"), title), ...field(t("Description"), about), ...field(t("By"), by), ...field(t("Market"), ptk));
    if (mine) {
      const link = el("div", "lib-sharelink");
      link.append(el("code", "", mine.url), copyBtn(mine.url, t("Link")));
      ed.append(...field(t("Link"), link));
    }
    // what goes out, read from magpie as Share would send it
    const [adv, inner] = advFold({ cls: "advanced", editor: true });
    const out = el("pre", "lib-sharejson");
    inner.append(el("div", "hint expl", t("What goes to usemagpie.ai: the set's name, text and sub-rules, not the agents it is given to.")), out);
    (async () => {
      try { out.textContent = JSON.stringify((await api("library/share/public", { kind, name })).item, null, 2); }
      catch (e) { out.textContent = e.message; }
    })();
    ed.append(adv);
    const bar = el("div", "bar");
    if (mine) {
      const stop = button(t("Stop sharing"), "danger lib-sharestop", async () => {
        stop.disabled = true;
        try {
          libShared = (await api("library/share/unpublish", { kind, name })).state;
          status(t("{name} is no longer shared", { name: label }), "ok");
          closeLibModal(true);
          render();
        } catch (err) { stop.disabled = false; status(err.message, "err"); }
      });
      stop.title = t("Its link stops opening and it leaves the market; copies others imported stay theirs");
      bar.append(stop);
    }
    bar.append(el("span", "grow"), button(t(mine ? "Done" : "Cancel"), "", () => closeLibModal(true)));
    const go = button(t(mine ? "Update" : "Share"), "primary lib-sharego", async () => {
      go.disabled = true;
      go.classList.add("busy");
      try {
        const st = await api("library/share/publish", { kind, name, meta: { title: title.value.trim() || label, description: about.value.trim(), author: by.value.trim(), public: pcb.checked } });
        libShared = st.state;
        libMkt[kind].list = null; // read again when next opened, with it
        const url = st.published.url;
        if (mine) status(t("{name} updated at {url}", { name: label, url }), "ok");
        else await copy(url, label, null, t("{name} is shared: its link is copied", { name: label }));
        render();
        shareLib(kind, name, label);
      } catch (err) {
        go.disabled = false;
        go.classList.remove("busy");
        status(t(err.message), "err", 8000);
      }
    });
    bar.append(go);
    ed.append(bar);
    ui.modal = { save: () => go.click() };
    openLib(ed);
  }

  // a magpie://rule or magpie://instructions link (libView in
  // importlink.go): the market of its kind, with the item open over it
  async function openLibLink(v) {
    const [kind, id] = String(v).split(":");
    if (!LIB_KINDS[kind] || !/^[a-z2-7]{12}$/.test(id || "")) return;
    await ui.loading;
    if (!enabled(kind) || !ui.lib || ui.page.hidden || await window.openDiscover(kind) === false) return;
    try {
      const p = await api("library/share/get", { kind, id });
      if (view !== "discover" || !enabled(kind)) return;
      const c = { id: p.id, url: p.url, title: p.title, description: p.description, author: p.author, version: p.version, uses: p.uses, likes: p.likes, liked: p.liked, mine: p.mine, imported: p.imported, page: p };
      openLibItem(kind, c);
    } catch (e) { status(t(e.message), "err", 8000); }
  }

  // The agents a project's first instructions are for: those here that
  // read a project's instructions file and have the shared ones on, else
  // every one of them here.
  function projectInstrDefaults() {
    const all = shownAgents().filter((a) => a.projectInstructions && !a.gone);
    const on = all.filter((a) => (ui.lib.instructions?.agents || []).some((x) => x.agent === a.id && x.on));
    return (on.length ? on : chosenOf(all)).map((a) => a.id);
  }

  function projectInstructionRow(p) {
    const all = shownAgents().filter((a) => a.projectInstructions);
    const on = (p.instrAgents || []).filter((id) => all.some((a) => a.id === id));
    // an agent reading the same file as one that has them has them too
    const via = (a) => { const o = on.find((id) => agentOf(id)?.projectInstructions === a.projectInstructions); return o ? nameOf(o) : ""; };
    const say = (next) => next.length
      ? t("{name}'s instructions are in its files for {agents}", { name: p.name, agents: next.map(nameOf).join(", ") })
      : t("{name}'s instructions are taken out of its files", { name: p.name });
    const row = el("div", "row lib-row lib-projskill lib-projinstr-agents");
    const w = el("div", "who");
    const files = p.instrFiles?.length ? p.instrFiles : [...new Set(all.filter((a) => on.includes(a.id)).map((a) => a.projectInstructions))];
    w.append(el("div", "sub", files.join(", ")));
    row.append(w, agentChips(all, on, projectChange("projects/instructions", p.dir, "", say), { via }));
    return row;
  }

  // The project's card, open on the Instructions tab: its own text, saved
  // with the page's Save, and the chips of the agents whose project file
  // it is written into.
  function projectInstructions(p, card) {
    const det = el("div", "lib-detail lib-projinstr");
    det.dataset.detail = "proj:" + p.dir;
    const problem = p.problems?.instructions;
    if (problem) det.append(el("div", "lib-err", problem));
    const ta = el("textarea", "lib-text small");
    ta.dataset.lib = "projinstr:" + p.dir;
    ta.spellcheck = false;
    ta.value = projTexts[p.dir] ?? p.instr ?? "";
    ta.placeholder = t("What only this project needs — its stack, how to run its tests, what not to touch…");
    // the projects sharing the text have it as typed too
    ta.oninput = () => {
      for (const d of [p.dir, ...(p.instrWith || [])]) {
        projTexts[d] = ta.value;
        const o = d !== p.dir && document.querySelector(`textarea[data-lib="projinstr:${CSS.escape(d)}"]`);
        if (o) o.value = ta.value;
      }
      renderSaveBars();
    };
    ta.onkeydown = (e) => { e.stopPropagation(); if ((e.metaKey || e.ctrlKey) && e.key === "s") { e.preventDefault(); saveInstructions(); } };
    autosize(ta, 110);
    det.append(ta);
    det.append(projectInstructionRow(p));
    det.onclick = (e) => e.stopPropagation();
    card.append(det);
    const share = projectInstrShare(p);
    if (share) card.append(share);
    card.append(el("p", "lib-aside lib-projfoot", t("Written between two marker lines in the file each agent reads in the project — the rest of the file stays yours. A file MegaPie makes is kept out of git, its .gitignore untouched.")));
    const skip = shownAgents().filter((a) => a.instructions && !a.projectInstructions);
    if (skip.length) card.append(el("p", "lib-aside lib-projfoot", t("{agents} reads no project instructions file MegaPie knows of.", { agents: skip.map((a) => a.name).join(", ") })));
    return card;
  }

  // One text for several projects (yue_chen_0218 on X): the menu picks the
  // other projects that share this one's, each taking it as saved; a
  // change to it, from any of their cards, reaches them all.
  function projectInstrShare(p) {
    const shared = (p.instrWith || []).filter((d) => ui.lib.projects.some((x) => x.dir === d));
    const others = ui.lib.projects.filter((x) => x.dir !== p.dir);
    if (!others.length || !shared.length && !(p.instr || "").trim()) return null;
    const names = shared.map((d) => ui.lib.projects.find((x) => x.dir === d).name);
    const b = menuButton(names.length ? t("Also in {projects}", { projects: names.length > 2 ? names.slice(0, 2).join(", ") + " +" + (names.length - 2) : names.join(", ") }) : t("Use in more projects"), "lib-projpick lib-projinstr-with", () => {
      // a project with instructions of its own, other than these, has
      // them replaced: said beside it before it is picked
      const opts = others.map((x) => ({ v: x.dir, name: x.name, literalName: true, title: x.dir, find: x.dir,
        note: !shared.includes(x.dir) && (x.instr || "").trim() && x.instr !== p.instr ? "Its own instructions are replaced" : "" }));
      openProtoMenu(b, opts, shared, async (next) => {
        const said = next.map((d) => ui.lib.projects.find((x) => x.dir === d)?.name || d).join(", ");
        await change("projects/instructions", { dir: p.dir, with: next }, next.length
          ? t("{name}'s instructions are shared with {projects}", { name: p.name, projects: said })
          : t("{name} no longer shares its instructions", { name: p.name }));
      }, "Projects that share these instructions", "", "left", false, others.length > 8 ? "Find a project" : "");
    });
    b.setAttribute("aria-expanded", "false");
    const bar = el("div", "lib-projopts lib-projinstr-share");
    bar.onclick = (e) => e.stopPropagation();
    bar.append(b);
    return bar;
  }

  return {
    render: renderInstructions, project: projectInstructions, projectSummary, projectInstructionRow,
    discover: renderLibMarket, openLibLink, dirty, discard,
    invalidate() { libSharedAsked = false; },
  };
}
