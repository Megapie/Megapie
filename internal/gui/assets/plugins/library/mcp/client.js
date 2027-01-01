function libraryMCP(shared) {
  const {
    ui, GLYPH, addButton, agentChips, agentIcon, agentOf, agentless, autosize, barMore,
    bringInMenu, browse, button, byAgentButton, byAgentRows, change, chipsChange, chosenOf, closeLibModal,
    compact, confirmRemoveEveryServer, copyConfigButton, descIn, drawMarket, empty, endFoundPick,
    everyButtons, extLink, fetchMarket, fewNames, field2, fileMark, fileProblem, foldedFound, foldedRow,
    forAll, foundPickBar, foundPickButton, foundPickRow, foundPicked, foundServersShown, gatewayPage,
    glyph, haveIcons, inHub, intro, loadCheck, logo, mark, market, mcpAgents, membersOf, menuButton,
    modPick, nameOf, nativeSection, noteBox, noteHint, noteSub, onPartsLine, openFoundCheck, openLib,
    openPart, opened, partCount, partIcon, partsBar, pathLink, pathMenu, pickBar, pickButton, pickRow,
    pickingFor, projectMCPAgents, quietLoad, reaches, removeEveryButton, render, replacedSaid, report, rowName,
    runsLabel, sheetPick, shownAgents, skillAgents, splitChosen, sseBlocked, t, tag, take, tilde, toggle,
    twinRows, withCheck, withGone, withPlugin,
  } = shared;

  // the MCP hub's agents
  const hubAgents = () => twinRows(mcpAgents(), "sameMCP");

  // the hub's mark: magpie's bird, the one server each agent is given,
  // its tail three lines out to three servers (the owner's pick, 10-31)
  function hubMark() {
    const g = el("span", "lib-glyph lib-hubmark");
    g.innerHTML = '<svg viewBox="0 0 44 44" aria-hidden="true"><use href="#bird" clip-path="url(#bird-notail)"/>'
      + '<g fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"><path d="M13.5 24C9 21 7 15 4.5 9.5"/><path d="M13 25C9 24 6 21.5 3 19.5"/><path d="M12.5 26.2C9 27 6.5 28 4 29.5"/></g>'
      + '<g fill="currentColor"><circle cx="4" cy="8.5" r="2.6"/><circle cx="2.8" cy="19.2" r="2.6"/><circle cx="3.6" cy="29.8" r="2.6"/></g></svg>';
    return g;
  }
  // The servers' websites are being asked for their icons (iconsDue): the
  // page is read again for them a few times, then left to the next read.
  const ICON_READS = [3000, 8000, 20000];
  let iconReads = 0, iconTimer = 0;
  function awaitIcons(due) {
    if (!poll) return;
    if (!due) iconReads = 0;
    else if (!iconTimer && iconReads < ICON_READS.length) {
      iconTimer = setTimeout(async () => {
        iconTimer = 0;
        if (!document.querySelector(".proto-menu")) await quietLoad(); // not from under a menu
        awaitIcons(ui.lib?.iconsDue); // one that didn't read, a dialog being open, took its turn too
      }, ICON_READS[iconReads++]);
    }
  }

  let mcpMore = null;    // the MCP tab's Advanced fold, as the user left it

  // the row's menu of a server an agent's plugin declares: a copy in the
  // library, to give to other agents (0xRichardH on X), or why it works
  // only inside its agent (library.NoCopyWhy)
  const NO_COPY = {
    app: (a) => t("It works only inside {agent}'s app: the app starts it with a connection of its own.", { agent: a }),
    agent: (a) => t("It reads values {agent} fills in when it starts it.", { agent: a }),
    entry: () => t("Its entry isn't one the library can hold."),
  };
  function nativeServerMore(p, x) {
    const b = button("", "lib-icon lib-nativemore", (e) => {
      e.stopPropagation();
      if (b.classList.contains("open")) return closeAgentMenu();
      const taken = !x.noCopy && (ui.lib.servers || []).some((s) => s.name === x.name);
      const why = x.noCopy ? (NO_COPY[x.noCopy] || NO_COPY.entry)(p.agentName) : taken ? t("The library has a server called {name}", { name: x.name }) : "";
      openRowMenu(b, [{ name: t("Copy to the library"), literal: true, icon: GLYPH.doc, off: !!why, why,
        run: () => change("servers/copy-native", { agent: p.agent, dir: p.dir, name: x.name }, t("{name} is in the library now", { name: x.name })) }]);
    });
    b.append(svg(DOTS, 14, 2));
    b.title = t("More");
    b.setAttribute("aria-label", t("More"));
    b.setAttribute("aria-haspopup", "menu");
    return b;
  }

  // ---------- MCP servers ----------

  function serverLine(s) {
    if (s.transport === "stdio") return [s.command, ...(s.args || [])].map(quote).join(" ");
    return s.url;
  }
  // quote: an argument as this system's shell reads it, and words() reads
  // back. On Windows that is cmd's double quotes, and a \ is a path's, not an
  // escape: sh's 'C:\…\npx.cmd' read as quotes magpie had added to the
  // command (fremontdango on Discord), and a path typed as it is lost its \
  // and : on save (#2685). In '…' fish takes \' for
  // a quote and \\ for one \, where sh doesn't: such a \ goes outside it.
  const WIN_LINE = /^Win/.test(navigator.platform);
  function quote(a) {
    if (WIN_LINE) return a && !/[\s"'&|<>^%]/.test(a) ? a : '"' + a.replace(/"/g, '""') + '"';
    return /^[\w@%+=:,./-]+$/.test(a) ? a : "'" + a.replace(/'|\\(?=['\\]|$)/g, `'\\$&'`) + "'";
  }

  let serversOffFolded = true; // the servers turned off, folded below the ones on
  // the servers with no call through the router in 30 days (gandli on X):
  // the answer, read once a minute at most, and the checklist open (op is
  // "off" or "remove", pick the names ticked)
  let unusedSrv = null, unusedAsking = null, unusedAsk = null;
  try { serversOffFolded = localStorage.getItem("magpie.offServersOpen") !== "1"; } catch {}
  const openMcpPart = (k) => openPart("mcp", k);
  function renderServers(body) {
    const all = mcpAgents();
    pickingFor("servers", ui.lib.servers);
    // an agent's own servers (Codex's node_repl, added each time it starts)
    // aren't listed: magpie leaves them as they are
    const found = foundServersShown(), fnames = found.map((f) => f.server.name);
    if (ui.pickFound === "servers" && fnames.length < 2) endFoundPick();
    for (const n of foundPicked) if (!fnames.includes(n)) foundPicked.delete(n);
    const native = nativeSection("mcp");
    const nativeN = native.reduce((n, b) => n + b.querySelectorAll(".lib-native").length, 0);
    const count = partCount;
    const parts = [["router", t("MCP router")], ["servers", t("In the library") + count(ui.lib.servers.length)]];
    if (found.length || native.length) parts.push(["found", t("In your agents") + count(found.length + nativeN)]);
    const part = partsBar(body, "mcp", parts, "servers");
    // an agent's file magpie couldn't read is said on every part
    body.append(mcpFileProblems());
    queueMicrotask(loadWeekCalls);
    // each server is checked once a session, and again only once it
    // changed, whichever part shows: the router's count of tools is
    // theirs. One that no agent and no project has is started for nobody,
    // so it is checked only when the reader clicks its status (#1597,
    // xiaozhu1337), and again once it changed after that: a sign-in since
    // isn't left beside "needs sign-in" (新v学员 on Discord). With no
    // agent, the router is what starts them, so on it checks them too.
    // One turned off is started for nobody, and checked only on a click.
    if (ui.lib.servers.length) {
      const unchecked = ui.lib.servers.filter((s) => (!s.hidden && (inUse(s) || (agentless() && ui.lib.mcpHub && inHub(s))) || health.has(s.name)) && health.get(s.name)?.key !== healthKey(s));
      queueMicrotask(() => { if (poll) { checkHealth(unchecked); retryFailed(false, 5000); } });
    }
    if (part === "router") {
      body.append(...hubPart());
      // the tab's Advanced: its settings, beside the router's
      if (ui.lib.servers.length) body.append(mcpMorePart());
      return;
    }
    if (part === "found") {
      if (found.length) {
        const rh = el("div", "row-head lib-foundhead");
        rh.append(el("span", "grow"));
        // several brought in at once, and given to the others from the bar
        if (found.length > 1 && all.length) {
          rh.append(foundPickButton("servers"));
          onPartsLine(body, rh);
        }
        const scanHint = el("div", "lib-scanlisthint-wrap");
        scanHint.hidden = true;
        body.append(scanHint);
        withCheck((c) => c.foundServers.listHint(ui.lib, scanHint, found.map((f) => f.server.name)));
        // a part of its own: every one shown, none folded away
        body.append(foldedFound("mcp", found.map(foundServerRow), true));
        if (ui.pickFound === "servers") body.append(foundPickBar("servers"));
      }
      body.append(...native);
      return;
    }
    if (agentless()) body.append(intro(t("Turn on the MCP router to connect apps running on this computer.")));
    if (!ui.lib.servers.length) {
      const add = button(t("＋ Add a server"), "action", () => editServer(null));
      const acts = el("span", "lib-emptyacts");
      acts.append(add);
      // what the agents have already is a part away
      if (found.length) {
        const go = button(t("In your agents") + count(found.length), "action lib-tofound", () => openMcpPart("found"));
        acts.append(go);
      }
      body.append(empty(t("No servers in the library yet"), t("Paste a server's JSON from its README, or fill it in."), acts));
    } else {
      const list = el("div", "list lib-list");
      // turned off, they fold away below the ones on, as Providers' do
      // (hzlxb on X), folded at first and remembered; while picking, the
      // fold stays open, for every server picked to be in sight
      const offList = el("div", "list lib-list lib-offlist");
      offList.id = "lib-offServers";
      const offHead = el("div", "row-head off-head lib-offhead");
      const fold = el("button", "fold");
      fold.type = "button";
      fold.setAttribute("aria-controls", offList.id);
      const offCount = el("span", "note");
      fold.append(el("span", "label", t("Servers turned off")), offCount, svg(CHEV_R, 11, 1.6));
      offHead.append(fold);
      const syncFold = () => {
        const offs = offList.childElementCount, open = !!ui.picking || !serversOffFolded;
        offHead.hidden = !offs;
        list.hidden = offs > 0 && !list.childElementCount;
        offList.hidden = !offs || !open;
        offCount.textContent = offs || "";
        fold.disabled = !!ui.picking;
        fold.setAttribute("aria-expanded", String(open));
        fold.title = t(open ? "Fold the servers turned off away" : "Show the servers turned off");
      };
      const scanHint = el("div", "lib-scanlisthint-wrap");
      scanHint.hidden = true;
      const syncScanHint = () => {
        if (ui.picking) { scanHint.replaceChildren(); scanHint.hidden = true; return; }
        const names = ui.lib.servers.filter((s) => !s.hidden || !serversOffFolded).map((s) => s.name);
        if (names.length) withCheck((c) => c.server.listHint(ui.lib, scanHint, names));
        else { scanHint.replaceChildren(); scanHint.hidden = true; }
      };
      fold.onclick = (e) => {
        e.stopPropagation();
        serversOffFolded = !serversOffFolded;
        try { localStorage.setItem("magpie.offServersOpen", serversOffFolded ? "0" : "1"); } catch {}
        syncFold();
        syncScanHint();
      };
      // in the order the reader picked (#481), A→Z till then
      const fill = () => {
        const sorted = [...ui.lib.servers].sort(byName(sortOf("libServers")));
        for (const [section, hidden] of [[list, false], [offList, true]]) {
          const rows = sorted.filter((server) => !!server.hidden === hidden).map((server) => serverRow(server, all));
          section._mcpAgentCount = rows.reduce((count, row) => {
            const chips = row.querySelector(":scope > .lib-agents");
            return Math.max(count, Number(chips?.style.getPropertyValue("--lib-agent-count") || 0));
          }, 0);
          section.style.setProperty("--lib-mcp-count", section._mcpAgentCount);
          section.replaceChildren(...rows);
        }
        syncFold();
      };
      // one heading over the list, with what the skills' has (#1027): the
      // order, Select, every server on or off for every agent shown, one
      // agent's (#475, or out of a hidden one) and every server out
      const unused = el("div", "lib-unused");
      body.append(unused);
      drawUnused(unused);
      queueMicrotask(loadUnused);
      const many = ui.lib.servers.length > 1, by = byAgentRows("servers").length;
      if (many || by) {
        const rh = el("div", "row-head lib-serverhead");
        // named by the part's segment over it
        rh.append(el("span", "grow"));
        if (many) rh.append(testAllBtn(), sortBy("libServers", NAME_SORTS, fill));
        // the rest under ⋯, as the skills' (ryanpascal on Discord)
        if (many && all.length) rh.append(pickButton("servers"));
        rh.append(barMore([
          ...many && all.length ? everyButtons("servers", all).map((b) => [b, GLYPH.power]) : [],
          by && [byAgentButton("servers"), GLYPH.person],
          null,
          many && [removeEveryButton("servers"), GLYPH.trash],
        ]));
        onPartsLine(body, rh);
      }
      fill();
      body.append(scanHint, list, offHead, offList);
      syncScanHint();
      if (ui.picking) body.append(pickBar(all));
      const after = el("div", "after-list");
      after.append(button(t("＋ Add server"), "", () => editServer(null)));
      body.append(after);
    }
    const skip = shownAgents().filter((a) => !a.mcp);
    if (skip.length) body.append(el("p", "lib-aside", t("{agents} has no MCP servers MegaPie can write.", { agents: skip.map((a) => a.name).join(", ") })));
    // WorkBuddy connects a server only once it is trusted there, again
    // after its command or address changes (#1266)
    for (const wb of shownAgents().filter((a) => (a.id === "workbuddy" || a.id === "workbuddy-ai") && a.mcp)) {
      if (ui.lib.servers.some((s) => s.agents?.includes(wb.id))) {
        body.append(el("p", "lib-aside lib-wb-trust", t("{agent} connects a server only once you trust it: switch it on in {agent}'s MCP settings, and again after its command or address changes.", { agent: wb.name })));
      }
    }
  }

  // What few change, folded under Advanced right below the server list,
  // as the skill router's are below their cards: whether
  // the servers are given their telemetry opt-outs (noTrack in the
  // library; 狮子座 on Discord). Open while it is off, till the user folds
  // it; then as they left it.
  function mcpMorePart() {
    const on = ui.lib.mcpNoTrack !== false;
    const [more, list] = advFold({ cls: "lib-mcpmore", open: mcpMore ?? !on, keep: (o) => { mcpMore = o; }, inner: "list lib-list" });
    const r = el("div", "row lib-row lib-notrack");
    const w = el("div", "who");
    w.append(el("div", "name", t("Turn off server telemetry")));
    r.append(glyph(GLYPH.pulse), w, toggle(on, t("Turn off server telemetry"), (v) =>
      change("servers/no-track", { on: v }).then((ok) => {
        if (ok) status(v
          ? t("Servers are asked not to send telemetry — restart your agents to use it")
          : t("Servers send telemetry as they would — restart your agents to use it"), "ok");
      })));
    list.append(r);
    return more;
  }

  // Whole-file failures belong to the agent, not an individual server
  // Keep them visible even when the summary is hidden or no server is listed
  function mcpFileProblems() {
    const list = el("div", "list lib-list lib-mcpfiles");
    for (const a of ui.lib.agents.filter((a) => a.mcp && !gatewayPage())) {
      const problem = fileProblem(a.id, "mcp");
      if (!problem) continue;
      const row = el("div", "row lib-row"), who = el("div", "who");
      const name = el("div", "name", a.name);
      name.append(fileMark(problem));
      const sub = el("div", "sub");
      sub.append(pathLink(a.mcp));
      who.append(name, sub);
      row.append(agentIcon(a.icon), who);
      list.append(row);
    }
    list.hidden = !list.childElementCount;
    return list;
  }

  // The MCP hub (#2679): magpie as each agent's one MCP server, handing
  // each call on to the library's servers ticked for it, and one address
  // for any other app with every server in the library. A switch, off
  // till turned on; on, what it serves, the address with Connect, and the
  // agents that keep each server's own entry, with why.
  function hubPart() {
    const list = el("div", "list lib-list lib-hublist");
    const row = el("div", "row lib-row lib-hub");
    const who = el("div", "who");
    who.append(el("div", "name", t("MCP router")));
    who.append(el("div", "sub wraps", agentless()
      ? (ui.lib.mcpHub ? t("Any app connects at the address below for every server in the library, as server__tool.") : t("Serve every server in the library at one address, for any app to connect to."))
      : ui.lib.mcpHub
      ? t("Each agent is given one server, MegaPie, in place of these. MegaPie runs each server once for all of them and hands each call to it, as server__tool. Restart an agent for it to read the change.")
      : t("Serve every server through MegaPie: each agent is given one server, MegaPie, in place of these, and any other app connects at one address.")));
    if (ui.lib.mcpHub) {
      const stats = el("div", "sub lib-hubstats", hubStats());
      stats.title = stats.textContent;
      who.append(stats);
    }
    row.append(hubMark(), who, toggle(!!ui.lib.mcpHub, t("MCP router"), (on) =>
      change("servers/hub", { on }, agentless()
        ? (on ? t("The MCP router is on: apps can connect at its address") : t("The MCP router is off"))
        : on
        ? t("The agents are given MegaPie's one MCP server — restart them to use it")
        : t("The agents are given each server's own entry again — restart them to use it"))));
    // how the servers' tools are called (the owner, 11-27), under the
    // router, which is what sees the calls
    list.append(row, callsRow());
    const out = [list];
    if (!ui.lib.mcpHub) return out;
    // the one address any other app connects at
    const at = el("div", "row lib-row lib-hubat");
    const aw = el("div", "who");
    // what it is, not who: the hub's address (the owner: "Other apps" over
    // an address read as nonsense); who connects there is in the tooltip
    aw.append(el("div", "name", t("Router address")));
    aw.title = t("Any other app, as Cursor or VS Code, connects here for every server in the library");
    const u = el("div", "sub mono lib-hubURL", hubURL());
    u.title = hubURL();
    aw.append(u);
    const connect = button(t("Connect…"), "", () => connectHub());
    connect.classList.add("lib-hubconnect");
    at.append(glyph(GLYPH.web), aw, copyBtn(hubURL(), t("Address")), connect);
    list.append(at);
    list.append(hubNoteRow(), hubToolsRow(), hubCodeRow());
    const names = (why) => hubAgents().filter((a) => a.hub === why).map((a) => a.name).join(", ");
    const why = [
      ["no-remote", "{agents} keeps each server's own entry, so its servers stay when it leaves MegaPie's gateway."],
      ["commands", "{agents} runs only servers it starts as a command, so it keeps each server's own entry."],
      ["taken", "A server in the library is called MegaPie, so {agents} keeps each server's own entry: give that server another name for the router to be used."],
      ["own", "{agents} has an MCP server called MegaPie of its own, which MegaPie leaves as it is, so it keeps each server's own entry."],
    ];
    for (const [k, text] of why) {
      const n = names(k);
      if (n) {
        const p = el("p", "lib-aside lib-hub-why", t(text, { agents: n }));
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
    return out;
  }
  // What the router says of itself to the agents (packinggoodsllc_07668 on
  // Discord: one magpie in China and one in Los Angeles serve the same
  // tools, and an agent fetching Google should pick Los Angeles): before
  // each tool's description and in what it tells an agent connecting.
  function hubNoteRow() {
    const row = el("div", "row lib-row lib-hubnoterow");
    const who = el("div", "who");
    who.append(el("div", "name", t("Router name")));
    who.append(el("div", "sub wraps", t("Agents use this name to distinguish routers.")));
    const f = el("input", "lib-filter lib-hubname");
    f.type = "text";
    f.value = ui.lib.hubNote || "";
    f.maxLength = 80;
    f.spellcheck = false;
    f.autocomplete = "off";
    f.setAttribute("aria-label", t("Router name"));
    let saved = ui.lib.hubNote || "";
    const save = () => {
      const note = f.value.trim().replace(/\s+/g, " ");
      if (note === saved) return;
      const was = saved;
      saved = note;
      // a change of settings, not of the agents' files: no result to report
      change("servers/hub-note", { note }).then((ok) => {
        if (!ok) { saved = was; return; }
        status(note
          ? t("Agents are told this router is {name} — restart them to read it", { name: note })
          : t("Router name cleared. Restart agents to apply the change."), "ok");
      });
    };
    f.onkeydown = (e) => {
      e.stopPropagation();
      // an Enter that ends an input method's composition is the IME's
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") { e.preventDefault(); f.blur(); }
      if (e.key === "Escape") { e.preventDefault(); f.value = saved; f.blur(); }
    };
    f.onblur = save;
    row.append(glyph(GLYPH.doc), who, f);
    return row;
  }
  // Tools on demand (ArvinCharl on X: the router's tools filled the
  // context): on, the default, an agent that doesn't search its MCP tools
  // itself and is given more than a few is given two in their place, one
  // finding a tool and one running it (gateway.hubOnDemand). Off gives
  // every agent every tool whole (settings' routerAllTools).
  // what the row says: the threshold and the agents that search their
  // tools themselves come from the gateway's own (hubOnDemandOver,
  // hubFindsItself in the library's view), so the words can't leave one
  // out again: they named four of the six (11-18)
  function hubToolsSay() {
    const say = t("An agent given more than {n} tools gets two in their place, one that finds a tool and one that runs it, so their definitions stay out of every request.", { n: ui.lib.hubOnDemandOver });
    const finds = ui.lib.hubFindsItself || [];
    if (finds.length < 2) return say;
    // a sentence ending in a full-width stop (zh) is followed by none
    return say + (say.endsWith("。") ? "" : " ") + t("{list} and {last} find tools themselves and are given every one.", { list: finds.slice(0, -1).join(t(", ")), last: finds.at(-1) });
  }
  function hubToolsRow() {
    const row = el("div", "row lib-row lib-hubtoolsrow");
    const who = el("div", "who");
    who.append(el("div", "name", t("Tools on demand")));
    who.append(el("div", "sub wraps", hubToolsSay()));
    const on = !ui.lib.hubAllTools;
    row.append(glyph(GLYPH.search), who, toggle(on, t("Tools on demand"), (v) =>
      change("servers/hub-tools", { on: !v }).then((ok) => {
        if (ok) status(v
          ? t("Agents are given the router's tools on demand — restart them to use it")
          : t("Agents are given every tool of the router — restart them to use it"), "ok");
      })));
    return row;
  }
  // Code mode: on, the default, the router also gives each agent run_code,
  // which runs a script calling its tools and gives back only what the
  // script returns (gateway.hubCodeOn). Off takes it away (settings'
  // routerNoCode).
  function hubCodeRow() {
    const row = el("div", "row lib-row lib-hubcoderow");
    const who = el("div", "who");
    who.append(el("div", "name", t("Code mode")));
    who.append(el("div", "sub wraps", t("Agents can run a short script that calls several tools in one step, and only its result reaches the model.")));
    row.append(glyph(GLYPH.cmd), who, toggle(ui.lib.hubCode !== false, t("Code mode"), (v) =>
      change("servers/hub-code", { on: v }).then((ok) => {
        if (ok) status(v
          ? t("Agents can run code with the router's tools — restart them to use it")
          : t("Agents no longer run code with the router's tools — restart them to use it"), "ok");
      })));
    return row;
  }
  // the servers each agent is given directly, by name, for the hub's lines
  const directNames = () => ui.lib.servers.filter((s) => !inHub(s)).map((s) => s.name).join(", ");
  // what the hub serves: its servers, their tools as far as checked, and
  // the agents given it
  function hubStats() {
    const servers = ui.lib.servers.filter(inHub);
    const parts = [servers.length === 1 ? t("1 server") : t("{n} servers", { n: servers.length })];
    const known = servers.filter((s) => health.get(s.name)?.h?.state === "ok");
    if (known.length) {
      const n = known.reduce((sum, s) => sum + Math.max(0, (health.get(s.name).h.tools || 0) - (s.disabledTools?.length || 0)), 0);
      parts.push(n === 1 ? t("1 tool") : t("{n} tools", { n }));
    }
    const given = hubAgents().filter((a) => a.hub === "on").map((a) => a.name);
    if (given.length) parts.push(t("in {agents}", { agents: given.length > 3 ? t("{first} and {n} more", { first: given.slice(0, 2).join(", "), n: given.length - 2 }) : given.join(", ") }));
    // the owner, counting two servers and seeing one: where the other went
    const direct = agentless() ? "" : directNames();
    if (direct) parts.push(t("{name} is given to each agent directly", { name: direct }));
    return parts.join(" · ");
  }
  const hubURL = () => mcpAddress(state.settings || {}, ui.lib.hubPath.replace(/\/+$/, ""));

  // ---------- MCP calls (the owner, 11-27) ----------
  // Each server's calls on its row, a row under the router that opens
  // how the servers and their tools are doing, and that view: calls,
  // failures, how long they took, when, and what the last failure said
  // (/api/usage/mcp, MCPActivityOf). Only a call that passes through
  // magpie is seen: the router's and magpie's own servers'. A server an
  // agent runs from its own entry is called with no word to magpie, so its
  // row says nothing, never a 0 that isn't so.
  let mcpPeriod = "7d";
  try {
    const saved = localStorage.getItem("magpie.mcpCallsPeriod");
    const p = saved === "24h" ? "last:24h" : saved;
    if (USAGE_PERIODS.some(([k]) => k === p)) mcpPeriod = p;
  } catch {}
  const mcpUse = new Map(), mcpAsking = new Map(); // period → { at, data }, and the read under way
  function mcpCalls(period, fresh) {
    const had = mcpUse.get(period);
    if (had && !fresh && Date.now() - had.at < 60000) return Promise.resolve(had.data);
    if (mcpAsking.has(period)) return mcpAsking.get(period);
    // an answer without its lists (an older magpie's, a proxy's) is no
    // read: the rows then say nothing, and the page draws as before
    const p = api("usage/mcp?period=" + encodeURIComponent(period) + usageZoneQ())
      .then((data) => {
        if (!Array.isArray(data?.servers) || !Array.isArray(data?.agents)) throw new Error(t("Couldn't read the MCP calls"));
        mcpUse.set(period, { at: Date.now(), data });
        return data;
      })
      .finally(() => mcpAsking.delete(period));
    mcpAsking.set(period, p);
    return p;
  }
  // the rows count the last 7 days: read once a minute at most, and drawn
  // in place, so a server row never moves for it
  const weekCalls = () => mcpUse.get("7d")?.data;
  // Servers with no call through the router in 30+ days, and none added
  // since: magpie sees every call of those alone (library.UnusedServers),
  // so a server an agent runs from its own entry is never one. A banner
  // over the list offers to turn them off or remove them, each after a
  // checklist, through the page's own paths (servers/on, Remove's sheet).
  function loadUnused(fresh) {
    if (!fresh && unusedSrv && Date.now() - unusedSrv.at < 60000) return;
    if (unusedAsking) return;
    unusedAsking = api("library/servers/unused")
      .then((v) => { if (Array.isArray(v?.servers)) unusedSrv = { at: Date.now(), list: v.servers }; })
      .catch(() => {})
      .finally(() => {
        unusedAsking = null;
        for (const box of ui.page.querySelectorAll(".lib-unused")) drawUnused(box);
      });
  }
  function drawUnused(box) {
    const list = (unusedSrv?.list || []).map((u) => ({ u, s: ui.lib.servers.find((s) => s.name === u.name) })).filter((x) => x.s && !x.s.hidden);
    box.replaceChildren();
    box.hidden = !list.length || !!ui.picking;
    if (box.hidden) { unusedAsk = null; return; }
    const top = el("div", "lib-unused-top");
    top.append(el("span", "lib-unused-dot"), el("span", "grow", list.length === 1
      ? t("{name} has had no calls for 30+ days", { name: list[0].s.name })
      : t("{n} servers have had no calls for 30+ days", { n: list.length })));
    const ask = (op) => {
      unusedAsk = unusedAsk?.op === op ? null : { op, pick: new Set(list.map((x) => x.s.name)) };
      drawUnused(box);
    };
    const off = button(t("Turn off unused servers ({n})", { n: list.length }), "action lib-unused-off", () => ask("off"));
    const rm = button(t("Remove unused servers ({n})", { n: list.length }), "action danger lib-unused-rm", () => ask("remove"));
    for (const [b, op] of [[off, "off"], [rm, "remove"]]) b.setAttribute("aria-expanded", String(unusedAsk?.op === op));
    const acts = el("div", "lib-unused-acts");
    acts.append(off, rm);
    top.append(acts);
    box.append(top);
    if (!unusedAsk) return;
    const names = new Set(list.map((x) => x.s.name));
    for (const n of [...unusedAsk.pick]) if (!names.has(n)) unusedAsk.pick.delete(n);
    const panel = el("div", "lib-unused-ask"), rows = el("div", "lib-unused-list");
    for (const { u, s } of list) {
      const row = el("label", "lib-unused-item"), cb = el("input");
      cb.type = "checkbox";
      cb.checked = unusedAsk.pick.has(s.name);
      cb.onchange = () => { if (cb.checked) unusedAsk.pick.add(s.name); else unusedAsk.pick.delete(s.name); syncGo(); };
      const who = el("span", "lib-unused-who");
      who.append(el("span", "lib-unused-name", s.name), el("span", "lib-unused-meta", u.lastUsed
        ? t("Last call {n} days ago", { n: u.days })
        : t("No calls in {n} days", { n: u.days })));
      row.append(cb, who);
      rows.append(row);
    }
    panel.append(rows);
    // what each does, before it is done
    if (unusedAsk.op === "off") panel.append(el("p", "lib-unused-says", t("Turned off, a server is given to no agent or app. Its settings are kept, and it can be turned on again.")));
    const foot = el("div", "lib-unused-foot"), go = button("", "action" + (unusedAsk.op === "remove" ? " danger" : ""), async () => {
      const chosen = list.filter((x) => unusedAsk.pick.has(x.s.name)).map((x) => x.s);
      if (!chosen.length) return;
      if (unusedAsk.op === "remove") { confirmRemoveEveryServer(chosen); return; }
      const n = chosen.length;
      unusedAsk = null;
      if (await change("servers/on-some", { names: chosen.map((x) => x.name), on: false },
        n === 1 ? t("{name} is off; its settings are kept", { name: chosen[0].name }) : t("{n} servers are off; their settings are kept", { n }))) loadUnused(true);
    });
    const syncGo = () => {
      const n = unusedAsk.pick.size;
      go.disabled = !n;
      go.textContent = unusedAsk.op === "off"
        ? (n === 1 ? t("Turn off 1 server") : t("Turn off {n} servers", { n }))
        : (n === 1 ? t("Remove 1 server…") : t("Remove {n} servers…", { n }));
    };
    syncGo();
    foot.append(el("span", "grow"), button(t("Cancel"), "", () => { unusedAsk = null; drawUnused(box); }), go);
    panel.append(foot);
    box.append(panel);
  }

  function loadWeekCalls() {
    mcpCalls("7d").then(paintCalls, () => {});
  }
  function paintCalls() {
    for (const b of ui.page.querySelectorAll(".lib-calls")) paintCall(b);
    for (const r of ui.page.querySelectorAll(".lib-mcpcallsrow")) paintCallsRow(r);
  }
  // magpie sees a server's calls while the router serves it
  const callsSeen = (s) => !s.hidden && !!ui.lib.mcpHub && inHub(s);

  const num = (n) => Number(n || 0).toLocaleString(intlLang());
  const pct = (r) => new Intl.NumberFormat(intlLang(), { style: "percent", maximumFractionDigits: r > 0 && r < 0.1 ? 1 : 0 }).format(r);
  const callsText = (n) => (n === 1 ? t("1 call") : t("{n} calls", { n: num(n) }));
  function msText(ms) {
    if (ms < 1000) return t("{n} ms", { n: num(Math.round(ms)) });
    const f = (x) => x.toLocaleString(intlLang(), { maximumFractionDigits: 1 });
    return ms < 60000 ? t("{n} s", { n: f(ms / 1000) }) : t("{n} min", { n: f(ms / 60000) });
  }
  const failedRate = (x) => (x.calls ? x.failed / x.calls : 0);

  // a sparkline of bars, a bucket each: its calls, the failed part in red
  // at its foot; an empty bucket a faint tick, so a quiet day reads as one
  function spark(series, failed, w = 40, h = 14) {
    const ns = "http://www.w3.org/2000/svg", s = document.createElementNS(ns, "svg");
    const n = series.length || 1, step = w / n, bw = Math.max(1, step * (n > 12 ? 0.7 : 0.6));
    const max = Math.max(1, ...series);
    s.setAttribute("viewBox", `0 0 ${w} ${h}`);
    s.setAttribute("width", w);
    s.setAttribute("height", h);
    s.setAttribute("class", "lib-spark");
    s.setAttribute("aria-hidden", "true");
    const rect = (cls, x, y, ht) => {
      const r = document.createElementNS(ns, "rect");
      r.setAttribute("class", cls);
      for (const [k, v] of [["x", x], ["y", y], ["width", bw], ["height", ht]]) r.setAttribute(k, Math.round(v * 100) / 100);
      s.append(r);
    };
    series.forEach((v, i) => {
      const x = i * step + (step - bw) / 2;
      if (!v) return rect("nil", x, h - 1, 1);
      const bh = Math.max(2, (v / max) * h);
      rect("ok", x, h - bh, bh);
      const f = failed?.[i] || 0;
      if (f) { const fh = Math.max(1.5, (bh * f) / v); rect("bad", x, h - fh, fh); }
    });
    return s;
  }

  // a server's calls on its row: the week's bars and count, a click into
  // the view, that server open
  function callsEl(s) {
    const b = el("button", "lib-calls");
    b.type = "button";
    b.dataset.server = s.name;
    b.onclick = (e) => { e.stopPropagation(); openMCPCalls(s.name); };
    paintCall(b);
    return b;
  }
  function paintCall(b) {
    const s = ui.lib.servers.find((x) => x.name === b.dataset.server), week = weekCalls();
    const a = week?.servers.find((x) => x.name === b.dataset.server), n = a?.calls || 0;
    b.hidden = !week || !s || (!n && !callsSeen(s));
    if (b.hidden) return void b.replaceChildren();
    b.classList.toggle("none", !n);
    b.replaceChildren(...(n ? [spark(a.series, a.failed_series)] : []), el("span", "lib-callsn", compact(n)));
    const said = [n === 1 ? t("1 call in the last 7 days") : t("{n} calls in the last 7 days", { n: num(n) })];
    if (a?.failed) said.push(t("{n} failed", { n: num(a.failed) }));
    if (n) said.push(t("median {time}", { time: msText(a.p50) }));
    b.title = said.join(" · ");
    b.setAttribute("aria-label", b.title);
  }

  // the way in, under the router: the week in a line and its bars
  function callsRow() {
    const row = el("div", "row lib-row click lib-mcpcallsrow");
    row.onclick = () => openMCPCalls();
    row.tabIndex = 0;
    row.setAttribute("role", "button");
    row.onkeydown = (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); openMCPCalls(); } };
    paintCallsRow(row);
    return row;
  }
  function paintCallsRow(row) {
    const week = weekCalls(), n = week?.calls || 0;
    const who = el("div", "who");
    who.append(el("div", "name", t("MCP calls")));
    const line = !week ? "" : !n ? t("No calls in the last 7 days")
      : [n === 1 ? t("1 call in the last 7 days") : t("{n} calls in the last 7 days", { n: num(n) }),
        week.failed ? t("{rate} failed", { rate: pct(failedRate(week)) }) : t("none failed"),
        t("median {time}", { time: msText(week.p50) })].join(" · ");
    const sub = el("div", "sub lib-callssub", line || " ");
    sub.title = line;
    who.append(sub);
    row.replaceChildren(glyph(GLYPH.pulse), who, ...(n ? [spark(week.series, week.failed_series, 56, 18)] : []), svg(CHEV_R, 12, 1.6));
  }

  // The view: the period's calls in four figures, its calls bucket by
  // bucket, then each server, opening to its tools, the last failures and
  // who called. A period picked is kept; while another is read, what is
  // shown stays, dimmed, rather than the sheet jumping.
  function openMCPCalls(focus) {
    const ed = el("div", "editor lib-editor lib-mcpcalls roomy");
    const head = el("div", "ehead");
    head.append(hubMark(), el("b", "", t("MCP calls")));
    ed.append(head);
    const pane = el("div", "lib-mcppane");
    const open = new Set(focus ? [focus] : []), openFails = new Set();
    let shown = null, drawnPeriod = "", allFailures = false, scrolled = !focus;
    const load = () => {
      const want = mcpPeriod, had = mcpUse.get(want)?.data;
      if (had) draw(had);
      pane.classList.toggle("busy", !had && !!shown);
      mcpCalls(want, true).then((d) => {
        if (!ed.isConnected || want !== mcpPeriod) return;
        pane.classList.remove("busy");
        draw(d);
      }, (e) => {
        if (!ed.isConnected || want !== mcpPeriod) return;
        pane.classList.remove("busy");
        if (shown) status(e.message, "err");
        else pane.replaceChildren(el("p", "lib-mcpnone", e.message));
      });
    };
    const choices = USAGE_PERIODS.map(([k, name]) => [k, t(name)]);
    if (!choices.some(([k]) => k === mcpPeriod)) choices.push([mcpPeriod, mcpPeriod.replace("..", " – ")]);
    ed.append(segs(choices, mcpPeriod, (k) => {
      mcpPeriod = k;
      try { localStorage.setItem("magpie.mcpCallsPeriod", k); } catch {}
      load();
    }), pane);
    const bar = el("div", "bar");
    // each call, in Usage › Requests: the filter lent for the period shown
    const reqs = button(t("See each call in Requests"), "lib-mcpreqs", async () => {
      const p = mcpPeriod;
      if (await closeLibModal(true)) window.openUsageMCP?.(p);
    });
    reqs.hidden = typeof window.openUsageMCP !== "function";
    bar.append(reqs, el("span", "grow"), button(t("Done"), "primary", () => closeLibModal(true)));
    ed.append(bar);

    const section = (title, n, ...kids) => {
      const g = el("section", "lib-mcpgrp");
      const h = el("div", "lib-mcpsec");
      h.append(el("span", "", title));
      if (n != null) h.append(el("span", "lib-mcpn", num(n)));
      g.append(h, ...kids);
      return g;
    };
    const longer = { "last:24h": "No calls in the last 24 hours", "7d": "No calls in the last 7 days", "30d": "No calls in the last 30 days" };

    const draw = (d) => {
      const fresh = drawnPeriod !== d.period;
      shown = d;
      drawnPeriod = d.period;
      const out = [];
      if (!d.calls && !d.prev_calls) {
        const none = el("div", "lib-mcpnone");
        none.append(glyph(GLYPH.pulse, "lib-glyph lib-mcpnoneic"), el("b", "", t(longer[d.period] || "No requests")),
          el("p", "", ui.lib.mcpHub ? t("Each call an agent or an app makes through the MCP router shows here.") : t("MegaPie sees the calls made through the MCP router: turn it on for every server's calls to show here.")));
        out.push(none);
      } else {
        out.push(summary(d, fresh));
        if (d.servers.length) out.push(section(t("Servers"), d.servers.length, servers(d)));
        if (d.failures.length) out.push(section(t("Recent failures"), null, failures(d)));
        if (d.agents.length) out.push(section(t("By agent"), null, agents(d)));
      }
      const direct = ui.lib.mcpHub && !agentless() ? directNames() : "";
      if (direct) out.push(el("p", "lib-aside lib-mcpnote", t("{servers} is run by each agent itself, so its calls don't pass through MegaPie and aren't counted here.", { servers: direct })));
      pane.replaceChildren(...out);
      // the server the reader clicked, in sight once
      if (!scrolled) {
        scrolled = true;
        const row = [...pane.querySelectorAll(".lib-mcpsrv")].find((r) => r.dataset.server === focus);
        const body = ed.querySelector(".ebody");
        // only as far as it takes to show the server and its tools, so the
        // figures over them stay in sight where the window has room
        const tools = row?.nextElementSibling;
        if (row && body) requestAnimationFrame(() => {
          const box = body.getBoundingClientRect(), top = row.getBoundingClientRect().top, end = (tools || row).getBoundingClientRect().bottom;
          const by = Math.min(end - box.bottom + 16, top - box.top - 12);
          if (by > 0) body.scrollTop += by;
        });
      }
    };

    // the period in one card: four figures over the calls a bucket each.
    // Calls says how it compares with the period as long before it; the
    // readout over the bars says the range, or the bucket under the
    // pointer; the failed part of a bar is red at its foot
    const fmt = (o) => new Intl.DateTimeFormat(intlLang(), o);
    const dayF = { month: "short", day: "numeric" }, hourF = { hour: "numeric", minute: "2-digit" };
    const endOf = (d, i) => new Date(i + 1 < d.starts.length ? d.starts[i + 1] : d.until);
    const bucketName = (d, i) => {
      const a = new Date(d.starts[i]);
      return d.bucket === "hour" ? fmt({ ...dayF, ...hourF }).formatRange(a, endOf(d, i)) : fmt({ weekday: "short", ...dayF }).format(a);
    };
    const axisName = (d, i) => fmt(d.bucket === "hour" ? hourF : dayF).format(new Date(d.starts[i]));
    const rangeName = (d) => d.bucket === "hour"
      ? fmt({ ...dayF, ...hourF }).formatRange(new Date(d.starts[0]), new Date(d.until))
      : fmt(dayF).formatRange(new Date(d.starts[0]), new Date(d.starts[d.starts.length - 1]));
    const summary = (d, fresh) => {
      const card = el("div", "lib-mcpsum");
      const figs = el("div", "lib-mcpfigs");
      const fig = (label, value, foot, tip, cls = "") => {
        const x = el("div", "lib-mcpfig " + cls);
        x.append(el("div", "lib-mcpfl", label), el("div", "lib-mcpfv", value));
        if (foot) x.append(foot);
        if (tip) x.title = tip;
        return x;
      };
      let delta = null;
      if (d.prev_calls) {
        const r = (d.calls - d.prev_calls) / d.prev_calls;
        delta = el("div", "lib-mcpff lib-mcpdelta", Math.abs(r) < 0.005 ? t("as before") : (r > 0 ? "↑ " : "↓ ") + pct(Math.abs(r)));
      }
      const rate = failedRate(d);
      figs.append(
        fig(t("Calls"), num(d.calls), delta, d.prev_calls ? t("{calls} the period before", { calls: callsText(d.prev_calls) }) : ""),
        fig(t("Failed"), d.calls ? pct(rate) : "—", d.failed ? el("div", "lib-mcpff", callsText(d.failed)) : null, "", d.failed ? "bad" : ""),
        fig(t("Median"), d.calls ? msText(d.p50) : "—", null, t("Half the calls took no longer than this")),
        fig("p95", d.calls ? msText(d.p95) : "—", null, t("95% of the calls took no longer than this")));

      const chart = el("div", "lib-mcpchart");
      const read = el("div", "lib-mcpread"), when = el("span", "lib-mcpwhen"), what = el("span", "lib-mcpwhat");
      read.append(when, what);
      const say = (i) => {
        const calls = i == null ? d.calls : d.series[i], failed = i == null ? d.failed : d.failed_series[i];
        when.textContent = i == null ? rangeName(d) : bucketName(d, i);
        what.replaceChildren(el("span", "", callsText(calls)), ...(failed ? [el("span", "bad", t("{n} failed", { n: num(failed) }))] : []));
      };
      say(null);
      const plot = el("div", "lib-mcpplot");
      plot.dataset.n = d.series.length;
      const max = Math.max(1, ...d.series);
      const top = el("div", "lib-mcpmax");
      top.append(el("span", "", num(max)));
      const half = el("div", "lib-mcpmid");
      plot.append(top, half);
      const bars = [];
      d.series.forEach((v, i) => {
        const col = el("div", "lib-mcpcol");
        const b = el("div", "lib-mcpbar" + (v ? "" : " nil"));
        if (v) {
          b.style.height = Math.max(2, (v / max) * 100) + "%";
          const f = d.failed_series[i] || 0;
          if (f) { const fb = el("div", "lib-mcpfail"); fb.style.height = Math.max(8, (f / v) * 100) + "%"; b.append(fb); }
        }
        col.append(b);
        col.setAttribute("aria-label", bucketName(d, i) + ": " + callsText(v));
        col.onpointerenter = () => say(i);
        plot.append(col);
        bars.push(b);
      });
      plot.onpointerleave = () => say(null);
      plot.setAttribute("role", "img");
      plot.setAttribute("aria-label", rangeName(d) + ": " + callsText(d.calls));
      const axis = el("div", "lib-mcpaxis");
      const n = d.starts.length;
      for (const i of [0, Math.floor((n - 1) / 2), n - 1]) axis.append(el("span", "", axisName(d, i)));
      chart.append(read, plot, axis);
      // a new period's bars rise from the line: a change of what is shown
      if (fresh && !calm()) {
        bars.forEach((b, i) => b.animate([{ transform: "scaleY(.3)", opacity: 0 }, { transform: "none", opacity: 1 }],
          { duration: 240, delay: Math.min(i, 12) * 12, easing: "cubic-bezier(.23, 1, .32, 1)", fill: "backwards" }));
      }
      card.append(figs, chart);
      return card;
    };

    // each server: its week in bars, calls, failed, median; a click opens
    // its tools, each with its last failure in full
    const servers = (d) => {
      const list = el("div", "list lib-list lib-mcplist");
      const hd = el("div", "lib-mcpcols");
      hd.append(el("span", "lib-mcpc-name"), el("span", "lib-mcpc-spark"), el("span", "lib-mcpc", t("Calls")), el("span", "lib-mcpc", t("Failed")), el("span", "lib-mcpc lib-mcpc-ms", t("Median")), el("span", "lib-mcpc lib-mcpc-ms", "p95"), el("span", "lib-mcpc-chev"));
      const out = el("div", "lib-mcpservers");
      out.append(hd, list);
      const cells = (x) => [
        el("span", "lib-mcpc", num(x.calls)),
        el("span", "lib-mcpc" + (x.failed ? " bad" : " quiet"), x.failed ? pct(failedRate(x)) : "—"),
        el("span", "lib-mcpc lib-mcpc-ms", msText(x.p50)),
        el("span", "lib-mcpc lib-mcpc-ms quiet", msText(x.p95)),
      ];
      for (const sv of d.servers) {
        const known = ui.lib.servers.find((s) => s.name === sv.name);
        const row = el("button", "row lib-row lib-mcpsrv");
        row.type = "button";
        row.dataset.server = sv.name;
        const who = el("div", "who");
        who.append(el("div", "name mono", sv.name));
        const sub = el("div", "sub", (sv.tools.length === 1 ? t("1 tool") : t("{n} tools", { n: sv.tools.length })) + " · " + ago(sv.last));
        sub.title = stamp(sv.last);
        who.append(sub);
        const chev = el("span", "lib-mcpc-chev");
        chev.append(svg(CHEV_R, 11, 1.6));
        row.append(mark(known?.icon, known?.transport === "stdio" || !known ? GLYPH.cmd : GLYPH.web), who, spark(sv.series, sv.failed_series, 48, 16), ...cells(sv), chev);
        const tools = el("div", "lib-mcptools");
        for (const tl of sv.tools) {
          const tr = el("div", "row lib-row lib-mcptool");
          const tw = el("div", "who");
          tw.append(el("div", "name mono", tl.name));
          const tsub = el("div", "sub", ago(tl.last));
          tsub.title = stamp(tl.last);
          tw.append(tsub);
          if (tl.last_error) {
            const er = el("div", "lib-mcperr mono", tl.last_error);
            er.title = stamp(tl.last_error_at) + "\n" + tl.last_error;
            tw.append(er);
          }
          tr.append(tw, el("span", "lib-mcpc-spark"), ...cells(tl), el("span", "lib-mcpc-chev"));
          tools.append(tr);
        }
        const shut = !open.has(sv.name);
        tools.hidden = shut;
        row.setAttribute("aria-expanded", String(!shut));
        row.onclick = () => {
          const opening = !open.has(sv.name);
          if (opening) open.add(sv.name); else open.delete(sv.name);
          row.setAttribute("aria-expanded", String(opening));
          if (opening) { tools.hidden = false; sheet(tools, true); }
          else sheet(tools, false, () => { if (!open.has(sv.name)) { tools.hidden = true; for (const a of tools.getAnimations()) a.cancel(); } });
        };
        list.append(row, tools);
      }
      return out;
    };

    // what failed: a line a tool and message, the one failed last first,
    // with how many times; opened, the message in full and the last calls
    // that met it, each when, by whom and how long it took
    const failKey = (f) => f.server + "\n" + f.tool + "\n" + f.error;
    const failures = (d) => {
      const box = el("div", "lib-mcpfails");
      const list = el("div", "list lib-list lib-mcplist");
      const some = allFailures ? d.failures : d.failures.slice(0, 5);
      for (const f of some) {
        const key = failKey(f);
        const row = el("button", "row lib-row lib-mcpfailrow");
        row.type = "button";
        const who = el("div", "who");
        const nm = el("div", "name mono");
        nm.append(el("span", "lib-mcpsrvname", f.server + " › "), f.tool);
        who.append(nm, el("div", "lib-mcperr mono", f.error));
        const side = el("div", "lib-mcpwhenat");
        if (f.count > 1) side.append(el("span", "lib-mcpx", "×" + num(f.count)));
        side.append(el("span", "lib-mcpago", ago(f.t)));
        side.title = stamp(f.t);
        const chev = el("span", "lib-mcpc-chev");
        chev.append(svg(CHEV_R, 11, 1.6));
        row.append(glyph(GLYPH.warn, "lib-glyph lib-mcpbadic"), who, side, chev);
        const more = el("div", "lib-mcpfaildet");
        const full = el("pre", "lib-mcperrfull mono", f.error);
        const calls = el("div", "lib-mcpfailcalls");
        for (const c of f.calls) {
          const line = el("div", "lib-mcpfailcall");
          const at = el("span", "", ago(c.t));
          at.title = stamp(c.t);
          line.append(at, el("span", "quiet", agentName(c.agent)), el("span", "quiet lib-mcpms", msText(c.ms)));
          calls.append(line);
        }
        if (f.count > f.calls.length) calls.append(el("div", "lib-mcpfailcall quiet", t("{n} earlier", { n: num(f.count - f.calls.length) })));
        more.append(full, calls);
        const shut = !openFails.has(key);
        more.hidden = shut;
        row.setAttribute("aria-expanded", String(!shut));
        row.onclick = () => {
          const opening = !openFails.has(key);
          if (opening) openFails.add(key); else openFails.delete(key);
          row.setAttribute("aria-expanded", String(opening));
          if (opening) { more.hidden = false; sheet(more, true); }
          else sheet(more, false, () => { if (!openFails.has(key)) { more.hidden = true; for (const a of more.getAnimations()) a.cancel(); } });
        };
        list.append(row, more);
      }
      box.append(list);
      if (d.failures.length > 5) {
        const more = button(allFailures ? t("Show fewer") : t("Show all {n}", { n: d.failures.length }), "lib-mcpall", () => { allFailures = !allFailures; draw(shown); });
        box.append(more);
      }
      return box;
    };
    const agentName = (id) => (id ? ui.lib.agents?.find((a) => a.id === id)?.name || id : t("Another app"));

    // who made the calls: each agent's share, as a bar under its count
    const agents = (d) => {
      const list = el("div", "list lib-list lib-mcplist");
      const max = Math.max(1, ...d.agents.map((a) => a.calls));
      for (const a of d.agents) {
        const ag = a.agent ? ui.lib.agents?.find((x) => x.id === a.agent) : null;
        const row = el("div", "row lib-row lib-mcpagent");
        const who = el("div", "who");
        who.append(el("div", "name", agentName(a.agent)));
        const meter = el("div", "lib-mcpmeter");
        const fill = el("i");
        fill.style.width = (a.calls / max) * 100 + "%";
        meter.append(fill);
        who.append(meter);
        row.append(ag ? agentIcon(ag.icon) : glyph(a.agent ? GLYPH.person : GLYPH.web), who,
          el("span", "lib-mcpc", num(a.calls)), el("span", "lib-mcpc" + (a.failed ? " bad" : " quiet"), a.failed ? t("{n} failed", { n: num(a.failed) }) : "—"));
        list.append(row);
      }
      return list;
    };

    ui.modal = { save: () => closeLibModal(true), dirty: () => false };
    openLib(ed);
    load();
  }

  // Connect to the hub (#2679): two tabs. Agents: every agent magpie looks
  // after, in three groups, each a switch of its own. Not connected
  // comes first, then connected, then the agents that keep each server's
  // own entry, with why. Over them is one line of how many go through
  // magpie, and in the bar a Connect all for the rest. With many agents,
  // the connected and the kept fold to one row each and a search narrows
  // them all. Other apps: the one address, and a row per app with what
  // adds it, by its install link (servers/hub-open, which the app
  // confirms) or by copying its entry. The agents are magpie's to
  // connect, never a command for the user to run; Cursor is among them
  // when it's here.
  let hubTab = "agents";
  const hubFold = { on: true, kept: true };
  function connectHub() {
    const url = hubURL();
    const json = (o) => JSON.stringify(o, null, 2);
    const served = () => ui.lib.servers.filter(inHub);
    const ed = el("div", "editor lib-editor lib-hubsheet");
    const head = el("div", "ehead");
    head.append(hubMark(), el("b", "", t("Connect an app")));
    ed.append(head);
    const pane = el("div", "lib-hubpane");
    const bar = el("div", "bar");
    let busy = false, changed = false, q = "";
    const why = new Set();
    if (!hubAgents().length) hubTab = "apps";
    if (hubAgents().length) ed.append(segs([["agents", t("Agents")], ["apps", t("Other apps")]], hubTab, (k) => { hubTab = k; draw(); }));
    ed.append(pane, bar);

    // posts agents-all for some agents, on or off, and says what came of it
    const give = async (ids, on, b) => {
      if (busy) return;
      busy = true;
      for (const x of ed.querySelectorAll(".lib-hubpane button, .bar button")) x.disabled = true;
      b?.classList.add("busy");
      const mine = (a) => membersOf(a).some((id) => ids.includes(id));
      const named = hubAgents().filter(mine);
      try {
        const v = await api("library/servers/agents-all", { agents: ids, on });
        take(v);
        changed = true;
        const now = hubAgents().filter(mine);
        const failed = now.filter((a) => on ? a.hub !== "on" : a.hub === "on");
        if (failed.length) status(t("{agent} couldn't be connected", { agent: failed.map((a) => a.name).join(", ") }), "warn", 8000);
        else if (!on) status(t("{agent} no longer has the library's servers — restart it to read the change", { agent: named[0]?.name || "" }), "ok");
        else {
          const own = replacedSaid(v.result);
          status((named.length === 1 ? t("{agent} is connected — restart it to use MegaPie's tools", { agent: named[0].name })
            : t("{n} agents are connected — restart them to use MegaPie's tools", { n: named.length })) + (own && " · " + own), own ? "warn" : "ok", own ? 12000 : undefined);
        }
        render();
      } catch (e) {
        status(e.message, "err", 6000);
      }
      busy = false;
      if (ed.isConnected) draw();
    };

    // an agent's row: a switch, or, kept, why in a word and in full
    const agentRow = (a) => {
      const st = a.hub || (a.noRemote ? (a.commandsOnly ? "commands" : "no-remote") : "");
      const row = el("div", "row lib-row lib-hubagent");
      row.dataset.agent = a.id;
      row.dataset.state = st || "none";
      if (a.members) row.dataset.members = a.members.join("\t");
      const who = el("div", "who");
      who.append(rowName(a));
      if (a.aside && st !== "no-remote" && st !== "commands") who.append(el("div", "sub", a.aside));
      row.append(agentIcon(a.icon), who);
      if (st === "on" || !st) {
        const sw = toggle(st === "on", t("{agent} through MegaPie", { agent: a.name }), (on) => give(membersOf(a), on, sw));
        if (!st && !served().length) { sw.disabled = true; sw.title = t("The library has no MCP servers yet"); }
        row.append(sw);
        return [row];
      }
      row.classList.add("lib-hubkept");
      row.append(el("span", "lib-hubtag", { "no-remote": t("Own entries"), commands: t("Own entries"), own: t("Has its own MegaPie"), taken: t("Name taken"), unreadable: t("The MCP config could not be read") }[st]));
      const open = why.has(a.id);
      const i = el("button", "lib-hubinfo");
      i.type = "button";
      i.setAttribute("aria-expanded", open ? "true" : "false");
      i.setAttribute("aria-label", t("Why"));
      i.title = t("Why");
      i.append(svg("M8 2.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11z M8 7.2v3.6 M8 5.2v.1", 14, 1.3));
      i.onclick = (e) => { e.stopPropagation(); open ? why.delete(a.id) : why.add(a.id); draw(); };
      row.append(i);
      if (!open) return [row];
      const p = el("p", "lib-hubwhy", {
        "no-remote": t("It keeps each server's own entry, so its servers stay when it leaves MegaPie's gateway"),
        commands: t("It runs only servers it starts as a command, so it keeps each server's own entry"),
        own: t("It has a server called MegaPie of its own, which MegaPie leaves as it is"),
        taken: t("A server in the library is called MegaPie: give it another name to connect"),
        unreadable: t("The MCP config could not be read"),
      }[st]);
      p.dataset.why = st;
      return [row, p];
    };
    // a group: its name and count, a fold when there are many, its rows
    const group = (key, title, list, many) => {
      if (!list.length) return [];
      const sec = el("div", "lib-hubgrp");
      sec.dataset.group = key;
      const h = el("div", "lib-hubsec");
      h.append(el("span", "", title), el("span", "lib-hubn", String(list.length)));
      const folds = many && key !== "off" && !q;
      const folded = folds && hubFold[key];
      if (folds) {
        const f = button(folded ? t("Show all") : t("Hide"), "lib-hubfold", () => { hubFold[key] = !hubFold[key]; draw(); });
        f.setAttribute("aria-expanded", folded ? "false" : "true");
        h.append(f);
      }
      const box = el("div", "list lib-list lib-hubagents");
      // one row for them all; those not chosen on the Agents page, that
      // don't use the library, one row for them
      const [near, far] = key === "off" && !q ? splitChosen(list, "hub", () => false) : [list, []];
      if (folded) box.append(foldedRow(list, () => { hubFold[key] = false; draw(); }));
      else box.append(...near.flatMap(agentRow), ...(far.length ? [foldedRow(far, () => { opened.add("hub"); draw(); }, t("Not set up"))] : []));
      sec.append(h, box);
      return [sec];
    };

    const drawAgents = () => {
      const all = hubAgents();
      const st = (a) => a.hub || (a.noRemote ? (a.commandsOnly ? "commands" : "no-remote") : "");
      const can = all.filter((a) => st(a) === "on" || !st(a));
      const on = can.filter((a) => st(a) === "on");
      const kept = all.filter((a) => !can.includes(a));
      const many = all.length > 8;
      // agents → magpie → servers, and the one line of where things stand
      const flow = el("div", "lib-hubflow");
      const route = el("div", "lib-hubroute");
      const ends = (items, more) => {
        const s = el("span", "lib-hubstack");
        s.append(...items);
        if (more > 0) s.append(el("span", "ic lib-hubmore", "+" + more));
        return s;
      };
      // magpie itself in the middle: the bird the sidebar shows, on a plain tile
      const node = el("span", "lib-hubnode");
      node.innerHTML = '<svg viewBox="0 0 44 44" width="22" height="22" aria-hidden="true"><use href="#bird"/></svg>';
      const srv = served();
      route.append(ends(on.slice(0, 3).map((a) => agentIcon(a.icon)), on.length - 3), el("span", "lib-hubwire"), node, el("span", "lib-hubwire"),
        ends(srv.slice(0, 3).map((s) => mark(s.icon, s.transport === "stdio" ? GLYPH.cmd : GLYPH.web)), srv.length - 3));
      flow.append(route);
      flow.append(el("p", "lib-hublead", !srv.length ? t("The library has no MCP servers yet")
        : can.length === 1 ? t(on.length ? "{agent} uses the library's servers through MegaPie" : "{agent} can use the library's servers through MegaPie", { agent: can[0].name })
        : t("{on} of {all} agents use the library's servers through MegaPie", { on: on.length, all: can.length })));
      const left = can.length - on.length;
      const sub = [left ? t("{n} more can use them", { n: left }) : t("Each server runs once, for all of them")];
      if (kept.length) sub.push(kept.length === 1 ? t("1 keeps each server's own entry") : t("{n} keep each server's own entry", { n: kept.length }));
      const direct = directNames();
      if (direct) sub.push(t("{name} is given to each agent directly", { name: direct }));
      // each part whole on its line, the dot kept with the part before it
      const line = el("p", "lib-hubsub");
      sub.forEach((x, i) => line.append(...(i ? [" "] : []), el("span", "", x + (i < sub.length - 1 ? "\u00a0·" : ""))));
      flow.append(line);
      const out = [flow];
      if (many) {
        const box = el("label", "lib-hubsearch");
        box.append(svg("M7 2.5a4.5 4.5 0 1 0 0 9 4.5 4.5 0 0 0 0-9z M10.3 10.3l3.2 3.2", 13, 1.5));
        const inp = el("input");
        inp.type = "search";
        inp.id = "lib-hubq";
        inp.placeholder = t("Find an agent");
        inp.setAttribute("aria-label", t("Find an agent"));
        inp.value = q;
        inp.oninput = () => { q = inp.value.trim(); draw(); };
        box.append(inp);
        out.push(box);
      }
      const m = (a) => !q || a.name.toLowerCase().includes(q.toLowerCase());
      const groups = [
        ...group("off", t("Not using the library"), can.filter((a) => !st(a) && m(a)), many),
        ...group("on", t("Using the library"), on.filter(m), many),
        ...group("kept", t("Keep each server's own entry"), kept.filter(m), many),
      ];
      out.push(...(groups.length ? groups : [el("p", "lib-hubnone", t("No agent called “{q}”", { q }))]));
      return out;
    };

    // any other app: the address, and a row per app with what adds it
    const drawApps = () => {
      const out = [el("p", "lib-hublead lib-hubapps", t("Any app that speaks MCP connects at this address"))];
      const addr = el("div", "lib-hubaddr");
      addr.append(el("code", "", url), copyBtn(url, t("Address")));
      out.push(addr, el("p", "lib-hubcap", t("Only apps running on the same computer as MegaPie can connect.")));
      // the address that gives its tools on demand (gateway.HubOnDemandQuery;
      // Passings_z on X): which app connects isn't known, so the plain
      // address gives every tool, and an app that doesn't search its tools
      // itself asks for them on demand. Only while Tools on demand is on,
      // since with it off the query changes nothing
      if (!ui.lib.hubAllTools && ui.lib.hubOnDemandQuery) {
        const lazy = url + "?" + ui.lib.hubOnDemandQuery;
        const addr2 = el("div", "lib-hubaddr lib-hubaddr-lazy");
        addr2.append(el("code", "", lazy), copyBtn(lazy, t("Address")));
        out.push(addr2, el("p", "lib-hubcap", t("For an app that doesn't search its tools itself: past {n} tools, it is given one that finds a tool and one that runs it.", { n: ui.lib.hubOnDemandOver })));
      }
      const apps = [
        ...(mcpAgents().some((a) => a.id === "cursor") ? [] : [{ id: "cursor", icon: "cursor", name: "Cursor", link: true, where: t("Or add it to ~/.cursor/mcp.json"), text: json({ mcpServers: { magpie: { url } } }) }]),
        { id: "vscode", icon: "vscode", name: "VS Code", link: true, where: t("Or add it to .vscode/mcp.json, or to your user mcp.json"), text: json({ servers: { magpie: { type: "http", url } } }) },
        { id: "windsurf", icon: "windsurf", name: "Windsurf", where: t("Paste it into ~/.codeium/windsurf/mcp_config.json"), text: json({ mcpServers: { magpie: { serverUrl: url } } }) },
        { id: "json", icon: "generic", name: t("Other"), where: t("Cline, LM Studio and any app that takes MCP servers as JSON"), text: json({ mcpServers: { magpie: { type: "http", url } } }) },
      ];
      const sec = el("div", "lib-hubgrp");
      sec.append(el("div", "lib-hubsec", t("Add to an app")));
      const box = el("div", "list lib-list lib-hubappl");
      for (const a of apps) {
        const row = el("div", "row lib-row lib-hubapp");
        row.dataset.app = a.id;
        const who = el("div", "who");
        const link = a.link && !web;
        who.append(el("div", "name", a.name), el("div", "sub", link ? t("{app} asks you to confirm, then it's ready", { app: a.name }) : a.where));
        row.append(icon(a.icon), who);
        if (link) {
          const go = button(t("Add"), "lib-hubpill lib-hubadd", async () => {
            go.disabled = true;
            try {
              await api("library/servers/hub-open", { app: a.id });
              status(t("{app} asks you to confirm adding MegaPie", { app: a.name }));
            } catch (e) { status(e.message, "err"); }
            go.disabled = false;
          });
          go.title = t("Add to {app}", { app: a.name });
          row.append(go);
        }
        const cp = button(t("Copy entry"), "lib-hubpill lib-hubcopy", () => copy(a.text, a.name, cp, t("{app}'s entry copied", { app: a.name })));
        cp.title = a.text;
        if (link) cp.classList.add("quiet");
        row.append(cp);
        box.append(row);
      }
      sec.append(box);
      out.push(sec);
      return out;
    };

    const done = button(t("Done"), "", () => closeLibModal(true));
    const draw = () => {
      const top = pane.scrollTop;
      const focus = document.activeElement?.id === "lib-hubq";
      pane.replaceChildren(...(hubTab === "agents" ? drawAgents() : drawApps()));
      pane.scrollTop = top;
      if (focus) { const i = pane.querySelector("#lib-hubq"); i.focus(); i.setSelectionRange(i.value.length, i.value.length); }
      // the one primary action: Connect all while there are agents to connect
      // the agents shown: not those folded away
      const rest = hubTab === "agents" && served().length ? splitChosen(hubAgents().filter((a) => !a.hub && !a.noRemote), "hub", () => false)[0] : [];
      bar.replaceChildren(el("span", "grow lib-hubnote", changed ? t("Restart an agent for it to read the change") : ""), done);
      done.className = "text" + (rest.length ? "" : " primary");
      done.disabled = false;
      if (rest.length) {
        const all = button(t("Connect all"), "primary lib-huball", (e, b) => give(rest.flatMap(membersOf), true, b));
        all.title = rest.map((a) => a.name).join(", ");
        bar.append(all);
      }
    };
    draw();
    ui.modal = { save: () => (bar.querySelector(".lib-huball") || done).click(), dirty: () => false };
    openLib(ed);
  }

  function serverRow(s, all) {
    const row = el("div", "row lib-row click lib-server" + (s.hidden ? " off" : ""));
    row.dataset.server = s.name;
    const who = el("div", "who");
    const nm = el("div", "name mono", s.name);
    // its tags head the line under the name, before its command, which is
    // what gives way: the name's line never wraps
    const line = el("div", "lib-srvline"), tags = el("span", "lib-srvtags");
    if (s.signIn?.dead) line.append(tag(t("Sign-in ran out"), "warn", t("Open it to sign in again")));
    else if (s.signIn?.signedIn) line.append(tag(t("Signed in"), "lib-signed", t("The agents given it use MegaPie's sign-in")));
    // the server check (skillcheck.js): a tag when it has warnings; not
    // for magpie's own, nor a plugin's
    if (!ui.picking) withCheck((c) => c.server.rowTag(s, ui.lib, tags, () => editServer(s)));
    withPlugin(line, s);
    // through the hub or each agent's own entry (#4382), said on every
    // row while the hub is on and turned from there (MetalHqa on X)
    if (ui.lib.mcpHub && !agentless() && !ui.picking) line.append(routeTag(s));
    // its status beside the name, not in it: the name is still the name
    who.classList.add("lib-srvwho");
    who.append(nm, healthEl(s.name));
    const sub = el("div", "sub mono", serverLine(s));
    sub.title = serverLine(s);
    line.append(tags, noteSub(s.note, sub, serverLine(s)));
    who.append(line);
    // its calls this week, where magpie sees them; a click shows them.
    // The tools its status opens are a line of their own under the row,
    // the row's width (KwenSiu on X: in the name's column they took about
    // half of it, beside nothing)
    row.append(mark(s.icon, s.transport === "stdio" ? GLYPH.cmd : GLYPH.web), who, toolsEl(s.name), ...removeAct(() => confirmRemoveServer(s)), ...(ui.picking ? [] : [callsEl(s), testServerEl(s.name)]),
      // no agent to give it to: other apps reach it through the router.
      // One kept to this computer isn't offered to another's agents.
      ...(agentless() && !all.length ? [] : [agentChips(withGone(all, s.agents, "mcp"), s.agents, chipsChange("servers/agents", s.name, "servers", (x) => serverRow(x, all)), { problems: s.problems, blocked: sseBlocked(s), all: true })]),
      ...serverSwitch(s));
    if (ui.picking) return pickRow(row, s.name);
    // a line of its own under the row, not in the name's column (tao0194)
    row.onclick = (e) => { if (!(ui.lib.servers.length > 1 && mcpAgents().length && modPick(e, "servers", s.name))) editServer(s); };
    row.title = t("Edit {name}", { name: s.name });
    // a right-click reconnects it, whatever its status shows
    row.oncontextmenu = (e) => {
      if (e.target.closest("input, textarea, .lib-tools")) return;
      e.preventDefault();
      e.stopPropagation();
      const again = agentMenu?.anchor === row;
      closeAgentMenu();
      closeProtoMenu();
      if (again) return;
      openRowMenu(row, [{ name: t("Reconnect server"), literal: true, icon: GLYPH.reconnect, tip: t("Connect to it anew and list its tools again. Agents get the new list without restarting MegaPie."), run: () => reconnectServer(s.name) }], { x: e.clientX, y: e.clientY });
    };
    return row;
  }

  // Whether a server goes through the MCP router, on its row: a click
  // turns it the other way, as the editor's switch does, and the agents
  // are written again at once (ServerHub). Kept direct, it is the tag the
  // row had before (.lib-direct).
  function routeTag(s) {
    const on = s.hub !== "direct";
    const b = el("button", "lib-tag lib-route" + (on ? " on" : " lib-direct"), on ? "" : t("Not through the router"));
    // on is the rule: its mark alone; the words are for the one that isn't
    if (on) { b.append(partIcon("router")); b.setAttribute("aria-label", t("Through the router")); }
    b.type = "button";
    b.setAttribute("role", "switch");
    b.setAttribute("aria-checked", on ? "true" : "false");
    b.title = on ? t("The agents reach it through the MCP router. Click to give each agent its own entry for it") : t("Each agent is given its own entry for it, as with the MCP router off");
    b.onclick = (e) => {
      e.stopPropagation();
      change("servers/router", { name: s.name, on: !on },
        on ? t("{name} is given to each agent directly", { name: s.name }) : t("{name} goes through the MCP router", { name: s.name }));
    };
    return b;
  }

  // A server off for everyone, or on again as it was (swang20201 on X:
  // an installed server could only be removed). Off, no agent or
  // app at the router's address has it, and it keeps its settings, env
  // and sign-in; on, the agents it had get it back. While picking, the
  // bar is the one acting, as with Remove.
  function serverSwitch(s) {
    if (ui.picking) return [];
    const on = !s.hidden;
    return [toggle(on, t("Turn {name} on or off", { name: s.name }), (v) => change("servers/on", { name: s.name, on: v },
      v ? t("{name} is on again", { name: s.name }) : t("{name} is off; its settings are kept", { name: s.name })))];
  }

  // A server's own Remove on its row, as a skill's has (#2364,
  // szoxidy: a server turned off for every agent stayed in the list, its
  // only Remove inside the editor its row opens). It asks first in the
  // page, naming the one it takes and what goes with it. While picking,
  // the bar's Remove is the one, and the row keeps the room it had.
  function removeAct(run) {
    if (ui.picking) return [];
    const acts = el("div", "lib-rowacts");
    const rm = button("", "lib-icon danger lib-rm", run);
    rm.append(svg(GLYPH.trash, 13, 1.4));
    rm.title = t("Remove");
    acts.append(rm);
    return [acts];
  }
  function confirmRemoveOne(kind, name, title, lines) {
    const ed = el("div", "editor lib-editor lib-rmone");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.trash), el("b", "", title));
    ed.append(head);
    for (const l of lines) if (l) ed.append(el("p", "lib-confirm", l));
    const bar = el("div", "bar");
    const go = button(t("Remove"), "primary danger-fill", async () => {
      go.disabled = true;
      if (await change(kind + "/remove", { name }, t("{name} removed", { name }))) closeLibModal(true);
      else go.disabled = false;
    });
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click() };
    openLib(ed);
  }
  const takenFromOne = (x) => x.agents?.length
    ? t("It is taken out of the library and out of {agents}.", { agents: x.agents.map(nameOf).join(", ") })
    : t("It is taken out of the library; no agent has it.");
  function confirmRemoveServer(s) {
    confirmRemoveOne("servers", s.name, t("Remove the MCP server {name}?", { name: s.name }), [
      takenFromOne(s),
      s.signIn?.signedIn && t("MegaPie's sign-in to it is forgotten too."),
      t("Servers your agents have that aren't in the library stay as they are."),
    ]);
  }
  // Whether a server works, as magpie found by connecting to it: started
  // (or reached) and asked for its tools. Its row shows it as a dot and a
  // few words, the whole reason in its tooltip; a click checks it again.
  // A server that listed its tools shows them instead, by name and what
  // each says it does (nf1qaz2w on Discord), with Check again under them.
  const checks = new AbortController();
  const health = new Map(); // name → { key: the server as checked, h: what was found, null while checking, asked: when }
  const FAIL_POLL = 20000; // how often the page asks again about a server not working (retryFailed)
  const toolsOpen = new Set(); // the servers whose tools are shown
  const toolsAt = new Map(); // where the reader scrolled each one's list, for the next drawing of it
  // the router taking a command or leaving it to the agents is a check
  // anew: they start it in their project and the router in home (inProject)
  const healthKey = (s) => JSON.stringify([s.transport, s.command, s.args, s.env, s.url, s.headers, s.signIn,
    s.transport === "stdio" && !!ui.lib.mcpHub && s.hub !== "direct"]);
  const toolList = (name) => { const h = health.get(name)?.h; return h?.state === "ok" ? h.toolList || [] : []; };
  // The library keeps every agent it
  // gave a server to, those the page leaves out too: one hidden on the
  // Agents page, one no longer installed, one with no MCP of its own. A
  // server on only for those has every chip off, and isn't started for
  // them on its own (#1597, xiaozhu1337: ida-pro-mcp and windbg-mcp were)
  const inUse = (s) => {
    const shown = new Set(mcpAgents().map((a) => a.id));
    return (s.agents || []).some((id) => shown.has(id));
  };
  // whether the library has it on for anyone at all, shown here or not
  const onAnywhere = (s) => !!s.agents?.length;
  // a click checks a server again, or for the first time one in no use;
  // not while it is being checked
  function recheck(name, look) {
    const s = ui.lib.servers.find((x) => x.name === name), e = health.get(name);
    if (s && (!e || e.h)) checkHealth([s], true, look);
  }
  // Explicit Test button on each MCP server row and Test all in the
  // "In the library" header (#10802); health text stays clickable as before.
  let testingAllServers = false;
  function paintTest(x) {
    const boxes = typeof x === "string" ? (ui.page?.querySelectorAll(`.lib-test[data-server="${CSS.escape(x)}"]`) || []) : [x];
    for (const b of boxes) {
      const name = b.dataset.server, e = health.get(name);
      const busy = !!e && !e.h;
      b.textContent = busy ? t("Testing…") : t("Test");
      b.disabled = busy;
      b.title = t("Test the MCP server {name}", { name });
    }
  }
  function testServerEl(name) {
    const b = button(t("Test"), "lib-test", () => recheck(name, !!health.get(name)?.h?.canLook));
    b.type = "button";
    b.dataset.server = name;
    paintTest(b);
    return b;
  }
  function paintTestAll(node) {
    const b = node || ui.page?.querySelector(".lib-serverhead .lib-testall");
    if (!b) return;
    b.textContent = testingAllServers ? t("Testing…") : t("Test all");
    b.disabled = testingAllServers;
    b.classList.toggle("busy", testingAllServers);
  }
  async function testAllServers() {
    if (testingAllServers || !ui.lib?.servers?.length) return;
    const list = ui.lib.servers.filter((s) => { const e = health.get(s.name); return !e || e.h; });
    if (!list.length) return;
    testingAllServers = true;
    paintTestAll();
    try { await checkHealth(list, true, false); }
    finally { testingAllServers = false; paintTestAll(); }
  }
  function testAllBtn() {
    const b = button(t("Test all"), "lib-updall lib-testall", () => testAllServers());
    b.type = "button";
    b.title = t("Test every MCP server in the library");
    paintTestAll(b);
    return b;
  }
  // Reconnect: the server connected to anew where magpie holds it (the
  // router, Codex's sessions), its tools listed again and given to the
  // agents, then checked as a click checks it. Why its tools couldn't be
  // listed there is said, beside what the check found.
  function reconnectServer(name) {
    const s = ui.lib.servers.find((x) => x.name === name), e = health.get(name);
    if (!s || (e && !e.h)) return;
    checkHealth([s], true, false, false, () => api("library/mcp/reconnect", { name }).then((r) => {
      if (r.error) status(r.error, "err");
      else if (r.servers?.[name]?.state === "ok") status(t("{name} reconnected", { name }), "ok", 1500);
      return r;
    }));
  }
  function healthEl(name) {
    const b = el("button", "lib-health");
    b.type = "button";
    b.dataset.server = name;
    b.onclick = (e) => {
      e.stopPropagation(); // the row opens the editor
      // a server that asks for a sign-in is signed in to from its status
      // (the owner: a click on "needs sign-in" signs in)
      const s = ui.lib.servers.find((x) => x.name === name);
      if (mcpSigning?.name === name && mcpSigning.id) return editServer(s); // under way: its dialog has Cancel
      if (canSignIn(s)) return signInFromRow(s);
      // the agents sign in to it themselves: a click looks for their
      // sign-ins in the keychain too, which macOS may ask about first
      if (!toolList(name).length) return recheck(name, !!health.get(name)?.h?.canLook);
      if (toolsOpen.has(name)) toolsOpen.delete(name); else toolsOpen.add(name);
      toolsAt.delete(name);
      paintHealth(name);
    };
    paintHealth(b);
    return b;
  }
  // toolsEl is the list a server's status opens: filled by paintHealth
  function toolsEl(name) {
    const box = el("div", "lib-tools");
    box.dataset.server = name;
    box.hidden = true;
    box.onclick = (e) => e.stopPropagation(); // reading or selecting it opens no editor
    paintTools(box);
    return box;
  }
  function paintTools(box) {
    const name = box.dataset.server, list = toolList(name);
    // while it is checked again the list stays as it was, so nothing under
    // the click moves until the answer comes
    if (health.get(name) && !health.get(name).h && !box.hidden) return;
    box.hidden = !(toolsOpen.has(name) && list.length);
    if (box.hidden) return box.replaceChildren();
    // a field being typed in, drawn anew here, keeps the caret, as render's
    const typing = box.contains(document.activeElement) && document.activeElement.dataset.lib ? document.activeElement : null;
    const caret = typing && [typing.selectionStart, typing.selectionEnd];
    const ul = el("ul", "lib-toollist");
    ul.onscroll = () => toolsAt.set(name, ul.scrollTop);
    const off = toolsOffOf(name);
    for (const tl of list) {
      const li = el("li", "lib-tool" + (off.includes(tl.name) ? " off" : ""));
      const txt = el("div", "lib-tooltxt");
      const top = el("div", "lib-tooltop");
      top.append(el("span", "lib-toolname mono", tl.name));
      txt.append(top);
      if (tl.description) txt.append(el("span", "lib-tooldesc", tl.description));
      li.append(txt, toolSwitch(name, tl.name, !off.includes(tl.name)));
      toolArgs(li, top, name, tl);
      ul.append(li);
    }
    const parts = [ul];
    // the agents given it that can't leave out a single tool get them all,
    // which is said here rather than shown as off for them too
    const cant = (ui.lib.servers.find((s) => s.name === name)?.agents || []).map(agentOf).filter((a) => a && a.mcp && !a.toolsOff);
    if (cant.length) parts.push(el("p", "lib-toolcant", t("{agents} can't turn off single tools: they get every tool of the server.", { agents: cant.map((a) => a.name).join(", ") })));
    const foot = el("div", "lib-toolfoot");
    const h = health.get(name).h;
    if (h.tools > list.length) foot.append(el("span", "note", t("{n} more not shown", { n: h.tools - list.length })));
    // Reconnect, not only a check: the router's own connection is made
    // anew and its list given to the agents (zhao_jiaxi_3261 on X: a
    // server's new tools reached them only on a restart)
    const again = button(t("Reconnect server"), "", () => reconnectServer(name));
    again.title = t("Connect to it anew and list its tools again. Agents get the new list without restarting MegaPie.");
    foot.append(el("span", "grow"), again);
    parts.push(foot);
    const at = toolsAt.get(name), back = () => { if (at) ul.scrollTop = at; };
    box.replaceChildren(...parts);
    if (box.isConnected) back(); else ui.fits.push(back);
    const field = typing && box.querySelector(`[data-lib="${CSS.escape(typing.dataset.lib)}"]`);
    if (field) { field.focus(NO_SCROLL); field.setSelectionRange(...caret); }
  }
  // Each tool has a switch (nf1qaz2w on Discord): one turned off is left
  // out by the agents given the server that can leave out a single tool.
  // A click flips its own switch at once and nothing else on the page, so
  // the list doesn't move under it; quick clicks are sent as one.
  const toolsSending = new Map(); // server → { want: the tools off, as last clicked }
  const toolsOffOf = (name) => toolsSending.get(name)?.want || ui.lib.servers.find((s) => s.name === name)?.disabledTools || [];
  function toolSwitch(name, tool, on) {
    const s = toggle(on, t("{tool} on", { tool }), () => {});
    s.dataset.tool = tool;
    s.onclick = (e) => {
      e.stopPropagation();
      const now = s.getAttribute("aria-checked") !== "true";
      s.classList.toggle("on", now);
      s.setAttribute("aria-checked", String(now));
      s.closest("li")?.classList.toggle("off", !now);
      const cur = toolsOffOf(name);
      setToolsOff(name, now ? cur.filter((x) => x !== tool) : [...new Set([...cur, tool])].sort());
    };
    return s;
  }
  async function setToolsOff(name, want) {
    const w = toolsSending.get(name);
    if (w) { w.want = want; return; }
    const me = { want };
    toolsSending.set(name, me);
    let sent = null, v = null;
    try {
      while (!sent || sent.join("\n") !== me.want.join("\n")) {
        sent = me.want;
        v = await api("library/servers/tools", { name, names: sent });
      }
      toolsSending.delete(name);
      take(v);
      report(v, t("Tools of {name} saved", { name }));
    } catch (e) {
      toolsSending.delete(name);
      status(e.message, "err");
      // the switches go back to what the library has
      for (const box of ui.page.querySelectorAll(`.lib-tools[data-server="${CSS.escape(name)}"]`)) {
        const off = toolsOffOf(name);
        for (const s of box.querySelectorAll(".lib-switch[data-tool]")) {
          const on = !off.includes(s.dataset.tool);
          s.classList.toggle("on", on);
          s.setAttribute("aria-checked", String(on));
          s.closest("li")?.classList.toggle("off", !on);
        }
      }
    }
  }
  // A tool's arguments can have defaults (rigentei on X): what a call
  // leaves out is filled in with them where it goes through magpie. They
  // are folded under the tool, whose name has the names of those set beside
  // it, never the values: one may be private. A field saves when it is
  // left, one at a time, and nothing else on the page is drawn anew for it.
  const argsOpen = new Set(); // the tools whose arguments are shown, by argKey
  const argsTyped = new Map(); // a field's text not saved yet, by argKey
  const argsSending = new Map(); // a tool's argKey → { argument: the JSON sent and not answered yet, "" for none }
  const argKey = (...of) => JSON.stringify(of);
  function defaultsOf(name, tool) {
    const d = { ...ui.lib.servers.find((s) => s.name === name)?.toolDefaults?.[tool] };
    for (const [arg, v] of Object.entries(argsSending.get(argKey(name, tool)) || {})) if (v) d[arg] = JSON.parse(v); else delete d[arg];
    return d;
  }
  // why a default isn't filled in, as the gateway judges it too
  // (tooldefaults.Args.Problem)
  const isA = (v, type) => v === null ? type === "null" : Array.isArray(v) ? type === "array" : type === "integer" ? Number.isInteger(v) : typeof v === type;
  const argTakes = (a, v) => !a.types?.length || a.types.some((x) => isA(v, x));
  function argProblem(takes, arg, v) {
    const a = takes.args?.find((x) => x.name === arg), j = JSON.stringify(v);
    if (!a) return takes.open ? "" : t("The tool no longer has this argument, so it isn't filled in.");
    return argTakes(a, v) && (!a.enum?.length || a.enum.some((x) => JSON.stringify(x) === j)) ? "" : t("The tool doesn't take this value, so it isn't filled in.");
  }
  // A field's text as the JSON to save: a string is typed bare, and what
  // reads as another kind the tool takes is that ("" is none). What doesn't
  // fit is saved as typed and said to be wrong, never changed behind the
  // reader. argShown is the text that gives a value back.
  function argJSON(text, a) {
    if (!text) return "";
    const string = a.types?.includes("string");
    if (!string || a.types.length > 1) try { if (argTakes(a, JSON.parse(text)) || !string) return text.trim(); } catch {}
    return JSON.stringify(text);
  }
  function argShown(v, a) {
    if (v === undefined) return "";
    const j = JSON.stringify(v);
    return typeof v === "string" && argJSON(v, a) === j ? v : j;
  }
  function toolArgs(li, top, name, tl) {
    const takes = tl.takes || {}, key = argKey(name, tl.name);
    const b = el("button", "lib-toolargs"), box = el("div", "lib-argbox");
    b.type = "button";
    b.onclick = (e) => {
      e.stopPropagation();
      if (argsOpen.has(key)) argsOpen.delete(key); else argsOpen.add(key);
      li.paintArgs();
    };
    let rows = null;
    li.paintArgs = () => {
      const d = defaultsOf(name, tl.name), open = argsOpen.has(key), names = el("span", "mono"), wrong = [];
      const why = Object.fromEntries(Object.keys(d).map((arg) => [arg, argProblem(takes, arg, d[arg])]));
      // one not filled in first, where a narrow window doesn't cut it off
      const set = Object.keys(d).sort((a, b) => !why[a] - !why[b] || (a < b ? -1 : 1));
      for (const arg of set) {
        const p = why[arg];
        if (p) wrong.push(arg + ": " + p);
        if (names.firstChild) names.append(", ");
        names.append(el("span", p ? "bad" : "", arg));
      }
      b.hidden = !set.length && !takes.args?.length;
      b.title = [t("Default arguments"), ...wrong].join("\n");
      b.setAttribute("aria-expanded", String(open));
      b.setAttribute("aria-label", [t("Default arguments"), set.join(", "), ...wrong].filter(Boolean).join(" "));
      b.replaceChildren(...(set.length ? [names] : []));
      box.hidden = !open || b.hidden;
      if (box.hidden) { rows = null; box.replaceChildren(); return; }
      if (!rows) {
        const listed = takes.args || [];
        rows = [...listed, ...set.filter((arg) => !listed.some((a) => a.name === arg)).map((arg) => ({ name: arg, gone: !takes.open }))].map((a) => argRow(name, tl.name, a, takes));
        const head = el("p", "lib-arghead", t("Default arguments"));
        head.title = t("Filled in when a call leaves them out");
        box.append(head, ...rows);
        const past = ui.lib.servers.find((s) => s.name === name)?.past || [];
        if (past.length) box.append(el("p", "lib-argpast", t("Not filled in for {agents}: connected to this server directly.", { agents: past.map(nameOf).join(", ") })));
      }
      for (const r of rows) r.paint(d);
    };
    top.append(b);
    li.append(box);
    li.paintArgs();
  }
  function argRow(name, tool, a, takes) {
    const row = el("div", "lib-arg"), key = argKey(name, tool, a.name), bad = el("span", "lib-argbad");
    const values = (a.enum?.length ? a.enum : a.types?.length && a.types.every((x) => x === "boolean" || x === "null") ? [true, false] : []).filter((v) => v !== null);
    // what a call has with nothing set here, said so it isn't read as set
    const unset = a.default !== undefined && a.default !== null ? t("Tool default: {value}", { value: argShown(a.default, a) }) : "";
    let ctl, show;
    if (a.gone) {
      // nothing to set any more, only to take away
      ctl = el("div", "lib-arggone");
      const v = el("span", "mono"), rm = button("", "lib-icon", () => saveDefault(name, tool, a.name, ""));
      rm.append(svg(GLYPH.trash, 13, 1.4));
      rm.title = t("Remove");
      rm.setAttribute("aria-label", t("Remove") + " " + a.name);
      ctl.append(v, rm);
      show = (d) => { row.hidden = !(a.name in d); v.textContent = v.title = argShown(d[a.name], a); };
    } else if (values.length) {
      let cur;
      const said = (v) => typeof v === "string" ? v : JSON.stringify(v);
      ctl = menuButton("", "lib-argpick", () => {
        openProtoMenu(ctl, [{ v: "", name: unset || t("Not set"), literalName: true, note: "" }, ...values.map((v) => ({ v: JSON.stringify(v), name: said(v), literalName: true, note: "" }))],
          cur === undefined ? "" : JSON.stringify(cur), (v) => saveDefault(name, tool, a.name, v), a.name);
        // the argument's name as the tool has it, though it be a word magpie translates
        [...document.querySelectorAll(".proto-menu .pm-head")].at(-1).textContent = a.name;
      });
      menuOpener(ctl);
      show = (d) => {
        cur = d[a.name];
        ctl.firstChild.textContent = cur === undefined ? unset || t("Not set") : said(cur);
        ctl.classList.toggle("set", cur !== undefined);
        ctl.setAttribute("aria-label", a.name + " " + ctl.firstChild.textContent);
      };
    } else {
      ctl = el("input", "words lib-argin mono");
      ctl.type = "text";
      ctl.spellcheck = false;
      ctl.autocomplete = "off";
      ctl.setAttribute("autocapitalize", "off");
      ctl.setAttribute("aria-label", a.name);
      ctl.dataset.lib = "arg:" + key;
      const like = a.types?.includes("string") ? "" : a.types?.includes("array") ? '["a", "b"]' : a.types?.includes("object") ? '{"a": 1}' : "";
      ctl.placeholder = unset || (like ? t("e.g. {value}", { value: like }) : t("Not set"));
      ctl.title = unset;
      ctl.oninput = () => argsTyped.set(key, ctl.value);
      ctl.onkeydown = (e) => {
        e.stopPropagation();
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Escape") { argsTyped.delete(key); ctl.value = argShown(defaultsOf(name, tool)[a.name], a); }
        if (e.key === "Escape" || e.key === "Enter") { e.preventDefault(); ctl.blur(); }
      };
      // the page drawn anew takes the field away under the reader and gives
      // it back: that isn't leaving it
      ctl.onblur = () => setTimeout(() => {
        const drawn = !ctl.isConnected && ui.page.querySelector(`[data-lib="${CSS.escape(ctl.dataset.lib)}"]`);
        if (!argsTyped.has(key) || drawn) return;
        const text = argsTyped.get(key), json = argJSON(text, a), was = defaultsOf(name, tool)[a.name];
        if (json ? JSON.stringify(JSON.parse(json)) === JSON.stringify(was) : was === undefined) argsTyped.delete(key);
        else saveDefault(name, tool, a.name, json, text);
      });
      show = (d) => {
        const text = argsTyped.has(key) ? argsTyped.get(key) : argShown(d[a.name], a);
        if (ctl.value !== text) ctl.value = text;
      };
    }
    row.append(el("span", "lib-argname mono", a.name), ctl, bad);
    row.paint = (d) => {
      show(d);
      bad.textContent = a.name in d ? argProblem(takes, a.name, d[a.name]) : "";
      bad.hidden = !bad.textContent;
    };
    return row;
  }
  let argsSaved = Promise.resolve(); // each save waits for the one before
  function saveDefault(name, tool, arg, json, text) {
    const key = argKey(name, tool), field = argKey(name, tool, arg), paint = () => {
      for (const li of ui.page.querySelectorAll(`.lib-tools[data-server="${CSS.escape(name)}"] .lib-tool`)) li.paintArgs();
    };
    argsSending.set(key, { ...argsSending.get(key), [arg]: json });
    paint();
    argsSaved = argsSaved.then(async () => {
      let v = null, failed = "";
      try { v = await api("library/servers/tool-default", { name, tool, arg, value: json }); } catch (e) { failed = e.message; }
      const sending = argsSending.get(key);
      if (sending?.[arg] === json) { delete sending[arg]; if (!Object.keys(sending).length) argsSending.delete(key); }
      if (v) {
        // typed on since, it is saved when the field is left
        if (argsTyped.get(field) === text) argsTyped.delete(field);
        take(v);
        report(v, t("Tools of {name} saved", { name }));
      } else status(failed, "err");
      paint();
    });
  }
  // quiet asks again about servers shown as not working, which keep what
  // they show until the answer comes, and are painted only if it differs
  async function checkHealth(list, fresh, look, quiet, ask) {
    if (!list.length) return;
    const keys = new Map(list.map((s) => [s.name, healthKey(s)]));
    const was = new Map(), asked = Date.now();
    for (const [name, key] of keys) {
      if (quiet) { const e = health.get(name); was.set(name, JSON.stringify(e.h)); e.asking = true; e.asked = asked; continue; }
      health.set(name, { key, h: null, asked });
      paintHealth(name);
    }
    let got = {}, failed = null;
    try { got = (await (ask ? ask() : api("library/mcp/check", { names: [...keys.keys()], fresh: !!fresh, look: !!look }, null, checks.signal))).servers || {}; } catch (e) { failed = e.message; }
    if (checks.signal.aborted) return;
    let signIns = false;
    for (const [name, key] of keys) {
      // a server changed while it was checked has been asked for again
      if (health.get(name)?.key !== key) continue;
      if (quiet) {
        const e = health.get(name);
        if (!e.asking) continue; // a click's check meanwhile
        e.asking = false;
        // a quiet ask that failed leaves the row as it was
        if (!got[name] || JSON.stringify(got[name]) === was.get(name)) continue;
      }
      const h = got[name] || (failed ? { state: "error", why: "request", detail: failed } : null);
      // the check found magpie's sign-in run out (the server refused even
      // a renewed token): the row's tag says so, not "Signed in" beside
      // "needs sign-in" (新v学员 on Discord)
      const s = ui.lib.servers.find((x) => x.name === name);
      if (h?.signIn && s && (!!h.signIn.signedIn !== !!s.signIn?.signedIn || !!h.signIn.dead !== !!s.signIn?.dead)) {
        s.signIn = h.signIn;
        health.set(name, { key: healthKey(s), h, asked });
        signIns = true;
        continue;
      }
      if (h) health.set(name, { key, h, asked }); else health.delete(name);
      paintHealth(name);
    }
    if (signIns && ui.tab === "mcp") render();
  }
  // A server shown as not working is asked about again (李飞 on Discord: a
  // local server another app starts after magpie stayed "connection
  // refused" while every call through the router worked): at once when the
  // page or its MCP tab is opened, and while it is open, quietly, the
  // gateway deciding whether the failure's wait is over or the router
  // reached it since (failRetry, forgetFailed in mcp_check.go). One that
  // didn't answer in time isn't kept by the gateway, so only opening asks
  // it again.
  function retryFailed(fresh, since) {
    if (!ui.lib || !ui.page || ui.page.hidden || ui.tab !== "mcp" || document.hidden) return;
    const list = ui.lib.servers.filter((s) => {
      const e = health.get(s.name);
      return e?.h?.state === "error" && !e.asking && e.key === healthKey(s) && (fresh || e.h.why !== "timeout") && Date.now() - (e.asked || 0) >= since;
    });
    if (list.length) checkHealth(list, fresh, false, true);
  }
  function healthWords(h, s) {
    const more = (x) => (h.detail ? x + "\n" + h.detail : x);
    const count = (n) => (n === 1 ? t("1 tool") : t("{n} tools", { n }));
    // it exits in home and lists its tools in a project folder, where an
    // agent starts it (fff-mcp, math_milian on Discord): fine for agents
    // that start it themselves, not those magpie runs it for, in home
    if (h.state === "ok" && h.project) return [count(h.tools), more(t("It started in a project folder and listed its tools, as an agent starts it there. It exits when started in your home folder"))];
    // it speaks only MCP 2026-07-28 on, which magpie speaks to it; an
    // agent given it directly connects with its own client
    if (h.state === "ok" && h.stateless) {
      const tip = ui.lib.mcpHub
        ? t("It speaks only MCP {v}. The agents given it directly connect with their own clients, which may not speak it yet: turn on Through the MCP router in its editor, and MegaPie speaks it for them", { v: h.stateless })
        : t("It speaks only MCP {v}. The agents given it connect with their own clients, which may not speak it yet: turn on the MCP router, and MegaPie speaks it for them", { v: h.stateless });
      return [count(h.tools) + " · MCP " + h.stateless, tip];
    }
    if (h.state === "ok") return [count(h.tools), t("It started and listed its tools")];
    // an agent signed in to it on its own (Claude Code's /mcp)
    // uses it, though magpie's check, without that sign-in, was asked for
    // one: the row says who, not "needs sign-in" (CyberCaius on Discord)
    if (h.state === "auth" && h.agentSignIn?.length) {
      const names = h.agentSignIn.map(nameOf);
      const text = t("signed in in {agent}", { agent: names[0] }) + (names.length > 1 ? " +" + (names.length - 1) : "");
      // kept out of the router: each agent connects with its own sign-in
      if (h.why === "own") return [text, t("{agents}: signed in to it on its own, and uses it. MegaPie's check doesn't have that sign-in, so it can't list the tools", { agents: names.join(", ") })];
      return [text, t("{agents}: signed in to it on its own, and uses it. MegaPie's check doesn't have that sign-in, so it can't list the tools: open it to sign in once in MegaPie too", { agents: names.join(", ") })];
    }
    // each agent given it connects to it and signs in itself, which
    // magpie's check, with no sign-in, can't stand for (qingnianxiaozhe on
    // X: Figma signed in to in Claude Code, Codex and agy said "needs
    // sign-in")
    if (h.state === "auth" && h.why === "own") {
      const tip = t("The agents given it connect to it themselves, each with its own sign-in, which MegaPie can't see. Its check, without one, was asked to sign in");
      return [t("agents sign in"), h.looked ? tip + "\n" + t("No sign-in of Claude Code's or Codex's to it is in the keychain") : tip];
    }
    if (h.state === "auth") {
      const why = h.oauth
        ? (s?.transport === "http" ? t("The server asks for a sign-in — open it to sign in once in MegaPie") : t("The server asks for a sign-in"))
        : t("The server refused MegaPie (HTTP {code}) — a key in its headers may be missing or wrong", { code: h.code || 401 });
      return [t("needs sign-in"), h.detail ? why + "\n" + h.detail : why];
    }
    switch (h.why) {
      case "home": return [t("won't start in home"), more(t("It exits when started in your home folder, where MegaPie runs it for the agents given it, and works in a project folder. Turn off Through the MCP router in its editor, so each agent starts it in its own project"))];
      // Chrome DevTools' or Playwright's server in magpie's container: its
      // tools are listed, and each fails for want of a Chrome
      case "nobrowser": return [t("no Chrome here"), t("It lists its {n} tools, but they drive a Chrome it starts itself, and there is none where MegaPie runs. Start it with {opt} at a Chrome it can reach", { n: h.tools, opt: h.detail })];
      case "notfound": return [t("can't start: {cmd} not found", { cmd: h.detail }), t("Can't start it: there is no {cmd} on the PATH MegaPie has", { cmd: h.detail })];
      case "start": return [t("can't start"), more(t("Can't start it"))];
      case "exited": return [h.code ? t("exited ({code})", { code: h.code }) : t("exited"), more(h.code ? t("It exited with code {code} before listing its tools", { code: h.code }) : t("It exited before listing its tools"))];
      // which step went unanswered, and for how long (#1467): a slow server
      // lists its tools long after it initialized
      case "timeout": {
        const n = Math.round((h.waited || 0) / 1000);
        if (!h.step) return [t("no answer"), more(t("No answer in {n} seconds", { n }))];
        return [t("no answer to {step}", { step: h.step }), more(t("No answer to {step} in {n} seconds", { step: h.step, n }))];
      }
      case "http": return ["HTTP " + h.code, t("The server answered {status}", { status: h.detail })];
      case "refused": return [t("connection refused"), more(t("Nothing is listening at that address"))];
      case "unreachable": return [t("can't reach"), more(t("Can't reach the server"))];
      case "protocol": return [t("bad reply"), more(t("It answered, but not as an MCP server does"))];
      // it takes only MCP versions with no initialize (2026-07-28 on,
      // #6137): the router can't open it; an agent's own client can
      case "version": return [t("needs MCP {v}", { v: h.detail }), t("It speaks only MCP {v}, which the MCP router doesn't speak yet. Turn off Through the MCP router in its editor, so each agent connects to it itself", { v: h.detail })];
      // the same, given to each agent directly: their own clients connect
      case "version-direct": return [t("MCP {v}", { v: h.detail }), t("MegaPie can't check it: it speaks only MCP {v}, which MegaPie doesn't speak yet. The agents given it connect to it themselves", { v: h.detail })];
      // a renewal the server rate-limited (429): still signed in, and
      // renewed once the server's wait is over (#7451)
      case "ratelimited": return [t("renewal rate-limited"), more(t("The server is limiting how often MegaPie renews its sign-in. It stays signed in, and MegaPie renews it once the wait is over"))];
      // a renewal whose token endpoint answered 5xx or couldn't be reached
      // (#7915): still signed in, backed off and retried
      case "renewal-unavailable": return [t("renewal failed, retrying"), more(t("The sign-in is kept. Renewal will be tried again after a wait"))];
      // a ${NAME} magpie's own environment hasn't; an agent started from a
      // shell that has it still gets it
      case "novar": return [t("{names} not set", { names: h.detail }), t("MegaPie can't check it: {names} isn't set where MegaPie runs. An agent started where it is set still gets it", { names: h.detail })];
      default: return [t("couldn't check"), more(t("MegaPie couldn't check it"))];
    }
  }
  // paintHealth fills a row's status in place, by the button or the
  // server's name, so a check ending moves nothing on the page
  function paintHealth(x) {
    // the hub's count of tools follows each check
    const stats = ui.page.querySelector(".lib-hubstats");
    if (stats) stats.textContent = stats.title = hubStats();
    const boxes = typeof x === "string" ? ui.page.querySelectorAll(`.lib-health[data-server="${CSS.escape(x)}"]`) : [x];
    for (const b of boxes) {
      const e = health.get(b.dataset.server);
      b.removeAttribute("aria-expanded");
      if (!e) {
        // one in no use waits for a click (#1597); one in use is about
        // to be checked
        const s = ui.lib.servers.find((x) => x.name === b.dataset.server);
        b.hidden = !s || inUse(s);
        b.className = "lib-health idle";
        b.replaceChildren(el("span", "", t("not checked")));
        b.title = t(s && onAnywhere(s) ? "No agent shown here has it on, so it isn't checked on its own" : "No agent has it, so it isn't checked on its own") + "\n" + t("Click to check it");
        continue;
      }
      b.hidden = false;
      const sg = mcpSigning?.name === b.dataset.server ? mcpSigning : null;
      if (sg && (sg.state === "starting" || sg.state === "waiting")) {
        b.className = "lib-health auth";
        b.replaceChildren(el("span", "", sg.state === "starting" ? t("Opening the sign-in…") : t("Finish signing in in your browser…")));
        b.title = t("Click to see the sign-in");
        continue;
      }
      if (!e.h) {
        b.className = "lib-health checking";
        b.replaceChildren(el("span", "", t("checking…")));
        b.title = t("Connecting to it to list its tools");
        continue;
      }
      const [text, tip] = healthWords(e.h, ui.lib.servers.find((s) => s.name === b.dataset.server));
      // a check magpie couldn't make for want of a variable only the
      // agent's own launch sets says nothing of the server, so it isn't
      // painted as broken (#2308, ASD-max: Codex's host-only codex_app,
      // whose pipe Codex itself hands it)
      b.className = "lib-health " + (e.h.state === "ok" || e.h.agentSignIn?.length ? "ok" : e.h.why === "own" ? "unknown" : e.h.state === "auth" || e.h.why === "ratelimited" || e.h.why === "renewal-unavailable" ? "auth" : e.h.why === "novar" || e.h.why === "version-direct" ? "unknown" : "err");
      b.replaceChildren(el("span", "", text));
      if (toolList(b.dataset.server).length) {
        const open = toolsOpen.has(b.dataset.server);
        b.classList.add("has-list");
        b.setAttribute("aria-expanded", String(open));
        b.title = tip + "\n" + (open ? t("Click to hide them") : t("Click to see them"));
      } else b.title = tip + "\n" + (canSignIn(ui.lib.servers.find((s) => s.name === b.dataset.server)) ? t("Click to sign in") : e.h.canLook ? t("Click to look for their sign-ins in the keychain too (macOS may ask first)") : t("Click to check again"));
    }
    const name = typeof x === "string" ? x : x.dataset.server;
    paintTest(name);
    for (const box of ui.page.querySelectorAll(`.lib-tools[data-server="${CSS.escape(name)}"]`)) paintTools(box);
  }

  // magpie's sign-in to a remote server (#615): signed in once here, and
  // every agent given the server reaches it through magpie, with it
  let mcpSigning = null; // { name, id, state, error } while one is under way
  let signDraw = null; // the open dialog's sign-in box, drawn as a sign-in moves
  function signMoved(name) {
    if (signDraw && !signDraw.box.isConnected) signDraw = null;
    signDraw?.draw();
    if (name) paintHealth(name);
  }
  // one the row's status signs in to: a remote server that asked for a
  // sign-in, unless an agent's own sign-in already uses it
  function canSignIn(s) {
    const h = s && health.get(s.name)?.h;
    return !!h && s.transport === "http" && h.state === "auth" && !!h.oauth && !h.agentSignIn?.length && h.why !== "own";
  }
  async function startMCPPage(flow, label) {
    const { name } = flow;
    const st = await api("library/mcp-signin", typeof label === "string" ? { name, add: true, label } : { name });
    if (mcpSigning !== flow) {
      if (st.id) api("library/mcp-signin/" + st.id + "/cancel", {}).catch(() => {});
      return;
    }
    if (web && st.url && !st.linkOnly && !st.openError) {
      try { await openSignInPage(st.url); } catch (e) { st.openError = e.message; }
    }
    if (mcpSigning !== flow) return;
    mcpSigning = { ...st, name };
    return st;
  }

  // a sign-in from a row's status, as the dialog's Sign in starts one; the
  // dialog opens when the user has something to do there: the browser
  // didn't open (the link to open by hand) or the sign-in failed
  async function signInFromRow(s) {
    const name = s.name;
    const flow = mcpSigning = { name, state: "starting" };
    signMoved(name);
    try {
      const st = await startMCPPage(flow);
      if (!st) return;
      signMoved(name);
      if (st.openError || st.linkOnly) editServer(s);
      followSignIn(st.id, name);
    } catch (e) {
      if (mcpSigning !== flow) return;
      mcpSigning = { name, state: "failed", error: t(e.message) };
      // made direct when it admits only the apps it lists (refusedAt)
      await api("library").then(take, () => {});
      if (mcpSigning?.name !== name) return;
      signMoved(name);
      editServer(ui.lib.servers.find((x) => x.name === name) || s);
    }
  }
  // followed with the dialog closed too, for the row to say it's signed in
  async function followSignIn(id, name) {
    while (mcpSigning?.id === id) {
      await new Promise((r) => setTimeout(r, 800));
      let st;
      try { st = await api("library/mcp-signin/" + id); } catch { continue; }
      if (mcpSigning?.id !== id) return;
      if (st.state === "waiting") continue;
      if (st.state === "done") {
        mcpSigning = null;
        await api("library").then(take, () => {});
        status(t("Signed in to {name} — the agents given it use MegaPie's sign-in", { name }), "ok");
        render();
      } else mcpSigning = st.state === "canceled" ? null : { ...st, name };
      signMoved(name);
      return;
    }
  }
  // name is the server as saved ("" for one being added); ready saves what
  // the editor shows when it isn't that (a URL changed to the one that
  // signs in, as Exa's ?login) and gives the name it's saved as, for the
  // sign-in to be to the server the form shows. ready.saves says it would
  // save, and the button then says so; box.redraw draws it again as the
  // form changes
  function signInBox(name, ready) {
    const box = el("div", "lib-signin");
    const draw = () => {
      box.replaceChildren();
      const cur = ui.lib.servers.find((x) => x.name === name)?.signIn || {};
      const sg = mcpSigning?.name === name ? mcpSigning : null;
      const line = el("div", "lib-signin-line");
      if (sg && (sg.state === "starting" || sg.state === "waiting")) {
        line.append(el("span", "note", sg.state === "starting" ? t("Opening the sign-in…") : t("Finish signing in in your browser…")),
          button(t("Cancel"), "", async () => {
            if (sg.id) await api("library/mcp-signin/" + sg.id + "/cancel", {}).catch(() => {});
            mcpSigning = null;
            draw();
            signMoved(name);
          }));
      } else if (cur.accounts?.length > 1) {
        // several sign-ins: the one in use is what every agent is given
        box.append(acctList(cur.accounts.map((a) => ({ id: a.id, name: a.label || t("Account {n}", { n: cur.accounts.indexOf(a) + 1 }), on: a.active, bad: a.dead })), "signin", name, draw));
        line.append(addSign(), el("span", "grow"), button(t("Sign out"), "", signOut));
      } else if (cur.signedIn && !cur.dead) {
        line.append(tag(t("Signed in"), "lib-signed"), el("span", "note", t("The agents given it use MegaPie's sign-in")), el("span", "grow"), name ? addSign() : "", button(t("Sign out"), "", signOut));
      } else {
        if (cur.dead) line.append(tag(t("Sign-in ran out"), "warn"));
        line.append(button(ready?.saves?.() ? t("Save and sign in") : cur.dead ? t("Sign in again") : t("Sign in"), "action", () => start()));
      }
      box.append(line);
      // the browser didn't start (#2043): the page to open by hand, rather
      // than waiting on one that never opened until the sign-in times out;
      // or the user keeps sign-in pages to a browser of their own
      // (settings.SignInLinkOnly): the link to copy there, or open here
      if (sg?.state === "waiting" && (sg.openError || sg.linkOnly) && sg.url) {
        box.append(!sg.openError
          ? el("div", "note", t("MegaPie didn't open the sign-in page, as set in Settings. Copy the link below into the browser you sign in with."))
          : el("div", "lib-signin-err", sg.openError === openBlocked ? t("Your browser blocked the sign-in page.")
            : t("MegaPie couldn't open your browser: {error}. Open the sign-in link below in a browser yourself.", { error: sg.openError })));
        const link = el("div", "lib-signin-link");
        const u = el("code", "", sg.url);
        u.title = sg.url;
        const cp = copyBtn(sg.url, t("Sign-in link"));
        cp.title = t("Copy link");
        link.append(u, cp);
        if (/^https?:\/\//i.test(sg.url)) link.append(button(sg.linkOnly ? t("Open in browser") : t("Open again"), "", async () => {
          try { await openSignInPage(sg.url); sg.openError = ""; } catch (e) { sg.openError = e.message; }
          if (mcpSigning === sg) draw();
        }));
        box.append(link);
      }
      // a browser that can't reach magpie's loopback callback (magpie on a
      // server or in Docker, the page open on another machine) ends on a
      // page that won't load: its whole address, pasted, carries the code
      // to finish the sign-in (@OoopsHh on X)
      if (sg?.state === "waiting" && sg.pasteCallback) {
        box.append(el("div", "note", t("If the page the browser ends on won't load (MegaPie runs on a server or in Docker), copy its whole address and paste it here.")));
        const form = el("form", "lib-signin-callback");
        const u = field2(sg.cbURL || "", t("Callback URL"), () => {});
        u.classList.add("mono");
        u.setAttribute("aria-label", t("Callback URL"));
        u.autocomplete = "off";
        u.disabled = !!sg.cbBusy;
        const finish = async (e) => {
          if (e) { e.preventDefault(); e.stopPropagation(); }
          const val = (sg.cbURL || "").trim();
          if (!val || sg.cbBusy || mcpSigning !== sg) return;
          sg.cbBusy = true;
          sg.cbErr = "";
          draw();
          try {
            await api("library/mcp-signin/" + sg.id + "/callback", { url: val });
            // followSignIn sees the sign-in done and finishes the box
          } catch (err) {
            if (mcpSigning !== sg) return;
            sg.cbBusy = false;
            sg.cbErr = t(err.message);
            draw();
          }
        };
        const go = button(t("Finish sign-in"), "action", finish);
        go.type = "submit";
        if (sg.cbBusy) saving(go, t("Signing in…"));
        go.disabled = !(sg.cbURL || "").trim() || !!sg.cbBusy;
        u.oninput = () => { sg.cbURL = u.value; go.disabled = !u.value.trim() || !!sg.cbBusy; };
        u.onkeydown = (e) => { e.stopPropagation(); if (e.isComposing || e.keyCode === 229) return; if (e.key === "Enter") finish(e); };
        form.onsubmit = finish;
        form.append(u, go);
        box.append(form);
        if (sg.cbErr) box.append(el("div", "lib-signin-err", sg.cbErr));
      }
      if (sg?.state === "failed") box.append(el("div", "lib-signin-err", sg.error));
    };
    // another sign-in to the server, called what the reader types
    let adding = false;
    function addSign() {
      if (!adding) return button(t("＋ Add account"), "lib-addacct", () => { adding = true; draw(); box.querySelector(".lib-acct-new input")?.focus(); });
      const f = el("span", "lib-acct-new");
      const i = field2("", t("Name"), () => {});
      i.maxLength = 60;
      const go = () => { adding = false; start(i.value.trim()); };
      i.addEventListener("keydown", (e) => { if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); e.stopPropagation(); go(); } });
      f.append(i, button(t("Sign in"), "action", go), button(t("Cancel"), "", () => { adding = false; draw(); }));
      return f;
    }
    async function start(label) {
      const flow = mcpSigning = { name, state: "starting" };
      draw();
      try {
        if (ready) {
          const saved = await ready();
          // canceled while it was saved
          if (mcpSigning !== flow) return;
          name = flow.name = saved;
        }
        const st = await startMCPPage(flow, label);
        if (!st) return;
        draw();
        followSignIn(st.id, name);
      } catch (e) {
        if (mcpSigning !== flow) return;
        // magpie's words in the reader's language, where it has them
        mcpSigning = { name, state: "failed", error: t(e.message) };
        draw();
        // a server that admits only the apps it lists is made direct
        // (refusedAt, #1619): the rows, and the form's Save, take it
        await api("library").then(take, () => {});
        render();
        ready?.failed?.(e.message);
      }
    }
    async function signOut() {
      try {
        take(await api("library/mcp-signout", { name }));
        status(t("Signed out of {name} — the agents are given the server's own address again", { name }), "ok");
        render();
        draw();
      } catch (e) { status(e.message, "err", 6000); }
    }
    box.redraw = draw;
    signDraw = { box, draw };
    draw();
    return box;
  }

  // the accounts of a server, one in use (Elorynth on X): a click on a row
  // puts it in use, in place; every agent given the server follows. kind is
  // "signin" for magpie's OAuth sign-ins, "header" for sets of headers
  function acctList(rows, kind, name, redraw) {
    const list = el("div", "lib-accts");
    list.setAttribute("role", "radiogroup");
    const call = async (op, id) => {
      try {
        take(await api("library/mcp-account", { name, kind, op, id }));
        render();
        redraw();
      } catch (e) { status(e.message, "err", 6000); }
    };
    for (const r of rows) {
      const row = el("div", "lib-acct" + (r.on ? " on" : ""));
      const pick = el("button", "lib-acct-pick");
      pick.setAttribute("role", "radio");
      pick.setAttribute("aria-checked", r.on ? "true" : "false");
      pick.append(el("span", "lib-acct-dot"), el("span", "lib-acct-name", r.name));
      if (r.bad) pick.append(tag(t("Sign-in ran out"), "warn"));
      pick.onclick = (e) => { e.stopPropagation(); if (!r.on) call("use", r.id); };
      row.append(pick);
      if (r.id !== "") {
        const x = button("", "lib-x", () => call("remove", r.id));
        x.append(svg("M4.5 4.5l7 7M11.5 4.5l-7 7", 11, 1.6));
        x.title = t("Remove");
        row.append(x);
      }
      list.append(row);
    }
    return list;
  }
  // Authorization headers a server can be asked with, besides its own
  function headerAccounts(name) {
    const box = el("div", "lib-hdr-accts");
    let adding = false;
    const draw = () => {
      box.replaceChildren();
      const s = ui.lib.servers.find((x) => x.name === name);
      if (!s) return;
      const l = s.accounts || [];
      if (l.length) {
        box.append(acctList([{ id: "", name: t("Default"), on: !s.account }, ...l.map((a) => ({ id: a.id, name: a.name, on: a.id === s.account }))], "header", name, draw));
      }
      if (!adding) {
        box.append(button(t("＋ Add account"), "lib-addacct", () => { adding = true; draw(); box.querySelector(".lib-acct-form input")?.focus(); }));
        return;
      }
      const form = el("div", "lib-acct-form");
      let label = "", headers = { Authorization: "" };
      const add = async () => {
        try {
          take(await api("library/mcp-account", { name, kind: "header", op: "add", label, headers }));
          adding = false;
          render();
          draw();
        } catch (e) { status(e.message, "err", 6000); }
      };
      const n = field2("", t("Name"), (v) => { label = v; });
      n.maxLength = 60;
      form.append(n, pairs(headers, "Authorization", "Bearer …", (v) => { headers = v; }),
        el("div", "lib-acct-act"), );
      form.lastChild.append(button(t("Add"), "action", add), button(t("Cancel"), "", () => { adding = false; draw(); }));
      box.append(form);
    };
    box.redraw = draw;
    draw();
    return box;
  }

  function foundServerRow(f) {
    const s = f.server;
    const row = el("div", "row lib-row lib-foundserver");
    const who = el("div", "who");
    const nm = el("div", "name mono", s.name);
    withCheck((c) => c.foundServers.rowTag(s.name, ui.lib, nm, () => openFoundCheck(s.name, [{ key: s.name, line: serverLine(s), remove: () => confirmRemoveFoundServer(f) }], "foundServers")));
    who.append(nm);
    const sub = el("div", "sub mono", serverLine(s));
    sub.title = serverLine(s);
    who.append(sub);
    const have = el("div", "lib-have");
    haveIcons(have, s.agents, "sameMCP", { make: icon });
    row.append(mark(f.icon, s.transport === "stdio" ? GLYPH.cmd : GLYPH.web), who, have);
    if (f.others?.length) row.append(tag(t("differs in {agents}", { agents: fewNames(f.others) }), "warn", t("{agents} has another server by this name; bringing this one in leaves that one as it is", { agents: f.others.map(nameOf).join(", ") })));
    const b = button(t("Bring in"), "action", (e, b) => bringInMenu(b, "servers", [f]));
    b.title = t("Keeps it in the library: {agents} go on having it, and you can give it to the others", { agents: s.agents.map(nameOf).join(", ") });
    // gone from the agents' own MCP settings without bringing it in first
    // (#1618), as a skill of their own is (#1303)
    const rm = button("", "lib-icon danger", () => confirmRemoveFoundServer(f));
    rm.append(svg(GLYPH.trash, 13, 1.4));
    rm.title = t("Remove");
    if (ui.pickFound === "servers") return foundPickRow(row, s.name);
    row.append(b, rm);
    row.onclick = (e) => { if (foundServersShown().length > 1 && mcpAgents().length) modPick(e, "servers", s.name, true); };
    return row;
  }

  function confirmRemoveFoundServer(f) {
    const s = f.server;
    const ed = el("div", "editor lib-editor");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.trash), el("b", "", t("Remove {name}?", { name: s.name })));
    ed.append(head);
    const agents = s.agents.map(nameOf).filter(Boolean);
    ed.append(el("p", "lib-confirm", t("It is taken out of the MCP settings of {agents}. Each file is copied to MegaPie's backups before it changes.", { agents: agents.join(", ") })));
    if (f.others?.length) ed.append(el("p", "lib-confirm", t("{agents} has another server by this name; that one stays.", { agents: f.others.map(nameOf).join(", ") })));
    const bar = el("div", "bar");
    const go = button(t("Remove"), "primary danger-fill", async () => { if (await change("servers/remove-found", { name: s.name }, t("{name} removed", { name: s.name }))) closeLibModal(true); });
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click() };
    openLib(ed);
  }

  // A command line split the way a shell would, quotes and all.
  function words(s) {
    const out = [];
    let cur = "", q = "", any = false;
    for (let i = 0; i < s.length; i++) {
      const c = s[i];
      if (q) {
        // on Windows "" in quotes is one ", as quote() writes it
        if (c === q && WIN_LINE && q === '"' && s[i + 1] === '"') cur += s[++i];
        else if (c === q) q = "";
        else if (c === "\\" && q === '"' && !WIN_LINE && i + 1 < s.length) cur += s[++i];
        else cur += c;
      } else if (c === "'" || c === '"') { q = c; any = true; }
      else if (c === "\\" && !WIN_LINE && i + 1 < s.length) { cur += s[++i]; any = true; }
      else if (/\s/.test(c)) { if (cur || any) out.push(cur); cur = ""; any = false; }
      else cur += c;
    }
    if (cur || any) out.push(cur);
    return out;
  }

  // The servers in JSON the user pasted: a README's {"mcpServers": {...}},
  // one server's entry, or VS Code's {"servers": {...}}.
  // Remove commas before a closing bracket only when they are outside a JSON
  // string, so a value such as "x,]" keeps its literal comma
  const closer = /\s*[}\]]/y;
  function jsonWithoutTrailingCommas(text) {
    let out = "", string = false, escape = false;
    for (let i = 0; i < text.length; i++) {
      const c = text[i];
      if (string) {
        out += c;
        if (escape) escape = false;
        else if (c === "\\") escape = true;
        else if (c === '"') string = false;
        continue;
      }
      if (c === '"') { string = true; out += c; continue; }
      // looked at where it stands, not on a copy of the rest: a long paste
      // has many commas
      if (c === ",") { closer.lastIndex = i + 1; if (closer.test(text)) continue; }
      out += c;
    }
    return out;
  }

  function serversIn(text) {
    let v;
    const source = text.trim();
    try { v = JSON.parse(source); } catch {
      try { v = JSON.parse(jsonWithoutTrailingCommas(source)); } catch {
        try { v = JSON.parse("{" + jsonWithoutTrailingCommas(source).replace(/,\s*$/, "") + "}"); } catch { return null; }
      }
    }
    if (!v || typeof v !== "object") return null;
    const map = v.mcpServers || v.servers || v.mcp || v.context_servers || null;
    const one = (name, e) => {
      if (!e || typeof e !== "object") return null;
      const url = e.url || e.serverUrl || e.httpUrl || e.uri;
      const s = { name: (name || "").replace(/[^A-Za-z0-9_-]+/g, "-").replace(/^-+|-+$/g, ""), env: {}, headers: {} };
      if (url) {
        s.transport = e.type === "sse" || e.transport === "sse" || /\/sse\/?$/.test(url) ? "sse" : "http";
        s.url = url;
        s.headers = { ...(e.headers || e.http_headers || {}) };
      } else if (e.command) {
        s.transport = "stdio";
        const cmd = Array.isArray(e.command) ? e.command : [e.command];
        s.command = String(cmd[0]);
        s.args = [...cmd.slice(1), ...(e.args || [])].map(String);
        s.env = { ...(e.env || e.environment || {}) };
      } else return null;
      return s;
    };
    if (map && typeof map === "object") {
      return Object.entries(map).map(([n, e]) => one(n, e)).filter(Boolean);
    }
    if (v.command || v.url || v.serverUrl || v.httpUrl) { const s = one(v.name || "", v); return s ? [s] : null; }
    const entries = Object.entries(v).filter(([, e]) => e && typeof e === "object" && (e.command || e.url || e.serverUrl || e.httpUrl));
    return entries.length ? entries.map(([n, e]) => one(n, e)).filter(Boolean) : null;
  }

  // Key–value rows for a server's environment or headers.
  function pairs(obj, keyHint, valHint, onChange) {
    const box = el("div", "lib-pairs");
    const rows = Object.entries(obj || {});
    const emit = () => onChange(Object.fromEntries(rows.filter(([k]) => k.trim()).map(([k, v]) => [k.trim(), v])));
    const draw = () => {
      box.replaceChildren();
      rows.forEach((r, i) => {
        const line = el("div", "lib-pair");
        const k = field2(r[0], keyHint, (v) => { r[0] = v; emit(); });
        const v = field2(r[1], valHint, (x) => { r[1] = x; emit(); });
        const x = button("", "lib-x", () => { rows.splice(i, 1); emit(); draw(); });
        x.append(svg("M4.5 4.5l7 7M11.5 4.5l-7 7", 11, 1.6));
        x.title = t("Remove");
        line.append(k, v, x);
        box.append(line);
      });
      box.append(button(t("＋ Add"), "lib-addpair", () => { rows.push(["", ""]); draw(); box.querySelectorAll(".lib-pair input")[rows.length * 2 - 2]?.focus(); }));
    };
    draw();
    return box;
  }

  // lineBox is a command line in a box that wraps, so a long one (npx
  // with a database's host, user, password and name, hema_17384 on
  // Discord) is read and edited whole. It is still one line: Enter saves,
  // and a line break is a space between words, a shell's \ before it too.
  function lineBox(value, placeholder, onInput) {
    const ta = el("textarea", "lib-text small mono lib-cmd");
    ta.rows = 1;
    ta.value = value || "";
    ta.placeholder = placeholder || "";
    ta.spellcheck = false;
    ta.setAttribute("autocapitalize", "off");
    ta.setAttribute("autocorrect", "off");
    ta.oninput = () => onInput(WIN_LINE ? ta.value : ta.value.replace(/\\\r?\n/g, " "));
    ta.onkeydown = (e) => { e.stopPropagation(); if (e.isComposing || e.keyCode === 229) return; if (e.key === "Escape") closeLibModal(); else if (e.key === "Enter" && ui.modal?.save) { e.preventDefault(); ui.modal.save(); } };
    autosize(ta, 27);
    return ta;
  }

  // refHint: how a value is read from a variable (#1250)
  const refHint = () => t("A value can name a variable, as {ref}: each agent is given it in its own way, so the token stays out of its settings", { ref: "${NAME}" });

  // the start of mcpauth.ErrNoRegistration
  const NO_REGISTRATION = "the server's sign-in doesn't let an app register itself";
  // a server's own OAuth app, to tell a changed one: "" for none
  const appOf = (x) => (x?.transport === "http" && x.oauth?.clientId ? JSON.stringify([x.oauth.clientId, x.oauth.clientSecret || "", x.oauth.callbackPort || 0]) : "");

  // A saved server's icon, in its editor, is a button: a picture of the
  // user's own in place of the one found for it (@qingnianxiaozhe on X: a
  // local server has none), kept on this computer alone
  // (library/server_icon.go). Removed, the one found shows again.
  // look gives the icon and the glyph the editor shows now
  function serverIconPick(s, look) {
    const b = el("button", "lib-iconpick");
    b.type = "button";
    b.setAttribute("aria-haspopup", "menu");
    b.setAttribute("aria-expanded", "false");
    b.setAttribute("aria-label", t("Icon"));
    const draw = () => b.replaceChildren(mark(...look()));
    b.redraw = draw;
    draw();
    const file = el("input");
    file.type = "file";
    file.accept = "image/png,image/jpeg,image/webp,image/svg+xml,.svg";
    file.hidden = true;
    const set = async (data) => {
      if (!(await change("mcp-icon", { name: s.name, data }))) return;
      const now = ui.lib.servers?.find((x) => x.name === s.name);
      s.icon = now?.icon || "";
      s.ownIcon = now?.ownIcon || "";
      draw();
    };
    file.onchange = async () => {
      const f = file.files[0];
      file.value = "";
      if (!f) return;
      if (f.type && !/^image\/(png|jpeg|webp|svg\+xml)$/.test(f.type)) return status(t("Use a PNG, JPEG, WebP or SVG picture"), "err", 6000);
      if (f.size > 4 << 20) return status(t("The picture is over 4 MB; pick a smaller one"), "err", 6000);
      // as base64 in JSON: the app's web view drops a File sent as the body
      const bytes = new Uint8Array(await f.arrayBuffer());
      let bin = "";
      for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
      await set(btoa(bin));
    };
    b.onclick = (e) => {
      e.stopPropagation();
      const items = [{ v: "pick", name: "Change Icon…", note: "" }];
      if (s.ownIcon) items.push({ v: "remove", name: "Remove Custom Icon", note: "" });
      openProtoMenu(b, items, "", (v) => v === "pick" ? file.click() : set(""), "Icon");
    };
    return [b, file];
  }
  function editServer(s, prefill) {
    const all = mcpAgents();
    const d = prefill || (s ? structuredClone(s) : { name: "", transport: "stdio", command: "", args: [], env: {}, url: "", headers: {}, agents: chosenOf(all).map((a) => a.id) });
    // A new server goes to the agents picked for new items that can reach
    // it as typed: one that can't (Claude Desktop off magpie's gateway, for
    // a remote one) was given it all the same, its chip lit but greyed, and
    // every save listed it as a failure (WaiooT on X). The paste and the
    // market's sheets leave such an agent out already. A saved server
    // keeps the agents it has.
    const given = () => s ? d.agents : d.agents.filter((id) => !agentOf(id) || reaches(d)(agentOf(id)));
    if (!d.env) d.env = {};
    if (!d.headers) d.headers = {};
    d.note = d.note || "";
    const ed = el("div", "editor lib-editor");
    const head = el("div", "ehead lib-serverhead");
    // its own icon while it runs as it did, or the one the user gave it;
    // another way of running is another server
    const look = () => [s && (s.ownIcon || d.transport === s.transport) ? s.icon : "", d.transport === "stdio" ? GLYPH.cmd : GLYPH.web];
    const headIcon = () => head.firstChild.redraw ? head.firstChild.redraw() : head.firstChild.replaceWith(mark(...look()));
    head.append(...(s ? serverIconPick(s, look) : [mark(...look())]), el("b", "", s ? s.name : t("New MCP server")));
    if (!s) head.append(el("span", "note", t("or paste its JSON anywhere here")));
    // the form, or the server as JSON (hema_17384 on Discord), in Claude
    // Code's .mcp.json shape, as Copy config gives it: read whole, edited,
    // pasted over. The note and the agents are the library's own and
    // stay in the form below it
    let view = "form", jsonBad = "";
    const viewBox = el("div", "lib-viewpick");
    const viewSegs = () => segs([["form", t("Form")], ["json", "JSON"]], view, (v) => {
      if (v === "form" && jsonBad) { err.textContent = jsonBad; viewBox.replaceChildren(viewSegs()); return; }
      view = v;
      err.textContent = "";
      draw();
      (view === "json" ? top.querySelector(".lib-json") : name).focus();
    });
    viewBox.append(viewSegs());
    head.append(viewBox);
    ed.append(head);
    // its check (skillcheck.js): what its settings and the code it runs
    // hold, with Remove beside a warning
    if (s) {
      const check = el("div", "lib-scanbox");
      ed.append(check);
      withCheck((c) => c.server.viewSection(s.name, check, { remove: () => confirmRemoveServer(s) }));
    }
    const err = el("div", "editor-error");

    let signBox = null; // the sign-in's, for its button to say it saves
    // a sign-in saves the form first only to sign in to another server than
    // the saved one; see ready
    ready.saves = () => !s || d.name !== s.name || d.transport !== s.transport || d.url !== (s.url || "") || appOf(d) !== appOf(s);
    // a server whose sign-in doesn't let magpie register itself (GitHub's,
    // 新v学员 on Discord): the fields for the user's own app open
    ready.failed = (msg) => {
      // the server as saved: Sign in saved the form first when it differed
      if (d.hub !== "direct" && ui.lib.servers.find((x) => x.name === d.name)?.hub === "direct") {
        original.hub = d.hub = "direct";
        drawKeep();
      }
      if (!msg.startsWith(NO_REGISTRATION) || !appBox) return;
      appOpen = true;
      drawApp();
      appBox.querySelector("input")?.focus();
    };
    let appOpen = !!d.oauth?.clientId, appBox = null, appHint = null;
    // the user's own OAuth app, by Claude Code's names (--client-id,
    // --client-secret, --callback-port)
    function drawApp() {
      appBox.replaceChildren();
      const hint = appHint;
      if (!appOpen) {
        appBox.append(button(t("Use your own OAuth app"), "lib-addpair", () => { appOpen = true; drawApp(); appBox.querySelector("input")?.focus(); }));
        if (hint) hint.textContent = t("For a server whose sign-in doesn't let MegaPie register itself, as GitHub's");
        return;
      }
      const a = () => (d.oauth ||= { clientId: "", clientSecret: "", callbackPort: 0 });
      const id = field2(d.oauth?.clientId, t("Client ID"), (v) => { a().clientId = v.trim(); signBox?.redraw(); });
      const secret = field2(d.oauth?.clientSecret, t("Client secret"), (v) => { a().clientSecret = v.trim(); signBox?.redraw(); });
      secret.type = "password";
      const port = field2(d.oauth?.callbackPort || "", t("Callback port"), (v) => {
        port.value = v.replace(/\D/g, "").slice(0, 5);
        a().callbackPort = Number(port.value) || 0;
        signBox?.redraw();
        if (hint) hint.textContent = callback();
      });
      port.inputMode = "numeric";
      port.classList.add("port");
      for (const [i, l] of [[id, t("Client ID")], [secret, t("Client secret")], [port, t("Callback port")]]) i.setAttribute("aria-label", l);
      const x = button("", "lib-x", () => { d.oauth = s?.oauth ? null : undefined; appOpen = false; drawApp(); signBox?.redraw(); });
      x.append(svg("M4.5 4.5l7 7M11.5 4.5l-7 7", 11, 1.6));
      x.title = t("Remove");
      appBox.append(id, secret, port, x);
      if (hint) hint.textContent = callback();
    }
    const callback = () => t("Made with its vendor (GitHub's under Settings › Developer settings › OAuth Apps), with {url} as its callback URL", { url: "http://localhost" + (d.oauth?.callbackPort ? ":" + d.oauth.callbackPort : "") + "/callback" });
    const name = field2(d.name, t("e.g. github"), (v) => { d.name = v.trim(); signBox?.redraw(); });
    const kindOf = () => segs([["stdio", t("Command")], ["http", "HTTP"], ["sse", "SSE"]], d.transport, (v) => { d.transport = v; draw(); });
    const kindBox = el("div");
    kindBox.append(kindOf());
    const nameF = field(t("Name"), name, t("Letters, digits, - and _ — what the agents call it")), kindF = field(t("Runs as"), kindBox);
    const top = el("div", "lib-slot");
    ed.append(top);
    const note = noteBox(d.note, t("e.g. The shop's database, read only"), (v) => { d.note = v; });
    ed.append(...field(t("Note"), note, noteHint()));
    const slot = el("div", "lib-slot");
    ed.append(slot);
    const agentsBox = el("div");
    ed.append(...field(t("Agents"), agentsBox));
    // with the hub on, a server can stay each agent's own entry (#4382,
    // cuipengcx90): one that reads its project from the folder it starts
    // in, or keeps a session's state. Shown while the hub is on, and for a
    // server the check found won't start in home, where magpie runs it for
    // Codex too (inHome), or speaks only an MCP version magpie doesn't
    // (#6137)
    d.hub = d.hub === "direct" ? "direct" : "";
    // the Keep running row follows the kind of server (draw)
    let drawKeep = () => {};
    if (ui.lib.mcpHub || (s && ["home", "version"].includes(health.get(s.name)?.h?.why))) {
      const hubBox = el("div", "lib-hubbox");
      // a command the router runs is ended after 10 minutes unused; kept
      // running, it lives until magpie quits (MasterYi on Discord: a
      // server whose browser asks to allow each new connection)
      const keepBox = el("div", "lib-keepbox");
      const keepRow = field(t("Keep running"), keepBox, t("On keeps it running until MegaPie quits, for a server that asks you to allow each new connection. Off ends it after 10 minutes unused"));
      const drawHub = () => {
        hubBox.replaceChildren(toggle(d.hub !== "direct", t("Through the MCP router"), (on) => { d.hub = on ? "" : "direct"; drawKeep(); }));
        keepBox.replaceChildren(toggle(!!d.keepAlive, t("Keep running"), (on) => { d.keepAlive = on; drawKeep(); }));
        for (const n of keepRow) n.hidden = !ui.lib.mcpHub || d.hub === "direct" || d.transport !== "stdio";
      };
      drawHub();
      drawKeep = drawHub;
      ed.append(...field(t("Through the MCP router"), hubBox, t("Off gives each agent its own entry for it, as with the router off: for a server that reads its project from the folder it starts in, or keeps a session's state")), ...keepRow);
    }
    // how long a call of one of its tools may take (steinxia on X): the
    // router waits that long, and the agents are given a timeout past it;
    // opt-in Pass client name forwards _meta["magpie/client"] only (#10906)
    const [more, inner] = advFold({ cls: "advanced lib-servermore", editor: true, open: !!d.callTimeout || !!d.passClient });
    const callWait = field2(d.callTimeout || "", ui.lib.mcpHub ? "50" : "", (v) => {
      callWait.value = v.replace(/\D/g, "").slice(0, 5);
      d.callTimeout = Number(callWait.value) || 0;
    });
    callWait.inputMode = "numeric";
    callWait.classList.add("lib-calltimeout");
    callWait.setAttribute("aria-label", t("Tool call timeout"));
    inner.append(...field(t("Tool call timeout"), callWait));
    const passBox = el("div", "lib-passclientbox");
    const passRow = field(t("Pass client name"), passBox, t("Forward the calling agent's name in _meta[\"magpie/client\"] on tool calls through the MCP router (never workspace folders)"));
    const drawPassClient = () => {
      passBox.replaceChildren(toggle(!!d.passClient, t("Pass client name"), (on) => { d.passClient = on; drawPassClient(); }));
      for (const n of passRow) n.hidden = !ui.lib.mcpHub || d.hub === "direct";
    };
    const prevDrawKeep = drawKeep;
    drawKeep = () => { prevDrawKeep(); drawPassClient(); };
    drawPassClient();
    inner.append(...passRow);
    ed.append(more, err);

    function drawAgents() {
      agentsBox.replaceChildren(agentChips(all, given(), sheetPick(agentsBox, "servers", (next) => { d.agents = next; drawAgents(); }), { names: true, blocked: sseBlocked(d), all: true }));
    }
    // the server as Copy config's Claude Code entry has it (fmtClaude)
    function jsonOf() {
      const e = d.transport === "stdio"
        ? { type: "stdio", command: d.command || "", args: d.args || [], env: d.env || {} }
        : { type: d.transport, url: d.url || "", ...(Object.keys(d.headers || {}).length ? { headers: d.headers } : {}) };
      return JSON.stringify({ mcpServers: { [d.name]: e } }, null, 2);
    }
    // what is typed is read as a paste is (serversIn): each valid edit is
    // the form's at once; one that isn't keeps the dialog from saving or
    // going back to the form until it is
    function jsonBox() {
      const ta = el("textarea", "lib-text small mono lib-json");
      ta.value = jsonOf();
      ta.spellcheck = false;
      ta.setAttribute("autocapitalize", "off");
      ta.setAttribute("autocorrect", "off");
      ta.oninput = () => {
        const found = serversIn(ta.value);
        jsonBad = !found?.length ? t("This isn't an MCP server's JSON") : found.length > 1 ? t("Only one server here; paste several outside this box to add them") : "";
        ta.setAttribute("aria-invalid", String(!!jsonBad));
        err.textContent = jsonBad;
        if (jsonBad) return;
        const f = found[0];
        Object.assign(d, { transport: f.transport, command: f.command || "", args: f.args || [], env: f.env || {}, url: f.url || "", headers: f.headers || {} });
        if (f.name) d.name = f.name;
        name.value = d.name;
        kindBox.replaceChildren(kindOf());
        drawAgents();
      };
      ta.onkeydown = (e) => {
        e.stopPropagation();
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Escape") closeLibModal();
      };
      autosize(ta, 160);
      return ta;
    }
    function draw() {
      slot.replaceChildren();
      drawKeep();
      if (view === "json") {
        signBox = appBox = null;
        top.replaceChildren(...field("JSON", jsonBox(), t("As Claude Code's .mcp.json has it. A value naming a variable, as {ref}, stays a name here", { ref: "${NAME}" })));
        headIcon();
        drawAgents();
        return;
      }
      top.replaceChildren(...nameF);
      slot.append(...kindF);
      const g = el("div", "lib-grid");
      if (d.transport === "stdio") {
        const line = lineBox([d.command, ...(d.args || [])].filter((x, i) => i > 0 || x).map(quote).join(" "), "npx -y @modelcontextprotocol/server-github", (v) => { const w = words(v); d.command = w[0] || ""; d.args = w.slice(1); });
        g.append(...field(t("Command"), line, t("The command and its arguments, as you'd type them")));
        g.append(...field(t("Environment"), pairs(d.env, "GITHUB_TOKEN", t("value"), (v) => { d.env = v; drawAgents(); }), refHint()));
      } else {
        const url = field2(d.url, "https://example.com/mcp", (v) => { d.url = v.trim(); signBox?.redraw(); });
        url.classList.add("mono");
        g.append(...field("URL", url));
        g.append(...field(t("Headers"), pairs(d.headers, "Authorization", "Bearer …", (v) => { d.headers = v; drawAgents(); }), refHint()));
        if (s && s.transport === d.transport && s.url) g.append(...field(t("Accounts"), headerAccounts(s.name)));
        // Sign in saves the form first when it is of another server than
        // the saved one, so a URL just changed (or a server just added) is
        // the one signed in to
        signBox = d.transport === "http" ? signInBox(s ? s.name : "", ready) : null;
        if (signBox) {
          appBox = el("div", "lib-app");
          const f = field(t("OAuth app"), appBox, " ");
          appHint = f[1].querySelector(".hint");
          g.append(...f);
          g.append(...field(t("Sign-in"), signBox, t("For a server that asks you to sign in (OAuth): MegaPie signs in once, and every agent given it uses that sign-in")));
        } else appBox = null;
      }
      // how long agents with an independent startup timeout wait for it
      // to start, shown only when one of them is here (#3168, #3536)
      const slow = [...new Set(all.filter((a) => a.startup).map((a) => a.name))];
      if (slow.length) {
        const wait = field2(d.startupTimeout || "", "", (v) => {
          wait.value = v.replace(/\D/g, "").slice(0, 5);
          d.startupTimeout = Number(wait.value) || 0;
        });
        wait.inputMode = "numeric";
        wait.classList.add("lib-startup");
        wait.setAttribute("aria-label", t("Startup timeout"));
        g.append(...field(t("Startup timeout"), wait, t("Seconds {agents} waits for the server to start. Empty uses each agent's own default; hand-written values in its config are kept", { agents: slow.join(", ") })));
      }
      slot.append(g);
      if (appBox) drawApp();
      headIcon();
      drawAgents();
    }
    draw();

    const bar = el("div", "bar");
    if (s) bar.append(button(t("Remove from the library"), "danger", async () => {
      if (!await confirmRemoval(s.name, "It will be removed from the library and the agents it was given to.")) return;
      if (await change("servers/remove", { name: s.name }, t("{name} is out of the library and the agents it was given to", { name: s.name }))) closeLibModal(true);
    }));
    if (s && projectMCPAgents().length) bar.append(copyConfigButton([s.name]));
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal));
    // send saves the form; s is then the server as saved, for a save after
    // a sign-in's to be of it
    const send = async () => {
      const body = { old: s ? s.name : "", server: { name: d.name, transport: d.transport, agents: given(), startupTimeout: d.startupTimeout || 0, callTimeout: d.callTimeout || 0, idleTimeout: d.idleTimeout || 0, keepAlive: !!d.keepAlive, hub: d.hub || "", passClient: !!d.passClient, note: d.note || "" } };
      if (d.transport === "stdio") Object.assign(body.server, { command: d.command, args: d.args, env: d.env });
      else Object.assign(body.server, { url: d.url, headers: d.headers, oauth: d.transport === "http" && d.oauth?.clientId ? d.oauth : null });
      take(await api("library/servers/save", body));
      const was = s;
      s = ui.lib.servers.find((x) => x.name === d.name) || s;
      return was;
    };
    const save = async () => {
      if (jsonBad) { err.textContent = jsonBad; return; }
      err.textContent = "";
      try {
        const was = await send();
        report(ui.lib.result, was ? t("{name} saved", { name: d.name }) : "");
        closeLibModal(true);
        render();
      } catch (e) { err.textContent = e.message; }
    };
    // before a sign-in: the form saved, the dialog left open, only when
    // the sign-in is to another server than the saved one (a new one, a
    // name or URL changed). It never saves the rest of the form on its
    // own: a header removed, then Sign in, then Cancel left the header
    // removed (新v学员 on Discord). A save says so on the button ("Save and
    // sign in"), and what it saved is what Cancel then keeps
    async function ready() {
      if (!ready.saves()) return s.name;
      err.textContent = "";
      const was = await send();
      report(ui.lib.result, was ? t("{name} saved", { name: d.name }) : "");
      ok.textContent = t("Save");
      original = structuredClone(d);
      render();
      return s.name;
    }
    const ok = button(s ? t("Save") : t("Add"), "primary", save);
    bar.append(ok);
    ed.append(bar);

    // a README's JSON pasted anywhere in the dialog fills it in
    ed.addEventListener("paste", (e) => {
      if (e.target.closest?.(".lib-json")) return; // the JSON box's own
      const text = e.clipboardData?.getData("text") || "";
      if (!/[{]/.test(text)) return;
      const found = serversIn(text);
      if (!found?.length) return;
      e.preventDefault();
      if (found.length === 1) {
        const f = found[0];
        Object.assign(d, { transport: f.transport, command: f.command || "", args: f.args || [], env: f.env || {}, url: f.url || "", headers: f.headers || {} });
        if (f.name && (!d.name || !s)) d.name = f.name;
        name.value = d.name;
        kindBox.replaceChildren(kindOf());
        draw();
        status(t("Filled in from what you pasted"), "ok");
      } else pasteMany(found, d.agents);
    });
    let original = structuredClone(d);
    ui.modal = { save, dirty: () => !!jsonBad || JSON.stringify(d) !== JSON.stringify(original) };
    openLib(ed);
    if (!s) requestAnimationFrame(() => name.focus());
  }

  // Several servers pasted at once: pick those to add.
  function pasteMany(found, agents) {
    const all = mcpAgents();
    const have = new Set(ui.lib.servers.map((s) => s.name));
    const pick = new Set(found.filter((f) => f.name && !have.has(f.name)).map((f) => f.name));
    let who = [...agents];
    const ed = el("div", "editor lib-editor");
    const head = el("div", "ehead");
    head.append(glyph(GLYPH.cmd), el("b", "", t("{n} servers in what you pasted", { n: found.length })));
    ed.append(head);
    const list = el("div", "lib-picks");
    for (const f of found) {
      const r = el("label", "lib-pick" + (have.has(f.name) ? " dim" : ""));
      const c = el("input");
      c.type = "checkbox";
      c.checked = pick.has(f.name);
      c.disabled = !f.name || have.has(f.name);
      c.onchange = () => { if (c.checked) pick.add(f.name); else pick.delete(f.name); go.textContent = label(); go.disabled = !pick.size; };
      const w = el("span", "who");
      w.append(el("span", "name mono", f.name || t("(no name)")), el("span", "sub mono", serverLine(f)));
      r.append(c, w);
      if (have.has(f.name)) r.append(tag(t("in the library"), ""));
      list.append(r);
    }
    ed.append(list);
    const agentsBox = el("div");
    const drawAgents = () => agentsBox.replaceChildren(agentChips(all, who, sheetPick(agentsBox, "servers", (n) => { who = n; drawAgents(); }), { names: true, all: true }));
    drawAgents();
    ed.append(...field(t("Agents"), agentsBox));
    const err = el("div", "editor-error");
    ed.append(err);
    const bar = el("div", "bar");
    const label = () => (pick.size === 1 ? t("Add 1 server") : t("Add {n} servers", { n: pick.size }));
    const go = button(label(), "primary", async () => {
      go.disabled = true;
      let last = null;
      const replaced = {};
      for (const f of found.filter((x) => pick.has(x.name))) {
        try {
          last = await api("library/servers/save", { old: "", server: { ...f, agents: who.filter((id) => reaches(f)(agentOf(id))) } });
          Object.assign(replaced, last.result?.replaced);
        } catch (e) { err.textContent = f.name + ": " + e.message; go.disabled = false; if (last) { take(last); render(); } return; }
      }
      take(last);
      report({ ...ui.lib.result, replaced }, t("Added {n} servers", { n: pick.size }));
      closeLibModal(true);
      render();
    });
    go.disabled = !pick.size;
    bar.append(el("span", "grow"), button(t("Cancel"), "", closeLibModal), go);
    ed.append(bar);
    ui.modal = { save: () => go.click() };
    openLib(ed);
  }
  // Who uses each server, by its market id: the computers whose library
  // had it in the last week (usemagpie.ai, through /api/plugins/counts),
  // asked at most hourly. A server with USED of them goes first, most used
  // first; the rest keep the market's own order, featured first.
  const USED = 20;
  let serverUsers = {}, usersAsked = 0, usersAsk = null;
  function askServerUsers() {
    if (!usersAsk || Date.now() - usersAsked > 36e5) {
      usersAsked = Date.now();
      usersAsk = api("plugins/counts").then((r) => { serverUsers = r.servers || {}; }, () => { usersAsked = Date.now() - 36e5 + 6e4; }); // a failed ask is tried again in a minute, not with every search
    }
    return usersAsk;
  }
  const usersOf = (x) => serverUsers[x.id]?.users || 0;
  function byUse(items) {
    const used = items.filter((x) => usersOf(x) >= USED).sort((a, b) => usersOf(b) - usersOf(a));
    return used.length ? [...used, ...items.filter((x) => usersOf(x) < USED)] : items;
  }

  // An address searched for that nothing listed is at: say so, over the
  // servers found by its name if any, and offer to add it by hand — the
  // form filled in with what the address says (an endpoint, a package).
  function customAt(q, c, found) {
    const box = el("div", "mk-msg mk-custom");
    box.append(el("span", "", found ? t("None of these is at {q} — they're found by its name.", { q }) : t("Nothing listed is at {q}.", { q })));
    box.append(button(t("＋ Add it yourself…"), "action", () => editServer(null, {
      name: c.name || "", transport: c.transport || "stdio", command: c.command || "", args: c.args || [], env: {},
      url: c.url || "", headers: {}, agents: chosenOf(mcpAgents()).map((a) => a.id),
    })));
    return box;
  }
  const needsKey = (x) => x.inputs?.some((i) => i.required);

  function serverCard(x) {
    const c = el("div", "mk-card click" + (x.have ? " have" : ""));
    c.dataset.id = x.id;
    const top = el("div", "mk-top");
    const who = el("div", "mk-who");
    const nm = el("div", "mk-name");
    nm.append(el("span", "mk-title", x.title || x.name));
    who.append(nm);
    const meta = el("div", "mk-meta");
    if (x.publisher) meta.append(el("span", "mk-pub", x.publisher));
    meta.append(el("span", "mk-badge", runsLabel(x)));
    if (x.unready) { const u = el("span", "mk-badge mk-unready", t("Not set up yet")); u.title = t(x.unready); meta.append(u); }
    if (needsKey(x)) { const k = el("span", "mk-badge mk-needs"); k.append(svg(GLYPH.key, 11, 1.5)); k.title = t("Needs {what} to add", { what: x.inputs.filter((i) => i.required).map((i) => t(i.label)).join(", ") }); meta.append(k); }
    who.append(meta);
    top.append(logo(x.icon, x.title || x.name), who);
    const d = descIn("mk-desc", x, true);
    forAll(who, d);
    const foot = el("div", "mk-foot");
    const n = usersOf(x);
    if (n) {
      const u = el("span", "mk-installs");
      u.append(svg(GLYPH.person, 11, 1.5), el("span", "", compact(n)));
      u.title = t("{n} people use it, counted from the last week", { n: n.toLocaleString(intlLang()) });
      foot.append(u);
    }
    foot.append(el("span", "mk-id mono", x.name), el("span", "grow"), (needsKey(x) || x.optIn) && !x.have ? button(t("Add…"), "action mk-add", () => serverSheet(x)) : addButton(x, () => checkedAddServer(x)));
    c.append(top, d, foot);
    c.onclick = () => serverSheet(x);
    c.title = t("About {name}", { name: x.title || x.name });
    return c;
  }

  // a card's Add: the server is checked first, as adding it would make
  // it; a warning, or a check that couldn't be made, opens its sheet to
  // show it instead of adding
  async function checkedAddServer(x) {
    const c = await loadCheck();
    const r = c && await c.server.market(x, {}).catch(() => null);
    if (!r || c.server.warns(r)) { serverSheet(x, r); return false; }
    return addServer(x, {}, null);
  }

  async function addServer(x, values, agents) {
    const body = { id: x.id, values };
    if (agents) body.agents = agents;
    const ok = await change("market/server", body, t("{name} is in the library now", { name: x.title || x.name }));
    if (ok) { x.have = x.name; drawMarket("mcp"); } // take asked the market again
    return ok;
  }

  // A market server up close: what it is, what it needs, and who gets it.
  function serverSheet(x, checked) {
    const all = mcpAgents();
    // an opt-in one (magpie's image generation costs what its model does)
    // goes only to the agents picked for it
    let agents = x.optIn ? [] : chosenOf(all.filter(reaches(x))).map((a) => a.id);
    const values = {};
    const ed = el("div", "editor lib-editor mk-sheet");
    const head = el("div", "mk-sheethead");
    const who = forAll(el("div", "mk-who"));
    who.append(el("div", "mk-name big", x.title || x.name));
    const meta = el("div", "mk-meta");
    if (x.publisher) meta.append(el("span", "mk-pub", x.publisher));
    meta.append(el("span", "mk-badge", runsLabel(x)));
    who.append(meta);
    head.append(logo(x.icon, x.title || x.name), who);
    if (x.homepage) head.append(extLink(x.homepage, t("Homepage")));
    ed.append(head);
    if (x.description) ed.append(forAll(descIn("mk-about", x)));
    if (x.signIn) ed.append(el("p", "mk-hint", t("Each agent asks you to sign in, in the browser, the first time it uses it.")));
    if (x.name === "magpie-settings") {
      ed.append(el("p", "mk-hint", t("Pick the agents that may read how MegaPie is set up and change a connected agent's model or reasoning effort.")));
    }
    // one of magpie's own that can't answer yet says why, and is added all
    // the same: it answers once that is set up, its tools saying how
    if (x.unready) ed.append(el("p", "mk-hint mk-unready", t(x.unready)));
    // its check: the warnings shown here so far, for Add to check again
    // with what the user filled in
    const check = el("div", "lib-scanbox mk-scan");
    let seen = 0;
    if (!x.have) {
      ed.append(check);
      withCheck((c) => c.server.marketSection(x, check, checked).then((r) => { seen = r ? c.server.warns(r) : 0; }));
    }
    const firsts = [];
    for (const i of x.inputs || []) {
      const f = field2("", i.placeholder || (i.where === "env" ? i.key : ""), (v) => { values[i.key] = v.trim(); });
      if (i.secret) f.type = "password";
      f.classList.add("mono");
      f.dataset.key = i.key;
      firsts.push(f);
      const hint = [i.description && t(i.description), i.where === "env" ? t("Set as {key}", { key: i.key }) : i.where === "header" ? t("Sent as the {key} header", { key: i.key }) : ""].filter(Boolean).join(" · ");
      ed.append(...field(t(i.label) + (i.required ? "" : " " + t("(optional)")), f, hint));
    }
    const agentsBox = el("div");
    const drawAgents = () => agentsBox.replaceChildren(agentChips(all, agents, sheetPick(agentsBox, "servers", (n) => { agents = n; drawAgents(); }), { names: true, blocked: sseBlocked(x), all: true }));
    drawAgents();
    ed.append(...field(t("Agents"), agentsBox));
    const err = el("div", "editor-error");
    ed.append(err);
    const bar = el("div", "bar");
    bar.append(el("span", "mk-id mono", x.name), el("span", "grow"), button(t(x.have ? "Close" : "Cancel"), "", closeLibModal));
    let save = () => {};
    if (!x.have) {
      const go = button(t("Add to the library"), "primary", async () => {
        err.textContent = "";
        const miss = (x.inputs || []).find((i) => i.required && !values[i.key]);
        if (miss) { err.textContent = t("{what} is needed", { what: t(miss.label) }); ed.querySelector(`[data-key="${CSS.escape(miss.key)}"]`)?.focus(); return; }
        go.disabled = true;
        go.textContent = t("Adding…");
        // a warning what was filled in brings (a script's path) is shown
        // before it is added
        const c = await loadCheck();
        const r = c && await c.server.market(x, values).catch(() => null);
        if (r && c.server.warns(r) > seen) {
          seen = c.server.warns(r);
          c.server.marketSection(x, check, r);
          go.disabled = false;
          go.textContent = t("Add to the library");
          return;
        }
        if (await addServer(x, values, agents)) closeLibModal(true);
        else { go.disabled = false; go.textContent = t("Add to the library"); }
      });
      bar.append(go);
      save = () => go.click();
    } else bar.prepend(el("span", "mk-have", t("In the library as {name}", { name: x.have })));
    ed.append(bar);
    ui.modal = { save };
    openLib(ed);
    if (firsts.length) requestAnimationFrame(() => firsts[0].focus());
  }

  let poll;
  return {
    render: renderServers, nativeServerMore, awaitIcons, customAt, card: serverCard, users: askServerUsers,
    enter() {
      poll = setInterval(() => retryFailed(false, FAIL_POLL), FAIL_POLL);
      awaitIcons(ui.lib.iconsDue);
      retryFailed(true, 10000);
    },
    leave() {
      clearInterval(poll);
      clearTimeout(iconTimer);
      poll = iconTimer = iconReads = 0;
    },
    dispose: () => checks.abort(),
    syncProblems() {
      ui.page.querySelector(".lib-mcpfiles")?.replaceWith(mcpFileProblems());
    },
    sortMarket(m) {
      m.byUse = !m.q.trim() && m.items.some(x => usersOf(x) >= USED);
      if (m.byUse) m.items = byUse(m.items);
    },
    async server(name) {
      if (!market.mcp.items || market.mcp.q.trim()) {
        market.mcp.q = "";
        await fetchMarket("mcp");
      }
      const x = market.mcp.items?.find(m => m.name === name || m.id === name);
      if (x && !x.have && !ui.page.hidden && ui.tab === "mcp") serverSheet(x);
    },
    calls(period) {
      if (period) mcpPeriod = period;
      openMCPCalls();
    },
  };
}
