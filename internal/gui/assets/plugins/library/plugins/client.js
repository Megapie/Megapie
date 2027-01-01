function libraryClaudePlugins(shared) {
  const {
    ui, GLYPH, agentChips, agentless, barMore, button, change, chipsChange, chosenOf, closeLibModal,
    confirmUpdate, descIn, drawMarket, empty, enabled, extLink, forAll, glyph, heldTag, installButton,
    loadCheck, loadNative, logo, nameOf, openInstall, openLib, openNativeCheck, projectChange,
    projectSkillBlocked, projectSkillRemoval, render, renderProjects, report, sheetPick, shownAgents, t,
    tag, take, toggle, withCheck,
  } = shared;

  // the same for the Claude plugins (library/plugin_check.go)
  let checkingPlugins = false, pluginsAutoChecked = false, updatingAllPlugins = false;
  // a Claude Code plugin's parts, from any of its installed records, in
  // the words a library plugin's are said in
  function claudeNativeParts(id) {
    if (!ui.nativeView) { if (!ui.nativeLoading) loadNative(); return ""; }
    const p = ui.nativeView.find((x) => x.agent === "claude" && x.name === id);
    if (!p) return "";
    const of = (kind) => (p.parts || []).filter((x) => x.kind === kind).map((x) => x.name);
    return pluginParts({ skills: of("skill"), mcp: of("mcp") });
  }

  // ---------- Claude plugins ----------

  // A Claude Code plugin kept as one item (FakeshadowzZ on X): its skills,
  // MCP servers are ordinary library items marked with
  // the plugin, so each agent gets them through the code that writes that
  // kind, and the other tabs go on listing them. The plugin's switch, its
  // agents and Remove act on every part at once (library/plugin.go).
  let plProbe = null;    // plugins found at an address: { source, found, pick:Set, agents }
  let plProbing = false;
  const pluginParts = (p) => [
    p.skills?.length ? t("Skills: {names}", { names: p.skills.join(", ") }) : "",
    p.mcp?.length ? t("MCP servers: {names}", { names: p.mcp.join(", ") }) : "",
    p.extensions?.length ? t("Pi extensions: {names}", { names: p.extensions.join(", ") }) : "",
  ].filter(Boolean).join(" · ");

  // what Claude Code alone runs of a plugin, which it is given whole, each
  // with its command (library/plugin_claude.go)
  const claudeKinds = () => ({
    mod: t("Mod script"), monitor: t("Background monitor"), "LSP server": t("Language server"), "MCP server": t("MCP server"),
    setting: t("Bundled setting"), "output style": t("Output style"), theme: t("Color theme"), workflow: t("Workflow script"), program: t("Bundled program"),
  });
  function claudeOnly(p) {
    if (!p.claudeOnly?.length) return [];
    const kinds = claudeKinds(), n = new Map();
    for (const x of p.claudeOnly) n.set(x.kind, (n.get(x.kind) || 0) + 1);
    const d = el("details", "lib-plgroup lib-plclaude adv-fold");
    d.append(el("summary", "", t("Only in Claude Code") + ": " + [...n].map(([k, c]) => (kinds[k] || k) + " " + c).join(" · ")));
    for (const x of p.claudeOnly) {
      const line = el("div", "lib-plown");
      line.append(el("div", "", (kinds[x.kind] || x.kind) + " · " + x.name));
      if (x.runs) line.append(el("div", "mono", x.runs));
      d.append(line);
    }
    return [d];
  }

  // the parts no agent is given (library/plugin.go), by name: a kind of
  // them ("hooks"), or one after its kind ("monitor watch")
  function leftNames(left) {
    const kinds = claudeKinds();
    return left.map(({ what }) => {
      const kind = Object.keys(kinds).find((k) => what.startsWith(k + " "));
      return kind ? kinds[kind] + what.slice(kind.length) : t(what);
    }).join(", ");
  }
  // what a change did, with the parts no agent is given of the plugins it
  // fetched, which its skipped names; each one's dialog says why
  const fetched = (did) => (res) => {
    const names = (res?.skipped || []).map((x) => x.what.replace(/^plugin:/, ""));
    const ps = (ui.lib.plugins || []).filter((p) => names.includes(p.name) && p.left?.length);
    const said = typeof did === "function" ? did(res) : did;
    if (!ps.length) return said;
    return said + " · " + t("Not carried: {names}", { names: ps.length === 1 ? leftNames(ps[0].left) : ps.map((p) => p.name + " (" + leftNames(p.left) + ")").join(", ") });
  };

  function renderPlugins(body) {
    const all = shownAgents();
    const plugins = ui.lib.plugins || [];
    if (!plugins.length) {
      if (ui.installFrom === "plugins") body.append(pluginFind());
      else body.append(empty(t("No Claude plugins in the library yet"), t("Install one from a folder, a git address or a marketplace.json."), installButton("plugins")));
      // Claude Code's own plugins can still be turned on for a project
      if (!agentless() && ui.lib.projects.length && (ui.lib.claudeInstalled || []).length) renderProjects(body, "plugins");
      return;
    }
    const list = el("div", "list lib-list lib-plugins");
    list.append(...[...plugins].sort((a, b) => a.name.localeCompare(b.name)).map((p) => pluginRow(p, all)));
    body.append(pluginsHead(plugins));
    if (ui.installFrom === "plugins") body.append(pluginFind());
    // the plugin check's reminder, once, when a row has its tag
    const scanHint = el("div", "lib-scanlisthint-wrap");
    scanHint.hidden = true;
    withCheck((c) => c.plugins.listHint(ui.lib, scanHint, plugins.map((p) => p.name)));
    body.append(scanHint, list);
    if (!agentless()) renderProjects(body, "plugins");
  }
  function pluginFind() {
    const card = el("div", "list lib-card lib-install lib-plfind");
    const line = el("div", "lib-find");
    const inp = el("input");
    inp.type = "text";
    inp.dataset.lib = "plsource";
    inp.placeholder = t("owner/repo, a git address, or a folder with a plugin or a marketplace.json");
    inp.spellcheck = false;
    inp.autocomplete = "off";
    inp.value = plProbe?.source || "";
    const go = button(plProbing ? t("Looking…") : t("Find plugins"), "action", () => find());
    go.disabled = plProbing;
    if (plProbing) go.classList.add("busy");
    inp.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") find(); else if (e.key === "Escape") openInstall(""); };
    line.append(glyph(GLYPH.web, "lib-mini"), inp, go);
    if (!plProbe?.found?.candidates.length) line.append(button(t("Cancel"), "", () => openInstall("")));
    card.append(line);
    async function find() {
      const src = inp.value.trim();
      if (!src || plProbing) return;
      plProbing = true;
      const mine = plProbe = { source: src };
      render();
      try {
        const f = await api("library/plugins/probe", { source: src });
        if (plProbe !== mine) return; // closed meanwhile
        const fresh = f.candidates.filter((c) => !c.have);
        plProbe = { source: src, found: f, pick: new Set((fresh.length === 1 ? fresh : []).map((c) => c.name)), agents: chosenOf(shownAgents()).map((a) => a.id) };
        if (!f.candidates.length) status(t("No Claude plugin found there"), "warn");
      } catch (e) {
        if (plProbe !== mine) return;
        plProbe = { source: src, error: e.message };
      }
      plProbing = false;
      render();
    }
    if (plProbe?.error) card.append(el("div", "lib-err", plProbe.error));
    if (plProbe?.found?.candidates.length) card.append(pluginPicks(plProbe));
    return card;
  }

  function pluginPicks(p) {
    const box = el("div", "lib-probe");
    const list = el("div", "lib-picks");
    // the plugin check of each pick's files, before it is installed
    const scanHint = el("div", "lib-scanpickhint-wrap");
    scanHint.hidden = true;
    const scans = [];
    for (const x of p.found.candidates) {
      const r = el("label", "lib-pick lib-plpick" + (x.have ? " dim" : ""));
      const cb = el("input");
      cb.type = "checkbox";
      cb.checked = p.pick.has(x.name);
      cb.onchange = () => { if (cb.checked) p.pick.add(x.name); else p.pick.delete(x.name); syncGo(); };
      const w = el("span", "who");
      w.append(el("span", "name", x.name), el("span", "sub", x.description || ""));
      const count = (n) => (n ? [String(n)] : []);
      const parts = x.remote ? t("Fetched from its own repository when installed")
        : pluginParts({ skills: count(x.skills), mcp: count(x.mcp), extensions: count(x.extensions) });
      if (parts) w.append(el("span", "sub lib-plparts", parts));
      w.append(...claudeOnly(x));
      if (x.left?.length) w.append(el("span", "sub lib-plleft", t("Not carried: {names}", { names: leftNames(x.left) })));
      r.append(cb, w);
      if (x.have) r.append(tag(t("in the library"), ""));
      list.append(r);
      if (x.scan && !x.have) { scans.push(x.scan); withCheck((k) => k.pickTag(x.scan, r)); }
    }
    if (scans.length) withCheck((k) => k.pickHint(scanHint, scans));
    box.append(scanHint, list);
    const foot = el("div", "lib-probefoot");
    const agentsBox = el("div");
    const drawAgents = () => agentsBox.replaceChildren(agentChips(shownAgents(), p.agents, sheetPick(agentsBox, "plugins", (n) => { p.agents = n; drawAgents(); }), { names: false, all: true }));
    drawAgents();
    foot.append(el("span", "note", t("for")), agentsBox, el("span", "grow"));
    foot.append(button(t("Cancel"), "", () => openInstall("")));
    const go = button("", "primary", async () => {
      go.disabled = true;
      go.textContent = t("Installing…");
      const n = p.pick.size;
      if (await change("plugins/install", { source: p.source, names: [...p.pick], agents: p.agents }, fetched(n === 1 ? t("1 plugin installed") : t("{n} plugins installed", { n })))) openInstall("");
      else { go.disabled = false; syncGo(); }
    });
    const syncGo = () => { const n = p.pick.size; go.textContent = n === 1 ? t("Install 1 plugin") : t("Install {n} plugins", { n }); go.disabled = !n; };
    syncGo();
    foot.append(go);
    box.append(foot);
    return box;
  }

  // The plugins' heading, as the skills' (jxqdeyouxiang on X): what a
  // check found to update, and Check for updates and Update all under ⋯.
  // The page checks by itself as the tab opens, as for the skills.
  // With none fetched from a source there is nothing to check.
  function pluginsHead(plugins) {
    const fresh = plugins.filter((p) => p.source);
    const rh = el("div", "row-head lib-skillshead lib-pluginshead");
    rh.append(el("span", "label", t("In the library")), el("span", "grow"), installButton("plugins"));
    if (!fresh.length) return rh;
    let check = false, updAll = false;
    const c = button(checkingPlugins ? t("Checking…") : t("Check for updates"), "lib-updall lib-check", () => checkPlugins());
    c.disabled = checkingPlugins;
    if (checkingPlugins) { c.classList.add("busy"); rh.append(c); }
    else check = [c, REAPPLY];
    if (ui.lib.pluginCheckDue && !checkingPlugins && !pluginsAutoChecked) {
      pluginsAutoChecked = true;
      queueMicrotask(() => { if (enabled("plugins")) checkPlugins(true); });
    }
    // one whose update has new warnings is updated from its own row, which
    // shows them first, as a skill's
    const stale = plugins.filter((p) => p.check?.status === "update" && !p.check.held);
    if (stale.length) {
      const u = button(t("Update {n}", { n: stale.length }), "action lib-updall", async (e, b) => {
        b.classList.add("busy");
        b.textContent = t("Updating…");
        await updatePlugins(stale.map((p) => p.name));
        b.classList.remove("busy");
      });
      rh.append(u);
    } else if (fresh.length > 1) {
      const u = button(updatingAllPlugins ? t("Updating…") : t("Update all"), "action lib-updall lib-updallnow", async () => {
        updatingAllPlugins = true;
        render();
        await updatePlugins();
        updatingAllPlugins = false;
        render();
      });
      u.disabled = updatingAllPlugins;
      if (updatingAllPlugins) { u.classList.add("busy"); rh.append(u); }
      else updAll = [u, GLYPH.down];
    }
    rh.append(barMore([check, updAll]));
    return rh;
  }

  // Which plugins changed at their sources: each row says, and the
  // heading offers to update just those. quiet is the page's own check:
  // it says only what there is to update.
  async function checkPlugins(quiet) {
    if (checkingPlugins) return;
    checkingPlugins = true;
    render();
    try {
      take(await api("library/plugins/check", {}));
      const got = (ui.lib.plugins || []).filter((p) => p.check);
      const n = got.filter((p) => p.check.status === "update").length;
      const unknown = got.filter((p) => p.check.status === "unknown");
      const has = n === 1 ? t("1 Claude plugin has an update") : t("{n} Claude plugins have updates", { n });
      if (quiet) { if (n) status(has, "ok"); }
      else {
        let msg = n ? has : t("Every Claude plugin is up to date");
        if (unknown.length) msg += " · " + t("{n} couldn't be checked: {error}", { n: unknown.length, error: unknown[0].check.error || "" });
        status(msg, unknown.length ? "warn" : "ok", unknown.length ? 8000 : undefined);
      }
    } catch (e) {
      if (!quiet) status(e.message, "err", 6000);
    }
    checkingPlugins = false;
    try { render(); } catch (e) { status(e.message, "err"); }
  }

  // The plugins named, or every one with a source, fetched again; one that
  // couldn't be is said, and the rest are updated all the same.
  async function updatePlugins(names) {
    try {
      const v = await api(names ? "library/plugins/update-some" : "library/plugins/update-all", names ? { names } : {});
      take(v);
      const res = v.result || {};
      const up = res.updated || [], no = res.unupdated || [];
      const said = fetched(up.length === 1 ? (res.current?.includes(up[0]) ? t("{name} is already up to date", { name: up[0] }) : t("{name} is updated", { name: up[0] }))
        : t("{n} Claude plugins up to date", { n: up.length }))(res);
      if (no.length || res.warned?.length) {
        const p = no[0], parts = [];
        if (p) parts.push(t("{name} wasn't updated: {error}", { name: p.what.replace(/^plugin:/, ""), error: p.error }) + (no.length > 1 ? " " + t("(and {n} more)", { n: no.length - 1 }) : ""));
        if (up.length) parts.push(said);
        if (res.warned?.length) parts.push((await loadCheck())?.heldSaid(res.warned));
        status(parts.filter(Boolean).join(" · "), "warn", 10000);
      } else report(res, said);
      render();
    } catch (e) {
      status(e.message, "err", 6000);
    }
  }

  // what an update of one plugin came to: new files, or the ones it had
  const pluginUpdated = (p) => (res) => res?.current?.includes(p.name)
    ? t("{name} is already up to date", { name: p.name }) : t("{name} is updated", { name: p.name });

  // Update of one plugin, or its upgrade to a newer release tag: one with
  // warnings the version here doesn't have shows them and asks first, as a
  // skill's does
  async function updatePlugin(p, tag) {
    const make = (seen) => tag
      ? change("plugins/upgrade", { name: p.name, tag, seen }, fetched(t("{name} is at {tag} now", { name: p.name, tag })))
      : change("plugins/update", { name: p.name, seen }, fetched(pluginUpdated(p)));
    // what the last check found is of Update's version, not of the tag's
    const known = !tag && p.check?.status === "update" && p.check.held;
    if (known) { confirmUpdate(p, known, make); return false; }
    const ok = await make();
    const held = ok && ui.lib.result?.warned?.[0];
    if (held) confirmUpdate(p, held, make);
    return ok && !held;
  }

  function pluginRow(p, all) {
    const row = el("div", "row lib-row click lib-plugin" + (p.off ? " off" : ""));
    const who = el("div", "who");
    const nm = el("div", "name mono", p.name + (p.version ? " " + p.version : ""));
    // what the last check found, tagged as a skill's is
    if (p.check?.status === "update" && p.check.held) nm.append(heldTag(p.source, () => updatePlugin(p)));
    else if (p.check?.status === "update") nm.append(tag(t("Update available"), "lib-new", p.source));
    else if (p.check?.status === "unknown") nm.append(tag(t("Not checked"), "lib-unchecked", p.check.error));
    // what the plugin check found in its files (gandli on X)
    withCheck((c) => c.plugins.rowTag(p.name, ui.lib, nm, () => pluginDetail(p)));
    who.append(nm);
    if (p.description) who.append(el("div", "lib-pldesc", p.description));
    // counts, not every name: PStack has a hundred (jinpwng on X); the
    // names are in the dialog, folded
    const line = [[t("Skills"), p.skills], [t("MCP servers"), p.mcp], [t("Pi extensions"), p.extensions], [t("Only in Claude Code"), p.claudeOnly]]
      .filter(([, v]) => v?.length).map(([k, v]) => k + " " + v.length).join(" · ");
    if (line) who.append(el("div", "sub lib-plparts", line));
    if (p.pending) who.append(el("div", "sub lib-plpending", t("Not fetched on this computer yet: Update tries again")));
    // Claude Code loads it natively, so magpie leaves Claude Code out of
    // its parts: each hook would run twice (jinpwng on X)
    if (p.claudeNative) who.append(el("div", "sub lib-plnative", t("Claude Code loads {id} itself, so MegaPie gives it none of this", { id: p.claudeNative })));
    // given whole, as the agent's own plugin, not as loose skills
    // (plugin_native.go; jtbbtnt54249 on X)
    if (p.native?.length) {
      const names = p.native.map((id) => ui.lib.agents?.find((a) => a.id === id)?.name || id);
      who.append(el("div", "sub lib-plnative lib-plwhole", t("Installed in {agents} as a plugin", { agents: names.join(", ") })));
    }
    // Update on the row, as a skill's: the spinner in its place while it
    // fetches, then whether anything changed
    const acts = el("div", "lib-rowacts");
    if (p.source) {
      const u = button("", "lib-icon lib-plupdate", async (e, b) => {
        glyphBusy(b, true);
        b.parentElement?.classList.add("busy");
        await updatePlugin(p);
        glyphBusy(b, false);
        b.parentElement?.classList.remove("busy");
      });
      u.append(svg(GLYPH.up, 13, 1.5));
      u.title = t("Update");
      acts.append(u);
    }
    row.append(glyph(GLYPH.folder), who, acts,
      agentChips(all, p.agents, chipsChange("plugins/agents", p.name, "plugins", (x) => pluginRow(x, all)), { all: true }),
      toggle(!p.off, t("Turn {name} on or off", { name: p.name }), (v) => change("plugins/on", { name: p.name, on: v },
        v ? t("{name} is on again", { name: p.name }) : t("{name} is off for every agent", { name: p.name }))));
    row.onclick = () => pluginDetail(p);
    row.title = t("Open the plugin {name}", { name: p.name });
    return row;
  }

  // a git source's tag pin, as library/plugin_tags.go reads it
  const PINNED_TAG = /\/(?:tree|blob|-\/tree|-\/blob|src\/tag|src\/branch)\/v?\d+(?:\.\d+){0,3}(?:[/?#]|$)/;

  function pluginDetail(p) {
    const ed = el("div", "editor lib-editor lib-pldetail");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.folder), el("b", "", p.name));
    ed.append(head);
    if (p.description) ed.append(el("p", "lib-pldesc", p.description));
    const check = el("div", "lib-scanbox");
    ed.append(check);
    const rows = [[t("Skills"), p.skills], [t("MCP servers"), p.mcp], [t("Pi extensions"), p.extensions]].filter(([, v]) => v?.length);
    for (const [label, names] of rows) {
      const d = el("details", "lib-plgroup adv-fold");
      d.append(el("summary", "", label + " " + names.length), el("div", "mono lib-plnames", names.join(", ")));
      ed.append(d);
    }
    ed.append(...claudeOnly(p));
    if (p.missing?.length) ed.append(el("div", "hint lib-plmissing", t("Taken out by hand: {names}", { names: p.missing.join(", ") })));
    if (p.left?.length) {
      const left = el("div", "lib-plleft"), by = new Map(); // by why, said once
      for (const x of p.left) by.set(x.why, [...(by.get(x.why) || []), x]);
      for (const [why, xs] of by) left.append(el("div", "hint", leftNames(xs) + " — " + t(why)));
      ed.append(...field(t("Not carried"), left));
    }
    if (p.source) ed.append(el("div", "hint lib-plsource mono", p.source + (p.pick ? " · " + p.pick : "")));
    const bar = el("div", "bar");
    bar.append(button(t("Remove from the library"), "danger", async () => {
      if (!await confirmRemoval(p.name, "It will be removed from the library and the agents it was given to.")) return;
      if (await change("plugins/remove", { name: p.name }, t("{name} is out of the library and the agents it was given to", { name: p.name }))) closeLibModal(true);
    }));
    bar.append(el("span", "grow"));
    if (p.source) bar.append(button(t("Update"), "", async () => {
      if (await updatePlugin(p)) closeLibModal(true);
    }));
    bar.append(button(t("Cancel"), "", closeLibModal));
    ed.append(bar);
    // pinned to a release tag (#7549): Update fetches that tag again, so
    // the repository's newer stable tags are asked for and offered
    if (PINNED_TAG.test(p.source || "")) {
      const pin = el("div", "lib-plpin");
      ed.insertBefore(pin, bar);
      api("library/plugin-tags?name=" + encodeURIComponent(p.name)).then((r) => {
        if (!r?.pin) return;
        pin.append(el("div", "hint", (r.newer || []).length ? t("Pinned to {tag}. Newer releases:", { tag: r.pin }) : t("Pinned to {tag}, the newest release.", { tag: r.pin })));
        const row = el("div", "lib-plpintags");
        for (const tag of (r.newer || []).slice(0, 4)) row.append(button(t("Update to {tag}", { tag }), "lib-btn", async () => {
          if (await updatePlugin(p, tag)) closeLibModal(true);
        }));
        if (row.childNodes.length) pin.append(row);
      }).catch(() => {}); // the tags unknown: nothing offered, Update still is
    }
    ui.modal = { dirty: () => false };
    openLib(ed);
    withCheck((c) => c.plugins.viewSection(p.name, check));
  }

  // The project's card, open on the Claude plugins tab: each library
  // plugin with the chips of the agents that take some part of it in a
  // project. A chip gives the agent every part it can take there; none
  // takes the plugin out, and only what magpie wrote for it (jinpwng on X).
  function projectPlugins(p, card) {
    const all = shownAgents().filter((a) => a.projectSkills);
    const plugins = (ui.lib.plugins || []).filter((b) => !b.mcp?.length || b.skills?.length || b.extensions?.length).sort((a, b) => a.name.localeCompare(b.name));
    for (const b of plugins) {
      const row = el("div", "row lib-row lib-projskill lib-projplugin" + (b.off ? " off" : ""));
      const w = el("div", "who");
      const n = el("div", "name mono", b.name);
      // a part not written says so on its plugin's row
      const keys = b.skills || [];
      const problem = keys.map((k) => p.problems?.[k]).find(Boolean);
      if (problem) n.append(tag(t("Not written"), "warn", problem));
      else if (b.off) n.append(tag(t("Off"), ""));
      w.append(n);
      const line = [[t("Skills"), b.skills], [t("Pi extensions"), b.extensions]]
        .filter(([, v]) => v?.length).map(([k, v]) => k + " " + v.length).join(" · ");
      const sub = el("div", "sub lib-plparts", problem || line);
      sub.title = problem || line;
      w.append(sub);
      // Claude Code loads it natively in this project: magpie writes
      // Claude Code none of it here, or each hook runs twice; given to
      // Claude Code user-wide, it runs twice here all the same
      const native = p.claudeNative?.[b.name], twice = p.claudeTwice?.[b.name];
      if (twice) w.append(el("div", "sub lib-plnative lib-pltwice", t("Claude Code loads {id} itself in this project too, so here it runs twice: take Claude Code off the plugin to stop it", { id: twice })));
      else if (native) w.append(el("div", "sub lib-plnative", t("Claude Code loads {id} itself, so MegaPie gives it none of this", { id: native })));
      const on = (p.plugins?.[b.name] || []).filter((id) => all.some((a) => a.id === id));
      const say = (next) => next.length
        ? t("{item} is in {name} for {agents}", { item: b.name, name: p.name, agents: next.map(nameOf).join(", ") })
        : t("{item} is out of {name}", { item: b.name, name: p.name });
      const blocked = (a) => projectSkillBlocked(p, a);
      row.append(glyph(GLYPH.folder), w, projectSkillRemoval(p, on, agentChips(all, on, projectChange("projects/plugin", p.dir, b.name, say), { blocked, used: new Set(Object.values(p.plugins || {}).flat()) })));
      card.append(row);
    }
    // the plugins Claude Code has installed itself, which only Claude reads
    // a project's enabledPlugins for: one chip, on for this project alone
    const claude = all.find((a) => a.id === "claude");
    const installed = ui.lib.claudeInstalled || [];
    if (claude && installed.length) {
      const mine = p.claudePlugins || [];
      for (const c of installed) {
        const row = el("div", "row lib-row lib-projskill lib-projplugin lib-projclaude");
        const w = el("div", "who");
        const nm = el("div", "name mono", c.id), key = "claude " + c.id;
        w.append(nm);
        if (ui.nativeView) withCheck((x) => x.foundPlugins.rowTag(key, ui.nativeView, nm, () => openNativeCheck(key, c.id)));
        // what it brings, as Claude Code's record of it declares (#7266):
        // read once the native list is in, and only listed, never written
        const n = claudeNativeParts(c.id);
        if (n) w.append(el("div", "sub lib-projclaude-parts", n));
        row.append(glyph(GLYPH.folder), w);
        const say = (next) => next.length
          ? t("{item} is in {name} for {agents}", { item: c.id, name: p.name, agents: nameOf("claude") })
          : t("{item} is out of {name}", { item: c.id, name: p.name });
        row.append(agentChips([claude], mine.includes(c.id) ? ["claude"] : [], projectChange("projects/claude-plugin", p.dir, c.id, say)));
        card.append(row);
      }
      card.append(el("p", "lib-aside lib-projfoot lib-projclaude-note", t("The plugins above are Claude Code's own, turned on for this project in .claude/settings.local.json. They stay installed through Claude Code.")));
    }
    return card;
  }

  // A plugin of Claude Code's official marketplace: installed into the
  // library from the marketplace, by the same install as an address
  // typed above, for every agent shown (its row's chips change that).
  function claudeCard(x) {
    const has = (ui.lib?.plugins || []).some((p) => p.name === x.name);
    const c = el("div", "mk-card" + (has ? " have" : ""));
    c.dataset.id = x.name;
    const top = el("div", "mk-top");
    const who = el("div", "mk-who");
    const nm = el("div", "mk-name");
    nm.append(el("span", "mk-title", x.title || x.name));
    who.append(nm);
    const meta = el("div", "mk-meta");
    if (x.author) meta.append(el("span", "mk-pub", x.author));
    if (x.category) meta.append(el("span", "mk-badge", x.category));
    who.append(meta);
    top.append(logo(x.icon, x.title || x.name), who);
    const d = descIn("mk-desc", x, true);
    forAll(who, d);
    const foot = el("div", "mk-foot");
    if (x.repo) foot.append(extLink(x.repo, t("Source")));
    else if (x.homepage) foot.append(extLink(x.homepage, t("Website")));
    foot.append(el("span", "grow"));
    if (has) {
      const b = el("span", "mk-have");
      b.append(svg(CHECK, 11, 2), el("span", "", t("Installed")));
      foot.append(b);
    } else {
      foot.append(button(t("Install"), "action mk-add", async () => {
        if (await change("plugins/install", { source: x.source, names: [x.name], agents: chosenOf(shownAgents()).map((a) => a.id) }, fetched(t("1 plugin installed")))) drawMarket("claude");
      }));
    }
    c.append(top, d, foot);
    return c;
  }

  return {
    render: renderPlugins, project: projectPlugins, card: claudeCard,
    cancelInstall() { plProbe = null; plProbing = false; },
  };
}
