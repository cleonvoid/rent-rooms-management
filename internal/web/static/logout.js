// Sign out (SPEC-05 FR-10, C-05-007): with unsaved readings of this account on the device, warn first; a second press signs
// out and clears this account's device copy. Texts come from the template.
(function () {
  "use strict";
  document.querySelectorAll("form[data-logout]").forEach(function (form) {
    const prefix = "rr-readings:" + form.dataset.logout + ":";
    let warned = false;
    form.addEventListener("submit", function (ev) {
      let keys = [];
      try {
        for (let i = 0; i < localStorage.length; i++) {
          const k = localStorage.key(i);
          if (k && k.indexOf(prefix) === 0) keys.push(k);
        }
      } catch (e) { return; } // storage blocked: nothing kept
      if (keys.length > 0 && !warned) {
        ev.preventDefault();
        warned = true;
        const box = form.querySelector("[data-logout-warn]");
        box.querySelector("p").textContent = (keys.length === 1 ? box.dataset.one : box.dataset.many).replace("%d", keys.length);
        box.hidden = false;
        return;
      }
      keys.forEach(function (k) { localStorage.removeItem(k); });
    });
  });
})();
