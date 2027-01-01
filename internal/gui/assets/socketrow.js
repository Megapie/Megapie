// Vertex's and Mistral's Responses APIs have no socket (provider.TakesSocket),
// so their editors have no row and save none, saved or picked from the
// preset (pr): it returns socketable narrowed so, for app.js's save.
window.socketRow = function ({ p, pr, draft, at, socketable: can = () => !!p?.takesSocket, addressOf = () => "", show = () => {} }) {
  const socketable = () => !["google-vertex", "mistral"].includes(p?.preset || pr?.id) && can();
  const def = () => {
    if ((p?.preset || pr?.id) === "remote-magpie") return false;
    if (p?.account) return p.socketDefault ?? !!p.takesSocket;
    return /^\s*https:\/\/api\.openai\.com(?:[:/?#]|\s*$)/i.test(addressOf("responses"));
  };
  const cur = () => draft.socket === "auto" || draft.socket === "on" ? "on" : draft.socket === "off" ? "off" : "";
  const labelOf = (v) => v ? t(v === "on" ? "On" : "Off") : t("Default ({mode})", { mode: t(def() ? "On" : "Off") });
  const pick = el("button", "sess-pick socket-pick");
  pick.type = "button";
  menuOpener(pick);
  pick.setAttribute("aria-label", t("WebSocket"));
  const paint = () => {
    const v = cur();
    pick.dataset.value = v;
    pick.classList.toggle("set", !!v);
    pick.replaceChildren(el("span", "", labelOf(v)), svg(CHEV, 11, 1.6));
  };
  pick.onclick = (e) => {
    e.stopPropagation();
    if (pick.classList.contains("open")) return closeProtoMenu();
    const d = def(), v = cur();
    const opts = [
      { v: "", name: labelOf(""), literalName: true, note: d ? "Follow the provider default for streaming over WebSocket" : "Use this provider's default: HTTP only" },
      { v: "on", name: "On", note: "Use WebSocket for supported requests. Return connection errors to the client." },
      { v: "off", name: "Off", note: "HTTP only" },
    ];
    openProtoMenu(pick, opts, v, (next) => {
      if (next === v) return;
      draft.socket = next;
      paint();
      pick.dispatchEvent(new Event("change", { bubbles: true }));
    }, "WebSocket", "sess-menu", "left");
  };
  const box = el("div", "socket-box");
  box.append(pick);
  const srow = field(t("WebSocket"), box);
  at.replaceWith(...srow);
  paint();
  show(() => {
    for (const e of srow) e.style.display = socketable() ? "" : "none";
    paint();
  });
  return socketable;
};
