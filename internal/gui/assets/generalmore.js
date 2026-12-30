// Settings › General › Advanced, drawn by app.js's renderSettings through
// modDraw, so it weighs nothing on the core.

// the Settings row's name says enough on its own (1ooogle on X): a line
// under Model name format only for an agent it changes nothing in
window.sayNoNamesInSettings = function sayNoNamesInSettings() {
  const who = $("#plainNamesSegs").parentElement.querySelector(".who"), said = noNamesSaid();
  who.querySelector(".no-names")?.remove();
  if (said) who.append(el("div", "sub no-names", said));
};

window.drawGeneralMore = function drawGeneralMore(s, keep) {
  sayNoNamesInSettings();
  // Tray icon shows requests in progress (normalcoder_ on X): the
  // menu bar's bird held mid-flap while the gateway has requests in
  // flight (traybusy.go). The Mac's alone (body.mac).
  $("#trayActivityRow").hidden = !menuBar;
  $("#trayActivitySegs").replaceChildren(segsOO(!s.trayNoActivity, (on) => savePrefs({ ...keep, trayNoActivity: !on })));
  // A plain launch can leave just the tray icon (settings.OpenInTray).
  const tray = desktop && !!s.openInTray;
  $("#openWindowRow").hidden = !desktop;
  $("#openWindowRow .who").title = t(menuBar
    ? "Off: MegaPie opens in the menu bar. Open MegaPie again to launch the browser"
    : "Off: MegaPie opens in the tray. Open MegaPie again to launch the browser");
  $("#openWindowSegs").replaceChildren(!desktop ? "" : segsOO(!tray, (on) =>
    writingPrefs(api("settings/open-window", { on }))
      .then((ns) => { prefs = state.settings = ns; renderSettings(); })
      .catch(settingsErr)));
  // Names open their settings: the group, provider and model names on
  // Routing and Routing groups that open their settings (chen on Discord,
  // 12-15); Off, they are plain words (routing/client.js dress)
  const linksOff = !!s.noNameLinks;
  $("#nameLinksSegs").replaceChildren(segsOO(!linksOff, (on) =>
    writingPrefs(api("settings/name-links", { on }))
      .then((ns) => { prefs = state.settings = ns; renderSettings(); window.routingPrefsShown?.(); })
      .catch(settingsErr)));
  $("#generalMore").hidden = false;
};
