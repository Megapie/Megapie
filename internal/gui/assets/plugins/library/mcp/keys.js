function libraryMCPKey(k, change, enabled) {
  const ms = k.mcp || [];
  return {
    badge: badge(),
    menu: anchor => ({ name: "MCP permissions", icon: PLUG_GLYPH, run: () => pick(anchor) }),
  };

  async function pick(anchor) {
    let list = [];
    try { ({ servers: list } = await api("caller-keys/mcp")); } catch (err) { status(t(err.message), "err"); return; }
    if (!enabled() || !anchor.isConnected) return;
    const opts = [{ v: "", name: "All servers on this computer only", note: "Select servers or tools below to allow remote calls when sharing is on." }, { v: "-", name: "No MCP server", note: "" }];
    for (const sv of list || []) {
      opts.push({ v: sv.name, name: sv.title || sv.name, note: sv.localOnly ? "Local calls only" : sv.title && sv.title !== sv.name ? sv.name : "", literalName: true });
      for (const tool of sv.tools || []) opts.push({ v: sv.name + "/" + tool, name: tool, note: sv.name + "/" + tool, literalName: true });
    }
    // what the CLI kept that the list hasn't: a server gone, or a tool it
    // no longer lists
    for (const v of ms) if (!opts.some((o) => o.v === v)) opts.push({ v, name: v, note: /^re:/i.test(v) ? "Pattern: models whose name it matches" : "Not served now", literalName: true });
    openProtoMenu(anchor, opts, [...ms], (picked) => {
      if (!enabled()) return;
      // "No MCP server" just ticked is none; left ticked beside a server
      // ticked since, the server
      const mcp = picked.includes("-") && !ms.includes("-") ? ["-"] : picked.length > 1 ? picked.filter((v) => v !== "-") : picked;
      (async () => {
        const out = await change("mcp-key", { key: k.id, mcp });
        if (out) status(t(!mcp.length ? "{name} can use all servers locally. Remote MCP is off." : mcp[0] === "-" ? "{name} may use no MCP server" : "{name} can use only the selected servers and tools. Local-only servers stay private.", { name: k.name }), "ok");
      })();
    }, "MCP permissions", "sess-menu key-mcp-menu", "right");
  }

  function badge() {
    if (!ms.length) return null;
    const b = el("button", "amodels key-mcp set");
    b.type = "button";
    const servers = new Set(ms.map((v) => v.split("/")[0]));
    b.textContent = ms[0] === "-" ? t("No MCP server") : ms.length === 1 ? ms[0] : t("{n} MCP servers", { n: servers.size });
    b.title = ms[0] === "-" ? t("No MCP server") : t("Only these MCP servers and tools: {list}", { list: ms.join(", ") });
    b.setAttribute("aria-label", t("MCP permissions"));
    b.setAttribute("aria-haspopup", "menu");
    b.setAttribute("aria-expanded", "false");
    b.onclick = (e) => {
      e.preventDefault();
      e.stopPropagation();
      if (b.classList.contains("open")) return closeProtoMenu();
      pick(b);
    };
    return b;
  }
}
