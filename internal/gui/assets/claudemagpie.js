// Claude MegaPie (#6459, xMopf7RF on X): the Agents page's "Use Claude
// MegaPie" button and the Separate app's Advanced fold. app.js imports this
// the first time either shows (isoLazy), so it weighs nothing on the
// core.
// desktopTwinBtn: Claude MegaPie.app made and put on magpie in one go, the
// user's own Claude Desktop left as it is (xMopf7RF on X, #6459), like a
// phone's app twin: its own app, its own folder
let addingTwin = false;
window.desktopTwinBtn = function (a) {
  const b = el("button", "ag-add ag-twin", t("Use Claude MegaPie"));
  b.type = "button";
  b.title = t("A second Claude Desktop, on MegaPie, in Applications. Your own Claude Desktop isn't changed. macOS only.");
  const busy = () => {
    b.disabled = true;
    saving(b, t("Adding…"));
  };
  if (addingTwin) busy();
  b.onclick = async (e) => {
    e.stopPropagation();
    if (b.disabled || addingTwin) return;
    addingTwin = true;
    busy();
    try {
      state = await api("settings/desktop-isolated", { on: true });
      state = await api("agents/connect/" + a.id, {});
      status(t("Open Claude MegaPie from Applications"), "ok");
    } catch (err) {
      status(t(err.message), "err");
    } finally {
      addingTwin = false;
      renderAgents();
    }
  };
  return b;
};

// the Claude MegaPie app's Code tab on a Claude Code folder of its own
// (#6459): set once, seldom changed, so it waits under Advanced, open while
// it is on or the user opened it
let desktopIsoMoreOpen = false;
window.desktopIsolatedMore = function (iso) {
  const [d] = advFold({ cls: "ag-iso-more", open: desktopIsoMoreOpen || !!iso.claude, keep: (o) => { desktopIsoMoreOpen = o; }, inner: false });
  d.append(agSwitchLine("ag-iso-claude", !!iso.claude, t("Its own Claude Code folder"), t("Its Code tab uses {path}, without your CLAUDE.md, skills, plugins or history. Quit and reopen Claude MegaPie after a change.", { path: iso.claudeDir || "~/.claude-megapie-desktop" }), async (on) => {
    state = await api("settings/desktop-isolated-claude", { on });
    status(t("Saved — quit and reopen Claude MegaPie to use it"), "ok");
  }));
  return d;
};
