window.putFirst = function (a, p, l) {
  const own = subOf(a.agent)?.own, user = shownText(p, l.user), on = !l.paused && (l.active || l.on), gw = t("The gateway now uses {user} first", { user }), as = t("{agent} is now signed in as {user}", { agent: a.agentName, user });
  // under Smart a new account renews last, so it waited for the others to
  // run low while it read First (dugujie62 on Discord): first: true
  // routes it In order. Only switch its sign-in has no order to say:
  // no request goes through magpie (the owner, 12-22)
  const note = !p?.switchOnly && (p?.account && !p.routing ? t("Routing is now In order: requests go to {user} first", { user }) : "");
  if (keptLogin(p)) {
    const ls = loginsInOrder(a, p);
    return accountAction("provider/arrange", { id: p.id, accountOrder: [l.user, ...ls.filter((x) => x !== l).map((x) => x.user)], first: true }, note || gw);
  }
  return accountAction("login/switch", { agent: a.agent, user: l.user, first: true }, on && note ? (own ? "" : as + " ") + note : own ? gw : as);
};
