window.currencyPrefs = function currencyPrefs(s, keep) {
  const pick = segs(CURRENCIES.map(([id, name]) => [id, t(name)]), s.currency || "usd", (v) => savePrefs({ ...keep, currency: v }));
  cardDetailsPref(s, keep);
  cardColumnsPref(s, keep);
  const rate = s.fx?.rate, sub = $("#currencySub");
  sub.textContent = t("Costs on the Usage page, in the tray panel and in the CLI use this currency. Each provider’s balance stays in its original currency.");
  $("#currencySegs").replaceChildren(pick);
  sub.title = rate ? t("1 USD = {rate} CNY{when}", { rate: rate.toFixed(2), when: s.fx.at ? " · " + (s.fx.stale ? t("last fetched {when}", { when: syncWhen(s.fx.at) }) : t("fetched {when}", { when: syncWhen(s.fx.at) })) : "" }) : "";
};

const CARD_PARTS = [["pace", "Pace number"], ["whole", "Whole-window estimate"], ["cost", "Whole-window API price"], ["resets", "Resets"], ["credits", "Use credits"]];
function cardDetailsPref(s, keep) {
  const hide = s.cardHide || [], shown = CARD_PARTS.filter(([v]) => !hide.includes(v)).map(([v]) => v);
  const b = el("button", "proto pick" + (hide.length ? " set" : ""));
  b.type = "button";
  const words = shown.length === CARD_PARTS.length ? t("All") : !shown.length ? t("Reset time only")
    : shown.map((v) => t(CARD_PARTS.find(([p]) => p === v)[1])).join(" · ");
  b.append(el("span", "", words), svg(CHEV, 11, 1.6));
  b.title = words; // the whole list, where a narrow row ends it in …
  b.onclick = (e) => {
    e.stopPropagation();
    if (b.classList.contains("open")) return closeProtoMenu();
    openProtoMenu(b, CARD_PARTS.map(([v, name]) => ({ v, name, note: "" })), shown, (on) => {
      savePrefs({ ...keep, cardHide: CARD_PARTS.map(([v]) => v).filter((v) => !on.includes(v)) });
    }, "Shown on the cards");
  };
  $("#cardDetailsPick").replaceChildren(b);
}

// how many of the Usage page's cards stand side by side, in every width of
// the window (settings.CardColumns, VIDDsys39 on X)
function cardColumnsPref(s, keep) {
  const cur = s.cardColumns || 0, name = (n) => n ? String(n) : t("Automatic");
  const b = el("button", "proto pick" + (cur ? " set" : ""));
  b.type = "button";
  b.append(el("span", "", name(cur)), svg(CHEV, 11, 1.6));
  b.onclick = (e) => {
    e.stopPropagation();
    if (b.classList.contains("open")) return closeProtoMenu();
    openProtoMenu(b, [0, 1, 2, 3, 4].map((v) => ({ v, name: name(v), literalName: true, note: "" })), cur, (v) => v !== cur && savePrefs({ ...keep, cardColumns: v }), "Allowance card columns");
  };
  $("#cardColumnsPick").replaceChildren(b);
}
