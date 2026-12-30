if (window.bootPrefs?.noNameLinks) document.documentElement.dataset.nameLinks = "off";
window.routingPrefsShown = function () {
  const s = typeof applyPrefs === "function" && applyPrefs.painted ? state.settings : null;
  if (s && !!s.noNameLinks !== (document.documentElement.dataset.nameLinks === "off")) {
    if (s.noNameLinks) document.documentElement.dataset.nameLinks = "off";
    else delete document.documentElement.dataset.nameLinks;
    window.routingNameLinks?.();
  }
};
