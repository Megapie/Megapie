// Keep accounts apart from Claude Code (#9811): the Claude provider's
// accounts all kept in magpie's own folders, and Claude Code's own sign-in
// on this computer never read or switched (provider.SetClaudeIsolated
// through provider/isolated).
window.apartField = function (p) {
  const [l, c] = tick(t("Keep accounts apart from Claude Code"), !!p.isolated);
  c.onchange = () => accountAction("provider/isolated", { id: p.id, isolated: c.checked },
    t(c.checked ? "MegaPie no longer reads or switches Claude Code's own sign-in" : "MegaPie reads and switches Claude Code's sign-in again"));
  return field(t("Claude Code's sign-in"), l, t("MegaPie never reads or switches Claude Code's own sign-in: each account is signed in in MegaPie, and the order only says which the gateway uses first."));
};

window.claudeRows = function (p, at) {
  if (at.isConnected) at.replaceWith(...apartField(p));
};
