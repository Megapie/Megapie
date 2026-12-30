magpie.plugin("routing", (ctx) => {
  const prepare = magpie.pageAssets("routing");
  let active = false;
  function start() {
    if (active) return;
    routingPage(part);
    active = true;
  }
  async function load() {
    await prepare();
    start();
  }
  const part = {
    key: "routing",
    title: "Routing",
    html: `
    <div class="row-head page-tools"><button class="fold" type="button" id="rtFold" aria-expanded="true" aria-controls="rt"><span class="rt-livedot" aria-hidden="true"></span><span class="note rt-live" data-t>live, as the gateway decides</span></button><span class="grow"></span>
      <button class="text rt-togroups" type="button" id="rtToGroups" data-feature="groups"><span data-t>Routing groups</span> ›</button>
      </div>
    <section class="rt" id="rt"></section>
    <div class="rt-more" id="rtMore"></div>
`,
    prepare,
    open: start,
  };
  ctx.slots.add("page", part);
  ctx.slots.add("page", {
    key: "groups",
    title: "Routing groups",
    html: `<div class="rt-gpage" id="rtGroups"></div>`,
    prepare,
    open: start,
    // Try again filled the page with its markup anew: the groups go back in
    mount(main) { window.routingGroupsHome?.(main); },
  });
  for (const name of ["openRoute", "routingOpenGroup"]) {
    window[name] = async (...args) => {
      try { await load(); }
      catch (err) { statusErr(err); return null; }
      return part[name](...args);
    };
  }
  window.routingRead = async () => {
    await load();
    await part.groupsRead;
  };

  // what a call was for when it isn't a turn of the conversation, as
  // Codex names it (x-openai-subagent): its own guardian review of an
  // approval, a thread's title, memories… — each on the model Codex picks
  // for it, so a list of Luna calls under a Sol composer reads as it is.
  const knownKind = (k) => Object.hasOwn(REQUEST_KINDS, k) ? REQUEST_KINDS[k] : null;
  const kindName = (k) => knownKind(k) ? t(knownKind(k).name) : k;
  window.kindName = kindName; // the Usage page's Requests say it too (#714)
  // The catalog is generated from usage.PurposeKinds; unknown names stay literal.
  const purposeOf = (kind) => !kind ? "unmarked" : knownKind(kind)?.purpose || "kind:" + kind;
  const purposeOptions = (ids, selected) => [...new Set([...ids, ...(selected ? [selected] : [])])].sort().map((id) => {
    const kind = id.slice(5);
    return { v: id, name: id === "unmarked" ? t("Unmarked") : kindName(kind), note: id === "unmarked"
      ? t("No purpose was recorded; this may be a conversation turn or an older record.")
      : knownKind(kind) ? "" : t("Unrecognized request purpose") };
  });
  window.purposeOf = purposeOf;
  window.purposeOptions = purposeOptions;
  // ClinePass names a reply by its virtual model config
  // (vmc/cw-glm-53-fallbacks, vmc/deepseek-v4p1-flash-1017-contributor-
  // fallbacks): usage.ClineServing reads the model asked for in it, so a
  // ClinePass reply marked swapped named another model's config and is said
  // as any swap is, here and on the Usage page's Requests (leon38998 on
  // Discord, 12-03); who answered is its Upstream tag
  function swapWhy(tr) {
    return t("The vendor was asked for {sent}, but its reply says {served} answered: likely another model. The same model under a dated name or spelled otherwise isn't marked.", { sent: tr.model, served: tr.served });
  }
  window.swapWhy = swapWhy; // the Usage page's Requests say it too
  const routedWhy = (tr) => t("{sent} is a routing group of the remote MegaPie, and it routed the request to {served}: the group picking one of its models, not the vendor swapping the model.", { sent: tr.model, served: tr.served });
  window.routedWhy = routedWhy;
});
