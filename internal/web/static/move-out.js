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
  let busy = 0, stale = false;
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
  document.addEventListener("readings:saved", function () {
    if (busy) return;
    if (preview.requestSubmit) preview.requestSubmit(); else preview.submit();
  });
  update();
})();
