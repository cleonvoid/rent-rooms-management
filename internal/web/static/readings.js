// The readings screen (SPEC-05 FR-9, FR-10, FR-11, ux.md §4, C-05-007). Plain JS, no dependency (DEC-3).
// The device copy, one localStorage key per account, contract, meter kind and month, holds the latest edit of a cell, the
// version it is based on and every edit id sent for it; never a name. It is written on every keystroke and removed when the
// server confirms the latest edit. A response to an earlier edit never clears or marks a newer one.
(function () {
  "use strict";
  const main = document.querySelector("main[data-month]");
  const textEl = document.getElementById("readings-text");
  if (!main || !textEl) return;
  const month = main.dataset.month;
  const prefix = "rr-readings:" + main.dataset.landlord + ":";
  const T = {}; // every user-visible text comes from the template (vi.json / en.json), as data-t-*
  Object.keys(textEl.dataset).forEach(function (k) { if (/^t[A-Z]/.test(k)) T[k[1].toLowerCase() + k.slice(2)] = textEl.dataset[k]; });
  const warnIcon = '<svg class="alert-icon" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z"></path><path d="M12 9v4"></path><path d="M12 17h.01"></path></svg>';
  const icons = {
    saving: '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M21 12a9 9 0 1 1-3-6.7"></path></svg>',
    saved: '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="m5 12.5 4.5 4.5L19 7.5"></path></svg>',
    unsaved: '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9.5"></circle><path d="M12 7v5l3 2"></path></svg>'
  };
  icons.refused = icons.unsaved;

  // ---- the device copy; in memory only when storage is blocked or full ----
  const memory = {};
  let storageOK = true;
  try { localStorage.setItem(prefix + "test", "1"); localStorage.removeItem(prefix + "test"); } catch (e) { storageOK = false; }
  function load(key) {
    if (!storageOK) return memory[key] || null;
    try { return memory[key] = JSON.parse(localStorage.getItem(key) || "null"); } catch (e) { return memory[key] || null; } // kept: storage may fill up later
  }
  function store(key, entry) {
    memory[key] = entry;
    if (storageOK) try { return localStorage.setItem(key, JSON.stringify(entry)); } catch (e) { storageOK = false; showStorage(); }
    forget(key); // never an older number than the one on screen: it would come back, and be sent, after a reload
  }
  function forget(key) { try { localStorage.removeItem(key); } catch (e) { /* nothing kept */ } }
  function drop(key) {
    delete memory[key];
    forget(key);
  }
  function showStorage() { document.querySelector("[data-storage-alert]").hidden = storageOK; }

  function uuid() {
    if (crypto.randomUUID) return crypto.randomUUID();
    const b = crypto.getRandomValues(new Uint8Array(16));
    b[6] = (b[6] & 15) | 64; b[8] = (b[8] & 63) | 128;
    const h = Array.from(b, function (x) { return x.toString(16).padStart(2, "0"); }).join("");
    return h.slice(0, 8) + "-" + h.slice(8, 12) + "-" + h.slice(12, 16) + "-" + h.slice(16, 20) + "-" + h.slice(20);
  }
  function group(n) { return n === null || n === undefined ? "" : String(n).replace(/\B(?=(\d{3})+(?!\d))/g, "."); }
  function digits(s) { return String(s || "").replace(/[.\s]/g, ""); }
  function fmt(s) { const args = Array.prototype.slice.call(arguments, 1); return s.replace(/%[sd]/g, function () { return String(args.shift()); }); }

  // ---- cells ----
  const cells = [];
  document.querySelectorAll("[data-cell]").forEach(function (node) {
    const ref = node.dataset.cell.split(" ");
    const c = {
      node: node, contract: ref[0], kind: ref[1], key: prefix + ref[0] + ":" + ref[1] + ":" + month,
      version: Number(node.dataset.version), editId: node.dataset.editId,
      input: node.querySelector("[data-input]"), start: node.querySelector("[data-start-input]"),
      old: node.querySelector("[data-old]"), neu: node.querySelector("[data-new]"),
      inflight: null, refused: null
    };
    if (c.input.disabled) return; // read only
    cells.push(c);
    [c.input, c.start, c.old, c.neu].forEach(function (el) {
      if (!el) return;
      el.addEventListener("input", function () { typed(c); });
      el.addEventListener("change", function () { send(c); });
    });
    node.addEventListener("click", function (e) {
      const b = e.target.closest("[data-action]");
      if (b) action(c, b.dataset.action, b);
    });
  });
  const byKey = {};
  cells.forEach(function (c) { byKey[c.key] = c; });

  function fields(c) {
    const swapOpen = !c.node.querySelector("[data-swap]").hidden;
    return {
      v: c.input.value, s: c.start ? c.start.value : "",
      o: swapOpen ? c.old.value : "", n: swapOpen ? c.neu.value : "", swap: swapOpen
    };
  }
  function setFields(c, e) {
    c.input.value = e.v || "";
    if (c.start) c.start.value = e.s || "";
    c.old.value = e.o || ""; c.neu.value = e.n || "";
    showSwap(c, !!e.swap || !!e.o || !!e.n);
  }
  function showSwap(c, on) {
    c.node.querySelector("[data-swap]").hidden = !on;
    const now = c.node.querySelector("[data-now-label]");
    now.hidden = !(on || (c.start && !c.start.closest("[data-start-field]").hidden));
    now.textContent = on ? T.nowNew : T.nowPlain;
  }

  // She typed: the latest values become the cell's pending edit, with no edit id until it is sent.
  function typed(c) {
    const e = load(c.key) || { base: c.version, sent: [] };
    Object.assign(e, fields(c));
    e.edit = null; delete e.a; delete e.conflict; delete e.refused; c.refused = null;
    store(c.key, e);
    paint(c, "unsaved");
    counts();
  }

  function send(c) {
    const e = load(c.key);
    if (!e || e.conflict || c.refused || signedOut) return;
    if (!e.edit) { e.edit = uuid(); e.sent.push(e.edit); store(c.key, e); }
    if (c.inflight === e.edit) return;
    c.inflight = e.edit;
    paint(c, "saving");
    const body = new URLSearchParams({
      contract: c.contract, kind: c.kind, month: month, version: String(e.base), edit_id: e.edit,
      value: e.v || "", start: e.s || "", old_final: e.swap ? e.o || "" : "", new_start: e.swap ? e.n || "" : "", accept: e.a == null ? "" : String(e.a)
    });
    let signal, timer;
    if (window.AbortSignal && AbortSignal.timeout) signal = AbortSignal.timeout(20000);
    else { const ac = new AbortController(); signal = ac.signal; timer = setTimeout(function () { ac.abort(); }, 20000); }
    const id = e.edit;
    window.fetch("/readings", { method: "POST", body: body, credentials: "same-origin", signal: signal })
      .then(function (r) { return r.json().catch(function () { return {}; }).then(function (j) { return [r.status, j]; }); })
      .then(function (res) { clearTimeout(timer); answer(c, id, res[0], res[1]); },
        function () { clearTimeout(timer); answer(c, id, 0, {}); });
  }

  // answer handles the reply to edit id; a reply to an earlier edit changes nothing (FR-9).
  function answer(c, id, status, j) {
    if (c.inflight === id) c.inflight = null;
    const e = load(c.key);
    if (!e || e.edit !== id) return;
    if (status === 401) { signedOut = true; document.querySelector("[data-signed-out]").hidden = false; paint(c, "unsaved"); counts(); return; }
    if (status === 200 && j.status === "saved") return confirmed(c, j);
    if (status === 409 && j.status === "stale") {
      if (same(e, j)) return confirmed(c, j);
      if (e.sent.indexOf(j.edit_id) >= 0) { // our own earlier edit made that version: resend the latest on it
        e.base = j.version; e.edit = null; store(c.key, e); return send(c);
      }
      e.conflict = j; store(c.key, e); paint(c, "unsaved"); counts(); return;
    }
    // Refused: never retried (FR-11). A read-only, locked or gone cell can't be saved, so the copy goes and her number stays on
    // screen with the reason; a refused typo stays on the device, marked, until she corrects it.
    if (status === 409 && (j.status === "read_only" || j.status === "locked")) {
      c.refused = T["reason" + (j.reason || "").replace(/(^|_)(.)/g, function (_, __, x) { return x.toUpperCase(); })] || T.reasonBilled;
      drop(c.key);
    } else if (status === 404) { c.refused = T.gone; drop(c.key); }
    else if (status === 422) { c.refused = T.invalid; e.refused = "invalid"; store(c.key, e); }
    paint(c, c.refused ? "refused" : "unsaved"); // a server error or lost signal keeps the number; the timer retries
    counts();
  }

  function same(e, j) {
    return digits(e.v) === (j.value == null ? "" : String(j.value)) &&
      (digits(e.s) === "" || digits(e.s) === String(j.start)) &&
      digits(e.swap ? e.o : "") === (j.old_final == null ? "" : String(j.old_final)) &&
      digits(e.swap ? e.n : "") === (j.new_start == null ? "" : String(j.new_start)) &&
      (e.a == null ? j.accepted_usage == null : j.accepted_usage === e.a);
  }

  function confirmed(c, j) {
    c.version = j.version; c.editId = j.edit_id;
    // Tell other tabs the version before the copy goes (FR-10: tabs never retry different numbers).
    store(c.key, { done: true, version: j.version, edit_id: j.edit_id, reply: j });
    drop(c.key);
    shown(c, j);
    counts();
    main.dispatchEvent(new CustomEvent("readings:saved", { bubbles: true })); // the move-out page recalculates (SPEC-10 C5)
  }

  // shown puts a confirmed reply on the cell: the state line and the warnings, from the server's numbers.
  function shown(c, j) {
    c.last = j;
    const prev = c.node.querySelector("[data-prev-start]"); // a corrected start is the cell's new "Số cũ"
    if (prev && j.start != null) prev.textContent = fmt(T.previous, group(j.start));
    paint(c, "saved");
  }

  function paint(c, state) {
    const st = c.node.querySelector("[data-state]");
    const e = load(c.key);
    let text = "";
    if (state === "saved") {
      const j = c.last;
      text = j && j.value == null ? T.cleared : T.saved;
      if (j && j.accepted_usage != null) text += " · " + T.kept;
      if (j && j.usage != null) text += " · " + fmt(T.used, group(j.usage));
    } else if (state === "refused") text = c.refused;
    else text = T[state];
    st.className = "reading-state state-" + state;
    st.innerHTML = icons[state] + "<span></span>";
    st.querySelector("span").textContent = text;
    if (state === "saved" && c.last) warnings(c, c.last);
    conflictBox(c, e && e.conflict);
  }

  function button(cls, label, act, extra) {
    const b = document.createElement("button");
    b.type = "button"; b.className = cls; b.textContent = label; b.dataset.action = act;
    if (extra) Object.assign(b.dataset, extra);
    return b;
  }
  function alertBox(text) {
    const d = document.createElement("div");
    d.className = "alert alert-warn"; d.setAttribute("role", "note");
    d.innerHTML = warnIcon + "<p></p>";
    d.querySelector("p").textContent = text;
    return d;
  }
  function warnings(c, j) {
    const box = c.node.querySelector("[data-warn]");
    if (!box) return;
    box.textContent = "";
    const w = j.warnings || [], has = function (p) { return w.indexOf(p) >= 0; };
    const swap = j.old_final != null || j.new_start != null;
    if (has("previous_missing")) box.appendChild(alertBox(T.previousMissing));
    if (has("replacement_incomplete")) box.appendChild(alertBox(T.swapIncomplete));
    if (has("below_previous")) box.appendChild(alertBox(fmt(T.below, group(j.previous))));
    if (has("high_unaccepted")) box.appendChild(alertBox(fmt(T.high, group(j.usage))));
    if (swap || has("below_previous") || has("high_unaccepted")) {
      const row = document.createElement("div");
      row.className = "reading-actions";
      if (has("high_unaccepted")) row.appendChild(button("btn btn-secondary btn-small", T.keep, "accept", { usage: j.usage }));
      row.appendChild(swap ? button("btn btn-secondary btn-small", T.swapCancel, "swap-cancel") : button("btn btn-secondary btn-small", T.swap, "swap"));
      box.appendChild(row);
    } else if (j.value != null) box.appendChild(button("reading-swap-link", T.swapLink, "swap"));
    box.hidden = !box.firstChild;
  }

  function conflictBox(c, j) {
    const box = c.node.querySelector("[data-conflict]");
    box.hidden = !j;
    box.textContent = "";
    if (!j) return;
    const mine = group(digits(c.input.value)) || "—", theirs = j.value == null ? "—" : group(j.value);
    const p = document.createElement("p");
    p.textContent = fmt(T.conflict, theirs, mine);
    box.appendChild(p);
    const row = document.createElement("div");
    row.className = "reading-actions";
    row.appendChild(button("btn btn-secondary btn-small", fmt(T.keepMine, mine), "keep-mine"));
    row.appendChild(button("btn btn-secondary btn-small", fmt(T.useSaved, theirs), "use-saved"));
    box.appendChild(row);
  }

  function action(c, act, b) {
    const e = load(c.key);
    if (act === "start-fix") {
      c.start.closest("[data-start-field]").hidden = false;
      b.remove();
      showSwap(c, !c.node.querySelector("[data-swap]").hidden); // labels the new reading under the opened start
      c.start.focus();
    } else if (act === "swap") {
      showSwap(c, true);
      c.old.focus();
    } else if (act === "swap-cancel") {
      c.old.value = ""; c.neu.value = ""; showSwap(c, false); typed(c); send(c);
    } else if (act === "accept") {
      typed(c);
      const x = load(c.key); x.a = Number(b.dataset.usage); store(c.key, x); send(c);
    } else if (act === "keep-mine" && e && e.conflict) {
      e.base = e.conflict.version; delete e.conflict; e.edit = null; store(c.key, e); send(c);
    } else if (act === "use-saved" && e && e.conflict) {
      const j = e.conflict;
      setFields(c, { v: group(j.value), s: group(j.start), o: group(j.old_final), n: group(j.new_start) });
      confirmed(c, j); // other tabs drop their conflict box and learn the version
    }
  }

  // ---- the page lines ----
  let signedOut = false;
  function counts() {
    let pending = 0, refused = 0;
    const torn = [];
    cells.forEach(function (c) {
      if (c.refused) refused++;
      const e = load(c.key);
      if (e && !e.done && !e.refused) (e.conflict ? torn.push(c) : pending++);
    });
    const plural = function (k, n) { return fmt(n === 1 ? T[k + "One"] : T[k], n); };
    const p = document.querySelector("[data-pending]");
    p.hidden = pending === 0; p.textContent = plural("pending", pending);
    const q = document.querySelector("[data-conflicts]"), a = q.querySelector("a");
    q.hidden = torn.length === 0; a.textContent = plural("conflicts", torn.length);
    a.onclick = function (ev) { ev.preventDefault(); torn[0].node.scrollIntoView({ block: "center" }); torn[0].node.querySelector("[data-conflict] button").focus(); };
    let left = 0;
    document.querySelectorAll("[data-row]").forEach(function (row) {
      const badge = row.querySelector("[data-all-in]");
      if (!badge || row.hasAttribute("data-read-only")) return;
      badge.hidden = cells.some(function (c) {
        if (c.node.closest("[data-row]") !== row) return false;
        return load(c.key) || c.input.value.trim() === "" || (c.start && c.start.value.trim() === "");
      });
      if (!badge.hidden) return;
      left++;
    });
    const count = document.querySelector("[data-left]");
    if (count) count.textContent = left ? plural("left", left) : T.done;
    main.dispatchEvent(new CustomEvent("readings:state", { bubbles: true, detail: { busy: pending + torn.length + refused } }));
  }

  // ---- retries: load, a timer, online, the page shown again ----
  function retry() {
    if (signedOut) return;
    cells.forEach(function (c) { const e = load(c.key); if (e && !e.done && !e.conflict && !e.refused) send(c); });
  }
  window.addEventListener("online", retry);
  document.addEventListener("visibilitychange", function () { if (document.visibilityState === "visible") retry(); });
  setInterval(retry, 15000);

  // Another tab wrote a cell: take its latest numbers, or its confirmation.
  window.addEventListener("storage", function (ev) {
    const c = byKey[ev.key];
    if (!c || ev.newValue === null) return;
    let e;
    try { e = JSON.parse(ev.newValue); } catch (x) { return; }
    if (e.done) { c.version = e.version; c.editId = e.edit_id; if (document.activeElement !== c.input) setFields(c, { v: group(e.reply.value), s: group(e.reply.start), o: group(e.reply.old_final), n: group(e.reply.new_start) }); shown(c, e.reply); counts(); return; }
    setFields(c, e); c.refused = e.refused ? T.invalid : null; paint(c, c.refused ? "refused" : "unsaved"); counts();
  });

  // "Next" on the keyboard: electricity → water → next room (ux.md §3).
  main.addEventListener("keydown", function (ev) {
    if (ev.key !== "Enter" || !ev.target.matches("[data-cell] input")) return; // on the move-out page, Enter in a deduction recalculates
    ev.preventDefault();
    const seq = Array.from(main.querySelectorAll("[data-cell] input:not([disabled])")).filter(function (el) { return el.offsetParent !== null; });
    const next = seq[seq.indexOf(ev.target) + 1];
    if (next) next.focus(); else ev.target.blur();
  });

  // On load, numbers left unsaved come back as "not saved yet", then save (FR-10).
  showStorage();
  cells.forEach(function (c) {
    const e = load(c.key);
    if (!e) return;
    if (e.done) { drop(c.key); return; }
    setFields(c, e);
    c.refused = e.refused ? T.invalid : null;
    paint(c, c.refused ? "refused" : "unsaved");
  });
  counts();
  retry();
})();
