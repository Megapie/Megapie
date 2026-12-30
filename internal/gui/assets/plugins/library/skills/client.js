function librarySkills(shared) {
  const {
    ui, GLYPH, MARKET_PAGE, SHARED_DIR, aboutIn, aboutSub, addButton, agentChips, agentIcon, agentOf,
    agentless, alwaysFor, barMore, bringInMenu, browse, bundleBar, bundleOnly, button,
    byAgentButton, byAgentRows, change, checkLine, chipsChange, chosenOf, closeLibModal, compact,
    confirmRemoveEverySkill, confirmUpdate, descIn, drawMarket, empty, enabled, endFoundPick, everyButtons,
    extLink, fewNames, field2, foldedFound, forAll, foundErrs, foundPickBar, foundPickButton, foundPickRow,
    foundPicked, gitRepoOf, glyph, goneSaid, groupChips, handOf, haveIcons, heldTag, idsOf, installButton,
    installsOf, isHidden, keepLines, litOf, loadCheck, logo, mark, market, menuButton, mktSort, modPick,
    nameOf, nativeSection, noteBox, noteHint, noteSub, onPartsLine, onlyBundle, openFoundCheck,
    openInstall, openLib, openPart, partCount, partsBar, patchChips, pathLink, pickAll, pickBar,
    pickButton, pickRow, pickSheet, picked, pickingFor, profileFamilies, projectSkillBlocked,
    projectSkillRemoval, projectTwinned, removeEveryButton, render, renderProjects, report, scopedChips,
    sharedDir, sheetPick, shownAgents, skillAgents, skillNamed, syncPicks, t, tag, take,
    takenFrom, tilde, toggle, twinned, updatedSaid, usedIn, withCheck, withGone, withPlugin,
  } = shared;

  function groupButtons(bar) {
    // a group of the user's made of them, or the ones in one let go (#791)
    if (sortOf("libSkills", SKILL_SORTS()) === "source") {
      const gb = button(t("Group…"), "lib-updall lib-pickgroup", () => { ui.naming = true; syncPicks(); });
      gb.title = t("Put the skills picked in a group of your own");
      bar.append(gb);
      const own = (ui.lib.skillGroups || []).filter((u) => u.skills.some((x) => picked.has(x)));
      if (own.length) {
        const ub = button(t("Ungroup"), "lib-updall lib-pickungroup", async () => {
          for (const u of own) await ungroup(u.name, u.skills.filter((x) => picked.has(x)));
        });
        ub.title = t("Take the skills picked out of their groups");
        bar.append(ub);
      }
    }
  }

  function projectCheck(p, nm) {
    const own = p.own?.skills || [];
    if (own.length) withCheck((c) => c.found.anyTag(own.map((r) => ownCheckKey(p, r)), ui.lib, nm, (hit) => {
      const rs = own.filter((r) => hit.includes(ownCheckKey(p, r)));
      openFoundCheck(rs.length === 1 ? rs[0].name : p.name, rs.map((r) => ownCheck(p, r)));
    }));
  }

  function project(p, card) {
    const opts = el("div", "lib-projopts");
    const copy = toggle(p.copy, t("Copy files instead of linking"), (on) =>
      change("projects/copy", { dir: p.dir, copy: on }, on ? t("{name} gets copies now", { name: p.name }) : t("{name} gets links now", { name: p.name })));
    const lab = el("label", "lib-projcopy");
    const words = el("span", "", t("Copy files instead of linking"));
    words.onclick = (e) => { e.preventDefault(); copy.click(); };
    lab.append(copy, words);
    opts.append(lab, el("span", "note", p.copy
      ? t("Copies are made again whenever the library's skill changes; edits made to them are replaced.")
      : t("Links follow the library's skill: an update reaches the project at once.")));
    const all = projectAgents();
    const shown = projectShown.get(p.dir) || new Map();
    projectShown.set(p.dir, shown);
    opts.append(projectSkillsPick(p, all));
    card.append(opts);

    const listed = ui.lib.skills.filter((s) => {
      // A chip can be clicked back while the card is open. A change in the
      // Library ends that temporary row along with its old exclusion.
      const agents = (s.agents || []).join("\n");
      if (shown.get(s.name) !== agents) shown.delete(s.name);
      if (p.skills[s.name]?.length || p.problems?.[s.name] || projectSkillExcluded(p, s)) shown.set(s.name, agents);
      return shown.has(s.name);
    });
    if (!listed.length) card.append(el("p", "lib-aside lib-projfoot lib-projnone", t("No skills yet")));
    if (listed.length >= 2 && all.length) card.append(projectGroupRow(p, listed, all));
    for (const s of listed) {
      const row = el("div", "row lib-row lib-projskill");
      row._skill = s.name;
      const w = projectSkillText(p, s);
      row.append(mark(s.icon, GLYPH.skill), w, projectSkillChips(p, s, all));
      card.append(row);
    }
    const dirs = [...new Set(all.map((a) => a.projectSkills))];
    const dsh = all.find((a) => projectSkillBlocked(p, a));
    if (dsh) card.append(el("p", "lib-aside lib-projfoot lib-projdsh", projectSkillBlocked(p, dsh)));
    card.append(el("p", "lib-aside lib-projfoot", t("Placed in {dirs} of the project and kept out of git, its .gitignore untouched. A folder there that isn't MegaPie's is left as it is.", { dirs: dirs.join(", ") })));
    const skip = shownAgents().filter((a) => a.skills && !a.projectSkills);
    if (skip.length) card.append(el("p", "lib-aside lib-projfoot", t("{agents} reads no project skills folder MegaPie knows of.", { agents: skip.map((a) => a.name).join(", ") })));
    return projectOwn(p, "skills", card);
  }

  function sortButton(rh, box) {
    rh.append(mktSort(sortOf("mktSkills", SKILL_MKT_SORTS), (v) => {
      try { localStorage.setItem("magpie.sort.mktSkills", v); } catch {}
      market.skills.shown = MARKET_PAGE;
      drawMarket("skills", box);
      describeSkills();
    }, SKILL_MKT_SORTS));
  }
  let probe = null;      // skills found at a source: { source, candidates, pick:Set, agents:Set }
  let probing = false;
  let checking = false;  // asking GitHub which skills it has changed
  let autoChecked = false; // the page checked by itself, as the server said it was due (#1449)
  let updatingAll = false; // Update all, picked from the bar's menu
  let regrouping = false; // the skills' repositories fetched to group them again
  let skillMore = null;  // the Skills tab's Advanced fold, as the user left it
  // skills.sh's search tells each skill's installs (gandli on X): as it
  // comes, magpie's own first, then the most installed and what the search
  // finds, or the most installed first. Kept per browser, as a list's order.
  const SKILL_MKT_SORTS = [["match", "Suggested"], ["installs", "Most installed"]];

  // ---------- skills ----------

  function renderSkills(body) {
    const all = skillAgents();
    // one agent's, while it can still be picked: with no skill in the
    // library, while the agent still has some of its own
    if (all.length < 2 || !all.some((a) => a.id === skillAgent) || !ui.lib.skills.length && !ui.lib.partial && !foundShown().length && !sameShown().length) skillAgent = "";
    pickingFor("skills", ui.lib.skills);
    // not checked since magpie started, or not for a while: the page
    // checks by itself, once, after it is drawn (#1449), whichever part
    // shows
    if (ui.lib.skills.length && ui.lib.checkDue && !checking && !autoChecked) {
      autoChecked = true;
      queueMicrotask(() => { if (enabled("skills")) checkSkills(true); });
    }
    // the parts (renderServers' PARTS): the Skill router with the tab's
    // Advanced, the library's skills, the agents' own (while a glance is
    // still looking through them too; with no agent, none), Discover
    const native = agentless() ? [] : nativeSection("skill");
    const nativeN = native.reduce((n, b) => n + b.querySelectorAll(".lib-native").length, 0);
    const found = agentless() ? [] : foundShown(), same = agentless() ? [] : sameShown();
    const parts = [["router", t("Skill router")], ["library", t("In the library") + partCount(ui.lib.skills.length)]];
    if (!agentless() && (ui.lib.partial || found.length || same.length || native.length)) parts.push(["found", t("In your agents") + partCount(found.length + same.length + nativeN)]);
    const part = partsBar(body, "skills", parts, "library");
    if (part !== "library") skillRoute = "";
    if (part === "router") {
      // the router's row, always: hidden while the library had no skill,
      // the owner (11-23) found no row and took it for no such feature
      body.append(...skillRouterPart());
      // one Advanced fold for the whole Skills tab (#9872)
      if (ui.lib.skills.length || ui.lib.skillRouter) body.append(skillMorePart());
      return;
    }
    if (part === "found") {
      renderFoundSkills(body, all, found, same);
      body.append(...native);
      return;
    }
    const mk = button(t("New skill"), "action lib-updall", () => newSkill());
    mk.dataset.lib = "new-skill";
    const add = el("div", "row-head lib-serverhead");
    add.append(el("span", "grow"), mk, installButton("skills"));
    onPartsLine(body, add);
    body.append(...newFoundPart());
    if (ui.installFrom === "skills") body.append(installCard());
    // an empty library: what the agents have already is a part away
    if (!ui.lib.skills.length && ui.installFrom !== "skills") {
      const n = found.length + same.length;
      body.append(empty(t("No skills yet"), t("Write one, install from an address, or find one in Discover."),
        n && button(t("In your agents") + partCount(n), "action lib-tofound", () => openPart("skills", "found"))));
    }
    if (ui.lib.skills.length) {
      const rh = el("div", "row-head lib-skillshead");
      const box = el("div", "lib-groups");
      // with the filter gone (eight skills or fewer left after a removal
      // made while filtering) what it held goes too, or nothing it hid
      // could be shown again
      if (ui.lib.skills.length > 8) rh.append(skillFilter(box, all));
      else skillQuery = "";
      if (all.length > 1) rh.append(skillAgentPick(all));
      if (ui.lib.skillRouter && ui.lib.skills.length > 1) rh.append(skillRoutePick());
      else skillRoute = "";
      const fresh = ui.lib.skills.filter((s) => s.kind === "github" || s.kind === "git" || s.origin);
      rh.append(el("span", "grow"));
      if (ui.lib.skills.length > 1) rh.append(sortBy("libSkills", SKILL_SORTS(), () => { if (box.isConnected) drawSkills(box, all); }));
      // what is used now and then waits under ⋯ (ryanpascal on Discord):
      // the bar keeps the order, Select, what is going on and what a check
      // found to do
      if (ui.lib.skills.length > 1 && all.length) rh.append(pickButton("skills"));
      let check = false, again = false, updAll = false;
      if (ui.lib.checkFolders || ui.lib.skills.some((s) => s.kind === "github" || s.kind === "git")) {
        const c = button(checking ? t("Checking…") : t("Check for updates"), "lib-updall lib-check", () => checkSkills());
        c.title = ui.lib.checkFolders
          ? t("Look in the repositories and folders your skills came from for changes and new skills")
          : ui.lib.skills.some((s) => s.kind === "git")
          ? t("Ask the repositories your skills came from which skills changed since they were installed")
          : t("Ask GitHub which skills changed since they were installed");
        c.disabled = checking;
        if (checking) { c.classList.add("busy"); rh.append(c); }
        else check = [c, REAPPLY];
      }
      // the groups traced again: a pack added a while ago is mostly older
      // copies its repository has edited since (White Immortal on Discord)
      if (ui.lib.skills.length > 1 && ui.lib.skills.some((s) => skillRepo(s))) {
        const g = button(regrouping ? t("Grouping…") : t("Group again"), "lib-updall lib-regroup", () => regroupSkills());
        g.title = t("Fetch the repositories your skills came from, and group the skills they have with them");
        g.disabled = regrouping;
        if (regrouping) { g.classList.add("busy"); rh.append(g); }
        else again = [g, GLYPH.folder];
      }
      // skills their source no longer has, from one place only: no group
      // heading is drawn to hold its Clean up, so the bar does
      if (skillGroups().length === 1) {
        const gone = ui.lib.skills.filter(isGone);
        if (gone.length) rh.append(cleanUpButton(gone));
      }
      // one changed here is updated from its own row, which asks first
      const stale = ui.lib.skills.filter(updatesPlainly);
      // a skill added to a folder the user took whole comes in with an
      // update (vizmoe42 on X), and is counted in it
      const autoNew = (ui.lib.newSkills || []).filter((n) => n.auto);
      if (stale.length || autoNew.length) {
        const n = stale.length + autoNew.length;
        const u = button(t("Update {n}", { n }), "action lib-updall", async (e, b) => {
          b.classList.add("busy");
          b.textContent = t("Updating…");
          if (stale.length) await updateAllSkills(stale.map((s) => s.name), autoNew.map((m) => m.id));
          else await change("skills/add-new", { names: autoNew.map((m) => m.id) }, autoNew.length === 1 ? t("1 skill installed") : t("{n} skills installed", { n: autoNew.length }), undefined, t("Updating…"));
          b.classList.remove("busy");
        });
        u.title = !stale.length
          ? autoNew.length === 1 ? newAddTip(autoNew[0]) : t("Adds the {n} skills, each for the agents that have its repository's other skills", { n: autoNew.length })
          : stale.length === 1 ? t("Fetch {name} from GitHub again", { name: stale[0].name }) : t("Fetch the {n} skills GitHub changed again", { n: stale.length });
        rh.append(u);
      } else if (fresh.length > 1) {
        // picked from the menu: the bar says it is at work till it is done
        const u = button(updatingAll ? t("Updating…") : t("Update all"), "action lib-updall lib-updallnow", async () => {
          updatingAll = true;
          render();
          await updateAllSkills();
          updatingAll = false;
          render();
        });
        u.title = t("Fetch the {n} skills from GitHub again", { n: fresh.length });
        u.disabled = updatingAll;
        if (updatingAll) { u.classList.add("busy"); rh.append(u); }
        else updAll = [u, GLYPH.down];
      }
      // every one kept in ~/.agents/skills, moved into the library at once
      // (tnt1223); a row moves its own
      const kept = ui.lib.skills.filter((s) => s.shared);
      const many = ui.lib.skills.length > 1;
      rh.append(barMore([
        check, updAll, again,
        many && [foldAllButton(box, all), () => foldAllBtn?.textContent === t("Expand all") ? MOVE_DOWN : MOVE_UP],
        null,
        ...many && all.length ? everyButtons("skills", all).map((b) => [b, GLYPH.power]) : [],
        byAgentRows("skills").length && [byAgentButton("skills"), GLYPH.person],
        ui.lib.projects?.length && projectAgents().length && [byProjectButton(), GLYPH.folder],
        kept.length > 1 && [handOverButton(kept), GLYPH.skill],
        null,
        many && [removeEveryButton("skills"), GLYPH.trash],
      ]));
      onlyBundle("skills", ui.lib.skills);
      const scanHint = el("div", "lib-scanlisthint-wrap");
      scanHint.hidden = true;
      const checkNames = ui.lib.skills.filter((s) => !s.missing).map((s) => s.name);
      // their descriptions in the app's language, asked about over the
      // list once; a filter finds a skill by either. The check's reminder
      // stays next to the list, whose place it keeps
      body.append(rh, ...bundleBar("skills"), scanHint);
      if (checkNames.length) withCheck((c) => c.listHint(ui.lib, scanHint, checkNames));
      drawSkills(box, all);
      body.append(box);
    } else {
      skillRoute = "";
    }
    if (ui.lib.skills.length && ui.picking) body.append(pickBar(all));
    if (ui.lib.newSkills?.length) renderNewSkills(body);
    // no agent here: nothing of agents' own skills, projects or folders
    if (agentless()) return;
    if (ui.lib.skills.length || ui.lib.projects.length) renderProjects(body, "skills");
    const skip = shownAgents().filter((a) => !a.skills);
    if (skip.length) body.append(el("p", "lib-aside", t("{agents} has no skills folder.", { agents: skip.map((a) => a.name).join(", ") })));
    // Desktop reads its skills list again only when its window is reloaded
    // (#638). Signed in to claude.ai it lists the account's skills alone,
    // never a local one (accountSkills; yxzlwz on X), so no reload shows them
    const desk = shownAgents().find((a) => a.id === "claude-desktop" && a.skills);
    if (desk?.accountSkills) {
      body.append(el("p", "lib-aside", t("Signed in to claude.ai, Claude Desktop lists only that account's skills, not the library's. Its Code tab uses the skills given to Claude Code; on a gateway, such as MegaPie's, Desktop lists the library's too.")));
    } else if (desk) {
      body.append(el("p", "lib-aside", t("Claude Desktop shows skill changes once its window is reloaded ({keys}). It gets a copy of each skill, and one you change in Desktop is left as it is.", { keys: /^Mac/.test(navigator.platform) ? "⌘R" : "Ctrl+R" })));
    }
  }

  // The Skills tab's In your agents part: the skills the agents have that
  // the library doesn't, and the ones by a library skill's name
  function renderFoundSkills(body, all, found, same) {
    // a glance hasn't looked through the agents' own skills yet (#541)
    if (ui.lib.partial) {
      const rh = el("div", "row-head lib-found-wait");
      rh.setAttribute("aria-busy", "true");
      rh.append(el("span", "note", t("Looking through the agents' skill folders…")), el("span", "grow"));
      body.append(rh);
    } else if (found.length || same.length) {
      const fnames = ui.lib.foundSkills.map((f) => f.name);
      if (ui.pickFound === "skills" && fnames.length < 2) endFoundPick();
      for (const n of foundPicked) if (!fnames.includes(n)) foundPicked.delete(n);
      for (const n of foundErrs.keys()) if (!fnames.includes(n)) foundErrs.delete(n);
      const rh = el("div", "row-head lib-foundhead");
      // with no skill in the library there is no heading above for the
      // agent pick, and this list is every agent's skills in one (MetalHqa
      // on X found no pick): it sits here instead
      if (!ui.lib.skills.length && all.length > 1) rh.append(skillAgentPick(all));
      rh.append(el("span", "grow"));
      // every one at once, rather than a click for each
      if (found.length > 1) {
        const names = found.map((f) => f.name);
        const all = button(t("Bring in all"), "action lib-updall lib-importall", (e, b) => bringInMenu(b, "skills", found));
        all.title = t("Brings the {n} skills into the library: the agents that have them go on having them, and you can give them to the others", { n: names.length });
        rh.append(foundPickButton("skills"), all);
      }
      if (rh.childElementCount > 1) onPartsLine(body, rh);
      const scanHint = el("div", "lib-scanlisthint-wrap");
      scanHint.hidden = true;
      body.append(scanHint);
      withCheck((c) => c.found.listHint(ui.lib, scanHint, [...found.map((f) => f.name), ...same.map((f) => f.path)]));
      // picking, every row is there to be picked
      if (found.length) body.append(foldedFound("skills", found.map(foundSkillRow), ui.pickFound === "skills", found.map((f) => f.name)));
      if (ui.pickFound === "skills") body.append(foundPickBar("skills"));
      // an agent's own by a library skill's name is its own still, the
      // library's given to it or not (629911dw on X), and settled here
      if (same.length) body.append(foldedFound("same-name", same.map(sameNameRow), false, same.map((f) => f.path)));
    }
  }

  // Skills a check for updates found in the GitHub repositories the
  // library's skills came from, beside them, that the library doesn't have:
  // ones a repository added since, or one the picker showed and wasn't
  // picked before magpie kept which it showed. Each is added for the agents
  // that have its repository's others, or set aside so a check doesn't
  // offer it again.
  // what Add does with a skill a repository added
  function newAddTip(n) {
    const names = (n.agents || []).map(nameOf).join(", ");
    return names ? t("Adds it to the library for {agents}, which have its repository's other skills", { agents: names }) : t("Adds it to the library");
  }
  function renderNewSkills(body) {
    const list = ui.lib.newSkills;
    const rh = el("div", "row-head lib-newhead");
    rh.append(el("span", "label", t("Also in their repositories")), el("span", "grow"));
    if (list.length > 1) {
      const ids = list.map((n) => n.id);
      const ign = button(t("Ignore all"), "lib-updall", () => change("skills/ignore-new", { names: ids }, t("{n} skills set aside", { n: ids.length })));
      ign.title = t("A check for updates won't offer these again");
      const add = button(t("Add all"), "action lib-updall", async (e, b) => {
        b.classList.add("busy");
        b.textContent = t("Adding…");
        await change("skills/add-new", { names: ids }, t("{n} skills added", { n: ids.length }));
        b.classList.remove("busy");
        b.textContent = t("Add all");
      });
      add.title = t("Adds the {n} skills, each for the agents that have its repository's other skills", { n: ids.length });
      rh.append(ign, add);
    }
    body.append(rh);
    const box = el("div", "list lib-list lib-newskills");
    for (const n of list) box.append(newSkillRow(n));
    body.append(box);
  }

  function newSkillRow(n) {
    const row = el("div", "row lib-row lib-newskill");
    const who = el("div", "who");
    const name = el("div", "name", n.displayName || n.name);
    if (skillProblem(n)) name.append(frontmatterTag(n));
    who.append(name);
    const sub = el("div", "sub", skillProblem(n) || n.description || "");
    sub.title = skillProblem(n) || n.description || "";
    who.append(sub);
    const src = el("div", "lib-src");
    if (n.kind === "folder") {
      // a folder the user added skills from: shown where it is
      src.append(pathLink(n.id));
    } else if (n.kind === "git" && !/^https?:\/\//.test(n.id)) {
      // an SSH address (git@host:path) or a file:// one: no page to open
      const a = el("span", "lib-srclink", n.id);
      a.title = n.id;
      src.append(a);
    } else {
      const a = el("a", "lib-srclink", n.kind === "git" ? n.id.replace(/^https?:\/\//, "") : n.repo + "/" + n.path);
      a.href = n.id;
      a.onclick = (e) => { e.preventDefault(); e.stopPropagation(); browse(n.id); };
      src.append(a);
    }
    who.append(src);
    const have = el("div", "lib-have");
    // one find without its list of agents doesn't take the page down (#1217)
    const agents = n.agents || [];
    haveIcons(have, agents, "sameSkills");
    const ign = button(t("Ignore"), "", () => change("skills/ignore-new", { names: [n.id] }, t("{name} set aside", { name: n.name })));
    ign.title = t("A check for updates won't offer it again");
    const add = button(t("Add"), "action", async (e, b) => {
      b.classList.add("busy");
      await change("skills/add-new", { names: [n.id] }, t("{name} is in the library now", { name: n.name }));
      b.classList.remove("busy");
    });
    add.title = newAddTip(n);
    row.append(glyph(GLYPH.skills), who, have, ign, add);
    if (n.scan) withCheck((k) => k.pickTag(n.scan, name, row));
    return row;
  }
  let skillQuery = "";         // what the filter over the skills holds
  let skillTimer = 0;          // the filter's redraw, waiting for typing to pause
  const unfiltered = new Set(); // groups folded while filtering, till the filter changes
  let folds = {};              // group → true when folded, false when opened by hand
  try { folds = JSON.parse(localStorage.getItem("magpie.libSkillFolds") || "{}") || {}; } catch {}
  function saveFolds() { try { localStorage.setItem("magpie.libSkillFolds", JSON.stringify(folds)); } catch {} }
  const repoOf = (u) => (u || "").replace(/^https:\/\/github\.com\//, "").split("/").slice(0, 2).join("/");
  // the repository a skill came from, however it came in: magpie traces
  // one not installed from GitHub too (the skills CLI's lock, the git
  // checkout it's in), so a repository's skills are one group (White
  // Immortal on Discord). owner/repo on GitHub, host/path elsewhere.
  const skillRepo = (s) => s.repo || (s.kind === "github" ? repoOf(s.source) : s.origin ? repoOf(s.origin) : "");
  // a host's (with a path, or a site's kit of skills alone, #1862) or GitHub's
  const repoURL = (r) => (/^[^/]+\.[^/]+(\/|$)/.test(r) ? "https://" + r : "https://github.com/" + r);
  // A short display name, with the full repository identifying its group
  // and supplying its links, searches and updates (#8796)
  const repoLabel = (r) => /^[^/]+\.[^/]+\//.test(r) ? r.split("/").slice(1).slice(-2).join("/") : r;
  const MANY = 40;   // a group bigger than this starts folded, and so do its parts
  const SPLIT = 8;   // a group bigger than this is split by folder, or by name
  // Heights the rows have (library.css): a list's room is known without
  // drawing it, but for a row its tags make taller (rowSizes).
  const ROW_H = 51, SUB_H = 36;
  // and a skill off on this computer has its tag on a line of its own
  // under the name (Tao on Discord: its description and path were cut off)
  const HERE_H = 23;
  // and so has one that calls a skill of its repository its agents don't
  // get (skillCallsLine)
  const skillH = (s) => ROW_H + (s.offHere || callsLined(s) ? HERE_H : 0);

  // By source (the groups, as they always were) or one flat list of every
  // skill by name, A→Z or Z→A (#481)
  const SKILL_SORTS = () => [["source", t("By source")], ...NAME_SORTS];
  // the groups, and each skill's text to filter by, worked out once for
  // each answer from magpie and each pick
  let grouped = {}; // sort → { lib, groups }
  // bySource: the project picker's grouping, whatever sort the list has
  function skillGroups(bySource = false) {
    const pick = bySource ? "source" : sortOf("libSkills", SKILL_SORTS());
    if (grouped[pick]?.lib === ui.lib) return grouped[pick].groups;
    if (pick !== "source") {
      const skills = [...ui.lib.skills].sort(byName(pick));
      const g = { key: "flat", repo: "", skills, parts: null,
        text: new Map(skills.map((s) => [s, (s.name + " " + (s.note || "") + " " + (s.description || "") + " " + (s.bundle || "") + " " + skillRepo(s)).toLowerCase()])) };
      grouped[pick] = { lib: ui.lib, groups: [g] };
      return grouped[pick].groups;
    }
    // the user's own groups first, in the order made, each skill in its
    // group rather than its source's (#791)
    const mine = (ui.lib.skillGroups || []).map((u) => ({ key: "my:" + u.name, repo: "", mine: u.name, skills: [], names: u.skills }));
    const inMine = new Map();
    for (const g of mine) for (const n of g.names) inMine.set(n, g);
    const by = new Map();
    for (const s of ui.lib.skills) {
      const own = inMine.get(s.name);
      if (own) { own.skills.push(s); continue; }
      const repo = skillRepo(s);
      const key = repo ? "gh:" + repo.toLowerCase() : "local";
      let g = by.get(key);
      if (!g) by.set(key, (g = { key, repo, skills: [] }));
      g.skills.push(s);
    }
    // Installed from GitHub (in the Library's search, Install, or by CC
    // Switch) above, this computer's below (#1031, mintonight): a
    // repository traced for skills only found here, and a group of the
    // user's with any of those in it, are with On this computer. One
    // author's repositories above are one group, each a part when many
    // (oil-oil/oil-ui, oil-oil/oil-ppt…): skills.sh lists many authors'
    // skills a repository each.
    const online = (s) => s.kind === "github" || !!s.origin;
    const repos = [...by.values()].filter((g) => g.key !== "local");
    const up = repos.filter((g) => g.skills.some(online)), down = repos.filter((g) => !g.skills.some(online));
    const owners = new Map();
    for (const g of up) {
      if (/^[^/]+\.[^/]+\//.test(g.repo)) continue; // another git host's
      const o = g.repo.split("/")[0].toLowerCase();
      if (!owners.has(o)) owners.set(o, []);
      owners.get(o).push(g);
    }
    for (const [o, gs] of owners) {
      if (gs.length < 2) continue;
      const all = { key: "owner:" + o, repo: gs[0].repo.split("/")[0], owner: true, skills: gs.flatMap((g) => g.skills) };
      up.splice(up.indexOf(gs[0]), 1, all);
      for (const g of gs.slice(1)) up.splice(up.indexOf(g), 1);
    }
    const byRepo = (a, b) => a.repo.localeCompare(b.repo);
    const mineHere = (g) => !g.skills.every(online);
    const groups = [...mine.filter((g) => g.skills.length && !mineHere(g)), ...up.sort(byRepo),
      ...mine.filter((g) => g.skills.length && mineHere(g)), ...down.sort(byRepo), ...(by.has("local") ? [by.get("local")] : [])];
    for (const g of groups) {
      g.skills.sort((a, b) => a.name.localeCompare(b.name));
      g.text = new Map(g.skills.map((s) => [s, (s.name + " " + (s.note || "") + " " + (s.description || "") + " " + (s.bundle || "") + " " + (g.mine || (g.owner ? skillRepo(s) : g.repo))).toLowerCase()]));
      g.parts = g.mine ? null : partsOf(g);
    }
    grouped[pick] = { lib: ui.lib, groups };
    return groups;
  }

  // A big group's parts. A repository's: by the folder its skills sit in
  // there when they sit in more than one, else by the start their names
  // share ("gh-review", "gh-triage" → gh), a start three or more share
  // being a part and the rest one more. On this computer the start comes
  // first (#791, mintonight: lark-* among skills in two folders, or a few
  // lark-* among many, had no part of their own), since the folder there
  // is only where an installer put a skill, and the rest go by folder.
  // Nothing is fetched: it's all in where each skill came from.
  function partsOf(g) {
    if (g.skills.length <= SPLIT) return null;
    const split = (skills, keyOf) => {
      const m = new Map();
      for (const s of skills) {
        const k = keyOf(s);
        if (!m.has(k)) m.set(k, []);
        m.get(k).push(s);
      }
      return m.size > 1 ? m : null;
    };
    const folderIn = (s) => {
      if (s.kind === "github") {
        // …/tree/<ref>/<path to the folder>/<skill>
        const m = /^https:\/\/github\.com\/[^/]+\/[^/]+\/tree\/[^/]+\/(.+)$/.exec(s.source || "");
        return m ? m[1].split("/").slice(0, -1).join("/") : "";
      }
      if (s.kind === "git") {
        // GitLab's …/-/tree/<ref>/<path to the folder>/<skill>
        const m = /\/-\/tree\/[^/]+\/(.+)$/.exec(s.source || "");
        return m ? m[1].split("/").slice(0, -1).join("/") : "";
      }
      if (s.kind === "folder") return tilde((s.source || "").replace(/[\\/][^\\/]+[\\/]?$/, ""));
      return "";
    };
    const byStart = () => {
      const segs = (s) => s.name.toLowerCase().split(/[-_:.\s]+/).filter(Boolean);
      // a start every name has says nothing: the part after it does
      const all = g.skills.map(segs);
      let skip = 0;
      while (all.every((x) => x.length > skip + 1 && x[skip] === all[0][skip])) skip++;
      const lead = new Map();
      for (const x of all) if (x.length > skip + 1) lead.set(x[skip], (lead.get(x[skip]) || 0) + 1);
      return split(g.skills, (s) => { const x = segs(s); const k = x.length > skip + 1 ? x[skip] : ""; return lead.get(k) >= 3 ? k : ""; });
    };
    const label = (key, mono) => key || (mono ? (g.repo ? t("At the top of the repository") : t("Kept in the library")) : t("Others"));
    const order = (a, b) => (!a.key) - (!b.key) || a.mono - b.mono || a.key.localeCompare(b.key);
    // an author's: by repository
    if (g.owner) {
      return [...split(g.skills, (s) => skillRepo(s).toLowerCase())]
        .map(([key, skills]) => ({ key: "repo:" + key, skills, mono: true, label: skillRepo(skills[0]) })).sort(order);
    }
    if (g.repo) {
      // the folder in the repository is known of those installed from it
      // only: one traced to it goes by its name with the rest
      let m = g.skills.every((s) => s.kind === "github" || s.kind === "git") ? split(g.skills, folderIn) : null, mono = true;
      if (!m) { mono = false; m = byStart(); }
      if (!m) return null;
      return [...m].map(([key, skills]) => ({ key, skills, mono, label: label(key, mono) })).sort(order);
    }
    const starts = byStart();
    const named = starts ? [...starts].filter(([k]) => k) : [];
    const rest = starts ? starts.get("") || [] : g.skills;
    const folders = split(rest, folderIn);
    const parts = named.map(([key, skills]) => ({ key, skills, mono: false, label: key }));
    if (folders) for (const [key, skills] of folders) parts.push({ key: "dir:" + key, skills, mono: true, label: label(key, true) });
    else if (rest.length) parts.push({ key: "", skills: rest, mono: false, label: label("", false) });
    return parts.length > 1 ? parts.sort(order) : null;
  }

  function skillFilter(box, all) {
    const f = el("input", "lib-filter lib-skillq");
    f.type = "search";
    f.dataset.lib = "skillq";
    f.placeholder = t("Filter {n} skills…", { n: ui.lib.skills.length });
    f.spellcheck = false;
    f.autocomplete = "off";
    f.value = skillQuery;
    // what's typed is kept at once (a redraw of the page shows it), the
    // rows drawn again once typing pauses
    const redraw = () => { clearTimeout(skillTimer); unfiltered.clear(); if (box.isConnected) drawSkills(box, all); };
    f.oninput = () => { skillQuery = f.value; clearTimeout(skillTimer); skillTimer = setTimeout(redraw, 120); };
    f.onkeydown = (e) => {
      e.stopPropagation();
      if (e.key === "Escape" && f.value) { e.preventDefault(); f.value = ""; skillQuery = ""; redraw(); }
    };
    return f;
  }

  // One agent's skills (MetalHqa on X: every agent's in one list): the
  // library's it has, ticked or read itself (~/.agents/skills, or through
  // another's folder, as its chip is lit), and those only in its own
  // folder. The list narrows as the filter's does; nothing is given or
  // taken. Kept while the window is open, as the filter is.
  let skillAgent = "";
  // While the skill router is on, filter by whether a skill goes through it
  // (new_niu_ma on X): "" all, "routed" listed in it, "direct" kept out of it
  // (marked direct or manual-only, matching routable() in skill_router.go).
  let skillRoute = "";
  const skillDirect = (s) => s.router === "direct" || !!s.manual;
  const skillRouteMatch = (s) => !skillRoute || (skillRoute === "direct" ? skillDirect(s) : !skillDirect(s));
  const skillNarrowed = (q) => !!(q || skillAgent || skillRoute);
  const hasSkill = (s, id) => (s.agents || []).includes(id) || !!s.always?.includes(id)
    || (agentOf(id)?.skillsAlso || []).some((o) => (s.agents || []).includes(o));
  const foundHas = (f, id) => f.agents.includes(id) || !!f.copies?.includes(id);
  const foundShown = () => (skillAgent ? ui.lib.foundSkills.filter((f) => foundHas(f, skillAgent)) : ui.lib.foundSkills);
  // the agents' own skills by the library's skills' names (sameNameSkills):
  // the agent picked has its own, in its folder, given the library's or not
  const sameShown = () => (ui.lib.partial ? [] : (ui.lib.sameNameSkills || []).filter((f) => !skillAgent || f.agents.includes(skillAgent)));
  // the app's menu, each agent with its icon and how many it has, as
  // Sessions' agent menu is; the button says the agent picked
  function skillAgentPick(all) {
    const found = ui.lib.partial ? [] : ui.lib.foundSkills;
    const same = ui.lib.partial ? [] : ui.lib.sameNameSkills || [];
    // its own by a library skill's name counts once: as the library's when
    // that's ticked for it, as its own when not
    const n = (id) => ui.lib.skills.filter((s) => hasSkill(s, id)).length + found.filter((f) => foundHas(f, id)).length
      + same.filter((f) => f.agents.includes(id) && !ui.lib.skills.some((s) => s.name === f.name && hasSkill(s, id))).length;
    const agents = all.map((a) => ({ v: a.id, name: a.name, icon: a.icon, note: String(n(a.id)), literalName: true })).filter((o) => o.note !== "0" || o.v === skillAgent);
    const cur = agents.find((o) => o.v === skillAgent);
    const b = menuButton(cur ? cur.name : t("All agents"), "lib-skillagent" + (cur ? " set" : ""), () => {
      if (b.classList.contains("open")) return closeProtoMenu();
      const opts = [{ v: "", name: t("All agents"), note: String(ui.lib.skills.length + found.length), literalName: true }, ...agents];
      openProtoMenu(b, opts, skillAgent, (v) => { skillAgent = v; unfiltered.clear(); render(); }, "Agent", "lib-agentmenu");
      document.querySelectorAll(".lib-agentmenu .pm-item").forEach((it, i) => it.firstChild.after(opts[i].icon ? icon(opts[i].icon) : el("span", "ic")));
    });
    if (cur) b.prepend(icon(cur.icon));
    b.title = cur ? cur.name : "";
    b.hidden = agents.length < 2 && !cur;
    return b;
  }

  // What a group shows: its skills the filter matches, and whether it's
  // folded. While filtering a group is open unless folded since the filter
  // changed; else as the user last left it, or folded when there are many.
  function skillRoutePick() {
    const direct = ui.lib.skills.filter(skillDirect).length;
    const opts = [
      { v: "", name: t("All"), note: String(ui.lib.skills.length), literalName: true },
      { v: "routed", name: t("Through the router"), note: String(ui.lib.skills.length - direct), literalName: true },
      { v: "direct", name: t("Not through the router"), note: String(direct), literalName: true },
    ];
    const cur = skillRoute ? opts.find((o) => o.v === skillRoute) : null;
    const b = menuButton(cur ? cur.name : t("Skill router"), "lib-skillroute" + (cur ? " set" : ""), () => {
      if (b.classList.contains("open")) return closeProtoMenu();
      openProtoMenu(b, opts, skillRoute, (v) => { skillRoute = v; unfiltered.clear(); render(); }, "Skill router", "lib-routemenu");
    });
    b.title = cur ? cur.name : "";
    return b;
  }

  // the filter matches a skill's plugin too (#7280), and a plugin's tag
  // picked shows only what it brought
  const skillHits = (g, q) => {
    const b = bundleOnly.skills, a = skillAgent, r = skillRoute;
    return q || b || a || r ? g.skills.filter((s) => {
      const full = a || r ? skillNamed(s.name) || s : s;
      return (!b || s.bundle === b) && (!a || hasSkill(full, a)) && (!r || skillRouteMatch(full)) && (!q || g.text.get(s).includes(q));
    }) : g.skills;
  };
  const groupFolded = (g, q) => (q ? unfiltered.has(g.key) : folds[g.key] ?? ui.lib.skills.length > MANY);

  let foldAllBtn = null;
  function foldAllButton(box, all) {
    const b = button("", "lib-updall lib-foldall", () => {
      const q = skillQuery.trim().toLowerCase(), narrow = skillNarrowed(q);
      const shown = skillGroups().filter((g) => skillHits(g, q).length);
      if (shown.length < 2) return;
      const fold = shown.some((g) => !groupFolded(g, narrow));
      for (const g of shown) {
        if (narrow) { if (fold) unfiltered.add(g.key); else unfiltered.delete(g.key); }
        else folds[g.key] = fold;
      }
      if (!narrow) saveFolds();
      if (box.isConnected) drawSkills(box, all);
    });
    b.hidden = true; // till the list is drawn, which says
    foldAllBtn = b;
    return b;
  }
  // the button as the groups drawn are: hidden with one group or none
  function paintFoldAll(shown, q) {
    const b = foldAllBtn;
    if (!b) return;
    b.hidden = shown.length < 2;
    const fold = shown.some((g) => !groupFolded(g, q));
    b.textContent = fold ? t("Collapse all") : t("Expand all");
    b.title = q ? (fold ? t("Fold every group that matches the filter") : t("Open every group that matches the filter"))
      : fold ? t("Fold every group") : t("Open every group");
  }

  // ---------- a long list, drawn near the view first ----------

  // A list of items of known heights ({ key, h, make }) drawn in two goes:
  // the rows near the page's view at once, with room kept above and below
  // for the rest, and then the rest while the page is idle, a few rows at
  // a time, each kept once drawn. A scroll builds nothing and takes nothing
  // away, so it only paints what's there — unless it outruns the filling,
  // when what's left is drawn at once rather than a view a frame. A row
  // still wanted after a change (a filter, a fold) is kept as it is.
  const lists = new Set();
  // A skill with three lines of tags or more is taller than its list
  // counted on: the list counts again (fit), and the next one drawn starts
  // from what each row came to, by its key.
  const tall = new Map();
  const rowSizes = new ResizeObserver((entries) => { for (const e of entries) e.target._fit(e.contentRect.height); });
  let listFrame = 0;
  function syncLists() {
    cancelAnimationFrame(listFrame);
    listFrame = 0;
    if (ui.page.hidden) return;
    let vp = null;
    for (const w of lists) {
      if (!w.el.isConnected) { if (w.shown) { lists.delete(w); rowSizes.unobserve(w.el); } continue; } // its page is gone; one drawn again comes back
      if (!w.full()) w.sync(vp ||= ui.page.getBoundingClientRect());
    }
  }
  const queueLists = () => { if (!listFrame) listFrame = requestAnimationFrame(syncLists); };
  // and while the page scrolls, its lists say so (library.css, .scrolling)
  let still = 0;
  const settled = () => { still = 0; for (const w of lists) w.el.classList.remove("scrolling"); };
  let sizing = 0;
  function listScroll() {
    queueLists();
    if (!still) for (const w of lists) w.el.classList.add("scrolling");
    clearTimeout(still);
    still = setTimeout(settled, 150);
  }
  // Thousands of chips sliding on every resize took most of each frame in WebKit.
  function listResize() {
    queueLists();
    if (!sizing) ui.page.classList.add("lib-resizing");
    clearTimeout(sizing);
    sizing = setTimeout(() => { sizing = 0; ui.page.classList.remove("lib-resizing"); }, 600);
  }

  function enter() {
    ui.page.addEventListener("scroll", listScroll, { passive: true });
    window.addEventListener("resize", listResize);
    for (const w of lists) rowSizes.observe(w.el);
    if (filling.size && !fillTask) fillTask = idle(fillSome);
    syncLists();
  }
  function leave() {
    ui.page.removeEventListener("scroll", listScroll);
    window.removeEventListener("resize", listResize);
    rowSizes.disconnect();
    clearTimeout(sizing);
    clearTimeout(still);
    settled();
    ui.page.classList.remove("lib-resizing");
    cancelAnimationFrame(listFrame);
    if (fillTask) (window.cancelIdleCallback || clearTimeout)(fillTask);
    fillTask = listFrame = sizing = 0;
  }

  // The filling: one list's next few rows per idle moment, the lists in turn.
  const FILL = 20;
  const filling = new Set();
  let fillTask = 0;
  const idle = window.requestIdleCallback
    ? (f) => requestIdleCallback(f, { timeout: 200 })
    : (f) => setTimeout(f, 24);
  function queueFill(w) {
    filling.add(w);
    if (!ui.page.hidden && !fillTask) fillTask = idle(fillSome);
  }
  function fillSome() {
    fillTask = 0;
    for (const w of filling) {
      if (!w.el.isConnected || w.full()) { filling.delete(w); continue; }
      w.grow(FILL);
      if (w.full()) filling.delete(w);
      break;
    }
    if (filling.size) fillTask = idle(fillSome);
  }

  function windowed() {
    const box = el("div", "lib-vl");
    const above = el("div", "lib-vpad"), below = el("div", "lib-vpad");
    box.append(above, below);
    let items = [], tops = [0], from = 0, to = 0;
    let live = new Map(); // key → its row, for the items from…to
    // placed: drawn where the view is since the items were set. A list set
    // before its page was in the window (render) has only its first rows,
    // and its first look at the view is a placing, not a scroll that
    // outran the filling: taken for one, it drew every row at once, all
    // 150 skills before the tab's first frame (gandli on X)
    let placed = false;
    const w = { el: box, shown: false };
    // the first item whose bottom is below y
    const at = (y) => {
      let lo = 0, hi = items.length;
      while (lo < hi) { const mid = (lo + hi) >> 1; if (tops[mid + 1] > y) hi = mid; else lo = mid + 1; }
      return lo;
    };
    const node = (i) => {
      const it = items[i];
      let n = live.get(it.key);
      if (!n) n = it.make();
      n.classList.toggle("first", i === 0);
      return n;
    };
    const pads = () => {
      above.style.height = tops[from] + "px";
      below.style.height = tops[items.length] - tops[to] + "px";
    };
    // draw items a…b around those drawn (a ≤ from, b ≥ to), or afresh,
    // keeping the rows of those already drawn
    function show(a, b, fresh) {
      if (!fresh && a === from && b === to) return;
      if (!fresh && a <= from && b >= to && from < to) {
        if (a < from) {
          const f = document.createDocumentFragment();
          const made = [];
          for (let i = a; i < from; i++) { const n = node(i); made.push([items[i].key, n]); f.append(n); }
          above.after(f);
          for (const [k, n] of made) live.set(k, n);
        }
        if (b > to) {
          const f = document.createDocumentFragment();
          for (let i = to; i < b; i++) { const n = node(i); live.set(items[i].key, n); f.append(n); }
          below.before(f);
        }
      } else {
        const next = new Map(), rows = [];
        for (let i = a; i < b; i++) { const n = node(i); next.set(items[i].key, n); rows.push(n); }
        for (const [k, n] of live) if (next.get(k) !== n) n.remove();
        live = next;
        // rows kept stay where they are; the others go in between them
        let prev = above;
        for (const n of rows) {
          if (prev.nextSibling !== n) prev.after(n);
          prev = n;
        }
      }
      from = a; to = b;
      pads();
    }
    w.full = () => from === 0 && to === items.length;
    // n more rows, below what's drawn first, then above it
    w.grow = (n) => {
      const b = Math.min(items.length, to + n);
      show(Math.max(0, from - (n - (b - to))), b);
    };
    const count = () => {
      tops = [0];
      for (const it of items) tops.push(tops[tops.length - 1] + it.h);
    };
    // the box came to h, not what was counted: each row drawn is counted
    // as it is, and what those above the first one wholly in view grew by
    // is scrolled past, so what is being read stays where it is
    box._fit = (h) => {
      if (!h || Math.abs(h - tops[items.length]) < .5) return;
      const k = box.getBoundingClientRect().height / h, edge = ui.page.getBoundingClientRect().top - 1;
      let grown = 0, past = 0;
      for (let i = from; i < to; i++) {
        const it = items[i], n = live.get(it.key), was = it.h;
        it.h = parseFloat(getComputedStyle(n).height) || was;
        if (it.h === was) continue;
        tall.set(it.key, it.h);
        const top = n.getBoundingClientRect().top - grown * k;
        grown += it.h - was;
        if (top < edge) past = grown;
      }
      count();
      if (past) { ui.page.scrollTop += past; readerLeaves(ui.page); }
    };
    w.set = (next) => {
      items = next;
      for (const it of items) it.h = tall.get(it.key) ?? it.h;
      count();
      // placed, what's near the view; until then the first rows, enough for one
      placed = false;
      if (box.isConnected && !ui.page.hidden) w.sync(ui.page.getBoundingClientRect(), true);
      else show(0, Math.min(items.length, 12), true);
      if (!w.full()) queueFill(w);
    };
    w.sync = (vp, fresh) => {
      w.shown = true;
      enlist();
      const r = box.getBoundingClientRect();
      const total = tops[items.length];
      if (!total) { show(0, 0, fresh); return; }
      const k = r.height ? r.height / total : 1; // the page may be zoomed
      const view = vp.height / k;
      const top = (vp.top - r.top) / k, bottom = (vp.bottom - r.top) / k;
      // the rows in view and half a view about it
      const a = top - view / 2 > total ? items.length : at(Math.max(0, top - view / 2));
      const b = bottom + view / 2 < 0 ? 0 : Math.min(items.length, at(bottom + view / 2) + 1);
      if (fresh || !placed) { placed = true; show(a, Math.max(a, b), true); return; }
      // a scroll past what's filled in: the rest, now
      if (from === to || (a < b && (a < from || b > to))) show(0, items.length, from === to);
    };
    const enlist = () => {
      if (lists.has(w)) return;
      lists.add(w);
      if (!ui.page.hidden) rowSizes.observe(box);
    };
    enlist();
    return w;
  }

  // The skills' lists as last drawn into a box: a group's list keeps its
  // rows through a filter or a fold, and draws only those it hasn't.
  let drawn = null; // { box, lists: Map group → window }
  function drawSkills(box, all) {
    // every hand on the page as wide as the widest a row can have, every
    // agent shown and none behind +n: All, and the chips' end, sit at one x
    // down the list, a heading's and a part's too (YujunT46308 on X: each
    // row's All at another x, the headings' further left). A row's hand
    // is its agents and the gone ones it still names, profiles as one chip.
    const every = withGone(all, ui.lib.skills.flatMap((s) => s.agents || []), "skills");
    box._handCols = handOf(every, profileFamilies(every)).length;
    box.style.setProperty("--lib-hand-cols", box._handCols);
    box.classList.toggle("picking", !!ui.picking);
    const groups = skillGroups();
    const q = skillQuery.trim().toLowerCase(), narrow = skillNarrowed(q);
    if (drawn?.box !== box) drawn = { box, lists: new Map() };
    const hitsOf = (g) => skillHits(g, q);
    const cards = [];
    const single = groups.length === 1;
    const redraw = () => { drawSkills(box, all); };
    const shown = [];
    for (const g of groups) {
      const hits = hitsOf(g);
      if (!hits.length) continue;
      if (!single) shown.push(g);
      const folded = !single && groupFolded(g, narrow);
      let w = drawn.lists.get(g.key);
      if (!folded) {
        if (!w) drawn.lists.set(g.key, (w = windowed()));
        w.el.classList.toggle("parted", !!g.parts);
        w.el.classList.toggle("has-logo", hits.some((s) => !!s.icon));
        w.set(groupItems(g, hits, all, narrow, redraw));
      }
      // from one place only: its list with no heading over it
      if (single) {
        const card = el("div", "list lib-list lib-vcard");
        w.el.classList.add("bare");
        card.append(w.el);
        cards.push(card);
      } else cards.push(groupCard(g, hits, all, folded, narrow, w, redraw));
    }
    if (!cards.length) {
      const msg = q ? t("No skill matches “{q}”.", { q: skillQuery.trim() })
        : skillAgent && skillRoute ? t("No skill matches the current filter.")
        : skillRoute === "direct" ? t("No skill is kept out of the router.")
        : skillRoute === "routed" ? t("No skill goes through the router.")
        : t("{agent} has none of the library's skills.", { agent: nameOf(skillAgent) });
      cards.push(el("div", "list lib-none", msg));
    }
    box.replaceChildren(...cards);
    paintFoldAll(shown, narrow);
    if (box.isConnected) { syncLists(); if (ui.picking) syncPicks(); } // the bar's All counts what the filter shows
  }

  // A group's list: its skills, or its parts, each a heading over its own.
  function groupItems(g, hits, all, filtering, redraw) {
    const row = (s) => ({ key: "s\n" + s.name, h: skillH(skillNamed(s.name) || s), make: () => skillRow(skillNamed(s.name) || s, all) });
    if (!g.parts) return hits.map(row);
    const hit = hits.length === g.skills.length ? null : new Set(hits);
    const items = [];
    for (const p of g.parts) {
      const ph = hit ? p.skills.filter((s) => hit.has(s)) : p.skills;
      if (!ph.length) continue;
      const fk = g.key + "\n" + p.key;
      const folded = filtering ? unfiltered.has(fk) : folds[fk] ?? g.skills.length > MANY;
      items.push({ key: ["p", p.key, folded, filtering, ph.length].join("\n"), h: SUB_H, make: () => partHead(g, p, ph, folded, filtering, fk, redraw, all) });
      if (!folded) for (const s of ph) items.push(row(s));
    }
    return items;
  }

  function partHead(g, p, hits, folded, filtering, fk, redraw, all) {
    const head = el("div", "row lib-row click lib-subhead" + (folded ? "" : " open"));
    const chev = el("span", "chev");
    chev.append(svg(CHEV_R, 10, 1.7));
    const n = p.skills.length;
    if (ui.picking) head.append(pickAll(hits));
    head.append(chev, el("span", "name" + (p.mono && p.key ? " mono" : ""), p.label),
      el("span", "sub", filtering && hits.length !== n ? t("{n} of {total}", { n: hits.length, total: n }) : String(n)));
    // a dot when GitHub changed some of its skills
    const stale = p.skills.filter((s) => s.check?.status === "update" && !isGone(s)).length;
    if (stale) {
      const dot = el("span", "lib-dot");
      dot.title = stale === 1 ? t("1 skill has an update") : t("{n} skills have updates", { n: stale });
      head.append(dot);
    }
    // its skills on or off for an agent at once, as a group's are (#791)
    head.append(el("span", "grow"));
    // a part's skills removed together, as its group's are; ahead of the
    // chips, as a row's buttons are, so the chips end where the rows' do
    const acts = el("div", "lib-rowacts");
    acts.append(removeGroupButton(hits, (g.mine || repoLabel(g.repo) || t("On this computer")) + " › " + p.label));
    head.append(acts);
    if (all.length) {
      const live = p.skills.map((s) => skillNamed(s.name) || s);
      head.append(groupChips(live, all, null));
    }
    head.title = folded ? t("Show its skills") : t("Hide its skills");
    // a click draws it anew, and the first part's only neighbour above is
    // the list's empty pad: the page held the next part's heading, pushed
    // down by the rows opened, and scrolled the clicked one away
    // (jinpwng on X). Held is its list instead, whose top doesn't move.
    head.dataset.unrolls = "";
    head.onclick = () => {
      if (filtering) { if (folded) unfiltered.delete(fk); else unfiltered.add(fk); }
      else { folds[fk] = !folded; saveFolds(); }
      redraw();
    };
    return head;
  }

  function groupCard(g, hits, all, folded, filtering, w, redraw) {
    const card = el("div", "list lib-card lib-group");
    card.dataset.group = g.key;
    const head = el("div", "row lib-row click lib-grouphead" + (folded ? "" : " open"));
    const who = el("div", "who");
    const title = g.mine || repoLabel(g.repo) || t("On this computer");
    const name = el("div", "name" + (g.repo ? " mono" : ""), title);
    who.append(name);
    const n = g.skills.length;
    const sub = el("div", "sub", filtering && hits.length !== n ? t("{n} of {total} skills", { n: hits.length, total: n })
      : n === 1 ? t("1 skill") : t("{n} skills", { n }));
    // those kept in ~/.agents/skills, which some agents read themselves:
    // said on the heading, before its chips are clicked (#1862)
    const shared = g.skills.filter((s) => all.some((a) => s.always?.includes(a.id)));
    if (shared.length) {
      const readers = all.filter((a) => shared.some((s) => s.always.includes(a.id))).map((a) => a.name).join(", ");
      const note = el("span", "lib-itself", " · " + t("{n} in ~/.agents/skills", { n: shared.length }));
      sub.title = t("{agents} read ~/.agents/skills themselves: they have these {n} whatever is ticked here, and turning the group off for them leaves those on", { agents: readers, n: shared.length });
      sub.append(note);
    }
    who.append(sub);
    const tags = el("div", "lib-tags");
    // one changed here is updated from its own row, which asks first (#1449)
    const stale = g.skills.filter(updatesPlainly);
    const gone = g.skills.filter((s) => isGone(skillNamed(s.name) || s));
    if (gone.length) tags.append(cleanUpButton(gone.map((s) => skillNamed(s.name) || s)));
    // every update in this group alone: the bar's Update {n} above is the
    // same button, so the heading doesn't say it twice (jtbbtnt54249 on X)
    const barSame = stale.length === ui.lib.skills.filter(updatesPlainly).length;
    if (stale.length && !barSame) {
      const u = button(t("Update {n}", { n: stale.length }), "action lib-updall", async (e, b) => {
        b.classList.add("busy");
        b.textContent = t("Updating…");
        await updateAllSkills(stale.map((s) => s.name));
      });
      u.title = stale.length === 1 ? t("Fetch {name} from GitHub again", { name: stale[0].name }) : t("Fetch the {n} skills GitHub changed again", { n: stale.length });
      tags.append(u);
    }
    const have = groupChips(g.skills, all, title);
    const acts = el("div", "lib-rowacts");
    // a group of the user's is renamed in place, or let go: its skills go
    // back to their sources' groups, and stay in the library as they are
    if (g.mine) {
      const rn = button(t("Rename"), "lib-updall lib-grouprename", () => renameGroup(g, name));
      rn.title = t("Rename this group");
      const un = button(t("Ungroup"), "lib-updall lib-ungroup", () => ungroup(g.mine, null));
      un.title = t("Let this group go: its skills go back to where they came from, and stay as they are");
      tags.append(rn, un);
    }
    if (g.repo) {
      const o = button("", "lib-icon", () => browse(repoURL(g.repo)));
      o.append(svg(GLYPH.out, 13, 1.4));
      o.title = repoURL(g.repo).startsWith("https://github.com/") ? t("Open {repo} on GitHub", { repo: g.repo }) : t("Open {repo}", { repo: g.repo });
      acts.append(o);
    }
    // every skill of the group at once, through the same sheet and
    // removal as Select's Remove… (rigentei on X: one row's trash at a
    // time, or Remove all); filtering, only those the filter shows
    acts.append(removeGroupButton(hits, title));
    const chev = el("span", "chev");
    chev.append(svg(CHEV_R, 11, 1.7));
    const pic = g.repo ? mark(g.skills.find((s) => s.icon)?.icon, GLYPH.skill, title) : glyph(g.mine ? GLYPH.skill : GLYPH.folder);
    if (ui.picking) head.append(pickAll(hits));
    // its buttons ahead of the chips, as a row's are: the chips end over
    // the rows' (library.css keeps the chevron's room at a row's end)
    head.append(pic, who, tags, acts, have, chev);
    head.title = folded ? t("Show its skills") : t("Hide its skills");
    head.onclick = () => {
      if (filtering) { if (folded) unfiltered.delete(g.key); else unfiltered.add(g.key); }
      else { folds[g.key] = !folded; saveFolds(); }
      redraw();
    };
    card.append(head);
    if (!folded) card.append(w.el);
    return card;
  }

  // the skills the filter shows, in every group, folded or not
  function shownSkills() {
    const q = skillQuery.trim().toLowerCase();
    return skillGroups().flatMap((g) => skillHits(g, q));
  }

  // the library's skills in the order they are drawn, in the groups and
  // parts open now: the list draws only the rows in sight (windowed)
  function skillOrder() {
    const groups = skillGroups(), q = skillQuery.trim().toLowerCase(), narrow = skillNarrowed(q), single = groups.length === 1, out = [];
    for (const g of groups) {
      const hits = skillHits(g, q);
      if (!hits.length || (!single && groupFolded(g, narrow))) continue;
      for (const it of groupItems(g, hits, [], narrow, null)) if (it.key.startsWith("s\n")) out.push(it.key.slice(2));
    }
    return out;
  }

  // The bar asking a group's name for the skills picked: a new group's, or
  // one there is, which they join. Enter makes it, Escape goes back.
  function nameBar(bar, skills) {
    bar.classList.add("naming");
    const f = el("input", "lib-filter lib-groupname");
    f.placeholder = t("Group name");
    f.spellcheck = false;
    f.autocomplete = "off";
    const have = (ui.lib.skillGroups || []).map((u) => u.name);
    const go = button(t("Group"), "action lib-updall lib-groupgo", () => makeGroup(f.value, skills));
    const sync = () => {
      const v = f.value.trim();
      go.disabled = !v;
      go.textContent = have.includes(v) ? t("Add to {name}", { name: v }) : t("Group");
    };
    f.oninput = sync;
    f.onkeydown = (e) => {
      e.stopPropagation();
      if (e.key === "Enter" && f.value.trim()) { e.preventDefault(); makeGroup(f.value, skills); }
      if (e.key === "Escape") { e.preventDefault(); ui.naming = false; syncPicks(); }
    };
    sync();
    const back = button(t("Cancel"), "lib-updall lib-groupcancel", () => { ui.naming = false; syncPicks(); });
    bar.append(el("span", "lib-pickn", skills.length === 1 ? t("Group 1 skill as") : t("Group {n} skills as", { n: skills.length })), f);
    // a group there is, to put them in with a click
    for (const h of have.slice(0, 4)) {
      const b = button(h, "lib-updall lib-groupto", () => makeGroup(h, skills));
      b.title = t("Add them to {name}", { name: h });
      bar.append(b);
    }
    bar.append(el("span", "grow"), back, go);
    requestAnimationFrame(() => f.focus({ preventScroll: true }));
    return bar;
  }

  async function makeGroup(name, skills) {
    name = name.trim();
    if (!name) return;
    try {
      const v = await api("library/skills/group", { name, names: skills.map((s) => s.name) });
      take(v);
      folds["my:" + name] = false; // a group just made is shown open
      saveFolds();
      ui.picking = "";
      ui.naming = false;
      picked.clear();
      report(v.result, skills.length === 1 ? t("{skill} is in {name}", { skill: skills[0].name, name }) : t("{n} skills are in {name}", { n: skills.length, name }));
    } catch (e) {
      status(e.message, "err", 6000);
    }
    render();
  }

  // a group of the user's let go, or only the skills named out of it
  async function ungroup(name, names) {
    try {
      const v = await api("library/skills/ungroup", { name, names: names || [] });
      take(v);
      if (names) for (const n of names) picked.delete(n);
      report(v.result, names ? t("{n} skills are out of {name}", { n: names.length, name }) : t("{name} is no longer a group", { name }));
    } catch (e) {
      status(e.message, "err", 6000);
    }
    render();
  }

  // a group's name, made a box to type its new one in
  function renameGroup(g, name) {
    const f = el("input", "lib-filter lib-grouprename-in");
    f.value = g.mine;
    f.spellcheck = false;
    f.autocomplete = "off";
    let done = false;
    const save = async () => {
      if (done) return;
      done = true;
      const to = f.value.trim();
      if (!to || to === g.mine) { render(); return; }
      try {
        const v = await api("library/skills/group", { old: g.mine, name: to, names: [] });
        take(v);
        if (g.key in folds) { folds["my:" + to] = folds[g.key]; delete folds[g.key]; saveFolds(); }
        report(v.result, t("{old} is now {name}", { old: g.mine, name: to }));
      } catch (e) {
        status(e.message, "err", 6000);
      }
      render();
    };
    f.onclick = (e) => e.stopPropagation();
    f.onkeydown = (e) => {
      e.stopPropagation();
      if (e.key === "Enter") { e.preventDefault(); save(); }
      if (e.key === "Escape") { e.preventDefault(); done = true; render(); }
    };
    f.onblur = save;
    name.replaceWith(f);
    f.focus({ preventScroll: true });
    f.select();
  }
  // An open project's card lists the skills it has, not every library
  // skill as though each were in it (POM_JUMPING on X): its menu picks
  // which go in. A row whose chips are switched off stays till the card is
  // closed, so it doesn't vanish under the pointer.
  const projectShown = new Map(); // project dir → the skills its open card lists
  const projectAgents = () => projectTwinned(shownAgents().filter((a) => a.projectSkills), "sameSkills", "projectSkills");

  // A project's own skill in the skill check: `npx skills add` without -g
  // puts one here (Hexguu on X)
  const ownCheckKey = (p, r) => p.dir + "/" + r.path;
  const ownCheck = (p, r) => ({ key: ownCheckKey(p, r), name: r.name, path: p.dir, rel: r.path });

  // What the project's own files already give agents, apart from what magpie
  // placed (#7245): read-only rows under a heading, no chips, nothing here
  // changes or takes them away. A skill there stays the project's: magpie
  // never raises one to every project by itself, also when several projects
  // have it, and Use everywhere is the user's own, on that one skill
  // (jasonidae on X), linking the project's folder into the library for the
  // agents that read it. One the library has by that name has none.
  // Take over makes it the library's for this project alone: its folder
  // moves into the library and magpie places it back, for the agents here
  // that read that folder in a project (projects/skill-adopt). Offered also
  // where the library has the very same files by its name (r.library
  // "same"), whose own then takes its place; never on another's.
  function projectOwn(p, key, card) {
    const rows = p.own?.[key] || [];
    if (!rows.length) return card;
    const box = el("div", "lib-projown");
    box.append(el("div", "lib-projownhead", t("Project's own")));
    for (const r of rows) {
      const row = el("div", "row lib-row lib-projskill lib-projownrow");
      const w = el("div", "who");
      const nm = el("div", "name mono", r.name);
      if (key === "skills") withCheck((c) => c.found.rowTag(ownCheckKey(p, r), ui.lib, nm, () => openFoundCheck(r.name, [ownCheck(p, r)])));
      w.append(nm);
      const line = [r.event, r.path].filter(Boolean).join(" · ");
      const sub = el("div", "sub mono", line);
      sub.title = r.description || line;
      w.append(sub);
      row.append(glyph(GLYPH.folder), w);
      const folder = key === "skills" ? r.path.slice(0, r.path.lastIndexOf("/")) : "";
      const readers = folder ? projectAgents().filter((a) => a.projectSkills === folder && !a.gone) : [];
      if (readers.length) row.dataset.path = r.path;
      if (r.library !== "other" && readers.some((a) => !projectSkillBlocked(p, a))) row.append(button(t("Take over"), "lib-btn", () => change("projects/skill-adopt", { dir: p.dir, path: r.path }, t("{name} is MegaPie's now, used in this project only", { name: r.name }))));
      if (readers.length && !(ui.lib.skills || []).some((s) => s.name === r.name)) row.append(button(t("Use everywhere"), "lib-btn", () => change("projects/skill-everywhere", { dir: p.dir, path: r.path }, t("{name} is in the library now", { name: r.name }))));
      box.append(row);
    }
    card.append(box);
    return card;
  }

  // The open card's menu of the library's skills, those in the project
  // ticked. One ticked goes to the agents the project's skills are for
  // already, or, in a project with none yet, to every agent here that
  // reads a project's skills; its chips change that after. One unticked is
  // taken out of the project. The rest keep their agents.
  function projectSkillExcluded(p, s) {
    return p.skillsOff?.[s.name]?.some((id) => s.agents?.includes(id));
  }

  // the agents a skill put in a project goes to: those its skills are for
  // already, or, in a project with none yet, every agent here that reads a
  // project's skills (dsh's left out where it reads them further up)
  function projectSkillAgents(p, all = projectAgents()) {
    const available = all.filter((a) => !projectSkillBlocked(p, a));
    const ids = new Set(available.map((a) => a.id));
    const used = [...new Set(Object.values(p.skills || {}).flat())].filter((id) => ids.has(id));
    return used.length ? used : chosenOf(available.filter((a) => !a.gone)).map((a) => a.id);
  }

  // Where an install puts its skills (Kxsg79bEYFP4 on X): the agents
  // themselves, or one project, as its card's Skills menu would, the chips
  // then the agents that read a project's skills. Only there with a
  // project to pick. s is the sheet's { dir, agents }; redraw draws it
  // again once the place changed.
  const installProject = (s) => (s.dir && (ui.lib.projects || []).find((p) => p.dir === s.dir && !p.missing)) || null;
  const installAgents = (s) => { const p = installProject(s); return p ? projectAgents().filter((a) => !projectSkillBlocked(p, a)) : skillAgents(); };
  const installBody = (s, body) => (installProject(s) ? { ...body, dir: s.dir } : body);
  const installedSay = (s, n) => {
    const p = installProject(s);
    if (!p) return n === 1 ? t("1 skill installed") : t("{n} skills installed", { n });
    return n === 1 ? t("1 skill installed in {name}", { name: p.name }) : t("{n} skills installed in {name}", { n, name: p.name });
  };
  function installWhere(s, redraw) {
    const shown = (ui.lib.projects || []).filter((p) => !p.missing);
    if (!shown.length) return null;
    const p = installProject(s);
    const b = menuButton(p ? p.name : t("Agents"), "lib-installwhere", () => {
      const opts = [{ v: "", name: t("Agents"), literalName: true, note: "" },
        ...shown.map((x) => ({ v: x.dir, name: x.name, literalName: true, note: tilde(x.dir) }))];
      openProtoMenu(b, opts, installProject(s)?.dir || "", (v) => {
        const to = v ? shown.find((x) => x.dir === v) : null;
        if ((to?.dir || "") === (installProject(s)?.dir || "")) return;
        s.dir = to?.dir || "";
        s.agents = to ? projectSkillAgents(to) : chosenOf(skillAgents()).map((a) => a.id);
        redraw();
      }, "Install to");
    });
    b.setAttribute("aria-expanded", "false");
    b.title = t("Install for the agents themselves, or into one project");
    return b;
  }

  function projectSkillsPick(p, all, after) {
    const b = menuButton(t("Skills"), "lib-projpick", () => {
      p = ui.lib.projects.find((x) => x.dir === p.dir) || p;
      // a skill from the Library is ticked while on in the project for
      // an agent that can have it turned off here; unticking turns it off
      const offIds = all.filter((a) => a.projectSkillOff).map((a) => a.id);
      const global = (s) => (s.agents || []).filter((id) => offIds.includes(id) && !routedOff(agentOf(id) || { name: id }, s));
      const inherited = (s) => !p.skills[s.name]?.length && global(s).some((id) => !(p.skillsOff?.[s.name] || []).includes(id));
      const now = ui.lib.skills.filter((s) => p.skills[s.name]?.length || p.problems?.[s.name] || inherited(s)).map((s) => s.name);
      // by source, as the Library lists them, a heading ticking its group
      const gs = skillGroups(true);
      const opts = gs.length < 2 ? ui.lib.skills.map((s) => ({ v: s.name, name: s.name, literalName: true, note: "" }))
        : gs.flatMap((g) => {
          const title = g.mine || repoLabel(g.repo) || t("On this computer");
          return [{ v: "\x00" + g.key, group: g.skills.map((s) => s.name), name: title, literalName: true, note: "", find: g.repo },
            ...g.skills.map((s) => ({ v: s.name, name: s.name, literalName: true, note: "", find: g.repo || title }))];
        });
      openProtoMenu(b, opts, now, async (next) => {
        const byName = (n) => ui.lib.skills.find((s) => s.name === n);
        let adds = next.filter((n) => !now.includes(n)), outs = now.filter((n) => !next.includes(n));
        // from the Library: on and off in the project, not the project's own
        const back = adds.filter((n) => projectSkillExcluded(p, byName(n)));
        const offs = outs.filter((n) => inherited(byName(n)));
        adds = adds.filter((n) => !back.includes(n));
        outs = outs.filter((n) => !offs.includes(n));
        if (back.length) {
          for (const n of back) projectShown.get(p.dir)?.delete(n);
          await change("projects/skill-off", { dir: p.dir, names: back, agents: [] }, t("{item} is back on in {name}", { item: back.join(", "), name: p.name }));
        }
        if (offs.length) {
          const ids = [...new Set(offs.flatMap((n) => global(byName(n))))];
          await change("projects/skill-off", { dir: p.dir, names: offs, agents: ids }, t("{item} is off in {name} for {agents}", { item: offs.join(", "), name: p.name, agents: ids.map(nameOf).join(", ") }));
        }
        const agents = projectSkillAgents(p, all);
        const names = (xs) => xs.join(", ");
        if (adds.length && agents.length) {
          await change("projects/skills", { dir: p.dir, names: adds, agents }, adds.length === 1
            ? t("{skill} is in {name} for {agents}", { skill: adds[0], name: p.name, agents: agents.map(nameOf).join(", ") })
            : t("{skills} are in {name} for {agents}", { skills: names(adds), name: p.name, agents: agents.map(nameOf).join(", ") }));
        }
        if (outs.length) {
          const shown = projectShown.get(p.dir);
          for (const n of outs) shown?.delete(n);
          await change("projects/skills", { dir: p.dir, names: outs, agents: [] }, outs.length === 1
            ? t("{skill} is out of {name}", { skill: outs[0], name: p.name })
            : t("{skills} are out of {name}", { skills: names(outs), name: p.name }));
        }
        after?.();
      }, "Pick the skills it gets", "", "right", false, ui.lib.skills.length > 8 ? "Find a skill" : "");
    });
    b.setAttribute("aria-expanded", "false");
    if (!ui.lib.skills.length || !all.length) b.disabled = true;
    return b;
  }

  function projectSkillText(p, s) {
    const w = el("div", "who");
    const n = el("div", "name", s.name);
    const problem = p.problems?.[s.name];
    if (problem) n.append(tag(t("Not placed"), "warn", problem));
    else if (skillProblem(s)) n.append(frontmatterTag(s));
    w.append(n);
    const sub = el("div", "sub", problem || skillProblem(s));
    sub.title = sub.textContent;
    w.append(sub.textContent ? sub : aboutSub(sub, s));
    return w;
  }

  function projectSkillChips(p, s, all) {
    const on = p.skills[s.name] || [];
    const via = (a) => { const o = on.find((id) => agentOf(id)?.projectSkills === a.projectSkills); return o ? nameOf(o) : ""; };
    const blocked = (a) => (s.agents || []).includes(a.id) && !s.hidden ? "" : projectSkillBlocked(p, a);
    return projectSkillRemoval(p, on, scopedChips(p, s, all, { all: true, via, cantOff: routedOff, blocked }));
  }

  // Batch Agent chips for all skills currently listed in a project card (#10927):
  // toggles an agent (or All) across every reachable skill in the project while
  // preserving each skill's other agents, batching identical resulting sets into
  // minimal projects/skills and projects/skill-off requests.
  function projectGroupRow(p, listed, all) {
    const row = el("div", "row lib-row lib-projagents");
    const label = el("div", "who");
    label.append(el("div", "lib-projagents-label", listed.length === 1 ? t("1 skill") : t("{n} skills", { n: listed.length })));
    row.append(label, projectGroupChips(p, listed, all));
    return row;
  }

  function projectGroupChips(p, listed, all) {
    const isGlobal = (s, a) => (s.agents || []).includes(a.id) && !s.hidden;
    const canOff = (s, a) => !!a.projectSkillOff && !routedOff(a, s);
    const isAlways = (s, a) => isGlobal(s, a) && !canOff(s, a);
    const isBlocked = (s, a) => !isGlobal(s, a) && !!projectSkillBlocked(p, a);
    const canChange = (s, a) => !isAlways(s, a) && !isBlocked(s, a);
    const hasIn = (s, a) => isGlobal(s, a)
      ? !(p.skillsOff?.[s.name] || []).includes(a.id)
      : (p.skills?.[s.name] || []).includes(a.id);
    const reach = (a) => listed.filter((s) => canChange(s, a)).length;
    const count = (a) => listed.filter((s) => canChange(s, a) && hasIn(s, a)).length;
    const full = all.filter((a) => reach(a) && count(a) === reach(a)).map((a) => a.id);

    const onChange = async (next) => {
      const latest = ui.lib.projects.find((x) => x.dir === p.dir) || p;
      const turnOn = next.filter((id) => !full.includes(id));
      const turnOff = full.filter((id) => !next.includes(id));
      if (!turnOn.length && !turnOff.length) return;
      const ownGroups = new Map();
      const offGroups = new Map();
      const same = (x, y) => x.length === y.length && x.every((id) => y.includes(id));
      const shown = projectShown.get(latest.dir);
      for (const s0 of listed) {
        const s = skillNamed(s0.name) || s0;
        const curOwn = latest.skills?.[s.name] || [];
        const curOff = latest.skillsOff?.[s.name] || [];
        const nextOwn = new Set(curOwn);
        const nextOff = new Set(curOff);
        for (const id of turnOn) {
          const a = all.find((x) => x.id === id);
          if (!a || !canChange(s, a)) continue;
          if (isGlobal(s, a)) nextOff.delete(id);
          else nextOwn.add(id);
        }
        for (const id of turnOff) {
          const a = all.find((x) => x.id === id);
          if (!a || !canChange(s, a)) continue;
          if (isGlobal(s, a)) nextOff.add(id);
          else nextOwn.delete(id);
        }
        const ownArr = [...nextOwn].sort();
        const offArr = [...nextOff].sort();
        if (!same(ownArr, curOwn)) {
          if (shown) shown.set(s.name, (s.agents || []).join("\n"));
          const k = ownArr.join("\0");
          if (!ownGroups.has(k)) ownGroups.set(k, { names: [], agents: ownArr });
          ownGroups.get(k).names.push(s.name);
        }
        if (!same(offArr, curOff)) {
          if (shown) shown.set(s.name, (s.agents || []).join("\n"));
          const k = offArr.join("\0");
          if (!offGroups.has(k)) offGroups.set(k, { names: [], agents: offArr });
          offGroups.get(k).names.push(s.name);
        }
      }
      const who = (ids) => ids.map(nameOf).join(", ");
      const msg = turnOn.length
        ? t("{n} skills are on for {agents}", { n: listed.length, agents: who(turnOn) })
        : t("{n} skills are off for {agents}", { n: listed.length, agents: who(turnOff) });
      let said = false;
      for (const g of ownGroups.values()) {
        await change("projects/skills", { dir: latest.dir, names: g.names, agents: g.agents }, said ? "" : msg);
        said = true;
      }
      for (const g of offGroups.values()) {
        await change("projects/skill-off", { dir: latest.dir, names: g.names, agents: g.agents }, said ? "" : msg);
        said = true;
      }
    };
    onChange.key = "projgroup\n" + p.dir;
    onChange.rows = true;

    const used = usedIn("projects/skill\n" + p.dir, () => ui.lib.skills.flatMap((x) => [
      ...(x.hidden ? [] : (x.agents || []).filter((id) => !(p.skillsOff || {})[x.name]?.includes(id))),
      ...((p.skills || {})[x.name] || []),
    ]));
    const always = (a) => {
      if (reach(a)) return "";
      const s = listed.find((x) => isAlways(x, a));
      return s ? (routedOff(a, s) || t("{agent} has it from the Library, and can't have it turned off in one project", { agent: a.name })) : "";
    };
    const blocked = (a) => (!reach(a) && !always(a) ? projectSkillBlocked(p, a) : "");
    return agentChips(all, full, onChange, {
      all: true,
      always,
      blocked,
      has: (a) => count(a) > 0,
      used,
      key: onChange.key,
      dress(box) {
        box.classList.add("lib-groupchips");
        for (const c of box.querySelectorAll(".lib-ag[data-members]")) {
          const ms = idsOf(c).map((id) => all.find((x) => x.id === id)).filter((a) => a && reach(a));
          if (ms.some((a) => count(a) && count(a) < reach(a)) || (ms.some((a) => count(a)) && !c.classList.contains("on"))) c.classList.add("some");
        }
        for (const c of box.querySelectorAll(".lib-ag[data-agent]")) {
          const a = all.find((x) => x.id === c.dataset.agent), k = a ? count(a) : 0, m = a ? reach(a) : 0;
          if (!m) continue;
          if (k && k < m) c.classList.add("some");
          c.title = k === m ? t("{agent} has all of them — click to take them away", { agent: a.name })
            : k ? t("{agent} has {n} of them — click to give it the rest", { agent: a.name, n: k })
            : t("Give {agent} all of them", { agent: a.name });
        }
      },
    });
  }

  function refreshProjectSkills(names, settled, dir) {
    for (const card of ui.page.querySelectorAll(".lib-project[data-dir]")) {
      if (dir && dir !== card.dataset.dir) continue;
      const p = ui.lib.projects.find((x) => x.dir === card.dataset.dir);
      if (!p) continue;
      const all = projectAgents();
      for (const row of card.querySelectorAll(":scope > .lib-projskill")) {
        if (!names.has(row._skill)) continue;
        const s = skillNamed(row._skill);
        if (!s) continue;
        // A global change can end an exclusion. A project click alone keeps
        // its row until the project closes, so a second click reverses it.
        if (!dir && settled && !p.skills[s.name]?.length && !p.problems?.[s.name] && !projectSkillExcluded(p, s)) {
          projectShown.get(p.dir)?.delete(s.name);
          row.remove();
          if (!card.querySelector(":scope > .lib-projskill")) card.querySelector(".lib-projopts:not(.lib-projmain)")?.after(el("p", "lib-aside lib-projfoot lib-projnone", t("No skills yet")));
          continue;
        }
        if (settled) row.querySelector(".who").replaceWith(projectSkillText(p, s));
        patchChips(row.querySelector(".lib-agents"), projectSkillChips(p, s, all));
      }
      const curListed = [...card.querySelectorAll(":scope > .lib-projskill")].map((r) => skillNamed(r._skill)).filter(Boolean);
      const batch = card.querySelector(":scope > .lib-projagents");
      if (curListed.length >= 2 && all.length) {
        if (batch) {
          const lbl = batch.querySelector(".lib-projagents-label");
          if (lbl) lbl.textContent = t("{n} skills", { n: curListed.length });
          patchChips(batch.querySelector(".lib-agents"), projectGroupChips(p, curListed, all));
        } else {
          card.querySelector(".lib-projopts:not(.lib-projmain)")?.after(projectGroupRow(p, curListed, all));
        }
      } else if (batch) {
        batch.remove();
      }
    }
  }

  // A skill the skill router lists is reached through the router's own
  // skill, which a project can't turn one off in.
  const routedOff = (a, s) => ui.lib.skillRouter && s.router !== "direct" && !s.manual
    ? t("{agent} reaches {skill} through the skill router, which can't leave it out in one project: set it to not go through the router first", { agent: a.name, skill: s.name })
    : "";

  // Every skill from GitHub, fetched again; the ones that couldn't be are
  // said, and the rest are updated all the same.
  // names, when given, are the skills to update: those a check found GitHub
  // to have changed. adds are the new skills of a folder taken whole the
  // heading's Update counts with them, by ID: an update of names takes in
  // only those (#9244).
  async function updateAllSkills(names, adds) {
    try {
      const v = await api(names ? "library/skills/update-some" : "library/skills/update-all", names ? (adds?.length ? { names, new: adds } : { names }) : {});
      take(v);
      const res = v.result || {};
      const up = res.updated?.length || 0, no = res.unupdated || [], gone = res.gone || [];
      // skills a folder taken whole added since, taken in with the update
      const added = res.installed?.length || 0;
      const addedSaid = added === 1 ? t("1 skill installed") : t("{n} skills installed", { n: added });
      // one changed here is left as it is (#1449): said apart from those
      // that couldn't be fetched
      const isEdited = (p) => ui.lib.skills.some((s) => s.edited && "skill:" + s.name === p.what);
      const kept = no.filter(isEdited).map((p) => p.what.replace(/^skill:/, "")), failed = no.filter((p) => !isEdited(p));
      const warned = res.warned?.length ? (await loadCheck())?.heldSaid(res.warned) : "";
      if (no.length || gone.length || warned) {
        const parts = [];
        if (gone.length) parts.push(goneSaid(gone));
        if (failed.length) {
          const p = failed[0];
          parts.push(t("{name} wasn't updated: {error}", { name: p.what.replace(/^skill:/, ""), error: p.error }) + (failed.length > 1 ? " " + t("(and {n} more)", { n: failed.length - 1 }) : ""));
        }
        if (warned) parts.push(warned);
        if (kept.length) parts.push(t("Kept as you changed them: {names}. Update each from its row to replace your changes.", { names: kept.join(", ") }));
        if (up) parts.push(t("{n} up to date", { n: up }));
        if (added) parts.push(addedSaid);
        status(parts.join(" · "), "warn", 10000);
      } else if (added) status(addedSaid + (up ? " · " + t("{n} skills up to date", { n: up }) : ""), "ok");
      else report(res, t("{n} skills up to date", { n: up }));
      render();
    } catch (e) {
      status(e.message, "err", 6000);
    }
  }

  // The new skills found in the agents taken over at once (newFoundPart):
  // one that couldn't be is said, and the others are taken over all the
  // same. Each stays with the agents that had it (skill_takeover.go), and
  // the toast names those, as the library has them now.
  async function takeOverFound(names) {
    try {
      const v = await api("library/skills/take-over", { names });
      take(v);
      const res = v.result || {}, no = res.unimported || [];
      const n = names.length - no.length;
      const ids = new Set((v.skills || []).filter((s) => names.includes(s.name)).flatMap((s) => s.agents || []));
      const agents = (v.agents || ui.lib.agents || []).filter((a) => ids.has(a.id)).map((a) => a.name);
      if (no.length) {
        const p = no[0];
        status(t("{name} wasn't brought in: {error}", { name: p.what.replace(/^skill:/, ""), error: p.error }) + (no.length > 1 ? " " + t("(and {n} more)", { n: no.length - 1 }) : ""), "warn", 8000);
      } else report(res, agents.length
        ? (n === 1 ? t("{name} is in the library now, for {agents}", { name: names[0], agents: agents.join(", ") }) : t("{n} skills are in the library now, for {agents}", { n, agents: agents.join(", ") }))
        : (n === 1 ? t("{name} is in the library now", { name: names[0] }) : t("{n} skills are in the library now", { n })));
      render();
    } catch (e) {
      status(e.message, "err", 6000);
    }
  }

  // Every skill on, or off, for every agent shown that can take skills, in
  // one write rather than a row's All for each (#443); an agent not shown
  // keeps what it has. Off asks first, in the page.
  // How the agents are given their skills (#896): links to the library's
  // folder, which an update reaches at once, or folders of their own, made
  // again when the library's skill changes. By agent gives one agent its
  // own way; Claude Desktop only ever takes copies.
  // What is set once and seldom changed, folded under Advanced right below
  // the list, as the MCP tab's is (jtbbtnt54249 on X: "太多管理按钮了我都看
  // 不懂"): how the agents get their skills, where they are put, and
  // whether they update by themselves. Open while one isn't its default;
  // once shown, as the user left it, so switching one back doesn't fold it
  // away from under the pointer.
  // With no agent here (magpie in Docker, a server; new_niu_ma on X) only
  // updating by themselves is left: the skills it fetches again are the
  // ones the magpies that use this one take. How, where and an agent's own
  // by the same name are about agents on this computer.
  function skillRouterNamePart() {
    const name = ui.lib.skillRouterName || "magpie-skills";
    const list = el("div", "list lib-list lib-routername-list");
    const nr = el("div", "row lib-row lib-routername-row");
    const nw = el("div", "who");
    nw.append(el("div", "name", t("Skill router name")));
    const field = input(ui.lib.skillRouterNamed ? name : "", "magpie-skills");
    field.className = "lib-setname lib-routername";
    field.setAttribute("aria-label", t("Skill router name"));
    const was = field.value;
    field.onchange = () => {
      const v = field.value.trim();
      if (v === was) return;
      change("skills/router-name", { name: v }, t("The agents' router skill is called {name} now — restart them to use it", { name: v || "magpie-skills" }));
    };
    const keys = field.onkeydown;
    field.onkeydown = (e) => { keys(e); if (e.key === "Enter") field.blur(); };
    nr.append(nw, el("span", "grow"), field);
    list.append(nr);
    return list;
  }

  function skillMorePart() {
    const hasSkills = ui.lib.skills.length > 0;
    const agents = hasSkills && skillAgents().length > 0;
    const named = !!(ui.lib.skillRouter && ui.lib.skillRouterNamed);
    const changed = !!(named || hasSkills && ui.lib.autoUpdateSkills || agents && (ui.lib.copySkills || ui.lib.sharedSkills || ui.lib.skillOwnWay && ui.lib.skillOwnWay !== "ask" || skillAgents().some((a) => a.howOwn) || ui.lib.foundSkip?.length));
    const [more] = advFold({ cls: "lib-skillmore", open: skillMore ?? changed, keep: (o) => { skillMore = o; }, inner: false });
    if (ui.lib.skillRouter) more.append(skillRouterNamePart());
    if (agents) more.append(skillHowBar(), skillWhereBar(), ownWayBar(), foundSkipBar());
    if (hasSkills) more.append(...skillAutoPart());
    return more;
  }

  function skillHowBar() {
    const bar = el("div", "lib-skillhow");
    bar.id = "lib-skillhow";
    const how = ui.lib.copySkills ? "copy" : "link";
    bar.append(el("span", "label", t("Give skills as")), segs([["link", t("Links")], ["copy", t("Copies")]], how, (h) => {
      if (h !== how) change("skills/how", { agent: "", how: h }, h === "copy" ? t("The agents get copies of their skills now") : t("The agents get links to their skills now"));
    }));
    const own = skillAgents().filter((a) => a.howOwn).length;
    const by = button(own ? t("By agent ({n})", { n: own }) : t("By agent"), "action lib-updall lib-howagent", () => openSkillHow());
    by.title = t("Give an agent its skills its own way");
    bar.append(by, el("span", "note", how === "copy"
      ? t("Each agent gets a folder of its own, made again when the library's skill changes. An edit made in a copy goes into the library and to the other agents.")
      : t("Links follow the library's skill: an update reaches the agents at once.")));
    return bar;
  }

  // Where the skills go (usrname1833): to the agents each is ticked for,
  // in their own folders, or also into ~/.agents/skills, which many agents
  // and tools read, so each of them has every skill. The files stay in the
  // library's folder either way; ~/.agents/skills gets links to them.
  function skillWhereBar() {
    const bar = el("div", "lib-skillhow lib-skillwhere");
    bar.id = "lib-skillwhere";
    const where = ui.lib.sharedSkills ? "shared" : "agents";
    bar.append(el("span", "label", t("Put skills in")), segs([["agents", t("Each agent's own folder")], ["shared", sharedDir(SHARED_DIR)]], where, (w) => {
      if (w !== where) change("skills/where", { how: w }, w === "shared" ? t("Every skill is in ~/.agents/skills now") : t("Skills go to the agents they're ticked for now"));
    }));
    bar.append(el("span", "note", where === "shared" && ui.lib.skillRouter
      ? t("The skill router lists nothing while every skill is in ~/.agents/skills: choose each agent's own folder.")
      : where === "shared"
      ? t("Every skill on here is linked into ~/.agents/skills too: each agent that reads that folder has every skill, whatever is ticked. The files stay in the library.")
      : t("Each agent gets the skills ticked for it, in its own folder.")));
    return bar;
  }

  // How an agent's own skill by a library skill's name is settled, kept
  // (#9872, IceCodeNew; skill_ownway.go): the agent's own kept, the
  // library's in its place (the agent's with the backups), or asked each
  // time, as it was before a way was chosen
  const ownWays = () => [["keep", t("Keep the agent's own")], ["library", t("Use the library's")], ["ask", t("Ask each time")]];
  // the agents' own skills that the library's is ticked for: what an
  // update meets
  const ownInWay = () => (ui.lib.sameNameSkills || []).filter((f) => !f.same && f.given?.length);
  function waySaid(way) {
    return way === "keep" ? t("Agents keep their own skills by the library's names")
      : way === "library" ? t("Agents get the library's skills in place of their own; theirs are kept with the backups")
      : t("The Library asks about each agent's own skill by a library skill's name");
  }
  function ownWayBar() {
    const bar = el("div", "lib-skillhow lib-ownway");
    const way = ui.lib.skillOwnWay || "ask";
    const ways = ownWays();
    const b = menuButton(ways.find(([v]) => v === way)[1], "lib-ownwaypick", () => openProtoMenu(b,
      ways.map(([v, name]) => ({ v, name, literalName: true, note: "" })), way, (v) => {
        if (v === way) return;
        // the library's put over agents' own asks first, saying whose
        if (v === "library" && ownInWay().length) askOwnWay(null, "library");
        else change("skills/own-way", { how: v }, waySaid(v));
      }, "When an agent has its own by the same name"));
    bar.append(el("span", "label", t("When an agent has its own by the same name")), b);
    return bar;
  }
  // The agents whose own skills are looked for, to list under In your
  // agents and offer to take over: every one, until the user leaves one
  // out (windy on Discord: Hermes has many skills of its own, for itself
  // only). One left out is looked through for none; what it has stays
  // where it is (Library.FoundSkip). A twin reads the same folder, so it
  // goes with its agent; one left out that isn't shown any more stays
  // left out. Only this computer's: another's are looked through there.
  function foundSkipAgents() {
    const all = twinned(shownAgents().filter((a) => a.skills), "sameSkills"), seen = new Set(), out = [];
    for (const a of all) {
      if (seen.has(a.id)) continue;
      const ids = [a.id, ...(a.twins || []).filter((id) => all.some((x) => x.id === id))];
      for (const id of ids) seen.add(id);
      out.push({ v: a.id, ids, name: ids.map(nameOf).reduce((m, x) => (x.length < m.length ? x : m)) });
    }
    return out;
  }
  function foundSkipBar() {
    const bar = el("div", "lib-skillhow lib-foundskip");
    const skip = ui.lib.foundSkip || [], groups = foundSkipAgents();
    const out = groups.filter((g) => g.ids.some((id) => skip.includes(id)));
    const b = menuButton(out.length ? t("All but {agents}", { agents: out.map((g) => g.name).join(", ") }) : t("All agents"), "lib-foundskippick", () => openProtoMenu(b,
      groups.map((g) => ({ v: g.v, name: g.name, literalName: true, note: "" })), groups.filter((g) => !out.includes(g)).map((g) => g.v), (on) => {
        const left = groups.filter((g) => !on.includes(g.v));
        const ids = [...skip.filter((id) => !groups.some((g) => g.ids.includes(id))), ...left.flatMap((g) => g.ids)];
        change("skills/found-skip", { agents: ids }, left.length
          ? t("Skills aren't looked for in {agents} now", { agents: left.map((g) => g.name).join(", ") })
          : t("Skills are looked for in every agent now"));
      }, "Look for skills in", "", "left", false, groups.length > 9 ? "Find an agent" : ""));
    bar.append(el("span", "label", t("Look for skills in")), b);
    return bar;
  }
  // when a copy last changed, as the reader's language writes it
  function changedOn(s) {
    const d = new Date(s || "");
    return isNaN(d) ? "" : d.toLocaleString(intlLang(), { dateStyle: "medium", timeStyle: "short" });
  }
  // a copy's place, and when it last changed
  function copySrc(p, at, link, who) {
    const src = el("div", "lib-src");
    if (who) src.append(el("span", "lib-copywho", who));
    if (link) src.append(el("span", "", t("linked from")));
    src.append(pathLink(link || p));
    const when = changedOn(at);
    if (when) src.append(el("span", "lib-when", when));
    return src;
  }
  // Each skill in an agent's way, the library's and the agent's with their
  // places and times, and the three ways: the one picked is kept for every
  // one from now on, then(), if any, runs. only, a way picked from the
  // menu, is the one offered beside Cancel.
  function askOwnWay(then, only) {
    const list = ownInWay();
    const names = [...new Set(list.map((f) => f.name))];
    const agents = [...new Set(list.flatMap((f) => f.given))].map(nameOf).join(", ");
    const ed = el("div", "editor lib-editor lib-ownask lib-ownwayask");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.skills), el("b", "", names.length === 1 ? t("{agents} has its own {name}", { agents, name: names[0] }) : t("{n} skills of the library's are in your agents as their own", { n: names.length })));
    ed.append(head);
    const box = el("div", "lib-owncopies");
    for (const name of names) {
      const fs = list.filter((f) => f.name === name);
      const g = el("div", "lib-owncopy");
      g.append(el("b", "", name), copySrc(fs[0].libPath, fs[0].libChanged, "", t("Library")));
      for (const f of fs) g.append(copySrc(f.path, f.changed, f.link, f.given.map(nameOf).join(", ")));
      box.append(g);
    }
    ed.append(box);
    const says = {
      keep: t("Keep the agent's own: it stays as it is and isn't given the library's. It's listed under In your agents, marked when the library's is newer."),
      library: t("Use the library's: the agent's own is moved to MegaPie's backups, where you can get it back, and the library's goes in its place, at each update too."),
      ask: t("Ask each time: the Library asks about each one."),
    };
    for (const [v] of ownWays()) if (!only || v === only) ed.append(el("p", "lib-confirm", says[v]));
    const bar = el("div", "bar");
    const pick = (v) => async () => {
      if (!(await change("skills/own-way", { how: v }, then ? "" : waySaid(v)))) return;
      closeLibModal(true);
      if (then) await then();
    };
    bar.append(el("span", "grow"));
    let safe;
    if (only) {
      safe = button(t("Cancel"), "", () => closeLibModal(true));
      bar.append(safe, button(ownWays().find(([v]) => v === only)[1], "primary", pick(only)));
    } else {
      // the safe one first in reach: nothing the user made moves
      const [keep, use, ask] = ownWays().map(([v, name]) => button(name, v === "keep" ? "primary" : "", pick(v)));
      bar.append(ask, use, keep);
      safe = keep;
    }
    ed.append(bar);
    ui.modal = { save: () => safe.click() };
    openLib(ed);
  }

  function skillAutoPart() {
    const list = el("div", "list lib-list lib-hublist lib-skillauto");
    const row = el("div", "row lib-row lib-hub");
    const who = el("div", "who");
    who.append(el("div", "name", t("Update by themselves")));
    who.append(el("div", "sub wraps", t("Fetch skills from GitHub and git again when they change there. One you changed here stays as it is.")));
    // switched on, it looks at once: what that updated is said first
    const auto = (on) => change("skills/auto-update", { on }, on ? (res) => [updatedSaid(res), t("Skills update by themselves now")].filter(Boolean).join(" · ") : t("Skills wait for you to update them now"));
    // the first time on, with agents' own skills in the library's way,
    // the user says how they're settled, then it's on (#9872)
    row.append(glyph(GLYPH.down), who, toggle(!!ui.lib.autoUpdateSkills, t("Update by themselves"), (on) =>
      on && !ui.lib.skillOwnWay && skillAgents().length && ownInWay().length ? askOwnWay(() => auto(true)) : auto(on)));
    list.append(row);
    return [list];
  }

  // The skill router: each agent is given one skill, magpie-skills or the
  // name the user gave it under Advanced (qingnianxiaozhe on X), whose
  // SKILL.md lists the skills ticked for it, in place of a link of each;
  // the agent reads one's SKILL.md when a task fits it (skill_router.go).
  // A skill kept direct, or one only for the user to type, keeps its link.
  // Skills that turned up in the agents since the user brought theirs in
  // (qingnianxiaozhe on X: installed with npx skills, a company CLI or an
  // agent's skill-creator): one line, over the install card, to take them
  // over in a click or leave them where they are (skill_takeover.go).
  // Taken over, each stays with the agents that had it (jasonidae on X:
  // it went to the agents most skills are ticked for, "提升到全局"); its
  // row's chips and All give it to more.
  function newFoundPart() {
    const names = ui.lib.newFoundSkills || [];
    if (ui.lib.partial || !names.length || !ui.lib.skills.length || agentless()) return [];
    const list = el("div", "list lib-list lib-newfound");
    const row = el("div", "row lib-row lib-newfound-row");
    const who = el("div", "who");
    const n = names.length;
    const title = n === 1 ? t("New skill in your agents") : t("{n} new skills in your agents", { n });
    const nm = el("div", "name", title);
    // said before Take over when one of them warns (Hexguu on X)
    withCheck((c) => c.found.anyTag(names, ui.lib, nm, (hit) => openFoundCheck(title, (ui.lib.foundSkills || []).filter((f) => hit.includes(f.name)).map(foundCheck))));
    who.append(nm);
    const sub = el("div", "sub", names.join(", "));
    sub.title = names.join("\n");
    who.append(sub);
    const leave = button(t("Not now"), "lib-updall lib-leavefound", () => change("skills/leave-found", { names }, ""));
    leave.title = t("Leave them where they are; they stay under In your agents");
    const take = button(t("Take over"), "action lib-updall lib-takeover", async (e, b) => {
      b.classList.add("busy");
      b.textContent = t("Taking over…");
      await takeOverFound(names);
      b.classList.remove("busy");
      b.textContent = t("Take over");
    });
    take.title = t("Move them into the library, for the agents that have them");
    if (ui.lib.skillRouter && ui.lib.takeOverDirect) take.title += " " + t("They skip the skill router, as most of yours do.");
    row.append(glyph(GLYPH.skill), who, leave, take);
    list.append(row);
    return [list];
  }

  function skillRouterPart() {
    const name = ui.lib.skillRouterName || "magpie-skills";
    const list = el("div", "list lib-list lib-hublist lib-skillrouter");
    const row = el("div", "row lib-row lib-hub");
    const who = el("div", "who");
    who.append(el("div", "name", t("Skill router")));
    who.append(el("div", "sub wraps", ui.lib.skillRouter
      ? t("Each agent is given one skill, {name}, that lists its skills. It reads a skill when a task fits it, so its prompt carries one description instead of every skill's. Restart an agent for it to read the change.", { name })
      : t("Give each agent one skill, {name}, that lists its skills, in place of each one: its prompt carries one description instead of every skill's.", { name })));
    // it lists the library's skills only: with none, say what brings them
    if (!ui.lib.skills.length) who.append(el("div", "sub wraps lib-skillrouter-empty", t("It lists the library's skills. Import the agents' own skills, under In your agents, for it to list them.")));
    // the Skills tab's star, not a skill's page: the row is the tab's
    // switch, not one more skill (the owner, 11-23)
    row.append(glyph(GLYPH.skills), who, toggle(!!ui.lib.skillRouter, t("Skill router"), (on) =>
      change("skills/router", { on }, on
        ? t("The agents are given {name} in place of their skills — restart them to use it", { name })
        : t("The agents are given each skill again — restart them to use it"))));
    list.append(row);
    const out = [list];
    if (!ui.lib.skillRouter) return out;
    const names = (why) => skillAgents().filter((a) => !a.gone && a.skillRouter === why).map((a) => a.name).join(", ");
    const why = [
      ["copies", "{agents} gets copies of its skills, so it keeps each skill of its own."],
      ["liveagent", "{agents} uses only the skills picked in its own list, so it keeps each skill of its own."],
      ["shared", "{agents} reads ~/.agents/skills, which other agents read too, so it keeps each skill of its own."],
      ["taken", "A skill in the library is called {name}, so {agents} keeps each skill of its own: give that skill or the router another name for the router to be used."],
      ["own", "{agents} has a skill called {name} of its own, which MegaPie leaves as it is, so it keeps each skill of its own: give the router another name under Advanced for it to be used."],
      ["none", "No skill of the library's is listed for {agents}: tick one for it, or list one kept out of the router."],
    ];
    for (const [k, text] of why) {
      const n = names(k);
      if (n) {
        const p = el("p", "lib-aside lib-hub-why", t(text, { agents: n, name }));
        p.dataset.why = k;
        out.push(p);
      }
    }
    // skills in an agent's own folder that the library doesn't have are not
    // listed, so each stays in its prompt
    const mine = skillAgents().filter((a) => !a.gone && (a.skillRouter === "on" || a.skillRouter === "none")
      && ui.lib.foundSkills.some((f) => !f.manual && f.agents.includes(a.id))).map((a) => a.name).join(", ");
    if (mine) {
      const p = el("p", "lib-aside lib-hub-why", t("{agents} has skills of its own that aren't in the library, so the router doesn't list them: bring them in under In your agents.", { agents: mine }));
      p.dataset.why = "found";
      out.push(p);
    }
    // the router's description, in the agent's prompt, has room for so
    // many names; the rest are only in the list it opens (niuniu_8964 on X)
    const unnamed = new Map();
    for (const a of skillAgents()) {
      if (!a.gone && a.skillRouter === "on" && a.routerUnnamed > 0) unnamed.set(a.routerUnnamed, [...(unnamed.get(a.routerUnnamed) || []), a.name]);
    }
    for (const [n, who] of unnamed) {
      const agents = who.join(", ");
      const p = el("p", "lib-aside lib-hub-why", n === 1
        ? t("{agents} sees 1 of the router's skills only once it opens the router: its description has no room to name it.", { agents })
        : t("{agents} sees {n} of the router's skills only once it opens the router: its description has no room to name them.", { n, agents }));
      p.dataset.why = "unnamed";
      out.push(p);
    }
    return out;
  }

  // An agent's way in the sheet, with why it gets copies when it didn't
  // ask for them (copyWhy, 4kT1FohCTP97031 on X: Claude Desktop's
  // copies-only row said no more than that)
  const COPY_WHY = {
    desktop: "Only ever takes copies: Cowork skips a linked skill",
    liveagent: "Only ever takes copies: LiveAgent refuses a linked skill",
    junction: "Only ever takes copies: on Windows it skips a linked skill",
    links: "Only ever takes copies: it won't read a linked skill",
  };
  function howLine(a) {
    if (a.copyWhy === "shared") return t("Gets copies: it reads the same folder as {agents}, which gets copies", { agents: (a.copyWith || []).join(", ") });
    if (a.mustCopy) return t(COPY_WHY[a.copyWhy] || "Only ever takes copies");
    return a.how === "copy" ? t("Gets copies") : t("Gets links");
  }

  function openSkillHow() {
    const ed = el("div", "editor lib-editor lib-byagent-sheet lib-howsheet");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.skill), el("b", "", t("How each agent gets its skills")));
    ed.append(head);
    ed.append(el("p", "lib-confirm", ui.lib.copySkills
      ? t("An agent can have its own way; the others get copies, as the library gives them.")
      : t("An agent can have its own way; the others get links, as the library gives them.")));
    const list = el("div", "list lib-list lib-byagent-list");
    let busy = false;
    const draw = () => list.replaceChildren(...ui.lib.agents.filter((a) => a.skills && !a.gone && (!isHidden(a) || a.howOwn)).map((a) => {
      const row = el("div", "row lib-row lib-byagent-row lib-how-row");
      row.dataset.agent = a.id;
      const who = el("div", "who");
      who.append(el("div", "name", a.name), el("div", "sub", howLine(a)));
      row.append(agentIcon(a.icon), who);
      if (!a.mustCopy) {
        row.append(segs([["", t("Library's way")], ["link", t("Links")], ["copy", t("Copies")]], a.howOwn ? a.how : "", async (h) => {
          if (busy) return;
          busy = true;
          try {
            const v = await api("library/skills/how", { agent: a.id, how: h });
            take(v);
            const now = agentOf(a.id);
            report(v.result, now?.how === "copy" ? t("{agent} gets copies of its skills now", { agent: a.name }) : t("{agent} gets links to its skills now", { agent: a.name }));
            render();
          } catch (e) {
            status(e.message, "err", 6000);
          }
          busy = false;
          if (list.isConnected) { draw(); markModalSaved(); }
        }));
      }
      return row;
    }));
    draw();
    ed.append(list);
    const bar = el("div", "bar");
    const done = button(t("Done"), "primary", closeLibModal);
    bar.append(el("span", "grow"), done);
    ed.append(bar);
    ui.modal = { save: () => done.click() };
    openLib(ed);
  }

  // Skills by project (Kxsg79bEYFP4 on X), beside By agent: each project
  // with the skills it has of its own and its card's Skills menu, which
  // puts several in at once. The project's card under the list has each
  // one's agents.
  function byProjectButton() {
    const b = button(t("By project"), "action lib-updall lib-byproject", () => openByProject());
    b.title = t("Pick the skills each project gets");
    return b;
  }

  function openByProject() {
    pickSheet("lib-byproject-sheet", GLYPH.folder, t("Skills by project"), () => ui.lib.projects || [], (p, draw) => {
      const row = el("div", "row lib-row lib-byagent-row lib-byproject-row");
      row.dataset.dir = p.dir;
      const who = el("div", "who");
      const name = el("div", "name", p.name);
      if (p.missing) name.append(tag(t("Folder is gone"), "warn"));
      const names = Object.keys(p.skills || {}).sort();
      const sub = el("div", "sub", names.length ? names.join(", ") : t("No skills yet"));
      sub.title = names.length ? names.join(", ") : tilde(p.dir);
      who.append(name, sub);
      row.append(glyph(GLYPH.folder), who, projectSkillsPick(p, projectAgents(), draw));
      return row;
    });
  }

  // a group's or a part's trash: its skills (those the filter shows) go as
  // Select's Remove… takes them, the sheet naming the group and how many
  function removeGroupButton(skills, group) {
    const rm = button("", "lib-icon danger lib-grouprm", () => confirmRemoveEverySkill(skills.map((s) => skillNamed(s.name) || s), group));
    rm.append(svg(GLYPH.trash, 13, 1.4));
    rm.title = t("Remove the skills in {group}", { group });
    return rm;
  }

  // Which skills GitHub changed since they were installed: each row says,
  // and the heading offers to update just those.
  // quiet is the page's own check as it opens the skills: it says only
  // what there is to update or add, and nothing when there is nothing.
  async function checkSkills(quiet) {
    if (checking) return;
    checking = true;
    render();
    try {
      take(await api("library/skills/check", {}));
      // with Update by themselves on, the check updated what it found
      let updated = updatedSaid(ui.lib.result);
      const got = ui.lib.skills.filter((s) => s.check);
      // but for one with new warnings, said once by name, not counted too
      const left = ui.lib.result?.warned || [];
      if (left.length) updated = [updated, (await loadCheck())?.heldSaid(left)].filter(Boolean).join(" · ");
      const n = got.filter((s) => s.check.status === "update" && !isGone(s) && !left.some((h) => h.name === s.name)).length;
      const unknown = got.filter((s) => s.check.status === "unknown");
      const gone = ui.lib.skills.filter(isGone).map((s) => s.name);
      let msg = n ? (n === 1 ? t("1 skill has an update") : t("{n} skills have updates", { n })) : gone.length ? "" : t("Every skill is up to date");
      if (updated) msg = updated + (msg ? " · " + msg : "");
      if (gone.length) msg += (msg ? " · " : "") + goneSaid(gone);
      const more = ui.lib.newSkills?.length || 0;
      if (more) msg += " · " + (more === 1 ? t("1 more skill in their repositories") : t("{n} more skills in their repositories", { n: more }));
      if (quiet) {
        const said = [];
        if (updated) said.push(updated);
        if (n) said.push(n === 1 ? t("1 skill has an update") : t("{n} skills have updates", { n }));
        if (gone.length) said.push(goneSaid(gone));
        if (more) said.push(more === 1 ? t("1 more skill in their repositories") : t("{n} more skills in their repositories", { n: more }));
        if (said.length) status(said.join(" · "), left.length ? "warn" : "ok", left.length ? 10000 : undefined);
      } else if (unknown.length) {
        msg += " · " + t("{n} couldn't be checked: {error}", { n: unknown.length, error: checkError(unknown[0].check) });
        status(msg, "warn", 8000);
      } else status(msg, gone.length || left.length ? "warn" : "ok", gone.length || left.length ? 10000 : undefined);
    } catch (e) {
      if (!quiet) status(e.message, "err", 6000);
    }
    checking = false;
    // drawn after the await, a page that can't be drawn says why, as one
    // loaded does, not left blank without a word (#1217)
    try { render(); } catch (e) { status(e.message, "err"); }
  }

  // Group again: each repository the library has skills from is fetched,
  // and the skills it has that weren't grouped with it join it
  async function regroupSkills() {
    if (regrouping) return;
    regrouping = true;
    render();
    try {
      const v = await api("library/skills/regroup", {});
      const n = v.regrouped || 0;
      take(v);
      status(n ? (n === 1 ? t("1 more skill grouped with its repository") : t("{n} more skills grouped with their repositories", { n }))
        : t("No more skills to group with their repositories"), "ok");
    } catch (e) {
      status(e.message, "err", 6000);
    }
    regrouping = false;
    try { render(); } catch (e) { status(e.message, "err"); }
  }

  // why a skill couldn't be checked: GitHub's rate limit used up said in
  // the page's words, with when it lifts and how a token raises it
  function checkError(c) {
    const l = c.limited;
    if (!l) return t(c.error);
    const d = l.until ? new Date(l.until) : null;
    const time = d && !isNaN(d) ? d.toLocaleTimeString(intlLang(), { hour: "2-digit", minute: "2-digit" }) : "";
    if (l.token) return time ? t("GitHub's rate limit for your GitHub token is used up until {time}", { time })
      : t("GitHub's rate limit for your GitHub token is used up for now");
    return time ? t("GitHub allows 60 requests an hour without a token, used up until {time}. Add a GitHub token in Settings › Network and sharing to raise it to 5,000.", { time })
      : t("GitHub allows 60 requests an hour without a token, used up for now. Add a GitHub token in Settings › Network and sharing to raise it to 5,000.");
  }

  function viaFor(s) {
    return (a) => {
      const also = ui.lib.agents.find((x) => x.id === a.id)?.skillsAlso || [];
      const other = also.find((id) => s.agents.includes(id));
      return other ? nameOf(other) : "";
    };
  }

  // A skill of the user's own: a name and a description make its SKILL.md
  // in the library's folder (josephBenchap on X); it opens in the reader,
  // whose path opens it in their editor.
  function newSkill() {
    const all = skillAgents();
    const d = { name: "", description: "", agents: chosenOf(all).map((a) => a.id) };
    const ed = el("div", "editor lib-editor lib-newskill");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.skill), el("b", "", t("New skill")));
    ed.append(head);
    const err = el("div", "editor-error");
    const name = field2("", t("e.g. my-skill"), (v) => { d.name = v.trim(); });
    name.classList.add("mono");
    ed.append(...field(t("Name"), name, t("Letters, digits, - and _ — what the agents call it")));
    const desc = el("textarea", "lib-text small lib-newskilldesc");
    desc.placeholder = t("e.g. Writes release notes. Use when asked for a changelog.");
    desc.spellcheck = false;
    desc.rows = 2;
    desc.maxLength = 1024;
    desc.oninput = () => { d.description = desc.value; };
    desc.onkeydown = (e) => { e.stopPropagation(); if (e.isComposing || e.keyCode === 229) return; if (e.key === "Escape") closeLibModal(); else if (e.key === "Enter") { e.preventDefault(); ui.modal?.save?.(); } };
    ed.append(...field(t("Description"), desc, t("What it does and when to use it: the agent reads this to decide when to load it")));
    const agentsBox = el("div");
    ed.append(...field(t("Agents"), agentsBox));
    ed.append(err);
    const drawAgents = () => agentsBox.replaceChildren(agentChips(all, d.agents, sheetPick(agentsBox, "skills", (next) => { d.agents = next; drawAgents(); }), { names: true, all: true }));
    drawAgents();
    const bar = el("div", "bar");
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal));
    const save = async () => {
      err.textContent = "";
      try {
        take(await api("library/skills/create", { name: d.name, description: d.description, agents: d.agents }));
        report(ui.lib.result, t("{name} is in the library now", { name: d.name }));
        render();
        const made = ui.lib.skills.find((x) => x.name === d.name);
        if (made) viewSkill(made); else closeLibModal(true);
      } catch (e) { err.textContent = e.message; }
    };
    bar.append(button(t("Create"), "primary", save));
    ed.append(bar);
    const original = JSON.stringify(d);
    ui.modal = { save, dirty: () => JSON.stringify(d) !== original };
    openLib(ed);
    requestAnimationFrame(() => name.focus());
  }

  function installCard() {
    const card = el("div", "list lib-card lib-install");
    const line = el("div", "lib-find");
    const inp = el("input");
    inp.type = "text";
    inp.dataset.lib = "source";
    inp.placeholder = t("owner/repo, a GitHub or GitLab link, any git repository's address, or a folder on this computer");
    inp.spellcheck = false;
    inp.autocomplete = "off";
    inp.value = probe?.source || "";
    const go = button(probing ? t("Looking…") : t("Find skills"), "action", () => find());
    go.disabled = probing;
    if (probing) go.classList.add("busy");
    inp.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") find(); else if (e.key === "Escape") openInstall(""); };
    line.append(glyph(GLYPH.web, "lib-mini"), inp, go);
    if (!probe?.found?.candidates.length) line.append(button(t("Cancel"), "", () => openInstall("")));
    card.append(line);
    async function find() {
      const src = inp.value.trim();
      if (!src || probing) return;
      // the download under the line, kept across the page's redraws; a
      // failed one says why there, with Try again (download)
      probe?.dl?.stop();
      const box = el("div", "lib-dlbox");
      probe = { source: src, box };
      const mine = () => probe?.box === box;
      probe.dl = download(box, (job) => api("library/skills/probe", { source: src, job }), (st) => {
        const was = probing;
        probing = st === "run";
        if (mine() && was !== probing) render();
      });
      const p = await probe.dl;
      if (!mine()) return; // Escape, or another find
      if (!p) { probe = { source: src }; render(); return; } // the address kept, to mend
      const fresh = p.candidates.filter((c) => !c.have);
      probe = { source: src, found: p, pick: new Set((fresh.length <= 3 ? fresh : []).map((c) => c.path)), agents: chosenOf(skillAgents()).map((a) => a.id), filter: "" };
      if (!p.candidates.length) status(t("No SKILL.md found there"), "warn");
      render();
    }
    if (probe?.box && !probe.found) card.append(probe.box);
    if (probe?.found) card.append(probeResult(probe));
    return card;
  }

  function skillPickerList(list, rows, picked, filter, drawRow, onPick) {
    list.replaceChildren();
    const groups = new Map();
    for (const row of rows) {
      const path = row.path || "";
      const dir = path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : "";
      if (!groups.has(dir)) groups.set(dir, []);
      groups.get(dir).push(row);
    }
    const q = filter.toLowerCase();
    const boxes = [];
    const sync = () => {
      for (const [box, paths] of boxes) {
        const count = paths.filter((path) => picked.has(path)).length;
        box.checked = count > 0 && count === paths.length;
        box.indeterminate = count > 0 && count < paths.length;
      }
    };
    const changed = () => { sync(); onPick(); };
    for (const [dir, group] of groups) {
      const visible = group.filter((row) => !q || [row.displayName, row.name, row.description, row.path].join(" ").toLowerCase().includes(q));
      if (groups.size > 1 && visible.length) {
        const paths = visible.filter((row) => !row.have).map((row) => row.path);
        const header = el("label", "lib-pick-directory");
        const box = el("input");
        box.type = "checkbox";
        box.disabled = !paths.length;
        box.onchange = () => {
          for (const path of paths) box.checked ? picked.add(path) : picked.delete(path);
          changed();
        };
        boxes.push([box, paths]);
        header.append(box, el("span", "", dir || t("Root directory")));
        list.append(header);
      }
      for (const row of visible) {
        const key = row.key ?? row.path;
        const box = el("input");
        box.type = "checkbox";
        box.disabled = row.have;
        box.onchange = () => {
          if (box.checked) picked.add(key); else picked.delete(key);
          changed();
        };
        boxes.push([box, [key]]);
        drawRow(row, box);
      }
    }
    sync();
    return sync;
  }

  // The skills of its own repository a picked one calls (seeridia on X:
  // grill-with-docs tells the agent to call grilling and domain-modeling,
  // and alone it does nothing): named under the list, picked only when
  // the user asks. rows carry calls as the keys of the rows they call.
  function callsPick(line, rows, pick, onPick) {
    const byKey = new Map(rows.map((x) => [x.key ?? x.path, x]));
    const callers = [], want = [];
    for (const x of rows) {
      if (!pick.has(x.key ?? x.path)) continue;
      const lack = (x.calls || []).filter((k) => byKey.has(k) && !byKey.get(k).have && !pick.has(k));
      if (lack.length) callers.push(x);
      for (const k of lack) if (!want.includes(k)) want.push(k);
    }
    if (!want.length) { line.replaceChildren(); line.hidden = true; return; }
    const nm = (x) => x.displayName || x.name;
    const names = listNames(want.map((k) => nm(byKey.get(k))));
    const go = button(want.length === 1 ? t("Pick it too") : t("Pick them too"), "link", () => { for (const k of want) pick.add(k); onPick(); });
    line.replaceChildren(el("span", "", callers.length === 1 ? t("{skill} calls {names}.", { skill: nm(callers[0]), names }) : t("The skills you picked call {names}.", { names })), " ", go);
    line.hidden = false;
  }

  function probeResult(p) {
    const box = el("div", "lib-probe");
    const c = p.found.candidates;
    // skills too big to install on their own, left out of the list (#2062)
    const left = (p.found.left || []).map((x) => el("div", "lib-none lib-left", t("{name} is too big to install: {size}, over the {limit} a skill may be", { name: x.path.split("/").pop() || p.found.source, size: Math.round(x.size / 1048576) + " MB", limit: "200 MB" })));
    if (!c.length) { box.append(...(left.length ? left : [el("div", "lib-none", t("No skills there — a skill is a folder with a SKILL.md in it."))])); return box; }
    const head = el("div", "lib-probehead");
    const src = p.found.kind === "github" ? "github.com/" + p.found.source.replace(/^https?:\/\/github\.com\//, "")
      : p.found.kind === "git" ? p.found.source.replace(/^https:\/\//, "") : tilde(p.found.source);
    head.append(el("span", "note", c.length === 1 ? t("1 skill in {src}", { src }) : t("{n} skills in {src}", { n: c.length, src })));
    head.append(el("span", "grow"));
    const fresh = c.filter((x) => !x.have);
    const every = button("", "", () => {
      const allOn = fresh.every((x) => p.pick.has(x.path));
      for (const x of fresh) allOn ? p.pick.delete(x.path) : p.pick.add(x.path);
      syncBoxes();
      syncGo();
    });
    if (fresh.length > 1) head.append(every);
    const scanHint = el("div", "lib-scanpickhint-wrap");
    scanHint.hidden = true;
    box.append(head, ...left, scanHint);
    if (c.length > 8) {
      const f = el("input", "lib-filter");
      f.type = "text";
      f.dataset.lib = "filter";
      f.placeholder = t("Filter…");
      f.value = p.filter;
      f.oninput = () => { p.filter = f.value; drawList(); };
      f.onkeydown = (e) => e.stopPropagation();
      box.append(f);
    }
    const list = el("div", "lib-picks");
    let syncBoxes, scanGen = 0;
    const drawList = () => {
      const scans = [];
      syncBoxes = skillPickerList(list, c, p.pick, p.filter, (x, cb) => {
        const r = el("label", "lib-pick" + (x.have ? " dim" : ""));
        const w = el("span", "who");
        const name = el("span", "name", x.displayName || x.name);
        if (skillProblem(x)) name.append(frontmatterTag(x));
        w.append(name, el("span", "sub", x.description || x.path || ""));
        r.append(cb, w);
        // another skill from elsewhere has its name (mora1n on Discord):
        // this one is in the library, or goes in beside it, by its own
        if (x.have && x.as) r.append(tag(t("In the library as {name}", { name: x.as }), "lib-as", t("In the library as {name}", { name: x.as })));
        else if (x.have) r.append(tag(t("in the library"), ""));
        // the library's by that name came from a folder (biubiu8802 on
        // X): this one takes its place, and it follows GitHub from then on
        else if (x.links) r.append(tag(t("links to GitHub"), "lib-as", t("The library's {name} came from a folder. This one takes its place and it updates from GitHub from then on; files of its own that differ are kept with the backups.", { name: x.name })));
        else if (x.as) r.append(tag(t("adds as {name}", { name: x.as }), "lib-as", t("The library has another skill called {name}, from elsewhere. This one goes in beside it as {as}.", { name: x.name, as: x.as })));
        list.append(r);
        if (x.scan && !x.have) { scans.push(x.scan); withCheck((k) => k.pickTag(x.scan, r)); }
      }, syncGo);
      const gen = ++scanGen;
      if (scans.length) withCheck((k) => { if (gen === scanGen) k.pickHint(scanHint, scans); });
      else { scanHint.replaceChildren(); scanHint.hidden = true; }
    };
    const calls = el("div", "note lib-scanhint lib-callspick");
    calls.hidden = true;
    box.append(list, calls);
    const foot = el("div", "lib-probefoot");
    const agentsBox = el("div");
    const drawAgents = () => agentsBox.replaceChildren(agentChips(installAgents(p), p.agents, sheetPick(agentsBox, "skills", (n) => { p.agents = n; drawAgents(); }), { names: false, all: true }));
    drawAgents();
    const where = installWhere(p, render);
    if (where) foot.append(where);
    foot.append(el("span", "note", t("for")), agentsBox, el("span", "grow"));
    foot.append(button(t("Cancel"), "", () => openInstall("")));
    const go = button("", "primary", async () => {
      go.disabled = true;
      go.textContent = t("Installing…");
      const n = p.pick.size;
      if (await change("skills/install", installBody(p, { source: p.source, paths: [...p.pick], agents: p.agents }), installedSay(p, n))) openInstall("");
      else { go.disabled = false; syncGo(); }
    });
    const syncGo = () => {
      const n = p.pick.size;
      go.textContent = n === 1 ? t("Install 1 skill") : t("Install {n} skills", { n });
      go.disabled = !n;
      every.textContent = fresh.every((x) => p.pick.has(x.path)) ? t("Select none") : t("Select all");
      callsPick(calls, c, p.pick, () => { syncBoxes(); syncGo(); });
    };
    drawList();
    syncGo();
    foot.append(go);
    box.append(foot);
    return box;
  }

  function skillChips(s, all) {
    const change = chipsChange("skills/agents", s.name, "skills");
    change.binding.all = all;
    return agentChips(withGone(all, s.agents, "skills"), s.agents, ownFirst(s.name, change),
      { problems: s.problems, via: viaFor(s), all: true, always: alwaysFor(s) });
  }
  // what a skill calls of its own repository and its agents don't get
  // (skill_calls.go): the library hasn't it, Add brings it from there, or
  // has it and doesn't give it the agents this one goes to. after, for
  // the skill's sheet, runs once Add or Give is done
  const callsLined = (s) => !!s.calls?.length && !s.missing && !s.offHere && !isGone(s);
  function skillCallsLine(s, after) {
    if (!callsLined(s)) return null;
    const line = el("div", "lib-hereline lib-callsline");
    const add = s.calls.filter((c) => !c.have), give = s.calls.filter((c) => c.have);
    const says = [];
    const part = (text, act) => {
      says.push(text);
      line.append(el("span", "note", text), act);
    };
    if (add.length) {
      part(t("Calls {names}, not in the library yet.", { names: listNames(add.map((c) => c.name)) }), button(add.length === 1 ? t("Add it too") : t("Add them too"), "link", async (e, b) => {
        b.disabled = true;
        if (!await change("skills/add-calls", { name: s.name }, (res) => t("{name} is in the library now", { name: listNames(res?.installed?.length ? res.installed : add.map((c) => c.name)) }))) b.disabled = false;
        else after?.();
      }));
    }
    if (give.length) {
      const agents = [...new Set(give.flatMap((c) => c.lacks || []))];
      const names = listNames(give.map((c) => c.have)), who = listNames(agents.map(nameOf));
      part(t("Calls {names}, not given to {agents}.", { names, agents: who }), button(give.length === 1 ? t("Give it too") : t("Give them too"), "link", async (e, b) => {
        b.disabled = true;
        if (!await change("skills/agents-some", { names: give.map((c) => c.have), agents, on: true }, t("{name} is given to {agents}", { name: names, agents: who }))) b.disabled = false;
        else after?.();
      }));
    }
    line.title = says.join(" ");
    return line;
  }
  // a skill's name, cut short before its tags are, and the box it is in,
  // which keeps the name's lines and the description's (.lib-tagroom)
  function tagRoom(name) {
    const who = el("div", "who lib-tagroom"), nm = el("div", "name");
    who.dataset.name = name;
    nm.append(el("span", "nm", name));
    return { who, nm };
  }

  function skillRow(s, all) {
    const row = el("div", "row lib-row click lib-skill" + (s.missing ? " missing" : "") + (s.offHere ? " offhere" : "") + (callsLined(s) ? " calls" : ""));
    const { who, nm } = tagRoom(s.name);
    withPlugin(nm, s, "skills");
    const c = s.check;
    const gone = isGone(s);
    if (gone) {
      // its source no longer has it: kept till the user takes it out
      const repo = gitRepoOf(s) || skillRepo(s);
      nm.append(tag(t("Removed upstream"), "warn lib-gone", repo
        ? t("{repo} no longer has this skill: it was removed there. It stays here until you remove it.", { repo })
        : t("Its source no longer has this skill: it was removed there. It stays here until you remove it.")));
    } else if (c?.status === "update" && c.held) {
      // its update has warnings the version here doesn't: it waits for the
      // user to see them (Hexguu on X; skill_update_check.go)
      nm.append(heldTag(t("Changed on GitHub since it was installed") + "\n" + checkLine(c), () => confirmUpdate(s, c.held)));
    } else if (c?.status === "update") {
      const b = tag(t("Update available"), "lib-new", t("Changed on GitHub since it was installed") + "\n" + checkLine(c));
      if (c.url) {
        b.classList.add("link");
        b.onclick = (e) => { e.stopPropagation(); browse(c.url); };
      }
      nm.append(b);
    } else if (c?.status === "unknown") {
      const b = tag(t("Not checked"), "lib-unchecked", checkError(c));
      // GitHub's limit without a token: the tag leads to where one is
      // added, Settings › Network and sharing's GitHub row
      if (c.limited && !c.limited.token) {
        b.classList.add("link");
        b.onclick = (e) => { e.stopPropagation(); openSettingsAt(e, "network", "#githubList .row"); };
      }
      nm.append(b);
    }
    // changed here since it was fetched from GitHub (#1449): an update asks
    // before it replaces that
    if (s.edited) nm.append(tag(t("Changed here"), "warn lib-edited", gitRepoOf(s)
      ? t("You changed it since it was fetched from {repo}. Updating asks before it replaces your changes.", { repo: gitRepoOf(s) })
      : t("You changed it since it was fetched from GitHub. Updating asks before it replaces your changes.")));
    // a copy in an agent that differs from the library's skill (#896): a
    // sync makes it again
    if (s.behind?.length) {
      const b = tag(t("Copy out of date"), "lib-new link lib-behind", t("The copy in {agents} differs from the library's skill. Click to copy it again.", { agents: s.behind.map(nameOf).join(", ") }));
      b.setAttribute("role", "button");
      b.tabIndex = 0;
      b.onclick = (e) => { e.stopPropagation(); change("all/sync", {}, t("Copies updated")); };
      b.onkeydown = (e) => {
        if (e.key !== "Enter" && e.key !== " ") return;
        e.preventDefault(); e.stopPropagation(); b.click();
      };
      nm.append(b);
    }
    if (s.pending) nm.append(tag(t("Not fetched yet"), "warn lib-pending", t("Not fetched on this computer yet: Update tries again")));
    if (skillProblem(s)) nm.append(frontmatterTag(s));
    if (s.manual) nm.append(manualTag(s.name));
    if (ui.lib.skillRouter && s.router === "direct" && !s.manual) nm.append(tag(t("Not through the router"), "lib-direct", t("Each agent is given it as its own skill, as with the skill router off.")));
    if (!s.missing) withCheck((c) => c.rowTag(s, ui.lib, nm, () => viewSkill(s)));
    let hereLine = null;
    if (s.offHere) {
      const b = tag(t("Skill disabled"), "link lib-offhere", t("Click to enable this skill for the selected agents."));
      b.setAttribute("role", "button");
      b.tabIndex = 0;
      b.onclick = (e) => { e.stopPropagation(); change("skills/on", { name: s.name, on: true }, t("Enabled skill {name}", { name: s.name })); };
      b.onkeydown = (e) => {
        if (e.key !== "Enter" && e.key !== " ") return;
        e.preventDefault(); e.stopPropagation(); b.click();
      };
      hereLine = el("div", "lib-hereline");
      hereLine.append(b);
    }
    who.append(nm);
    if (hereLine) who.append(hereLine);
    const callsLine = skillCallsLine(s);
    if (callsLine) who.append(callsLine);
    const sub = el("div", "sub", s.missing ? t("Its folder is gone from the library") : "");
    sub.title = s.description || "";
    who.append(s.missing ? sub : aboutSub(noteSub(s.note, sub), s));
    // where it came from is in its sheet, and in the row's tooltip: a
    // third line on every row, a path or a link mostly naming the group
    // or part it sits under, made the list hard to read (YujunT46308 on X)
    const acts = el("div", "lib-rowacts");
    // one its source no longer has has nothing to update from: Update all,
    // or a check, finds it there again if it comes back
    if (!gone && (s.kind === "github" || s.kind === "git" || s.origin)) {
      const u = button("", "lib-icon", async (e, b) => {
        if (s.edited || c?.status === "update" && c.held) return confirmUpdate(s, c?.held);
        // the spinner in place of its arrow, with the row's actions kept in
        // view while the fetch runs; then what came of it: updated,
        // nothing new, or the error
        glyphBusy(b, true);
        b.parentElement?.classList.add("busy");
        const ok = await change("skills/update", { name: s.name }, (res) => res?.current?.includes(s.name)
          ? t("{name} is already up to date", { name: s.name }) : t("{name} is updated", { name: s.name }));
        const held = ok && ui.lib.result?.warned?.[0];
        if (held) confirmUpdate(s, held);
        glyphBusy(b, false);
        b.parentElement?.classList.remove("busy");
      });
      u.append(svg(GLYPH.up, 13, 1.5));
      const gitRepo = gitRepoOf(s);
      u.title = s.origin ? t("Update from GitHub ({repo}, as CC Switch installed it)", { repo: s.origin.replace(/^https:\/\/github\.com\//, "") })
        : gitRepo ? t("Update from {repo}", { repo: gitRepo }) : t("Update from GitHub");
      if (c?.status === "current") u.title += "\n" + (gitRepo ? t("Up to date with {repo}", { repo: gitRepo }) : t("Up to date with GitHub")) + "\n" + checkLine(c);
      else if (c?.status === "update") u.title += "\n" + checkLine(c);
      if (s.edited) u.title += "\n" + t("Changed here: asks before it replaces your changes");
      acts.append(u);
    }
    // with the skill router on: kept out of it, each agent's own skill
    // (to type it as /name, or keep it in the prompt); one only for the
    // user to type is kept out anyway
    if (ui.lib.skillRouter && !s.manual) {
      const direct = s.router === "direct";
      const r = button("", "lib-icon lib-routedirect" + (direct ? " on" : ""), () => change("skills/router-direct", { name: s.name, on: !direct },
        direct ? t("{name} is listed in the skill router", { name: s.name }) : t("{name} is given to each agent as its own skill", { name: s.name })));
      r.append(svg(direct ? GLYPH.pasts : GLYPH.past, 13, 1.5));
      r.title = direct ? t("List it in the skill router") : t("Keep it out of the skill router: each agent is given it as its own skill, to type it as /{name}", { name: s.name });
      r.setAttribute("aria-pressed", direct ? "true" : "false");
      acts.append(r);
    }
    const here = button("", "lib-icon lib-here" + (s.offHere ? " on" : ""), () => change("skills/on", { name: s.name, on: !!s.offHere },
      s.offHere ? t("Enabled skill {name}", { name: s.name }) : t("Disabled skill {name}", { name: s.name })));
    here.append(svg(GLYPH.power, 13, 1.5));
    here.title = s.offHere ? t("Enable skill") : t("Disable skill");
    here.setAttribute("aria-pressed", s.offHere ? "true" : "false");
    acts.append(here);
    // the trash for every skill, as for a server: one brought in from the
    // agents (BeiWeiji on X) is put back in them from its sheet, or taken
    // off this computer (@Eternalfate__ on X: a trash that only put it
    // back left no way to)
    const rm = button("", "lib-icon danger", () => confirmRemoveSkill(s));
    rm.append(svg(GLYPH.trash, 13, 1.4));
    rm.title = t("Remove");
    acts.append(rm);
    row.append(mark(s.icon, GLYPH.skill), who, acts, skillChips(s, all));
    // the hover actions sit over the end of the name's column: the line's
    // link stays clear of them (library.css)
    if (callsLine) row.style.setProperty("--lib-acts", acts.children.length * 28 + 8 + "px");
    if (ui.picking) return pickRow(row, s.name);
    row.onclick = (e) => { if (!(ui.lib.skills.length > 1 && skillAgents().length && modPick(e, "skills", s.name))) viewSkill(s); };
    row.title = t("Read {name}'s SKILL.md", { name: s.name }) + (s.source ? "\n" + sourceSaid(s) : "");
    return row;
  }

  // Where a library skill came from, in its sheet: its repository's page,
  // a git address, or the folder it is linked from, a click away, and
  // Manage in magpie for one kept in ~/.agents/skills
  function skillSource(s) {
    if (!s.source) return null;
    const src = el("div", "lib-src");
    if (s.kind === "github") {
      const a = el("a", "lib-srclink", s.source.replace(/^https:\/\/github\.com\//, ""));
      a.href = s.source;
      a.onclick = (e) => { e.preventDefault(); e.stopPropagation(); browse(s.source); };
      src.append(a);
    } else if (s.kind === "git" && /^https?:\/\//.test(s.source)) {
      const a = el("a", "lib-srclink", s.source.replace(/^https:\/\//, ""));
      a.href = s.source;
      a.onclick = (e) => { e.preventDefault(); e.stopPropagation(); browse(s.source); };
      src.append(a);
    } else if (s.kind === "git") {
      // an SSH address (git@host:path) or a file:// one: no page to open
      const a = el("span", "lib-srclink", s.source);
      a.title = s.source;
      src.append(a);
    } else {
      src.append(el("span", "", t("linked from")), pathLink(s.source));
    }
    // kept in ~/.agents/skills, which some agents read themselves: moved
    // into the library, each of them can be turned off (tnt1223)
    if (s.shared) src.append(handOverButton([s]));
    return src;
  }
  // the same, as a line of the row's tooltip
  function sourceSaid(s) {
    if (s.kind === "github") return s.source.replace(/^https:\/\/github\.com\//, "");
    if (s.kind === "git") return s.source.replace(/^https:\/\//, "");
    return t("linked from") + " " + tilde(s.source);
  }

  // A skill its source no longer has (スライム on Discord): an update or a
  // check read the repository and found it removed there. Nothing takes
  // it out by itself; Clean up takes out every such skill of a group at
  // once, asking first, and a row's Remove takes out one.
  const isGone = (s) => !!s.gone || s.check?.status === "gone";
  // whether its update is made without a word: not one changed here, nor
  // one whose update has new warnings, which are updated from their rows
  const updatesPlainly = (s) => s.check?.status === "update" && !s.edited && !s.check.held && !isGone(s);
  function cleanUpButton(skills) {
    const b = button(t("Clean up {n}", { n: skills.length }), "action lib-updall lib-cleanup", () => confirmRemoveGone(skills));
    b.title = skills.length === 1 ? t("Remove {name}: its source no longer has it", { name: skills[0].name })
      : t("Remove the {n} skills their source no longer has", { n: skills.length });
    return b;
  }
  function confirmRemoveGone(skills) {
    const names = skills.map((s) => s.name), n = names.length;
    const repos = [...new Set(skills.map((s) => gitRepoOf(s) || skillRepo(s)).filter(Boolean))];
    const ed = el("div", "editor lib-editor lib-remove-gone");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.trash), el("b", "", n === 1 ? t("Remove {name}?", { name: names[0] }) : t("Remove {n} skills removed upstream?", { n })));
    ed.append(head);
    ed.append(el("p", "lib-confirm", repos.length === 1
      ? (n === 1 ? t("{repo} no longer has this skill: it was removed there.", { repo: repos[0] }) : t("{repo} no longer has these skills: they were removed there.", { repo: repos[0] }))
      : t("Their sources no longer have these skills: they were removed there.")));
    // each by name, and one changed here says so: removing it takes the change out too
    const list = el("ul", "lib-gonelist");
    for (const s of skills) {
      const li = el("li", "", s.name);
      if (s.edited) li.append(tag(t("Changed here"), "warn lib-edited", t("You changed it here since it was fetched.")));
      list.append(li);
    }
    ed.append(list);
    const keep = keepLines(ed, (keep) => [takenFrom(skills) + " " + (keep ? t("Their folders are moved to MegaPie's backups (Backups, at the top of the Library), not deleted.")
      : t("Their folders are deleted, with no copy kept."))], true);
    const bar = el("div", "bar");
    const go = button(n === 1 ? t("Remove") : t("Remove {n}", { n }), "primary danger-fill", async () => {
      go.disabled = true;
      if (await removeGone(names, !keep())) closeLibModal(true);
      else go.disabled = false;
    });
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click(), dirty: () => false }; // the keep box is a choice, not an edit to lose
    openLib(ed);
  }
  // only those still marked removed from their source are taken out; one
  // found there again meanwhile stays, and is said
  async function removeGone(names, noBackup) {
    try {
      const v = await api("library/skills/remove-gone", noBackup ? { names, noBackup } : { names });
      take(v);
      const res = v.result || {}, no = res.unremoved || [];
      const out = names.filter((x) => !no.some((p) => p.what === "skill:" + x));
      const done = out.length === 1 ? t("{name} removed", { name: out[0] }) : t("{n} skills removed", { n: out.length });
      if (no.length) status((out.length ? done + " · " : "") + t("{name} wasn't removed: {error}", { name: no[0].what.replace(/^skill:/, ""), error: no[0].error }) + (no.length > 1 ? " " + t("(and {n} more)", { n: no.length - 1 }) : ""), "warn", 10000);
      else report(res, done);
      render();
      return true;
    } catch (e) {
      status(e.message, "err", 6000);
      return false;
    }
  }

  // Skills kept in ~/.agents/skills (tnt1223 on Discord): agents that read
  // that folder themselves have each whatever is ticked, so none can be
  // turned off for one of them. Manage in magpie moves them into the
  // library's own folder, asking first and saying where they go; the
  // agents that read them there are ticked, and keep them till unticked.
  function handOverButton(skills) {
    const one = skills.length === 1;
    const b = button(one ? t("Manage in MegaPie") : t("Manage {n} in MegaPie", { n: skills.length }), one ? "lib-handover" : "action lib-updall lib-handover", async (e) => {
      e.stopPropagation();
      // from a skill's sheet, whose SKILL.md may be half edited: its ask
      // takes the sheet's place
      if (ui.modal?.dirty?.() && !(await confirmDiscard())) return;
      confirmHandOver(skills);
    });
    b.title = one ? t("Move it out of ~/.agents/skills into MegaPie's library, so you choose which agents get it")
      : t("Move these {n} from ~/.agents/skills into MegaPie's library, so you choose which agents get them", { n: skills.length });
    return b;
  }

  function confirmHandOver(skills) {
    const one = skills.length === 1, s = skills[0];
    const ed = el("div", "editor lib-editor lib-handover-ask");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.skill), el("b", "", one ? t("Manage {name} in MegaPie?", { name: s.name }) : t("Manage {n} skills in MegaPie?", { n: skills.length })));
    ed.append(head);
    const readers = [...new Set(skills.flatMap((x) => x.always || []))].map(nameOf).filter(Boolean).join(", ");
    // the entry only links to a folder elsewhere: only the link goes
    ed.append(el("p", "lib-confirm", one
      ? (s.sharedElsewhere ? t("Its entry in ~/.agents/skills, a link to {path}, is taken away. The folder stays where it is, and the library links to it.", { path: tilde(s.source) })
        : t("Its folder moves from {from} into MegaPie's library folder, {to}.", { from: tilde(s.shared), to: tilde(libSkillPath(s.name)) }))
      : t("Their folders move from ~/.agents/skills into MegaPie's library folder, {to}. One that only links there to a folder elsewhere keeps that folder; only the link goes.", { to: tilde(libSkillPath("")) })));
    if (readers) ed.append(el("p", "lib-confirm", one
      ? t("{agents} read ~/.agents/skills themselves. They keep it, ticked here, and you can turn it off for any of them, or on this computer only.", { agents: readers })
      : t("{agents} read ~/.agents/skills themselves. They keep them, ticked here, and you can turn each off for any of them, or on this computer only.", { agents: readers })));
    if (ui.lib.sharedSkills) ed.append(el("p", "lib-confirm", t("Every skill is kept in ~/.agents/skills now, which can't go with choosing agents. That setting goes off: MegaPie's links there are taken away, your own entries stay.")));
    ed.append(el("p", "lib-confirm lib-muted", one
      ? t("To put it back: {cmd}", { cmd: "megapie library skill hand-back " + s.name })
      : t("To put one back: {cmd}", { cmd: "megapie library skill hand-back <name>" })));
    const bar = el("div", "bar");
    const go = button(t("Move into the library"), "primary", async () => {
      go.disabled = true;
      if (await handOverSkills(skills.map((x) => x.name))) closeLibModal(true);
      else go.disabled = false;
    });
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click() };
    openLib(ed);
  }

  // where the library keeps a skill's folder: skills/<name> in its own
  function libSkillPath(name) {
    const dir = ui.lib.dir || "", sep = dir.includes("\\") ? "\\" : "/";
    return dir + sep + "skills" + (name ? sep + name : "");
  }

  async function handOverSkills(names) {
    if (ui.changing) return false;
    ui.changing = true;
    ui.page.setAttribute("aria-busy", "true");
    status(t("Moving…"), "", 120000);
    try {
      const v = await api("library/skills/hand-over", { names });
      take(v);
      status("");
      const res = v.result || {}, no = res.unmoved || [];
      const moved = names.filter((x) => !no.some((p) => p.what === "skill:" + x));
      const done = moved.length === 1 ? t("{name} is in MegaPie's library now", { name: moved[0] }) : t("{n} skills are in MegaPie's library now", { n: moved.length });
      if (no.length) status((moved.length ? done + " · " : "") + t("{name} wasn't moved: {error}", { name: no[0].what.replace(/^skill:/, ""), error: no[0].error }) + (no.length > 1 ? " " + t("(and {n} more)", { n: no.length - 1 }) : ""), "warn", 10000);
      else report(res, done);
      return true;
    } catch (e) {
      status(e.message, "err", 6000);
      return false;
    } finally {
      ui.changing = false;
      ui.page.removeAttribute("aria-busy");
      render();
    }
  }

  // A skill's trash asks first. One brought in from the agents (back) is
  // taken off this computer from here (@Eternalfate__ on X: its trash only
  // ever put it back): the sheet names the folder that goes, the one the
  // import moved in, or its entry in ~/.agents/skills, which the import
  // only linked to; a folder elsewhere it linked to stays, and so does an
  // agent's own skill by its name. Put back is the sheet's other way.
  function confirmRemoveSkill(s) {
    const back = !s.missing && s.back?.length ? s.back.map(nameOf).join(", ") : "";
    const ed = el("div", "editor lib-editor");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.trash), el("b", "", t("Remove {name}?", { name: s.name })));
    ed.append(head);
    // linked from ~/.agents/skills, the import's own: its entry there goes
    const fromShared = back && s.kind === "folder" && s.shared && !s.sharedElsewhere;
    const own = s.kind !== "folder" && !s.missing || fromShared;
    const path = tilde(fromShared ? s.shared : s.kind === "folder" ? s.source : libSkillPath(s.name));
    const theirs = back ? (ui.lib.problems || []).filter((p) => p.own && p.agent && p.what === "skill:" + s.name).map((p) => nameOf(p.agent)) : [];
    // its folder gone, nothing of it is left on disk to keep or delete
    const keep = keepLines(ed, (keep) => s.missing ? [t("It will be removed from the library and the agents it was given to.")] : back ? [!own
      ? t("It is taken out of every agent it was given to. The folder it was linked from, {path}, stays where it is.", { path })
      : keep ? t("It is taken out of every agent it was given to, and its folder, {path}, is moved to MegaPie's backups.", { path })
      : t("It is taken out of every agent it was given to, and its folder, {path}, is deleted, with no copy kept.", { path }),
    theirs.length && t("{agents} keep their own skill by this name: it isn't the library's, and stays as it is.", { agents: theirs.join(", ") })]
      : [!own
      ? t("It is taken out of every agent it was given to. The folder it was linked from stays where it is.")
      : keep ? t("It is taken out of every agent it was given to, and its folder is moved to MegaPie's backups.")
      : t("It is taken out of every agent it was given to, and its folder is deleted, with no copy kept.")], own);
    const bar = el("div", "bar");
    const body = () => ({ name: s.name, ...back && { delete: true }, ...!keep() && { noBackup: true } });
    const go = button(t("Remove"), "primary danger-fill", async () => { if (await change("skills/remove", body(), t("{name} removed", { name: s.name }))) closeLibModal(true); });
    // given back to the agents as they had it before it was brought in
    if (back) bar.append(button(t("Put back in {agents}", { agents: back }), "lib-putback", async () => {
      if (await change("skills/remove", { name: s.name }, t("{name} went back to {agents}", { name: s.name, agents: back }), undefined, t("Saving…"))) closeLibModal(true);
    }));
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click(), dirty: () => false }; // the keep box is a choice, not an edit to lose
    openLib(ed);
  }

  // A skill's files, read and edited here (refeccd on Discord: skills
  // handed over from ~/.agents/skills had no other place to be edited).
  // Markdown is shown as it reads, its front matter as rows; Save writes
  // the library's folder, so every agent given the skill gets it.
  async function viewSkill(s, file = "") {
    const ed = el("div", "editor lib-editor lib-reader lib-skillfile");
    const head = el("div", "ehead");
    const pick = el("button", "lib-filepick");
    pick.type = "button";
    pick.hidden = true;
    head.append(mark(s.icon, GLYPH.skill), el("b", "", s.name), pick, el("span", "grow"));
    const body = el("div", "lib-skillbody");
    const bar = el("div", "bar");
    // the user's note on it (youyo.p_10001 on Discord), over its files:
    // the library's own, never in a file an agent reads. Save shows once
    // it's changed, and saves the file being edited with it
    let was = s.note || "", note = was;
    const noteDirty = () => note.trim() !== was;
    const keep = button(t("Save"), "primary", () => save());
    keep.hidden = true;
    const noteIn = noteBox(was, t("e.g. For the weekly report; the other PDF skill is for forms"), (v) => { note = v; keep.hidden = !!ta || !noteDirty(); });
    const noteRow = el("div", "lib-skillnote");
    noteRow.append(...field(t("Note"), noteIn, noteHint()));
    const check = el("div", "lib-scanbox");
    const src = skillSource(s);
    if (src) src.classList.add("lib-skillsrc");
    // what it calls and its agents don't get, said here too, where it is
    // opened (seeridia on X), with the row's Add and Give; drawn again
    // from the page's own once either is done or a file is saved
    const calls = el("div", "lib-skillcalls");
    const drawCalls = () => {
      const line = skillCallsLine(ui.lib?.skills?.find((x) => x.name === s.name) || s, drawCalls);
      calls.replaceChildren(...line ? [line] : []);
      calls.hidden = !line;
    };
    drawCalls();
    ed.append(head, ...src ? [src] : [], calls, noteRow, check, body, bar);
    let cur = null, ta = null;
    const lf = (x) => x.replace(/\r\n?/g, "\n");
    const fileDirty = () => !!(ta && cur && ta.value !== lf(cur.text));
    ui.modal = { save: () => save(), dirty: () => fileDirty() || noteDirty() };
    const saveNote = async () => {
      if (!noteDirty()) return true;
      if (!(await change("skills/note", { name: s.name, note }, t("{name} saved", { name: s.name })))) return false;
      was = note = note.trim();
      keep.hidden = true;
      return true;
    };
    const read = async (f) => {
      body.replaceChildren(el("pre", "lib-md", "…"));
      try {
        cur = await api("library/skill?name=" + encodeURIComponent(s.name) + (f ? "&file=" + encodeURIComponent(f) : ""));
        show();
      } catch (e) {
        body.replaceChildren(el("pre", "lib-md", e.message));
        bar.replaceChildren(removeIt(), el("span", "grow"), button(t("Close"), "", closeLibModal));
      }
    };
    // taken out from its sheet too, as every other kind's editor does
    // (windy on Discord: only the row's trash, shown on hover, took one
    // out, and a skill whose folder is gone opens here to its error)
    const removeIt = () => button(t("Remove from the library"), "danger lib-skillrm", () => confirmRemoveSkill(s));
    const swap = async (f) => {
      if (f === cur?.file || fileDirty() && !(await confirmDiscard())) return;
      ta = null;
      read(f);
    };
    pick.onclick = (e) => {
      e.stopPropagation();
      openProtoMenu(pick, cur.files.map((f) => ({ v: f, name: f, literalName: true, note: "" })), cur.file, swap, "Files");
    };
    const show = () => {
      ta = null;
      pick.hidden = !(cur.files?.length > 1);
      pick.replaceChildren(el("span", "", cur.file), svg(CHEV, 10, 1.7));
      const view = rendered(cur);
      body.replaceChildren(view);
      drawCalls();
      const where = el("span", "note");
      where.append(pathLink(cur.path));
      keep.hidden = !noteDirty();
      bar.replaceChildren(removeIt(), where, el("span", "grow"), button(t("Edit"), "", edit), button(t("Close"), "", closeLibModal), keep);
    };
    const edit = () => {
      ta = el("textarea", "lib-text lib-skilltext");
      ta.spellcheck = false;
      ta.value = lf(cur.text);
      ta.onkeydown = (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Escape") return;
        e.stopPropagation();
        if ((e.metaKey || e.ctrlKey) && e.key === "s") { e.preventDefault(); save(); }
      };
      body.replaceChildren(ta);
      const note = el("span", "note lib-reaches", t("Saved in the library: every agent given {name} gets it", { name: s.name }) + " · " + (/^Mac/.test(navigator.platform) ? "⌘S" : "Ctrl+S"));
      bar.replaceChildren(note, el("span", "grow"), button(t("Cancel"), "", async () => { if (!fileDirty() || await confirmDiscard()) show(); }), button(t("Save"), "primary", save));
      ta.focus({ preventScroll: true });
      ta.setSelectionRange(0, 0);
    };
    const save = async () => {
      if (!(await saveNote()) || !ta) return;
      if (!fileDirty()) return show();
      const f = cur.file;
      if (await change("skills/save", { name: s.name, file: f, text: ta.value, was: cur.text }, t("{name} saved", { name: f }))) {
        ta = null;
        read(f);
      }
    };
    openLib(ed);
    read(file);
    withCheck((c) => c.viewSection(s.name, check, { open: (f) => swap(f), remove: () => confirmRemoveSkill(s) }));
  }
  // a skill's file as it reads: Markdown drawn, front matter as rows
  // (name, description), anything else as its text
  function rendered(f) {
    if (!/\.(md|markdown)$/i.test(f.file) || !window.mdRender) return el("pre", "lib-md", f.text);
    const text = f.text.replace(/\r\n?/g, "\n");
    const box = el("div", "lib-mdview");
    const m = text.match(/^---\n([\s\S]*?)\n---[ \t]*(?:\n|$)/);
    if (m) {
      const meta = [];
      for (const line of m[1].split("\n")) {
        const kv = line.match(/^([\w.-]+):\s*(.*)$/);
        if (kv) meta.push([kv[1], kv[2]]);
        else if (meta.length && line.trim()) meta[meta.length - 1][1] += " " + line.trim();
      }
      const dl = el("dl", "lib-fm");
      for (const [k, v] of meta) dl.append(el("dt", "", k), el("dd", "", v.replace(/^[>|][-+]?\s*/, "").trim().replace(/^(["'])(.*)\1$/, "$2")));
      if (meta.length) box.append(dl);
    }
    box.append(window.mdRender(m ? text.slice(m[0].length) : text));
    return box;
  }

  // its SKILL.md sets disable-model-invocation (sunset3279 on Discord):
  // the model doesn't use it on its own, only a /name the user types
  function manualTag(name) {
    return tag(t("Manual only"), "lib-manual", t("Its SKILL.md sets disable-model-invocation: Claude Code runs it only when you type /{name}, never on its own.", { name }));
  }

  function skillProblem(s) {
    return s?.frontmatterError ? t("SKILL.md front matter could not be read; its folder name is shown and its metadata is ignored") : "";
  }

  function frontmatterTag(s) {
    return tag(t("Front matter unreadable"), "warn", skillProblem(s));
  }

  // What the skill check found in skills outside the library (Hexguu on X:
  // the ones already installed), opened by their tag, before any is brought
  // in. Each is { key: its name in the check, name: said when the sheet has
  // several, path: where it is, rel: its place under path, remove }. An
  // MCP server outside it is opened the same way: { key, line: what it
  // runs or reaches, remove }, and so is a plugin an agent installed; of is
  // which of the check's kinds they are.
  const foundCheck = (f) => ({ key: f.name, name: f.name, path: f.path, remove: () => confirmRemoveFoundSkill(f) });

  function foundSkillRow(f) {
    const row = el("div", "row lib-row lib-found");
    const { who, nm } = tagRoom(f.name);
    nm.firstChild.title = f.name;
    if (skillProblem(f)) nm.append(frontmatterTag(f));
    if (f.manual) nm.append(manualTag(f.name));
    withCheck((c) => c.found.rowTag(f.name, ui.lib, nm, () => openFoundCheck(f.name, [foundCheck(f)])));
    who.append(nm);
    const sub = el("div", "sub", skillProblem(f) || f.description || "");
    sub.title = skillProblem(f) || f.description || "";
    who.append(sub);
    // put in the library's own folder by hand, not listed by it (#595)
    if (f.library) { const src = el("div", "lib-src"); src.append(el("span", "", t("in the library's folder, not listed")), pathLink(f.library)); who.append(src); }
    if (f.shared) { const src = el("div", "lib-src"); src.append(el("span", "", t("shared in")), pathLink(f.shared)); who.append(src); }
    if (f.link) { const src = el("div", "lib-src"); src.append(el("span", "", t("linked from")), pathLink(f.link)); who.append(src); }
    const have = el("div", "lib-have");
    // an agent with a copy of the very same files has it as much as one
    // with the folder itself: it isn't said to differ
    haveIcons(have, [...f.agents, ...(f.copies || [])], "sameSkills", { title: (name, ids) => f.agents.includes(ids[0]) ? name : name + " — " + t("{agents} has the very same files; bringing it in gives it the library's, its copy kept with the backups", { agents: name }) });
    row.append(glyph(GLYPH.skills), who, have);
    if (f.others?.length) row.append(tag(t("differs in {agents}", { agents: fewNames(f.others) }), "warn", t("{agents} has another skill by this name; bringing this one in leaves that one as it is", { agents: f.others.map(nameOf).join(", ") })));
    const b = button(t("Bring in"), "action", (e, b) => bringInMenu(b, "skills", [f]));
    b.title = f.library ? t("Lists it in the library where it is, nothing moved: you can give it to any agent")
      : f.shared ? t("Keeps it where it is in the shared skills folder and links to it: you can give it to any agent")
      : f.link ? t("Keeps a link to where it is: {agents} go on having it, and you can give it to the others", { agents: [...f.agents, ...(f.copies || [])].map(nameOf).join(", ") })
      : t("Moves it into the library and links it back: {agents} go on having it, and you can give it to the others", { agents: [...f.agents, ...(f.copies || [])].map(nameOf).join(", ") });
    // gone from the agents without bringing it in first (#1303)
    const rm = button("", "lib-icon danger", () => confirmRemoveFoundSkill(f));
    rm.append(svg(GLYPH.trash, 13, 1.4));
    rm.title = t("Remove");
    // picking, a row is its box, as Finder's are in a selection: its own
    // buttons give way to the bar's
    if (ui.pickFound === "skills") return foundPickRow(row, f.name);
    row.append(b, rm);
    row.onclick = (e) => { if (foundShown().length > 1) modPick(e, "skills", f.name, true); };
    return row;
  }

  // An agent's own skill by a library skill's name: its own, with where it
  // is, and the two ways to settle it. Use the library's sets its own aside
  // with the backups; Keep takes the library's off the agent, when it's
  // given, and is needed only then.
  function sameNameRow(f) {
    const row = el("div", "row lib-row lib-found lib-samename");
    const { who, nm } = tagRoom(f.name);
    nm.firstChild.title = f.name;
    if (skillProblem(f)) nm.append(frontmatterTag(f));
    if (f.manual) nm.append(manualTag(f.name));
    withCheck((c) => c.found.rowTag(f.path, ui.lib, nm, () => openFoundCheck(f.name, [{ key: f.path, path: f.path }])));
    who.append(nm);
    const sub = el("div", "sub", skillProblem(f) || f.description || "");
    sub.title = skillProblem(f) || f.description || "";
    who.append(sub);
    who.append(copySrc(f.path, f.changed, f.link));
    const have = el("div", "lib-have");
    haveIcons(have, f.agents, "sameSkills");
    const agents = f.agents.map(nameOf).join(", ");
    row.append(glyph(GLYPH.skills), who, have);
    // kept, an update doesn't reach it: said when the library's is newer
    const newer = !f.same && f.changed && f.libChanged && f.libChanged > f.changed;
    row.append(f.same
      ? tag(t("same as the library's"), "", t("{agents} has a copy of the library's {name}, the very same files", { agents, name: f.name }))
      : newer ? tag(t("the library's is newer"), "warn", t("The library's {name} changed after {agents}'s own", { agents, name: f.name }))
      : tag(t("not the library's"), "warn", t("The library has another skill called {name}; this one is {agents}'s own", { agents, name: f.name })));
    if (!f.same) {
      const cmp = button(t("Compare"), "action lib-compare", () => openCopies(f.name));
      cmp.title = t("The library's and each agent's copy of {name}, what differs, and which one to keep", { name: f.name });
      row.append(cmp);
    }
    const own = (ids) => Object.fromEntries(ids.map((id) => [id, [f.name]]));
    const use = button(t("Use the library's"), "action", () => change("skills/use-library-all", { own: own(f.agents) },
      t("{agent} has the library's {name} now; its own is kept with the backups", { agent: agents, name: f.name })));
    use.title = t("Sets {agent}'s own {name} aside with the backups and gives it the library's in its place", { agent: agents, name: f.name });
    row.append(use);
    // given the library's, it is in the agent's way: kept, it isn't given
    if (f.given?.length) {
      const given = f.given.map(nameOf).join(", ");
      const keep = button(t("Keep {agent}'s", { agent: given }), "action", () => change("skills/keep-own-all", { own: own(f.given) },
        t("{agent} keeps its own {name}", { agent: given, name: f.name })));
      row.append(keep);
    }
    return row;
  }

  // A skill's chips, asking first when an agent lit has a skill of its own
  // by that name (629911dw on X): keep its own, the library's not given to
  // it, or the library's in its place, its own set aside with the backups.
  // Nothing the user made is written over without that choice.
  function ownFirst(name, go) {
    const differs = (id) => (ui.lib.sameNameSkills || []).some((f) => f.name === name && !f.same && f.agents.includes(id));
    const w = (next, c) => {
      // a way chosen settles it without asking (#9872)
      if (ui.lib.skillOwnWay === "keep" || ui.lib.skillOwnWay === "library") return go(next, c);
      const lit = litOf(c.parentElement);
      const ask = next.filter((id) => !lit.includes(id) && differs(id));
      if (!ask.length) return go(next, c);
      const rest = next.filter((id) => !ask.includes(id));
      const moved = () => [...rest].sort().join() !== [...lit].sort().join();
      confirmOwnSkill(name, ask, async () => { if (moved()) await go(rest, c); }, async () => {
        if (moved()) await go(rest, c);
        const agents = ask.map(nameOf).join(", ");
        return change("skills/use-library-all", { own: Object.fromEntries(ask.map((id) => [id, [name]])) },
          t("{agent} has the library's {name} now; its own is kept with the backups", { agent: agents, name }));
      });
    };
    w.rows = go.rows;
    w.key = go.key;
    w.used = go.used;
    w.binding = go.binding;
    return w;
  }

  function confirmOwnSkill(name, ids, keep, use) {
    const agents = ids.map(nameOf).join(", ");
    const ed = el("div", "editor lib-editor lib-ownask");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.skills), el("b", "", t("{agents} has its own {name}", { agents, name })));
    ed.append(head);
    const fs = ids.map((id) => (ui.lib.sameNameSkills || []).find((x) => x.name === name && x.agents.includes(id))).filter(Boolean);
    if (fs[0]?.libPath) ed.append(copySrc(fs[0].libPath, fs[0].libChanged, "", t("Library")));
    for (const f of new Set(fs)) ed.append(copySrc(f.path, f.changed, f.link, ids.length > 1 ? f.agents.filter((id) => ids.includes(id)).map(nameOf).join(", ") : ""));
    ed.append(el("p", "lib-confirm", t("Keep: {agents} goes on with its own, and isn't given the library's.", { agents })));
    ed.append(el("p", "lib-confirm", t("Use the library's: its own is moved to MegaPie's backups, where you can get it back, and the library's goes in its place.")));
    const bar = el("div", "bar");
    const k = button(ids.length > 1 ? t("Keep their own") : t("Keep {agent}'s", { agent: agents }), "primary", async () => { closeLibModal(true); await keep(); });
    const go = button(t("Use the library's"), "", async () => { if (await use()) closeLibModal(true); });
    bar.append(el("span", "grow"), k, go);
    ed.append(bar);
    ui.modal = { save: () => k.click() }; // the safe one: nothing the user made moves
    openLib(ed);
  }

  // The library's skill and each agent's own copy by its name that
  // differs, with its place and time (#9872): what differs from the
  // library's is shown for each copy, and the one used is the library's
  // and every agent's; each other is kept with the backups.
  function openCopies(name) {
    const copies = (ui.lib.sameNameSkills || []).filter((f) => f.name === name && !f.same);
    if (!copies.length) return;
    const ed = el("div", "editor lib-editor lib-copies");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.skills), el("b", "", name));
    ed.append(head);
    const pick = (from, said) => async () => { if (await change("skills/pick-copy", { name, path: from }, said)) closeLibModal(true); };
    const line = (who, p, at, link, from) => {
      const r = el("div", "lib-copy");
      const w = el("div", "who");
      w.append(el("div", "name", who), copySrc(p, at, link));
      r.append(w);
      if (from) {
        const wrap = el("div", "ag-diff-wrap lib-diffwrap");
        wrap.hidden = true;
        const d = button(t("Differences"), "action lib-diffbtn", () => {
          wrap.hidden = !wrap.hidden;
          d.setAttribute("aria-expanded", String(!wrap.hidden));
          if (!wrap.hidden && !wrap.childElementCount) showDiff(wrap, name, from, who);
        });
        d.setAttribute("aria-expanded", "false");
        r.append(d);
        r.append(button(t("Use this one"), "action lib-usecopy", pick(from, t("{agent}'s {name} is the library's now; the others are kept with the backups", { agent: who, name }))));
        return [r, wrap];
      }
      r.append(button(t("Use this one"), "action lib-usecopy", pick("", t("Every agent has the library's {name} now; their own are kept with the backups", { name }))));
      return [r];
    };
    ed.append(...line(t("Library"), copies[0].libPath, copies[0].libChanged, ""));
    for (const f of copies) ed.append(...line(f.agents.map(nameOf).join(", "), f.path, f.changed, f.link, f.path));
    ed.append(el("p", "lib-confirm", t("The one you use goes to every agent here; each other copy is moved to MegaPie's backups, where you can get it back.")));
    ui.modal = { save: () => {} };
    openLib(ed);
  }
  async function showDiff(wrap, name, path, who) {
    wrap.append(el("div", "ag-diff-loading", t("Comparing…")));
    let files;
    try { files = await api("library/skills/diff", { name, path }); } catch (e) { wrap.replaceChildren(el("div", "ag-diff-loading", e.message)); return; }
    const out = el("div", "ag-diff");
    out.append(el("div", "lib-diffkey", t("− the library's · + {agent}'s", { agent: who })));
    for (const f of files || []) {
      const file = el("div", "ag-diff-file");
      file.append(el("div", "ag-diff-path", f.path));
      const row = (op, text, cls) => {
        const l = el("div", "ag-diff-line" + (cls ? " " + cls : ""));
        const c = el("code");
        c.textContent = text;
        l.append(el("span", "op", op), c);
        return l;
      };
      if (f.binary) file.append(row("", t("Not text; it differs"), "lib-diffnote"));
      for (const d of f.lines || []) file.append(d.op === "…" ? row("⋯", "", "lib-diffgap") : row(d.op === " " ? "" : d.op === "-" ? "−" : "+", d.text, d.op === "-" ? "del" : d.op === "+" ? "add" : ""));
      if (f.cut) file.append(row("", t("More differs than is shown"), "lib-diffnote"));
      out.append(file);
    }
    if (!files?.length) out.append(el("div", "ag-diff-loading", t("The same files")));
    wrap.replaceChildren(out);
  }

  // asked first, as a row's Remove asks: one alone is said as its row's
  // sheet says it; several, how many and where they go
  function confirmRemoveFoundSome(some) {
    const names = some.map((f) => f.name), n = names.length;
    const ed = el("div", "editor lib-editor");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.trash), el("b", "", n === 1 ? t("Remove {name}?", { name: names[0] }) : t("Remove {n} skills?", { n })));
    ed.append(head);
    // kept: folders moved to the backups, or deleted when no copy is kept,
    // an entry in ~/.agents/skills too: it leaves that folder either way
    // (@Eternalfate__ on X: most skills are there, and had no tick)
    const linked = some.filter((f) => f.link).length, kept = n - linked;
    const keep = keepLines(ed, (keep) => n === 1 ? foundSaid(some[0], keep) : (() => {
      const lines = [];
      const agents = [...new Set(some.flatMap((f) => [...f.agents, ...(f.copies || [])]))].map(nameOf).filter(Boolean);
      if (agents.length) lines.push(t("They are taken out of {agents}.", { agents: agents.join(", ") }));
      const shared = some.filter((f) => f.shared && !f.link).length;
      const where = [];
      if (kept) where.push(keep ? t("{n} folders are moved to MegaPie's backups (Backups, at the top of the Library), not deleted.", { n: kept })
        : t("{n} folders are deleted, with no copy kept.", { n: kept }));
      if (linked) where.push(t("{n} linked from folders of your own are only unlinked: those folders stay where they are.", { n: linked }));
      lines.push(where.join(" "));
      if (shared) lines.push(keep ? t("{n} have an entry in the shared skills folder, which goes to the backups too, so no agent reads them from there.", { n: shared })
        : t("{n} have an entry in the shared skills folder, which is deleted too, so no agent reads them from there.", { n: shared }));
      if (some.some((f) => f.others?.length)) lines.push(t("Another agent's own skill by one of these names stays."));
      return lines;
    })(), kept > 0);
    const bar = el("div", "bar");
    const go = button(n === 1 ? t("Remove") : t("Remove {n}", { n }), "primary danger-fill", async () => { go.disabled = true; if (await removeFoundSome(names, !keep())) closeLibModal(true); else go.disabled = false; });
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click(), dirty: () => false }; // the keep box is a choice, not an edit to lose
    openLib(ed);
  }

  // as the library's Remove… (#1852): the ones taken out leave the list and
  // the picks; one that couldn't be stays picked and says why on its row;
  // none taken out (the change refused) leaves the sheet open with why
  async function removeFoundSome(names, noBackup) {
    const what = (p) => p.what.replace(/^skill:/, "");
    try {
      const v = await api("library/skills/remove-found-some", noBackup ? { names, noBackup } : { names });
      take(v);
      const res = v.result || {}, no = res.unremoved || [];
      foundErrs.clear();
      for (const p of no) foundErrs.set(what(p), p.error);
      const gone = names.filter((x) => !foundErrs.has(x));
      for (const x of gone) foundPicked.delete(x);
      const done = gone.length === 1 ? t("{name} removed", { name: gone[0] }) : t("{n} skills removed", { n: gone.length });
      if (no.length) status((gone.length ? done + " · " : "") + t("{name} wasn't removed: {error}", { name: what(no[0]), error: no[0].error }) + (no.length > 1 ? " " + t("(and {n} more)", { n: no.length - 1 }) : ""), "warn", 10000);
      else report(res, done);
      render();
      return true;
    } catch (e) {
      status(e.message, "err", 6000);
      foundErrs.clear();
      if (names.length === 1) foundErrs.set(names[0], e.message);
      render();
      return false;
    }
  }

  // what removing one skill of the agents' own does, its folder kept in
  // the backups or (keep false) deleted
  function foundSaid(f, keep) {
    const agents = [...f.agents, ...(f.copies || [])].map(nameOf).filter(Boolean);
    return [
      !agents.length ? (keep ? t("Its folder is moved to MegaPie's backups.") : t("Its folder is deleted, with no copy kept."))
        : f.link ? t("It is taken out of {agents}. The folder it was linked from stays where it is.", { agents: agents.join(", ") })
        : keep ? t("It is taken out of {agents}, and its folder is moved to MegaPie's backups.", { agents: agents.join(", ") })
        : t("It is taken out of {agents}, and its folder is deleted, with no copy kept.", { agents: agents.join(", ") }),
      // its entry in ~/.agents/skills leaves it either way, deleted with
      // its folder when no copy is kept; a link there only goes
      f.shared && (f.link ? t("Its link in {path} goes too, so no agent reads it from there.", { path: f.shared })
        : keep ? t("Its entry in {path} goes to the backups too, so no agent reads it from there.", { path: f.shared })
        : t("Its entry in {path} is deleted too, so no agent reads it from there.", { path: f.shared })),
      f.others?.length && t("{agents} has another skill by this name; that one stays.", { agents: f.others.map(nameOf).join(", ") }),
    ];
  }

  function confirmRemoveFoundSkill(f) {
    const ed = el("div", "editor lib-editor");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.trash), el("b", "", t("Remove {name}?", { name: f.name })));
    ed.append(head);
    const keep = keepLines(ed, (keep) => foundSaid(f, keep), !f.link);
    const bar = el("div", "bar");
    const go = button(t("Remove"), "primary danger-fill", async () => { if (await change("skills/remove-found", keep() ? { name: f.name } : { name: f.name, noBackup: true }, t("{name} removed", { name: f.name }))) closeLibModal(true); });
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click(), dirty: () => false }; // the keep box is a choice, not an edit to lose
    openLib(ed);
  }
  const asked = new Set(); // skills whose description has been asked for

  // The descriptions skills.sh doesn't list, read from each SKILL.md.
  async function describeSkills() {
    // a repository's card names its skills: only a skill's own card waits for its about
    const ids = (market.skills.items ? entriesOf("skills").slice(0, market.skills.shown) : []).filter((x) => !x.skills && !x.description && !asked.has(x.id)).map((x) => x.id).slice(0, 60);
    if (!ids.length) return;
    ids.forEach((id) => asked.add(id));
    try {
      const about = await api("library/market/about", { ids });
      const names = new Map();
      for (const x of market.skills.items || []) if (about[x.id]) { x.description = about[x.id]; names.set(x.id, x.name); }
      for (const [id, d] of Object.entries(about)) {
        const p = document.querySelector(`.mk-card[data-id="${CSS.escape(id)}"] .mk-desc`);
        if (p && d) { aboutIn(p, names.get(id), d, true); p.classList.remove("wait"); }
      }
    } catch {}
    for (const p of document.querySelectorAll(".mk-desc.wait")) { p.classList.remove("wait"); p.textContent = ""; }
  }

  // What a list shows, a card each. skills.sh lists a repository's skills
  // one by one (Ethereal499 on X: mattpocock/skills' all apart), so two or
  // more from one repository are one card, the repository, where it first
  // comes in the list; it opens on its skills, to pick all or a few.
  // magpie's own keep cards of their own.
  function entriesOf(kind) {
    const m = market[kind];
    const pick = sortOf("mktSkills", SKILL_MKT_SORTS);
    if (m.entriesFor === m.items && m.entriesBy === pick) return m.entries;
    const by = new Map(), out = [];
    for (const x of m.items) {
      if (x.featured || !x.source) { out.push(x); continue; }
      const k = x.source.toLowerCase();
      let g = by.get(k);
      if (!g) { g = { repo: x.source, icon: x.icon, skills: [] }; by.set(k, g); out.push(g); }
      g.skills.push(x);
    }
    m.entries = out.map((e) => (e.skills?.length === 1 ? e.skills[0] : e));
    // the most installed first, a repository's card by its skills' installs
    // together, as its card counts them; the rest keep their order
    if (pick === "installs") m.entries.sort((a, b) => installsOf(b) - installsOf(a));
    m.entriesFor = m.items;
    m.entriesBy = pick;
    return m.entries;
  }

  // ---------- a skill's download (download.go) ----------
  // A bar that fills as the skill's files come, or runs along while their
  // size isn't known, with × to stop it: nothing of it is kept. One that
  // fails says why in the bar's place, with Try again, and × takes it away
  // (NiroD721 on X: a bad line was "Adding…" for minutes, with no way out).
  // run(job, ctl) makes the request that downloads, naming it job, and
  // calls ctl.installing() once the library's change begins, which can't
  // be stopped. The promise is run's answer, or null once × gave it up;
  // its stop() is that ×. onState hears "run", "failed" (with the error)
  // and "" (over).
  function download(box, run, onState) {
    let stop = () => {};
    const done = new Promise((resolve) => {
      const settle = (v) => { stop = () => {}; box.dataset.dl = ""; onState?.(""); resolve(v); };
      const go = () => {
        const job = "dl-" + Date.now().toString(36) + Math.random().toString(36).slice(2, 8);
        let over = false, timer = 0;
        const end = () => { over = true; clearTimeout(timer); };
        const track = el("div", "lib-dl-track wait");
        const fill = el("div", "lib-dl-fill");
        track.append(fill);
        track.setAttribute("role", "progressbar");
        track.setAttribute("aria-label", t("Downloading…"));
        const x = dlX(t("Cancel"), () => stop());
        const bar = el("div", "lib-dl");
        bar.append(track, x);
        box.replaceChildren(bar);
        box.dataset.dl = "run";
        onState?.("run");
        stop = () => {
          end();
          api("library/download/cancel", { job }).catch(() => {});
          settle(null);
        };
        const ctl = { installing: () => { x.hidden = true; track.classList.remove("wait"); fill.style.transform = "none"; } };
        const poll = async () => {
          const st = await api("library/download?job=" + encodeURIComponent(job)).catch(() => null);
          if (over) return;
          if (st?.phase === "install") ctl.installing();
          else if (st?.phase === "download") {
            const known = st.total > 0, f = known ? Math.min(1, st.got / st.total) : 0;
            track.classList.toggle("wait", !known);
            fill.style.transform = known ? `scaleX(${f})` : "";
            if (known) track.setAttribute("aria-valuenow", Math.round(f * 100));
            else track.removeAttribute("aria-valuenow");
          }
          timer = setTimeout(poll, 250);
        };
        timer = setTimeout(poll, 120);
        run(job, ctl).then((v) => {
          if (over) return;
          end();
          settle(v);
        }, (e) => {
          if (over) return;
          end();
          if (e.code === "download_cancelled") return settle(null);
          const failed = el("div", "lib-dl failed");
          const said = el("span", "lib-dl-err", e.message);
          said.title = e.message;
          failed.append(said, button(t("Try again"), "lib-dl-again", go), dlX(t("Remove"), () => settle(null)));
          box.replaceChildren(failed);
          box.dataset.dl = "failed";
          stop = () => settle(null);
          onState?.("failed", e.message);
        });
      };
      go();
    });
    done.stop = () => stop();
    return done;
  }
  function dlX(label, onclick) {
    const b = el("button", "lib-dl-x");
    b.type = "button";
    b.title = label;
    b.setAttribute("aria-label", label);
    b.append(svg(GLYPH.x, 10, 1.7));
    b.onclick = (e) => { e.stopPropagation(); onclick(); };
    return b;
  }

  // a market skill's Add: its download shown in the button's place
  function addSkillButton(x) {
    if (x.have) return addButton(x);
    const slot = el("span", "mk-addslot");
    slot.onclick = (e) => e.stopPropagation(); // the card behind opens its sheet
    const b = button(t("Add"), "action mk-add", async () => {
      const ok = await download(slot, (job, ctl) => checkedAdd(x, job, ctl));
      if (!ok && slot.isConnected) slot.replaceChildren(b);
    });
    slot.append(b);
    return slot;
  }

  function skillCard(x) {
    const c = el("div", "mk-card click" + (x.have ? " have" : ""));
    c.dataset.id = x.id;
    const top = el("div", "mk-top");
    const who = el("div", "mk-who");
    const nm = el("div", "mk-name");
    nm.append(el("span", "mk-title", x.name));
    if (x.official) { const o = el("span", "mk-official"); o.append(svg(CHECK, 9, 2.2)); o.title = t("Official — from the team that makes it"); nm.append(o); }
    who.append(nm);
    const meta = el("div", "mk-meta");
    meta.append(el("span", "mk-pub", x.source));
    who.append(meta);
    top.append(logo(x.icon, x.source), who);
    const d = descIn("mk-desc" + (x.description ? "" : " wait"), x, true);
    forAll(who, d);
    const foot = el("div", "mk-foot");
    // magpie's own skill has no count until skills.sh lists it
    // a trending skill's recent count isn't all its installs: none is told
    if (x.installs) {
      const n = el("span", "mk-installs");
      n.append(svg(GLYPH.down, 11, 1.5), el("span", "", compact(x.installs)));
      n.title = t("{n} installs", { n: x.installs.toLocaleString(intlLang()) });
      foot.append(n);
    }
    foot.append(el("span", "grow"), addSkillButton(x));
    c.append(top, d, foot);
    c.onclick = () => skillSheet(x);
    c.title = t("About {name}", { name: x.name });
    return c;
  }

  // a card's Add: the skill's files are checked first (fetched as adding
  // it would, and kept for it); a warning, or a check that couldn't be
  // made, opens its sheet to show it instead of adding
  // A download that broke is said on the card, with Try again (download).
  async function checkedAdd(x, job, ctl) {
    const c = await loadCheck();
    const r = c && await c.market(x, job);
    if (!r || c.warns(r)) { skillSheet(x, r); return false; }
    ctl?.installing();
    return addSkill(x, undefined, job);
  }

  async function addSkill(x, agents, job, s) {
    let body = { source: x.source, id: x.skillId };
    if (agents) body.agents = agents;
    if (job) body.job = job;
    const p = s && installProject(s);
    if (p) body = installBody(s, body);
    const ok = await change("market/skill", body, p ? t("{skill} is in {name} for {agents}", { skill: x.name, name: p.name, agents: agents.map(nameOf).join(", ") }) : t("{name} is in the library now", { name: x.name }));
    if (ok) { x.have = x.name; drawMarket("skills"); } // take asked the market again
    return ok;
  }

  // A repository's card: its name, how many of its skills the list has,
  // and their names; opened, every skill it holds, to pick from.
  // a repository Find skills has read, by its lowercased name: its card
  // then counts what the sheet lists, not what skills.sh does
  const repoRead = new Map();
  const repoCount = (g) => t("{n} skills", { n: repoRead.get(g.repo.toLowerCase())?.candidates.length ?? g.skills.length });
  function repoCard(g) {
    const read = repoRead.get(g.repo.toLowerCase());
    const fresh = read ? read.candidates.filter((c) => !c.have) : g.skills.filter((x) => !x.have);
    const c = el("div", "mk-card click mk-repo" + (fresh.length ? "" : " have"));
    c.dataset.id = "repo:" + g.repo;
    const top = el("div", "mk-top");
    const who = el("div", "mk-who");
    const nm = el("div", "mk-name");
    nm.append(el("span", "mk-title", g.repo));
    if (g.skills.some((x) => x.official)) { const o = el("span", "mk-official"); o.append(svg(CHECK, 9, 2.2)); o.title = t("Official — from the team that makes it"); nm.append(o); }
    who.append(nm);
    const meta = el("div", "mk-meta");
    meta.append(el("span", "mk-pub mk-count", repoCount(g)));
    who.append(meta);
    top.append(logo(g.icon, g.repo), who);
    const names = g.skills.map((x) => x.name).join(", ");
    const d = el("p", "mk-desc mk-names", names);
    d.title = names;
    forAll(who, d);
    const foot = el("div", "mk-foot");
    const installs = installsOf(g);
    if (installs) {
      const n = el("span", "mk-installs");
      n.append(svg(GLYPH.down, 11, 1.5), el("span", "", compact(installs)));
      n.title = t("{n} installs", { n: installs.toLocaleString(intlLang()) });
      foot.append(n);
    }
    foot.append(el("span", "grow"));
    if (!fresh.length) {
      const b = el("span", "mk-have");
      b.append(svg(CHECK, 11, 2), el("span", "", t("Added")));
      b.title = t("In the library");
      foot.append(b);
    } else foot.append(button(t("Choose…"), "action mk-add", () => repoSheet(g)));
    c.append(top, d, foot);
    c.onclick = () => repoSheet(g);
    c.title = t("Skills in {repo}", { repo: g.repo });
    return c;
  }

  // A repository up close: the skills the list has from it at once, then
  // every one it holds, as Find skills finds them; the list's are ticked.
  // A repository too big to fetch whole keeps the list's, each installed
  // by itself as its card's Add does (#2794).
  function repoSheet(g) {
    const all = skillAgents();
    const r = { agents: chosenOf(all).map((a) => a.id), found: null, error: "", filter: "", pick: new Set(g.skills.filter((x) => !x.have).map((x) => "m:" + x.skillId)) };
    const ed = el("div", "editor lib-editor mk-sheet mk-reposheet");
    const head = el("div", "mk-sheethead");
    const who = forAll(el("div", "mk-who"));
    who.append(el("div", "mk-name big", g.repo));
    const meta = el("div", "mk-meta");
    const installs = installsOf(g);
    if (installs) meta.append(el("span", "mk-badge", t("{n} installs", { n: compact(installs) })));
    who.append(meta);
    head.append(logo(g.icon, g.repo), who, extLink("https://github.com/" + g.repo, "GitHub"));
    ed.append(head);
    const box = forAll(el("div", "mk-repopicks"));
    ed.append(box);
    const agentsBox = el("div");
    const drawAgents = () => agentsBox.replaceChildren(agentChips(installAgents(r), r.agents, sheetPick(agentsBox, "skills", (n) => { r.agents = n; drawAgents(); }), { names: true, all: true }));
    drawAgents();
    // into the agents or one project (installWhere), once there is one
    const whereBox = el("div");
    const drawWhere = () => { const w = installWhere(r, drawWhere); whereBox.replaceChildren(...(w ? [w] : [])); drawAgents(); };
    drawWhere();
    if (whereBox.firstChild) ed.append(...field(t("Install to"), whereBox));
    ed.append(...field(t("Agents"), agentsBox));
    const bar = el("div", "bar");
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal));
    const go = button("", "primary", () => install());
    bar.append(go);
    ed.append(bar);
    // the rows: the repository's skills once fetched, else the list's
    const rows = () => r.found
      ? r.found.candidates.map((c) => ({ key: c.path, path: c.path, name: c.name, displayName: c.displayName || c.name, description: c.description,
        frontmatterError: c.frontmatterError, sub: c.description || c.path || "", have: c.have, as: c.as, scan: c.scan, calls: c.calls }))
      : g.skills.map((x) => ({ key: "m:" + x.skillId, name: x.name, description: x.description, sub: x.description || "", have: !!x.have, as: x.have && x.have !== x.name ? x.have : "" }));
    const syncGo = () => { const n = r.pick.size; go.textContent = n === 1 ? t("Install 1 skill") : t("Install {n} skills", { n }); go.disabled = !n; };
    const list = el("div", "lib-picks");
    const scanHint = el("div", "lib-scanpickhint-wrap");
    scanHint.hidden = true;
    let syncBoxes, scanGen = 0;
    const drawList = () => {
      const scans = [];
      syncBoxes = skillPickerList(list, rows(), r.pick, r.filter, (x, cb) => {
        const row = el("label", "lib-pick" + (x.have ? " dim" : ""));
        const w = el("span", "who");
        const name = el("span", "name", x.displayName || x.name);
        if (skillProblem(x)) name.append(frontmatterTag(x));
        const sub = el("span", "sub", x.sub);
        // the market's own words only: a repository's found SKILL.md may be the user's
        if (x.key.startsWith("m:") && x.sub) aboutIn(sub, x.name, x.sub);
        w.append(name, sub);
        row.append(cb, w);
        if (x.have && x.as) row.append(tag(t("In the library as {name}", { name: x.as }), "lib-as", t("In the library as {name}", { name: x.as })));
        else if (x.have) row.append(tag(t("in the library"), ""));
        else if (x.as) row.append(tag(t("adds as {name}", { name: x.as }), "lib-as", t("The library has another skill called {name}, from elsewhere. This one goes in beside it as {as}.", { name: x.name, as: x.as })));
        list.append(row);
        if (x.scan && !x.have) { scans.push(x.scan); withCheck((k) => k.pickTag(x.scan, row)); }
      }, draw);
      const gen = ++scanGen;
      if (scans.length) withCheck((k) => { if (gen === scanGen) k.pickHint(scanHint, scans); });
      else { scanHint.replaceChildren(); scanHint.hidden = true; }
    };
    const filter = el("input", "lib-filter");
    filter.type = "text";
    filter.dataset.lib = "repofilter";
    filter.placeholder = t("Filter…");
    filter.oninput = () => { r.filter = filter.value; drawList(); };
    filter.onkeydown = (e) => e.stopPropagation();
    // The sheet's parts are made once and changed in place: a list put in
    // again starts at its top, so a box ticked far down the list sent the
    // reader back to the first skill (cool_zjy on X).
    const note = el("span", "note");
    const every = button("", "mk-repoall", () => {
      const fresh = rows().filter((x) => !x.have), on = !fresh.every((x) => r.pick.has(x.key));
      for (const x of fresh) on ? r.pick.add(x.key) : r.pick.delete(x.key);
      syncBoxes();
      draw();
    });
    const hd = el("div", "lib-probehead");
    hd.append(note, el("span", "grow"), every);
    const wait = el("div", "lib-none mk-repowait", t("Looking through the whole repository…"));
    const err = el("div", "lib-none lib-left mk-repoerr");
    const calls = el("div", "note lib-scanhint lib-callspick");
    calls.hidden = true;
    box.append(hd, scanHint, filter, list, calls);
    function draw() {
      const rs = rows(), fresh = rs.filter((x) => !x.have);
      note.textContent = rs.length === 1 ? t("1 skill in {src}", { src: g.repo }) : t("{n} skills in {src}", { n: rs.length, src: g.repo });
      every.hidden = fresh.length < 2;
      every.textContent = fresh.every((x) => r.pick.has(x.key)) ? t("Select none") : t("Select all");
      filter.hidden = rs.length <= 8;
      // the waiting line and the error, each there only while it holds
      if (!r.found && !r.error) { if (!wait.parentNode) list.after(wait); } else wait.remove();
      if (r.error) { err.textContent = t("Only the skills skills.sh lists from it are here: {error}", { error: r.error }); if (!err.parentNode) box.append(err); } else err.remove();
      callsPick(calls, rs, r.pick, () => { syncBoxes(); draw(); });
      syncGo();
    }
    drawList();
    draw();
    async function install() {
      const n = r.pick.size;
      const done = installedSay(r, n);
      go.disabled = true;
      go.textContent = t("Installing…");
      let ok;
      if (r.found) {
        const paths = [...r.pick];
        ok = await change("skills/install", installBody(r, { source: r.found.source, paths, agents: r.agents }), done);
        if (ok) for (const c of r.found.candidates) if (paths.includes(c.path)) c.have = true;
      }
      else {
        // one at a time, as each card's Add does
        const picked = g.skills.filter((x) => r.pick.has("m:" + x.skillId));
        ok = true;
        for (const [i, x] of picked.entries()) {
          if (!await change("market/skill", installBody(r, { source: x.source, id: x.skillId, agents: r.agents }), i === picked.length - 1 ? done : "")) { ok = false; break; }
          x.have = x.name;
        }
      }
      if (ok) { closeLibModal(true); drawMarket("skills"); }
      else if (go.isConnected) syncGo();
    }
    ui.modal = { save: () => { if (!go.disabled) go.click(); } };
    openLib(ed);
    // the whole repository, as Find skills reads it; the list's picks
    // carried over by the folder name the market installs by
    // read before: the sheet opens on it, as its card counts it
    // the list drawn again as read: unchanged till the reader ticks a box,
    // so a sheet no one touched closes without asking Discard (@iXerol on
    // X, the provider editor's late fields)
    const settled = (f) => { const clean = !modalFormDirty(); f(); if (clean && ed.isConnected) markModalSaved(); };
    const adopt = (p) => settled(() => {
      const byId = (id) => p.candidates.find((c) => c.name === id) || p.candidates.find((c) => c.path.split("/").pop() === id);
      const pick = new Set();
      for (const k of r.pick) {
        if (!k.startsWith("m:")) { if (p.candidates.some((c) => c.path === k && !c.have)) pick.add(k); continue; }
        const c = byId(k.slice(2));
        if (c && !c.have) pick.add(c.path);
      }
      Object.assign(r, { found: p, pick });
      drawList();
      draw();
    });
    const key = g.repo.toLowerCase();
    if (repoRead.has(key)) adopt(repoRead.get(key));
    // the download in the waiting line's place: a line that broke gets
    // Try again; × or another failure (too big, gone) leaves the list's
    // skills, as a failed read did (download, #2794)
    const dl = el("div", "lib-dlbox");
    wait.append(dl);
    let failed = "";
    const probe = (job) => api("library/skills/probe", { source: g.repo, job }).catch((e) => {
      if (e.code === "download_partway") throw e;
      if (e.code === "download_cancelled") return null;
      return { error: e.message };
    });
    download(dl, probe, (st, e) => { failed = e || failed; }).then((p) => {
      if (!p || p.error) {
        if (ed.isConnected && !r.found) settled(() => { r.error = p?.error || failed || t("Download cancelled"); draw(); });
        return;
      }
      if (!p.candidates.length) {
        repoRead.delete(key);
        if (ed.isConnected) settled(() => { r.found = null; r.error = t("No SKILL.md found there"); draw(); });
        return;
      }
      repoRead.set(key, p);
      // the card behind says the count the sheet lists
      for (const n of document.querySelectorAll(".mk-repo .mk-count")) if (n.closest(".mk-repo").dataset.id.toLowerCase() === "repo:" + key) n.textContent = repoCount(g);
      if (ed.isConnected) adopt(p);
    });
  }
  function skillSheet(x, checked) {
    const s = { dir: "", agents: chosenOf(skillAgents()).map((a) => a.id) };
    const ed = el("div", "editor lib-editor mk-sheet");
    const head = el("div", "mk-sheethead");
    const who = forAll(el("div", "mk-who"));
    who.append(el("div", "mk-name big", x.name));
    const meta = el("div", "mk-meta");
    meta.append(el("span", "mk-pub", x.source));
    if (x.installs) meta.append(el("span", "mk-badge", t("{n} installs", { n: compact(x.installs) })));
    if (x.official) meta.append(el("span", "mk-badge", t("Official")));
    who.append(meta);
    head.append(logo(x.icon, x.source), who);
    if (!x.featured) head.append(extLink("https://skills.sh/" + x.source + "/" + x.skillId, "skills.sh"));
    ed.append(head);
    const about = forAll(x.description ? descIn("mk-about", x) : el("p", "mk-about", "…"));
    ed.append(about);
    if (!x.description) api("library/market/about", { ids: [x.id] }).then((r) => { x.description = r[x.id] || ""; if (x.description) aboutIn(about, x.name, x.description); else about.textContent = t("No description."); }).catch(() => { about.textContent = ""; });
    const src = el("div", "mk-hint");
    src.append(el("span", "", t("From")), extLink("https://github.com/" + x.source, "github.com/" + x.source));
    ed.append(src);
    if (!x.have) {
      const check = el("div", "lib-scanbox mk-scan");
      ed.append(check);
      withCheck((c) => c.marketSection(x, check, download, checked));
    }
    const agentsBox = el("div");
    const drawAgents = () => agentsBox.replaceChildren(agentChips(installAgents(s), s.agents, sheetPick(agentsBox, "skills", (n) => { s.agents = n; drawAgents(); }), { names: true, all: true }));
    drawAgents();
    if (!x.have) {
      const whereBox = el("div");
      const drawWhere = () => { const w = installWhere(s, drawWhere); whereBox.replaceChildren(...(w ? [w] : [])); drawAgents(); };
      drawWhere();
      if (whereBox.firstChild) ed.append(...field(t("Install to"), whereBox));
      ed.append(...field(t("Agents"), agentsBox));
    }
    const bar = el("div", "bar");
    bar.append(el("span", "grow"), button(t(x.have ? "Close" : "Cancel"), "", closeLibModal));
    let save = () => {};
    if (!x.have) {
      const go = button(t("Add to the library"), "primary", async () => {
        go.disabled = true;
        go.textContent = t("Adding…");
        if (await addSkill(x, s.agents, undefined, s)) closeLibModal(true);
        else { go.disabled = false; go.textContent = t("Add to the library"); }
      });
      bar.append(go);
      save = () => go.click();
    } else bar.prepend(el("span", "mk-have", t("In the library as {name}", { name: x.have })));
    ed.append(bar);
    ui.modal = { save };
    openLib(ed);
  }

  function cancelInstall() {
    probe?.dl?.stop();
    probe = null;
  }
  return {
    render: renderSkills, enter, leave, syncLists, project, projectCheck, skillChips, refreshProjectSkills, skillOrder,
    clearProject: dir => projectShown.delete(dir),
    probing: () => probing, cancelInstall, shownSkills, nameBar, groupButtons,
    filtering: () => skillQuery.trim() || skillAgent || skillRoute || bundleOnly.skills,
    foundShown, confirmRemoveFoundSome, sortButton, entriesOf, describe: describeSkills,
    card: x => x.skills ? repoCard(x) : skillCard(x),
    dispose() {
      clearTimeout(skillTimer);
      cancelInstall();
    },
  };
}
