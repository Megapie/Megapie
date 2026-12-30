let sharingRead = 0;
async function loadGatewaySharing() {
  const read = ++sharingRead;
  const since = prefsWrites;
  const s = await api("settings");
  if (view !== "gateway" || read !== sharingRead || !prefsSettled(since)) return;
  showGatewaySharing(s);
  renderGatewayOwn();
}

function showGatewaySharing(s) {
  prefs = state.settings = s;
  if (view !== "gateway") return;
  renderLAN(s);
  renderTunnels(s);
  renderAllow(s);
  readGatewayHTTPS().catch(statusErr);
}

// renderAllow: the addresses other computers may reach magpie from at
// all (lc on Discord: magpie in Docker on a public host), as IPs and CIDR
// ranges, under Access — a row to add one, and one row
// each to take it away. None listed lets every address in, with a gateway
// key, as before; this computer is always let in. MAGPIE_ALLOW_IPS, where
// set, is the list, shown and not edited here.
// A list that would shut out the page saving it names the address magpie
// sees the page from (Mathresearcher on Discord: which address?), and
// offers to add it to the list that was refused; behind Docker or a proxy
// that is the proxy's, not the user's computer's (gateway.peerAddr).
let allowDraft = { value: "", err: "", addr: "", tried: null };
function allowSays(m) {
  if (/is not an IP address/.test(m)) return t("Write an address as 203.0.113.7, or a range as 10.0.0.0/8 or 2001:db8::/32");
  const out = /shut out (\S+), the address/.exec(m);
  if (out) return t("That list leaves out {addr}, the address MegaPie sees this page open from: add it first, or this page can’t reach MegaPie", { addr: out[1] });
  if (/MAGPIE_ALLOW_IPS/.test(m)) return t("MAGPIE_ALLOW_IPS sets this list; change it there");
  return t(m);
}
function renderAllow(s) {
  const box = $("#allowList");
  box.replaceChildren();
  const env = s.allowIPsEnv || "";
  if (!s.lan && !s.onNetwork && !env) return;
  const list = env ? (s.allowIPsFromEnv || []) : (s.allowIPs || []);
  const d = allowDraft;
  const set = (next, done) => writingPrefs(api("settings/allowips", { ips: next }))
    .then((ns) => { prefs = state.settings = ns; d.err = d.addr = ""; d.tried = null; done?.(); renderAllow(ns); renderLAN(ns); status(t("Saved"), "ok", 1500); })
    .catch((e) => {
      d.err = allowSays(e.message);
      d.addr = /shut out (\S+), the address/.exec(e.message)?.[1] || "";
      d.tried = d.addr ? { next, done } : null;
      status(d.err, "err"); renderAllow(prefs);
    });
  const r = el("div", "row pref rule-row");
  const who = el("div", "who");
  const sub = d.err || (env ? t("Set by MAGPIE_ALLOW_IPS. Other computers reach MegaPie only from these addresses, even with a gateway key; this computer always can")
    : t("Other computers reach MegaPie only from these addresses or ranges (CIDR), even with a gateway key; this computer always can. None listed lets every address in"));
  who.append(el("div", "name", t("Allowed addresses")), el("div", "sub" + (d.err ? " err" : ""), sub));
  // the address the refusal named, added to the list that was refused in
  // one click
  if (d.err && d.addr && d.tried && !env) {
    const fix = el("button", "text allow-fix", t("Add {addr}", { addr: d.addr }));
    fix.type = "button";
    fix.title = t("Behind Docker or a reverse proxy, this is the proxy’s address, not your computer’s: adding it lets in everyone who comes through that proxy");
    const { next, done } = d.tried;
    fix.onclick = () => set([...next, d.addr], done);
    who.append(fix);
  }
  r.append(who);
  if (!env) {
    const field = input(d.value, "203.0.113.7, 10.0.0.0/8");
    field.className = "words rule-match allow-ip";
    field.setAttribute("aria-label", t("IP address or range"));
    field.autocomplete = "off";
    field.spellcheck = false;
    const add = el("button", "text", t("Add"));
    add.onclick = () => {
      d.value = field.value.trim();
      if (!d.value) return field.focus();
      set([...list, ...d.value.split(/[\s,;]+/).filter(Boolean)], () => { allowDraft = { value: "", err: "" }; });
    };
    field.oninput = () => { d.value = field.value; };
    field.onkeydown = (e) => { e.stopPropagation(); if (e.key === "Enter") add.onclick(); };
    const val = el("div", "val rule-add");
    val.append(field, add);
    r.append(val);
  }
  box.append(r);
  for (const a of list) {
    const row = el("div", "row pref allow-ip-row");
    const w = el("div", "who");
    w.append(el("div", "name", a));
    const v = el("div", "val");
    if (!env) {
      const x = el("button", "text", t("Remove"));
      x.onclick = () => set(list.filter((o) => o !== a));
      v.append(x);
    }
    row.append(w, v);
    box.append(row);
  }
}

