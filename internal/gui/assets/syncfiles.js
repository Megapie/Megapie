window.syncBar = function (ed, err, ...tools) {
  const bar = el("div", "bar");
  bar.append(...tools);
  const error = el("div", "editor-error", "");
  error.setAttribute("role", "alert");
  ed.append(error, bar);
  return (msg) => { ed.querySelector(".editor-error").textContent = msg || ""; };
};

// foldTo is taken at the click that puts a form in (e): it folds the form
// to what came of it, a line each, brought into sight unless the reader
// has scrolled since. The form is long: the first lines could be left
// under the tabs held at the top.
function foldTo(ed, e) {
  const go = scrollOnPurpose(e, 3000), v = ed.closest(".view"), at = v?.scrollTop;
  return (lines) => {
    const stays = go && v && v.scrollTop === at;
    ed.replaceChildren(...lines.map((l) => el("div", "done", l)));
    if (stays) { ed.scrollIntoView({ block: "nearest" }); arrived(v); }
  };
}

window.exportForm = function () {
  const ed = el("div", "editor sync-form");
  const p1 = input("", t("passphrase"), "password");
  const p2 = input("", t("again"), "password");
  const [keysL, keys] = tick(t("With the providers' API keys"), true);
  const [useL, use] = tick(t("With the usage history"), true);
  // sign-ins: off unless picked (qianxunji, curtinp118 on Discord)
  const [siL, si] = tick(t("With the sign-ins: subscription accounts and plugin sign-ins"), false);
  // the agents' own settings: off unless picked, never a key or magpie's own
  const [afL, af] = tick(t("With the agents' own settings: Claude Code, Codex, Pi and omp"), false);
  const what = el("div", "stack");
  what.append(keysL, useL, siL, afL);
  // moving the sign-ins a copy can't carry: this computer lets them go
  // once the file is written (EKvan on Discord)
  const [mvL, mv] = tick(t("Move the sign-ins that work on one computer at a time into the file: this computer stops using them"), false);
  mvL.classList.add("sync-move-signins");
  mvL.hidden = true;
  const passF = field(t("Passphrase"), p1, t("Needed to open the file. Subscriptions aren't in it: sign in to them on the other computer."));
  const passSay = passF[1].querySelector(".hint");
  si.onchange = () => {
    mvL.hidden = !si.checked;
    passSay.textContent = si.checked ? t("Needed to open the file. The sign-ins are in it: anyone with the file and the passphrase can use those accounts, so pick a strong one.")
      : t("Needed to open the file. Subscriptions aren't in it: sign in to them on the other computer.");
  };
  ed.append(...passF, ...field("", p2), ...field("", what), mvL);
  const go = el("button", "text primary", t("Export"));
  const cancel = el("button", "text", t("Cancel"));
  const say = syncBar(ed, "", el("span", "grow"), cancel, go);
  cancel.onclick = () => { syncOpen = ""; renderSync(); };
  go.onclick = async (e) => {
    if (!p1.value) return say(t("Pick a passphrase: the file is sealed with it"));
    if (p1.value !== p2.value) return say(t("The two passphrases differ"));
    const fold = foldTo(ed, e);
    go.classList.add("busy");
    try {
      const r = await api("backup/export", { pass: p1.value, keys: keys.checked, usage: use.checked, signIns: si.checked, moveSignIns: si.checked && mv.checked, agentFiles: af.checked });
      const lines = [t("Saved to {path}", { path: r.path })];
      if (r.signInsMoved?.length) lines.push(t("Moved into the file: the sign-ins of {names}. This computer no longer uses them. Import the file on one computer only.", { names: r.signInsMoved.join(t(", ")) }));
      // a sign-in its vendor lets one computer use stays here (#5583)
      if (r.signInsStay?.length) lines.push(t("Not in the file: the sign-ins of {names}. Each works on one computer at a time, so they stay signed in here. To take them along, export with Move the sign-ins ticked.", { names: r.signInsStay.join(t(", ")) }));
      if (r.pluginsLeft?.length) lines.push(t("Plugins added from a folder or file aren't in the backup: {names}. To use them on another computer, copy them there and add them in Plugins.", { names: r.pluginsLeft.join(t(", ")) }));
      // taken from the vendor's app here: renewed only from it, so never
      // moved (EKvan on Discord)
      if (r.signInsLocal?.length) lines.push(t("{names}: the sign-ins taken from the vendor's app on this computer renew only from that app, so they stay here. On the other computer, sign in to them in Providers › Add a provider, with the browser or with the app there.", { names: r.signInsLocal.join(t(", ")) }));
      fold(lines);
    } catch (e) {
      go.classList.remove("busy");
      say(e.message);
    }
  };
  return ed;
};

