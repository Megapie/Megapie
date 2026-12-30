// Settings › General › Get started: the Agents page's card, once its ×
// put it away, brought back (nothing did, and a user who hid it before
// setting up had no guide left). The row shows only while the card is
// hidden and would show otherwise.
// The card's own seldom-run actions live here too (guideDo in app.js).
window.guideBack = function () {
  const row = $("#guideBackRow");
  if (!row || !state) return;
  const set = ((state.served || 0) > 0 || anyMagpieModels()) && state.agents.some((a) => a.wired);
  row.hidden = gatewayMode || !state.settings?.guideHidden || set;
  if (row.hidden || row.querySelector("button")) return;
  const b = el("button", "text", t("Show"));
  b.type = "button";
  b.onclick = async () => {
    b.disabled = true;
    try {
      prefs = await writingPrefs(api("settings/guide", { hidden: false }));
      state.settings = prefs;
      renderAgents();
      status(t("Get started is back on the Agents page"), "ok");
    } catch (err) {
      statusTErr(err);
    }
    b.disabled = false;
    window.guideBack();
  };
  row.append(b);
};

window.hideGuide = async function () {
  if (guideBusy) return;
  const was = state.settings?.guideHidden;
  guideBusy = "hide";
  state.settings = { ...state.settings, guideHidden: true };
  renderAgents();
  status(t("Get started hidden; Settings › General brings it back"), "ok");
  try {
    prefs = await writingPrefs(api("settings/guide", { hidden: true }));
    state.settings = prefs;
    guideBusy = "";
  } catch (err) {
    guideBusy = "";
    state.settings = { ...state.settings, guideHidden: was };
    renderAgents();
    status(t(err.message), "err");
  }
};

// guideConnect: a chip of the card turns an agent on
window.guideConnect = async function (a, ev) {
  if (guideBusy) return;
  guideBusy = a.id;
  guideRedraw();
  try {
    state = await api("agents/connect/" + a.id, {});
    guideBusy = "";
    renderAgents();
    saidOk(null, 7000, a, state.connected);
  } catch (err) {
    guideBusy = "";
    guideRedraw();
    // every model taken out of its list: its list opens at its chip, as
    // at the row's switch (connectSwitch)
    const chip = err.code === "all_hidden" && document.querySelector(`.guide-agent[data-id="${CSS.escape(a.id)}"]`);
    if (chip) {
      noneLeft(a);
      openAgentModels(a, chip, ev);
      return;
    }
    status(t(err.message), "err");
  }
};
