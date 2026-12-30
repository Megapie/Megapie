let lookVersion = 0;
window.lookPaint = async function () {
  const version = ++lookVersion;
  try {
    const r = await (await fetch("api/appearance/css")).json();
    if (version !== lookVersion) return;
    let st = document.getElementById("lookCSS");
    if (!st) document.head.append((st = Object.assign(document.createElement("style"), { id: "lookCSS" })));
    st.textContent = r.css || "";
    // shown everywhere in one frame (app.js themeSwap), the panel's tint and
    // the title bar too
    window.themeSwap?.();
  } catch { /* the look stays as drawn */ }
};

window.drawLook = function (s, keep) {
  // Increase contrast: left to the system, it shows what the system asks
  // for, and either choice is the user's from then on (usrname1833)
  $("#contrastSegs").title = t("Darker text, clearer edges and selection, as with the system's Increase Contrast");
  $("#contrastSegs").replaceChildren(segsOO(s.contrast === "more" || (!s.contrast && matchMedia("(prefers-contrast: more)").matches), (v) => savePrefs({ ...keep, contrast: v ? "more" : "normal" })));
  $("#colorblindSegs").title = t("Colorblind-safe chart colors, and each allowance window's line in a dash of its own");
  $("#colorblindSegs").replaceChildren(segsOO(s.colorblind, (v) => savePrefs({ ...keep, colorblind: v })));
  $("#reduceMotionSegs").title = t("Animations stand still, as with the system's Reduce Motion, so MegaPie keeps the computer less busy");
  $("#reduceMotionSegs").replaceChildren(segsOO(s.reduceMotion, (v) => savePrefs({ ...keep, reduceMotion: v })));
  $("#birdSegs").title = t("MegaPie's bird hops on what is still loading; Off keeps it away, and MegaPie stops looking for it");
  $("#birdSegs").replaceChildren(segsOO(!s.noBird, (v) => savePrefs({ ...keep, noBird: !v })));
};