// signInsSaid: what putting a backup's sign-ins in did, as lines
window.signInsSaid = function (r) {
  const lines = [t("Sign-ins: {added} added, {updated} updated, {kept} kept as they are here", { added: r.added || 0, updated: r.updated || 0, kept: r.kept || 0 })];
  if (r.kept) lines.push(t("One kept as it is here was renewed later here, or is the account the agent itself is signed in with."));
  if (r.codex) lines.push(t("Codex is signed in with the backup's account."));
  // left on the computer the file came from: their vendor lets one
  // computer use a sign-in (#5583), so they are signed in to here
  if (r.stay?.length) lines.push(t("Not in the file: the sign-ins of {names}. Each works on one computer at a time, so they are still signed in on the computer the file was made on. To use them here, export there with Move the sign-ins ticked, or sign in to them in Providers › Add a provider.", { names: r.stay.join(t(", ")) }));
  if (r.local?.length) lines.push(t("{names}: the sign-ins taken from the vendor's app on the computer the file was made on renew only from that app, so they don't last here. Sign in to them here in Providers › Add a provider, with the browser or with the app on this computer.", { names: r.local.join(t(", ")) }));
  return lines;
};

// pluginsSaid: what putting a backup's plugins in did, as lines
window.pluginsSaid = function (r) {
  const lines = [], names = (list) => ({ names: list.join(t(", ")) });
  if (r.Plugins?.length) lines.push(t("Plugins added: {names}", names(r.Plugins)));
  for (const [spec, error] of Object.entries(r.PluginErrors || {})) lines.push(t("Couldn't add the plugin {spec}: {error}", { spec, error }));
  if (r.PluginsSkipped?.length) lines.push(t("Plugins not installed: {names}", names(r.PluginsSkipped)));
  if (r.PluginsLeft?.length) lines.push(t("Plugins added from a folder or file aren't in the backup: {names}. To use them here, copy them from the other computer and add them in Plugins.", names(r.PluginsLeft)));
  return lines;
};

// leftOutSaid: what of magpie's a backup has that MegaPie doesn't, as lines
window.leftOutSaid = function (r) {
  const names = r.LeftOut?.map((l) => l.Names ? t("{what} ({names})", { what: t(l.What), names: l.Names.join(t(", ")) }) : t(l.What)).join(t(", "));
  return names ? [t("In the backup, but MegaPie doesn't have it, so it wasn't put in: {names}", { names })] : [];
};

