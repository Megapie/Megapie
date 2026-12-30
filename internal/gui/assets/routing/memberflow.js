// A routing group's own routes, drawn in its members' rows: one
// conversation's turns, from magpie to a provider and on to the account
// that takes them.

// memberTurns: where each turn of a conversation goes. nodes are the
// group's providers and seats their accounts, both in the order the gateway
// would try them (seatJSON, groups.go). An account is kept while the
// conversation stays at its provider (affine, affinity.go). A turn is
// { node, seat, limited: seats that refused it, spent: the one it left
// before asking, back: those out have recovered }.
function memberTurns(mode, nodes) {
  const ready = (n) => n.seats.filter((s) => !s.state);
  const some = nodes.some((n) => ready(n).length);
  const ways = nodes.map((node) => ({ node, seats: some ? ready(node) : node.seats })).filter((w) => w.seats.length);
  if (!ways.length) return [];
  // Quota first leaves an account nearly used up before asking it; one it
  // has no quota for, and any In order, is left once it refuses
  const leave = (way, seat) => seat.resets && way.node.mode !== "order" && mode !== "order"
    ? { spent: seat } : { limited: [{ node: way.node, seat }] };
  const turn = (way, seat, why) => ({ node: way.node, seat, limited: [], ...why });
  const turns = [];
  if (mode === "rotate") {
    const rounds = Math.min(3, Math.max(2, ...ways.map((w) => w.seats.length)));
    for (let k = 0; k < rounds; k++) for (const w of ways) {
      const n = w.seats.length;
      if (w.node.mode === "rotate") turns.push(turn(w, w.seats[k % n]));
      else turns.push(turn(w, w.seats[Math.min(k, n - 1)], k && k < n ? leave(w, w.seats[k - 1]) : null));
    }
    return turns;
  }
  const [w, next] = ways, last = w.seats.at(-1);
  turns.push(turn(w, w.seats[0]));
  if (!mode) turns.push(turn(w, w.seats[0])); // stays, for its cache
  w.seats.slice(1).forEach((s, i) => turns.push(turn(w, s, leave(w, w.seats[i]))));
  if (!next) return turns;
  const why = leave(w, last);
  turns.push(turn(next, next.seats[0], why));
  if (why.limited) turns.push(turn(w, w.seats[w.node.mode === "rotate" ? 1 % w.seats.length : 0], { back: true }));
  return turns;
}

