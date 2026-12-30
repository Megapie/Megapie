// libKey: what the Library lists agents by, those hidden and those
// in view on the Agents page; app.js draws the Library again when it
// changes under it
function libKey() {
  return hiddenIds().join() + "|" + (state.agents?.length ? arrangeAgents().shown.map((a) => a.id).join() : "");
}
// libWay: a row's way to give agents magpie's own server name in the
// Library, or to turn it on; none in gateway mode (#2091, matrix0487).
// Settings' rows draw it (app.js, plugins/search), at render time, once
// app.js is up.
function libWay(name, label, cls) {
  if (gatewayMode || !window.librarySectionOn?.("mcp")) return [];
  const go = el("button", "link " + cls, label);
  go.type = "button";
  go.onclick = async () => {
    if (await show("library", "mcp") !== false) magpie.call("library", "server", name);
  };
  const line = el("div", "sub lib-way");
  line.append(go);
  return [line];
}

// libHidden: an entry is hidden on the Library's pages with the plugin's
// agent it covers, the same client (TRAE CN with trae-local,
// one_client.go), with every detected host app that shares its folder
// when the CLI itself isn't here (GitHub Copilot with VS Code /
// Copilot (JetBrains), #10798), as with its own id
const libHidden = (a) => isHidden(a)
  || !!a.covers?.some((id) => isHidden({ id }))
  || !!(a.sharedBy?.length && a.sharedBy.every((id) => isHidden({ id })));

magpie.plugin("library", (ctx) => {
  const sections = ["instructions", "mcp", "skills", "plugins"];
  const gatewayPage = () => typeof gatewayMode !== "undefined" && !!gatewayMode;
  // Until the library comes, its tabs are those it had last time: a page
  // with no agent here drew all a dozen, then three, and the sidebar's list
  // of them stood a dozen rows tall, empty, a moment (chen on Discord)
  let wasAgentless = false;
  try { wasAgentless = localStorage.getItem("magpie.libAgentless") === "1"; } catch {}
  const agents = () => part.agents?.();
  const tabsAgentless = () => gatewayPage() || (agents() ? !agents().length : wasAgentless);
  function rememberAgentless(value) {
    if (value === wasAgentless) return;
    wasAgentless = value;
    try { localStorage.setItem("magpie.libAgentless", value ? "1" : "0"); } catch {}
  }
  function allTabs(n = () => "") {
    return tabsAgentless() ? [
      ["instructions", t("Instructions")],
      ["mcp", t("MCP servers") + n("mcp")],
      ["skills", t("Skills") + n("skills")],
    ] : [
      ["instructions", t("Instructions")],
      ["mcp", t("MCP servers") + n("mcp")],
      ["skills", t("Skills") + n("skills")],
      ["plugins", t("Claude plugins") + n("plugins")],
    ];
  }
  const enabled = (id) => sections.includes(id) && !String(ctx.config.disabled || "").split(",").map((x) => x.trim()).includes(id);
  window.librarySectionOn = (id) => !featuresOff.has("library") && enabled(id);
  const shownTabs = (n) => allTabs(n).filter(([id]) => enabled(id));

  // the sections' switches under Library's row in Plugins › Built-in; a
  // change is saved after the one before it, from what that one left
  let saving = Promise.resolve();
  const wanted = new Map(); // id → { on }, not saved yet
  const paintSections = () => {
    for (const r of document.querySelectorAll("#builtinList .lib-section")) {
      const b = r.querySelector(".lib-switch"), id = r.dataset.section, on = (wanted.get(id) || { on: enabled(id) }).on;
      b.classList.toggle("on", on);
      b.setAttribute("aria-checked", String(on));
    }
  };
  function sectionRows(saveConfig) {
    const turn = (id, name, on) => {
      const want = { on };
      wanted.set(id, want);
      paintSections();
      saving = saving.then(async () => {
        try {
          await saveConfig({ disabled: sections.filter((x) => (x === id ? !on : !enabled(x))).join(",") });
          if (!on) {
            const undo = el("button", "status-act", t("Undo"));
            undo.type = "button";
            undo.onclick = () => { undo.disabled = true; turn(id, name, true); };
            status(t("{name} turned off", { name }), "ok", 8000, undo);
          }
        } catch (err) {
          status(t(err.message), "err");
        }
        if (wanted.get(id) === want) wanted.delete(id);
        paintSections();
      });
    };
    return allTabs().map(([id, name]) => {
      const b = libSwitch("use-credits", (wanted.get(id) || { on: enabled(id) }).on, name);
      b.onclick = () => turn(id, name, !b.classList.contains("on"));
      const r = magpie.ui.row(name, "", b);
      r.classList.add("feat-set", "lib-section");
      r.dataset.section = id;
      return r;
    });
  }

  const LIB_KINDS = { instructions: "Instructions" };
  function emptyLibrary() {
    part.main.replaceChildren(el("p", "pm-empty", [t("Plugins"), t("Built-in"), t("Library")].join(" › ")));
  }
  const menu = { sections, enabled, shownTabs, gatewayPage, tabsAgentless, rememberAgentless, LIB_KINDS, emptyLibrary };
  const prepare = magpie.pageAssets("plugins/library", () => {
    Object.assign(part, libraryPage(ctx, menu, part.main));
  });
  const part = {
    key: "library",
    title: "Library",
    tabs: () => shownTabs(),
    mount(main) {
      part.main = main;
      featRows.library = sectionRows;
    },
    prepare: () => sections.some(enabled) && prepare(),
    open: emptyLibrary,
  };
  ctx.slots.add("page", part);

  const keyControls = {
    key: "library.mcp",
    prepare: magpie.pageAssets("plugins/library/mcp/keys.js"),
    render: (key, change) => libraryMCPKey(key, change, () => enabled("mcp")),
  };
  let removeControls;
  function syncControls() {
    if (enabled("mcp")) removeControls ||= ctx.slots.add("gatewayKey", keyControls);
    else if (removeControls) {
      removeControls();
      removeControls = null;
    }
  }
  syncControls();
  ctx.onConfig(() => {
    syncControls();
    paintSections();
    if (part.reconfigure) part.reconfigure();
    else if (view === "library" && sections.some(enabled)) {
      prepare().then(() => { if (view === "library") part.open(); }).catch(err => ctx.broke("library", err));
    }
    if (view === "discover") window.loadPlugins();
  });

  for (const [key, title, section = key] of [
    ["mcp", "MCP servers"], ["skills", "Skills"], ...Object.entries(LIB_KINDS),
    ["claude", "Claude plugins", "plugins"],
  ]) {
    const available = () => enabled(section) && (key !== "claude" || !gatewayPage());
    ctx.slots.add("discover", {
      key, title,
      enabled: available,
      async render(host) {
        await part.prepare();
        if (host.isConnected && available()) await part.discover(host, key, available);
      },
    });
  }
});