window.importForm = function () {
  const ed = el("div", "editor sync-form");
  let chosen = null;
  const file = el("input");
  file.type = "file";
  file.accept = ".megapie-backup,.magpie-backup";
  file.hidden = true;
  const name = el("span", "fname", t("No file chosen"));
  const pick = el("button", "text", t("Choose…"));
  pick.onclick = () => file.click();
  const choose = (f) => {
    chosen = f;
    name.textContent = f ? f.name : t("No file chosen");
    unlook();
  };
  file.onchange = () => { if (file.files[0]) choose(file.files[0]); };
  // as base64 in JSON: the app's web view drops a File sent as the body
  const read = async (f) => {
    const bytes = new Uint8Array(await f.arrayBuffer());
    let bin = "";
    for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
    return btoa(bin);
  };
  const pf = el("div", "pair");
  pf.append(name, pick, file);
  const pass = input("", t("passphrase"), "password");
  const [agentsL, agents] = tick(t("Set the agents' models too"), true);
  const [useL, use] = tick(t("Bring in the usage history too, merged with the one here"), true);
  const [siL, si] = tick(t("Bring in the sign-ins too, when the file has them"), true);
  const [afL, af] = tick(t("Bring in the agents' own settings too, when the file has them"), true);
  const what = el("div", "stack");
  what.append(agentsL, useL, siL, afL);
  // the plugins the file has that aren't here: the first Import names them
  // and stops, the next one puts the file in with those. seen is what the
  // list is of: another file or passphrase, or the file saved over since,
  // is looked at anew.
  const [plL, pl] = tick(t("Install these, not on this computer yet"), true);
  const plList = el("div", "sync-plugins");
  const plBox = el("div");
  plBox.append(plL, plList);
  const plRow = field(t("Plugins"), plBox, t("Press Import again to go on."));
  let seen = null;
  const unlook = (specs = []) => {
    seen = null;
    plList.replaceChildren(...specs.map((s) => el("div", "", s)));
    for (const e of plRow) e.hidden = !specs.length;
  };
  unlook();
  pass.addEventListener("input", () => unlook());
  ed.append(...field(t("File"), pf), ...field(t("Passphrase"), pass), ...field("", what), ...plRow);
  const go = el("button", "text primary", t("Import"));
  const cancel = el("button", "text", t("Cancel"));
  const say = syncBar(ed, "", el("span", "grow"), cancel, go);
  cancel.onclick = () => { syncOpen = ""; renderSync(); };
  go.onclick = async (e) => {
    if (!chosen) return say(t("Choose a file first"));
    const fold = foldTo(ed, e);
    say("");
    go.classList.add("busy");
    try {
      const of = chosen, by = pass.value, changed = () => of !== chosen || by !== pass.value;
      const data = await read(of).catch(() => "");
      if (changed()) return;
      if (!data) {
        // empty, gone, or saved over since it was chosen, which Chromium
        // won't read; chosen again it is
        file.value = "";
        choose(null);
        return say(t("Choose a file first"));
      }
      if (seen?.data !== data || seen.pass !== by) {
        unlook();
        const plugins = (await api("backup/look", { data, pass: by })).plugins || [];
        if (changed()) return;
        unlook(plugins);
        seen = { data, pass: by, plugins };
        if (plugins.length) return;
      }
      const r = await api("backup/import", { plugins: pl.checked ? seen.plugins : [], data, pass: by, agents: agents.checked, usage: use.checked, signIns: si.checked, agentFiles: af.checked });
      const lines = [t("Providers: {added} added, {replaced} replaced; {agents} agent settings changed", { added: r.Added, replaced: r.Replaced, agents: r.Agents })];
      if (r.NeedKey?.length) lines.push(t("Needs a key: {names}", { names: r.NeedKey.join(", ") }));
      if (r.SignIns) lines.push(...signInsSaid(r.SignIns));
      // a backup carries a subscription's settings, its sign-in only when
      // made with them
      if (r.SignIn?.length) lines.push(r.SignIns
        ? t("This backup's settings use {names}, which isn't signed in on this computer, and the backup has no sign-in for it. To use it here, sign in in Providers › Add a provider; if you don't, nothing needs doing.", { names: subNames(r.SignIn) })
        : t("This backup's settings use {names}, which isn't signed in on this computer. A backup carries settings, not sign-ins: to use it here, sign in in Providers › Add a provider; if you don't, nothing needs doing.", { names: subNames(r.SignIn) }));
      lines.push(...pluginsSaid(r), ...leftOutSaid(r));
      if (r.Usage != null) lines.push(t("Usage history: {n} calls added", { n: r.Usage }));
      const ar = r.AgentFiles, agentName = (id) => ({ claude: "Claude Code", codex: "Codex", pi: "Pi", omp: "omp" })[id] || state?.agents?.find((a) => a.id === id)?.name || id;
      const names = ar?.written?.map(agentName).join(t(", "));
      if (names) lines.push(ar.backup ? t("Agents' settings put in: {names}. The files as they were are in {path}", { names, path: ar.backup }) : t("Agents' settings put in: {names}", { names }));
      else if (ar) lines.push(t("Agents' settings: the same as here"));
      for (const p of ar?.problems || []) lines.push(t("{agent}'s settings couldn't be put in: {error}", { agent: agentName(p.agent), error: p.error }));
      fold(lines);
      refreshAfterSync();
    } catch (e) {
      say(e.message);
    } finally {
      go.classList.remove("busy");
    }
  };
  return ed;
};