// memberFlow draws them in box. hub is magpie; a node's row, label, took and
// out are its line's, a seat's pip its mark there, when it has one. Returns
// play(moving): without moving, only where the turns ended up.
function memberFlow(box, hub, mode, nodes) {
  const NS = "http://www.w3.org/2000/svg", GAP = 10;
  const svgOf = (cls) => {
    const s = document.createElementNS(NS, "svg");
    s.setAttribute("class", cls);
    s.setAttribute("aria-hidden", "true");
    return s;
  };
  const under = svgOf("ps-wires"), over = svgOf("ps-sky");
  box.prepend(under);
  box.append(over);
  const wire = () => {
    const p = document.createElementNS(NS, "path");
    p.setAttribute("class", "ps-wire");
    under.append(p);
    return p;
  };
  const pipsOf = (n) => n.seats.map((s) => s.pip).filter(Boolean);
  for (const n of nodes) {
    n.wire = wire();
    if (pipsOf(n).length) n.bus = wire();
  }
  const mid = (e) => {
    const r = box.getBoundingClientRect(), b = e.getBoundingClientRect();
    return { l: b.left - r.left, r: b.right - r.left, x: (b.left + b.right) / 2 - r.left, y: (b.top + b.bottom) / 2 - r.top };
  };
  function lay() {
    const r = box.getBoundingClientRect();
    if (!r.width) return;
    for (const s of [under, over]) s.setAttribute("viewBox", `0 0 ${r.width} ${r.height}`);
    const h = mid(hub), x0 = h.r + 2;
    for (const n of nodes) {
      const b = mid(n.label), x = b.l - 6, mx = (x0 + x) / 2;
      n.wire.setAttribute("d", `M${x0} ${h.y} C${mx} ${h.y} ${mx} ${b.y} ${x} ${b.y}`);
      if (!n.bus) continue;
      // on a phone the accounts are on a line of their own, with no wire
      const at = pipsOf(n).map(mid), beside = Math.abs(at[0].y - b.y) < 4;
      if (beside) n.bus.setAttribute("d", `M${b.r + GAP} ${b.y} L${Math.max(...at.map((p) => p.l))} ${b.y}`);
      else n.bus.removeAttribute("d");
    }
  }
  new ResizeObserver(lay).observe(box);

  const turns = memberTurns(mode, nodes);
  const nth = (key, ns) => t(key, { n: ns.join(document.documentElement.lang.startsWith("zh") ? "、" : ", ") });
  const clear = (...cls) => { for (const n of nodes) for (const p of pipsOf(n)) p.classList.remove(...cls); };
  function reset() {
    clear("on", "used", "limited", "spent");
    for (const n of nodes) {
      n.turns = [];
      n.refused = [];
      n.took.textContent = n.out.textContent = "";
      for (const s of n.seats) s.say?.(s.state);
    }
    lay();
  }
  function refuse({ node, seat }, i) {
    seat.pip?.classList.remove("on");
    seat.pip?.classList.add("limited");
    if (!node.refused.includes(i + 1)) node.refused.push(i + 1);
    node.out.textContent = nth("Turn {n} limited", node.refused);
  }
  function spend(seat) {
    seat.pip?.classList.remove("on");
    seat.say?.("spent");
    lay();
  }
  function take({ node, seat }, i) {
    node.turns.push(i + 1);
    node.took.textContent = nth("Turn {n}", node.turns);
    clear("on");
    seat.pip?.classList.add("used", "on");
  }

  // the turns were made up: once told, each account says how it really is
  function settle() {
    clear("limited");
    for (const n of nodes) for (const s of n.seats) s.say?.(s.state);
    lay();
  }

  let playing = 0;
  return async function play(moving) {
    const mine = ++playing;
    over.replaceChildren();
    hub.classList.remove("busy");
    reset();
    if (!moving) {
      turns.forEach((x, i) => {
        if (x.back) clear("limited");
        if (x.spent) spend(x.spent);
        for (const l of x.limited) refuse(l, i);
        take(x, i);
      });
      settle();
      return;
    }
    const live = () => mine === playing && box.isConnected;
    const dot = document.createElementNS(NS, "circle");
    dot.setAttribute("r", 4.5);
    dot.setAttribute("class", "ps-dot");
    dot.setAttribute("visibility", "hidden");
    over.append(dot);
    const run = (ms, draw) => new Promise((res) => {
      const t0 = performance.now();
      requestAnimationFrame(function step(ts) {
        if (!live()) return res();
        const k = Math.min(1, Math.max(0, (ts - t0) / ms));
        draw?.((1 - Math.cos(Math.PI * k)) / 2);
        if (k < 1) requestAnimationFrame(step); else res();
      });
    });
    let at = null, here = null; // the node the dot is at, and where
    const put = (p) => {
      here = { x: p.x, y: p.y };
      dot.setAttribute("cx", p.x);
      dot.setAttribute("cy", p.y);
      dot.removeAttribute("visibility");
    };
    const along = async (w, ms, back) => {
      const L = w.getTotalLength();
      w.classList.add("on");
      await run(ms, (e) => put(w.getPointAtLength((back ? 1 - e : e) * L)));
      w.classList.remove("on");
    };
    const glide = async (n, to, ms) => {
      const from = here;
      n.bus.classList.add("on");
      await run(ms, (e) => put({ x: from.x + (to.x - from.x) * e, y: from.y + (to.y - from.y) * e }));
      n.bus.classList.remove("on");
    };
    const goTo = async (n, seat) => {
      if (at !== n) await along(n.wire, 460);
      at = n;
      if (!seat.pip || !live()) return;
      // past the provider's name, not over it
      const to = mid(seat.pip), x = mid(n.label).r + GAP;
      if (here.x < x && x < to.x) put({ x, y: to.y });
      await glide(n, to, 340);
    };
    const home = async (n, seat) => {
      const x = mid(n.label).r + GAP;
      if (seat.pip && x < here.x) await glide(n, { x, y: here.y }, 260);
      if (live()) await along(n.wire, 340, true);
      at = null;
    };
    await run(260);
    for (let i = 0; i < turns.length && live(); i++) {
      const x = turns[i];
      dot.classList.remove("ok", "bad");
      dot.style.opacity = 1;
      hub.classList.add("busy");
      if (x.back) clear("limited");
      if (x.spent) {
        spend(x.spent);
        await run(700);
      }
      at = null;
      for (const l of x.limited) {
        await goTo(l.node, l.seat);
        if (!live()) return;
        dot.classList.add("bad");
        refuse(l, i);
        await run(420);
        if (l.node !== x.node) await home(l.node, l.seat);
        dot.classList.remove("bad");
      }
      await goTo(x.node, x.seat);
      if (!live()) return;
      take(x, i);
      dot.classList.add("ok");
      dot.style.opacity = 0;
      hub.classList.remove("busy");
      await run(260);
    }
    if (!live()) return;
    dot.remove();
    settle();
  };
}
