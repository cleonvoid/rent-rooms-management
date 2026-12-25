// The move-out page (SPEC-10 FR-4, FR-8, C5, C6). Move out waits for a ticked box, for Recalculate after a changed date or
// deduction, and for every final reading to be saved; a saved reading recalculates. Without it the server still refuses (409).
(function () {
  "use strict";
  const form = document.querySelector("form[data-move-out]");
  const preview = document.getElementById("mo-preview");
  if (!form || !preview) return;
  const button = form.querySelector("button[type=submit]");
  const staleNote = document.querySelector("[data-stale]");
  const hard = Number(form.dataset.hard);
  let busy = 0, stale = false, due = false, pressed = 0;
  function update() {
    const boxes = Array.from(form.querySelectorAll("input[type=checkbox]"));
    button.disabled = hard > 0 || busy > 0 || stale || boxes.some(function (b) { return !b.checked; });
  }
  form.addEventListener("change", update);
  Array.from(preview.elements).forEach(function (el) {
    if (!el.name) return;
    const markStale = function () { stale = true; staleNote.hidden = false; update(); };
    el.addEventListener("input", markStale);
    el.addEventListener("change", markStale); // iOS Safari's date picker fires only change
  });
  document.addEventListener("readings:state", function (e) { busy = e.detail.busy; update(); });
  // A saved reading recalculates, which reloads the page: not under a field she is in or a button she is pressing, but after.
  function recalculate() {
    const el = document.activeElement; // the deductions stand outside their form, so ask the field for it
    if (!due || busy || pressed || (el && (el.matches("[data-cell] input") || el.form === preview))) return;
    due = false;
    if (preview.requestSubmit) preview.requestSubmit(); else preview.submit();
  }
  document.addEventListener("readings:saved", function () { due = stale = true; staleNote.hidden = false; update(); recalculate(); });
  document.addEventListener("focusout", function () { setTimeout(recalculate); }); // after the next field has the focus
  document.addEventListener("pointerdown", function () { pressed++; });
  ["pointerup", "pointercancel"].forEach(function (name) {
    document.addEventListener(name, function () { setTimeout(function () { pressed = Math.max(0, pressed - 1); recalculate(); }, 300); }); // a phone's click comes a little later
  });
  window.addEventListener("beforeunload", function () { due = false; }); // she tapped a link: don't bring her back
  update();
})();
