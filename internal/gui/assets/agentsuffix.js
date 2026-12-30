window.agentSuffixPick = function (a) {
  // kept by the id its lists are kept by (Agent.ListsFor)
  const id = a.id.split("#")[0].toLowerCase();
  const s = state.settings || {}, opts = formatOptions();
  const own = opts.find((o) => o.v === s.agentSuffix?.[id]);
  const every = t("As in Settings · {mode}", { mode: opts.find((o) => o.v === suffixMode(s)).name });
  const label = t("Model name format");
  const b = el("button", "sess-pick ag-suffix");
  b.type = "button";
  b.dataset.mode = own?.v || "";
  b.setAttribute("aria-label", label);
  b.setAttribute("aria-haspopup", "menu");
  b.setAttribute("aria-expanded", "false");
  b.append(el("span", "", own?.name || every), svg(CHEV, 11, 1.6));
  b.onclick = (e) => {
    e.stopPropagation();
    if (b.classList.contains("open")) return closeProtoMenu();
    const choices = [{ v: "", name: every }, ...opts.map(({ v, name }) => ({ v, name }))];
    openProtoMenu(b, choices, b.dataset.mode, (v) => {
      if (v === b.dataset.mode) return;
      writingPrefs(api("settings/agent-suffix", { agent: a.id, mode: v }))
        .then((ns) => { prefs = state.settings = ns; renderAgents(); })
        .catch(settingsErr);
    }, label, "sess-menu", "left");
  };
  return b;
};
