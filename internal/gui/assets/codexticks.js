window.codexTicks = function (a, l, at) {
  const [ao, cb] = tick(t("Access token only"), !!l.accessOnly);
  ao.classList.add("acc-access-only");
  ao.title = t("MegaPie never renews this sign-in, so another computer signed in to it stays signed in. Once its access token expires, import it again.");
  cb.onchange = () => accountAction("login/" + (cb.checked ? "access-only" : "renewed"), { agent: a.agent, user: l.user });
  at.replaceWith(ao);
};
