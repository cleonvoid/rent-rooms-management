// Share and Copy (SPEC-09 FR-4, FR-9). The buttons start hidden and show only where the browser can do them; the field and the
// text always work. A button's data-copy or data-share names the element whose value or text it uses; data-done is the
// confirmation, from the template.
(function () {
  "use strict";
  function valueOf(id) {
    const el = document.getElementById(id);
    return el ? (el.value !== undefined ? el.value : el.textContent).trim() : "";
  }
  if (navigator.clipboard && window.isSecureContext) {
    document.querySelectorAll("[data-copy]").forEach(function (btn) {
      const label = btn.textContent;
      let timer;
      btn.hidden = false;
      btn.addEventListener("click", function () {
        navigator.clipboard.writeText(valueOf(btn.dataset.copy)).then(function () {
          btn.textContent = btn.dataset.done;
          clearTimeout(timer); // a second tap restarts the wait
          timer = setTimeout(function () { btn.textContent = label; }, 2000);
        }, function () {}); // refused: she can still select the text
      });
    });
  }
  if (navigator.share) {
    document.querySelectorAll("[data-share-url]").forEach(function (btn) {
      btn.hidden = false;
      btn.addEventListener("click", function () {
        navigator.share({ url: valueOf(btn.dataset.shareUrl) }).catch(function () {}); // closed without sharing
      });
    });
  }
})();
