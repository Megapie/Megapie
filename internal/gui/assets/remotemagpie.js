window.remoteMagpieRows = async function (p, at, live) {
  if (!live()) return;
  const d = draft;
  let ticks;
  if (!p?.account) for (const [k, say, head] of [
    ["connectAgents", t("Connect new agents to this remote"), t("Agents")],
    ["reportAgents", t("List this computer's agents on this remote")],
  ]) {
    const [l, c] = tick(say, (d[k] ??= !!p?.[k]));
    l.classList.add(k.replace(/(?=[A-Z])/, "-").toLowerCase());
    c.onchange = () => (d[k] = c.checked);
    // a head starts a field; a tick with none joins the one before
    if (head) at.before(...field(head, (ticks = el("div", "agent-ticks"))));
    ticks.append(l);
  }
  const [l, c] = tick(t("With the provider serving it there"), !!d.upstreamProviders);
  l.classList.add("upstream-providers");
  c.onchange = () => { d.upstreamProviders = c.checked; d.onUpstreamProviders?.(); };
  at.before(...field(t("Model names"), l));
  at.remove();
};
