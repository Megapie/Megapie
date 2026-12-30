// addToolsFloat: the Providers page's heads stay pinned at the top of
// #view-providers on every width (app.css): the list's (#pvHead: the
// search, Select, Hide accounts, Add provider; chen on Discord) and the
// add sheet's (Back to added, the single search, Custom provider,
// Import…), so none of them scrolls away. Once something scrolls under
// one, .stuck fades in its frosted backdrop. app.js renderProviders
// imports this as the page first draws.
window.addToolsFloat = function () {
  const v = $("#view-providers");
  for (const head of v.querySelectorAll("#pvHead, #addSheet > .row-head")) {
    // where the head stands in the flow: under the last thing drawn before
    // it, else at the top of its box (the view's own scrolls)
    let p = head.previousElementSibling;
    while (p && !p.getClientRects().length) p = p.previousElementSibling;
    const box = head.parentElement, at = p ? p.getBoundingClientRect().bottom + parseFloat(getComputedStyle(p).marginBottom)
      : box.getBoundingClientRect().top + box.clientTop + parseFloat(getComputedStyle(box).paddingTop) - (box === v ? v.scrollTop : 0);
    head.classList.toggle("stuck", !v.hidden && !head.closest("[hidden]") && head.getBoundingClientRect().top - at > 2);
  }
};
$("#view-providers").addEventListener("scroll", () => addToolsFloat(), { passive: true });
addEventListener("resize", () => addToolsFloat());
// its height (--head-h) is where the Select bar holds and the room a row
// brought into view stops under
headRoom.observe($("#pvHead"));

// signInSeen: a sign-in started in the Providers add sheet, or from the same
// tiles under the list, is drawn under the last tile of its section, where a
// press of one seemed to do nothing: the press takes the reader there when it
// is cut off, with room around it for what the sign-in asks next. go:
// scrollOnPurpose of that press, e
window.signInSeen = async function (e, go, id, o) {
  const was = signing, p = startSignIn(id, false, undefined, o), v = $("#view-providers");
  if (!go) return;
  const box = () => $("#addSheet .signing, #pvBelow .signing"), cut = () => box() && cutOff(box(), v);
  const take = () => { if (cut()) box().scrollIntoView({ block: "center" }); arrived(v); };
  // one that asks something first is drawn once its script is in
  if (signing === was) await p;
  take();
  // a plugin's field comes after its first line: again when that cut it off
  // and the reader hasn't moved since
  const at = v.scrollTop;
  await p;
  if (v.scrollTop === at && cut() && scrollOnPurpose(e)) take();
};
