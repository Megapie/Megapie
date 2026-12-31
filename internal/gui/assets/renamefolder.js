// Settings › About › Config folder › Migrate…: what a setup from magpie
// still has under that name gets MegaPie's (oldname): folders, agents'
// configs and their sessions. As a move to another disk (autobackup.js),
// MegaPie restarts to make it, then says what it moved (movedNotice).
// As the app opens it is asked once a run (state.migrate).
window.renameFolderAsk = async function (opening) {
  let d;
  try { d = await api("datafolder"); } catch (e) { statusErr(e); return; }
  const r = d.rename;
  if (opening) api("datafolder/offered", {}).catch(statusErr);
  if (!r) { if (!opening) loadSettings(); return; } // renamed since the page was drawn
  const ed = el("div", "editor restore-ask rename-folder-ask");
  const head = el("div", "ehead");
  head.append(el("b", "", t("Migrate to MegaPie?")));
  ed.append(head);
  if (r.from?.length) {
    ed.append(...r.from.map((f, i) => el("p", "lib-confirm rename-folder-path", f + " → " + r.to[i])));
    ed.append(el("p", "lib-confirm", t("Settings, providers, sign-ins, plugins and environment come along. The old paths stay as links, so agents and magpie plugins keep working.")));
    ed.append(el("p", "lib-confirm", t("MegaPie doesn't have these, so they are off here already and aren't migrated: masking, client certificates, disabled models, groups with rules, providers from seven relay presets, and choosing by price or speed (such a group goes in order). Each file as it was stays beside the new one (*.before-megapie).")));
    if (r.recordings) ed.append(el("p", "lib-confirm", t("Conversations Magpie recorded stay in the config folder, under gateway-conversations: MegaPie doesn't show or delete them.")));
  }
  if (r.agents) ed.append(el("p", "lib-confirm", t("The agents you connected and their old sessions change from magpie to megapie. Quit open agents first; one in use is migrated when MegaPie next starts.")));
  ed.append(el("p", "lib-confirm", t("MegaPie restarts to do it.")));
  const said = el("p", "lib-confirm rename-folder-said", "");
  const err = el("p", "editor-error", r.error ? t("The last migration wasn't made: {error}", { error: r.error }) : "");
  const waits = (v) => { said.textContent = !v.rename?.pending ? "" : v.other ? t("Another MegaPie serves the gateway (megapie serve): stop it, then open MegaPie again to migrate") : t("Migrates when MegaPie starts again"); };
  waits(d);
  const bar = el("div", "bar");
  const go = el("button", "text primary", t("Migrate"));
  go.onclick = async (e) => {
    e.stopPropagation();
    go.disabled = true;
    go.classList.add("busy");
    err.textContent = "";
    try {
      const x = await api("datafolder/rename", {});
      if (x.restart) { go.textContent = t("Restarting…"); return; }
      go.classList.remove("busy");
      waits(x.view);
    } catch (x) {
      go.disabled = false;
      go.classList.remove("busy");
      err.textContent = x.message;
    }
  };
  const cancel = el("button", "text", t(opening ? "Not now" : "Cancel"));
  cancel.onclick = async (e) => {
    e.stopPropagation();
    if (said.textContent) { try { await api("datafolder/cancel", {}); } catch (x) { err.textContent = x.message; return; } }
    closeConfirmAsk();
  };
  bar.append(el("span", "grow"), cancel, go);
  ed.append(said, err, bar);
  confirmAsk = ed;
  openModal(ed);
  $("#modal").classList.add("lib");
  cancel.focus(NO_SCROLL);
};

// what was migrated, said once in the app (state.moved)
window.movedNotice = function (m) {
  const ed = el("div", "editor restore-ask moved-notice");
  const head = el("div", "ehead");
  head.append(el("b", "", m.error ? t("Some of it wasn't migrated") : t("Migrated to MegaPie")));
  ed.append(head);
  const line = (name, text) => {
    const p = el("p", "lib-confirm");
    p.append(el("b", "", name), " ", text);
    ed.append(p);
  };
  if (m.folders?.length) line(t("Folders"), m.folders.join(", "));
  if (m.agents?.length) line(t("Agents"), m.agents.join(", "));
  if (m.sessions) line(t("Sessions"), String(m.sessions));
  const left = [...(m.waiting || []), ...(m.left ? [m.left === 1 ? t("1 session") : t("{n} sessions", { n: m.left })] : [])];
  if (left.length) line(t("In use, migrated when MegaPie next starts:"), left.join(", "));
  if (m.error) ed.append(el("p", "editor-error", m.error));
  const bar = el("div", "bar"), ok = el("button", "text primary", t("OK"));
  ok.onclick = (e) => { cancelAsk(e); api("datafolder/seen", {}).catch(statusErr); };
  bar.append(el("span", "grow"), ok);
  ed.append(bar);
  confirmAsk = ed;
  openModal(ed);
  $("#modal").classList.add("lib");
  ok.focus(NO_SCROLL);
};