let httpsRead = 0, httpsFolded = false;
async function readGatewayHTTPS() {
  const read = ++httpsRead;
  const h = await api("settings/https");
  if (view === "gateway" && read === httpsRead) renderHTTPS(prefs, h);
}

function httpsSays(m) {
  if (/^this page is open from another computer: trust/.test(m)) return t("This page is open from another computer: trust MegaPie from the computer it runs on");
  if (/^this page is open from another computer/.test(m)) return t("This page is open from another computer: turn HTTPS on or off from the computer MegaPie runs on");
  if (m === "the system could not prompt for permission") return t("The system could not prompt for permission");
  if (/^MegaPie doesn't know where this system keeps/.test(m)) return t("MegaPie doesn’t know where this system keeps its trusted certificates");
  if (/^a certificate but no private key/.test(m)) return t("A certificate but no private key: choose the key’s file too");
  if (/^a private key but no certificate/.test(m)) return t("A private key but no certificate: choose the certificate’s file too");
  if (/^the private key belongs to none/.test(m)) return t("The private key belongs to none of the certificates");
  if (/^the private key has a passphrase/.test(m)) return t("The private key has a passphrase: choose one without");
  if (/^no PEM certificate or key/.test(m)) return t("No PEM certificate or key in the files chosen");
  return t(m);
}
function renderHTTPS(s, h) {
  const box = $("#httpsList");
  const far = s.lan || s.onNetwork;
  const post = (what, body) => writingPrefs(api("settings/https" + what, body))
    .then((nh) => {
      httpsRead++;
      renderHTTPS(prefs, nh);
      if (!what) {
        prefs.https = nh.on;
        loadGatewaySharing().catch(statusErr);
        loadProviders().catch(statusErr);
      }
      if (nh.saved) status(t("Saved to {path}", { path: nh.saved }), "ok", 4000);
    })
    .catch((e) => { status(httpsSays(e.message), "err"); renderHTTPS(prefs, h); });
  const rows = [];
  const row = (cls, name, sub, ...tools) => {
    const r = el("div", "row pref " + cls);
    const who = el("div", "who");
    who.append(el("div", "name", name));
    if (sub) who.append(sub instanceof Node ? sub : el("div", "sub", sub));
    const val = el("div", "val");
    val.append(...tools);
    r.append(who, val);
    rows.push(r);
    return r;
  };
  const toggle = segs([["off", t("Off")], ["on", t("On")]], h.served ? "on" : "off", (v) => {
    httpsFolded = false;
    post("", { on: v === "on" });
  });
  if (h.files) for (const b of toggle.querySelectorAll("button")) b.disabled = true;
  const header = row("https-row", "HTTPS", h.files ? t("Managed by --tls-cert") : t("When enabled, other devices must use HTTPS. Local apps can still use HTTP."), toggle);
  if (h.served) {
    const fold = el("button", "text https-fold", httpsFolded ? t("Expand") : t("Collapse"));
    fold.type = "button";
    fold.setAttribute("aria-expanded", String(!httpsFolded));
    fold.onclick = () => {
      httpsFolded = !httpsFolded;
      renderHTTPS(prefs, h);
      box.querySelector(".https-fold").focus();
    };
    header.querySelector(".val").prepend(fold);
  }
  if (httpsFolded) return box.replaceChildren(...rows);
  if (h.served && far) {
    const c = h.cert;
    const until = c && new Date(c.until).toLocaleDateString(intlLang(), { year: "numeric", month: "short", day: "numeric" });
    const mine = c?.from === "imported";
    const name = h.certError || h.files ? t("Certificate") : mine ? t("Imported certificate") : t("Self-signed certificate");
    const sub = el("div", h.certError ? "sub err" : "sub wraps");
    if (h.certError) sub.textContent = t(h.certError);
    else {
      const names = c.names || [];
      const list = el("span", "", names.slice(0, 2).join(", "));
      sub.append([h.files && c.file, t("Until {date}", { date: until })].filter(Boolean).join(" · "));
      if (names.length) sub.append(" · ", list);
      if (names.length > 2) {
        const label = t("Show {n} more", { n: names.length - 2 });
        const more = el("button", "text sub-more", label);
        more.type = "button";
        more.setAttribute("aria-expanded", "false");
        more.onclick = () => {
          const expand = more.getAttribute("aria-expanded") !== "true";
          list.textContent = (expand ? names : names.slice(0, 2)).join(", ");
          more.textContent = expand ? t("Collapse") : label;
          more.setAttribute("aria-expanded", String(expand));
        };
        sub.append(" ", more);
      }
    }
    const tools = [];
    if (c?.from === "magpie") {
      const save = el("button", "text https-ca", t("Export CA"));
      save.type = "button";
      save.onclick = () => post("/ca", {});
      tools.push(save);
    }
    if (!h.files) {
      const file = el("input");
      file.type = "file";
      file.multiple = true;
      file.accept = ".pem,.crt,.cer,.key,application/x-pem-file,application/x-x509-ca-cert";
      file.hidden = true;
      file.onchange = async () => {
        const files = await Promise.all([...file.files].map((f) => f.text()));
        file.value = "";
        if (files.length) post("/import", { files });
      };
      const pick = el("button", "text", mine ? t("Replace certificate") : t("Import certificate"));
      pick.title = t("Choose the PEM certificate and private key together");
      pick.type = "button";
      pick.onclick = () => file.click();
      tools.push(file, pick);
      if (mine) {
        const x = el("button", "text", t("Use self-signed"));
        x.type = "button";
        x.onclick = async () => {
          if (await confirmRemoval(t("Imported certificate"), "This deletes the imported copy and switches to a self-signed certificate.")) post("/remove", {});
        };
        tools.push(x);
      }
    }
    row("https-cert", name, sub, ...tools);
  }
  if (h.served) {
    const tr = h.trust || {};
    row("https-trust", t("Trust on this computer"), tr.fingerprint ? el("div", "sub wraps", "SHA-256 " + tr.fingerprint) : "",
      segs([["off", t("Off")], ["on", t("On")]], tr.trusted ? "on" : "off", (v) => post("/trust", { on: v === "on" })));
  }
  box.replaceChildren(...rows);
}

// renderLAN: the gateway shared on the local network, for agents on other
// machines. Gateway keys and connection examples live together in Gateway.
let lanProtocol = "openai";
// the address picked under Share on local network is kept like Connect's
let lanWant = "";
try { lanWant = localStorage.getItem("magpie.lanAddress") || ""; } catch {}
// lanShown: the addresses the gateway is offered at beyond this computer,
// those of them for other containers on this host, and a line on them
// when magpie runs in a container, for Gateway, Connect and the key page. On a page another computer opened, the
// address its browser reaches the gateway at (pageAt) comes first, as
// here. In a container magpie finds only its own addresses, and the page
// was reached at the host's, so it is offered there. Other containers
// on the host reach it at the host's Docker bridge address, the
// container's default route (jiezhengj on Discord: other containers on a
// NAS needed http://172.17.0.1:3425), which follows, said to be theirs.
function lanShown(urls, container, bridge, shared = urls.length > 0 || !!bridge) {
  const others = bridge ? [bridge] : [];
  // shared (an address to offer, or shared with no network address listed:
  // the page's port still hands client routes to the gateway via onePort),
  // the page's own reaches the gateway too (#10974)
  const here = shared && pageAt(urls);
  if (!container) {
    const near = here ? [here, ...urls.filter((u) => u !== here)] : urls;
    return { urls: [...near, ...others.filter((u) => !near.includes(u))], others, sub: "", here };
  }
  if (here) return { urls: [here, ...others], others, here,
    sub: others.length ? t("Other devices use the address this page was opened at, and other containers on this host the host’s Docker bridge address, on the gateway’s port; MAGPIE_PUBLIC_URL sets another")
      : t("Where this page was opened; MAGPIE_PUBLIC_URL sets another") };
  if (others.length) return { urls: others, others,
    sub: t("Other containers on this host use the host’s Docker bridge address, on the gateway’s port; other devices use the host’s own, which MAGPIE_PUBLIC_URL puts here") };
  return { urls, others, sub: t("The container’s own addresses, which other devices can’t reach: set MAGPIE_PUBLIC_URL to the host’s") };
}
// pageAt: where this page's browser reaches the gateway, when another
// computer opened it (remotePage): the address of urls (the gateway's own)
// at the page's host, else the page's own address, whose port hands the
// gateway's routes to it (onePort). Behind NAT, a proxy or a container's
// published ports (KaCli on Discord) the page's own is the one known to
// reach magpie, where this computer's 127.0.0.1 or a container's 172.17…
// reaches nothing. "" on this computer.
function pageAt(urls) {
  if (!remotePage) return "";
  const host = (u) => { try { return new URL(u).hostname; } catch { return ""; } };
  return urls.find((u) => host(u) === location.hostname) || location.origin + location.pathname.replace(/\/[^/]*$/, "");
}
// gwShown: the gateway's address a page shows for clients to use:
// MAGPIE_PUBLIC_URL to other machines' browsers, else the one this
// page's browser reaches it at (pageAt), else this computer's
function gwShown(g) {
  return web && g.publicURL || gwLAN(g).here || g.url;
}
// setGw: Settings' read (/api/settings) as the gateway's (providers'),
// whose lan is true too when MAGPIE_ADDR puts it on the network
function setGw(s) {
  return { ...s, lan: !!(s.lan || s.onNetwork), url: s.gateway, container: s.lanContainer, containerHost: s.lanContainerHost };
}
// gwLAN: lanShown for the gateway's read (providers', or Settings'),
// which says whether its addresses are a container's and where other
// containers reach it
function gwLAN(g) {
  return lanShown(g?.lan && g.lanURLs || [], !!g?.container, g?.lan && g.containerHost || "", !!g?.lan);
}
// addrWho: the words every list of the gateway's addresses names one by,
// for g (providers' gateway, or Settings' read as one): this computer's,
// the one other containers on this host use, one on the internet, and
// MAGPIE_PUBLIC_URL by its kind, a private address being the local
// network's like the rest. jiezhengj on Discord: Connect called the NAS's
// 192.168.31.218 "Public address" (公网地址) and the Docker bridge's
// 172.17.0.1 "Local network", while the list above it said otherwise.
function addrWho(g, u, others = []) {
  if (u === g.url) return t("This computer");
  if (u && u === pageAt([])) return t("Where this page was opened");
  if (others.includes(u)) return t("Other containers on this host");
  if ((g.lanPublic || []).includes(u) || u === g.publicURL && g.publicKind === "internet") return t("On the internet");
  if (u === g.publicURL && g.publicKind !== "local") return t("Public address");
  return t("Local network");
}
// gwFar: where other machines reach the gateway, for the key page: other containers' address only when there is no other
function gwFar(g) {
  const { urls, others } = gwLAN(g), far = urls.filter((u) => !others.includes(u));
  return far.length ? far : urls;
}
// sharedGatewayURL: where other machines reach the gateway while it is shared.
function sharedGatewayURL(g) {
  const u = gwFar(g);
  return u[0] && (g.publicURL || (u.includes(lanWant) ? lanWant : u[0]));
}
// renderTunnels: Gateway › Service › Answer tunnels on this
// computer (ZhenZhi on Discord: a cloud agent through a Cloudflare
// Tunnel). On, a tunnel or proxy here (cloudflared, Tailscale Funnel) is
// answered with a gateway key while sharing is off; the gateway stays on
// loopback. Sharing on, or MAGPIE_ADDR on the network, answers tunnels
// already, so the row isn't drawn then.
function renderTunnels(s) {
  const list = $("#tunnelsList");
  list.replaceChildren();
  if (s.lan || s.onNetwork) return;
  const r = el("div", "row pref tunnels-row");
  const who = el("div", "who");
  who.append(el("div", "name", t("Answer tunnels on this computer (gateway key required)")));
  const val = el("div", "val");
  val.append(segs([["off", t("Off")], ["on", t("On")]], s.tunnels ? "on" : "off", (v) =>
    writingPrefs(api("settings/tunnels", { on: v === "on" })).then((ns) => { prefs = state.settings = ns; renderTunnels(ns); })
      .catch((e) => { status(t(e.message), "err"); renderTunnels(prefs); })));
  r.append(who, val);
  list.append(r);
}

function renderLAN(s) {
  const box = $("#lanList");
  box.replaceChildren();
  if (!s.lan && !s.onNetwork) return;
  const { urls, others, here } = gwLAN(setGw(s));
  if (!urls.length) return;
  const selected = [lanWant, s.publicURL].find((u) => u && urls.includes(u)) || urls[0];
  const far = new Set(s.lanPublic || []);
  const listed = (s.allowIPsEnv ? s.allowIPsFromEnv : s.allowIPs)?.length > 0;
  const warning = listed
    ? t("An internet address: only the addresses under Allowed addresses get in")
    : t("An internet address: anyone online can reach MegaPie here with a gateway key. To keep it to this network, list its range under Allowed addresses");
  function picker(base, text) {
    const button = el("button", "proto pick lan-interface");
    button.type = "button";
    button.setAttribute("aria-label", t("Address"));
    button.append(text, svg(CHEV, 11, 1.6));
    button.onclick = (e) => {
      e.stopPropagation();
      if (button.classList.contains("open")) return closeProtoMenu();
      const choices = urls.map((v) => ({
        v, name: base(v),
        note: far.has(v) ? t("On the internet") : others.includes(v) ? t("Other containers on this host") : v === here ? t("Where this page was opened") : "",
      }));
      openProtoMenu(button, choices, selected, (v) => {
        lanWant = v;
        keepPick("magpie.lanAddress", v);
        renderLAN(s);
      }, "Address", "lan-address-menu");
    };
    return button;
  }
  box.append(gatewayAddressRow(selected, lanProtocol, (v) => { lanProtocol = v; }, {
    picker: urls.length > 1 ? picker : null, warning: far.has(selected) ? warning : "",
  }));
}
