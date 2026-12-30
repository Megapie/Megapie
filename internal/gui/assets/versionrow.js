const parts = (r) => {
  const val = r.querySelector(".val");
  const dim = () => { for (const b of val.querySelectorAll("button")) { b.disabled = true; b.classList.add("busy"); } };
  return { val, sub: r.querySelector(".who .sub"), dim };
};

// restartSelf asks for the restart, and says in the row what came of it.
// Desktop restarts open a fresh browser address. Only a shared page
// keeps its address across runs and can poll it for a restart.
window.restartSelf = async function (r, u) {
  const { val, sub, dim } = parts(r);
  dim();
  try {
    await api("restart", installFrom());
  } catch (e) {
    if (!r.isConnected) return;
    sub.textContent = t("Couldn't restart MegaPie") + (e.message ? " · " + e.message : "");
    sub.classList.add("wraps");
    for (const b of val.querySelectorAll("button")) { b.disabled = false; b.classList.remove("busy"); }
    return;
  }
  sub.textContent = t("Restarting…");
  if (desktop || !u.run) return;
  for (let i = 0; i < 180; i++) {
    await new Promise((res) => setTimeout(res, 1000));
    const n = await fetch("api/update").then((x) => (x.ok ? x.json() : null)).catch(() => null);
    if (n && n.run && n.run !== u.run) return location.reload();
  }
};
