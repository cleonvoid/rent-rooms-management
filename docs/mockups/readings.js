// Mock-up behaviour for readings.html (C-05-002). Nothing is sent anywhere: "saving" is a timer, the device copy is localStorage.
(function () {
  "use strict";

  const messages = {
    en: {
      "app.name": "Rent Rooms", "lang.switch": "Tiếng Việt", "lang.switch_aria": "Switch to Vietnamese (Tiếng Việt)",
      "nav.home": "Home", "home.buildings": "Buildings",
      "readings.home_title": "Meter readings", "readings.home_missing_before": "", "readings.home_missing_after": "rooms still missing readings for",
      "readings.home_done": "All readings are in for", "readings.home_none": "No room needs readings for", "readings.home_link": "Enter readings",
      "readings.title": "Readings for", "readings.months": "Months", "readings.first_month": "No earlier month",
      "readings.storage_blocked": "This browser won't keep numbers on the device. Unsaved numbers last only while this page stays open. Saving still works.",
      "readings.left_before": "", "readings.left_after": "rooms still missing readings", left_after_one: "room still missing readings", now_plain: "Reading now", cleared: "Number cleared", swap_link: "Meter replaced?",
      "readings.how": "Type a number, then press “Next” on the keyboard: electricity, then water, then the next room. Each box saves when you move on.",
      "zalo.eyebrow": "For timing (not an app screen)", "zalo.title": "Renters' messages with their numbers",
      "zalo.how": "Read each message and enter the numbers, once on paper and once on the readings screen. Messages arrive out of room order; one corrects a number.",
      electricity: "Electricity (kWh)", water: "Water (m³)", rep: "Receives the bill", previous: "Last", all_in: "All in", now_new: "New meter's reading now",
      pending_one: "1 number not saved yet. It is kept on this device and saves when the signal is back.",
      pending: "%n numbers not saved yet. They are kept on this device and save when the signal is back.",
      conflicts_one: "1 number needs your choice: another device saved a different one ↓",
      conflicts: "%n numbers need your choice: another device saved different ones ↓", at_move_in: "at move-in",
      water_per_person: "Water is charged per person: no meter to read.",
      read_only: "Moved out and settled on paper on 10/01/2027. These numbers can't be changed.",
      start_label: "Meter reading on 01/01/2027 (water metered from this month)",
      start_prev: "Starts this month",
      saving: "Saving…", saved: "Saved", unsaved: "Not saved yet",
      used: "Used",
      below: "Lower than last month (%p). Fix the number, or record a new meter if it was replaced.",
      high: "Used %u, more than twice last month (%l). Check the number, or keep it.",
      keep: "Yes, keep this number", swap: "New meter fitted", swap_cancel: "Not a new meter",
      old_final: "Old meter's last reading", new_start: "New meter's first reading",
      swap_incomplete: "Enter both meter numbers to bill this month.",
      conflict: "Another device just saved %s. This one has %y. Which do you keep?", keep_mine: "Keep %y", use_saved: "Use %s",
      kept: "Accepted"
    }
  };
  // Vietnamese: the page's own text, plus the strings the script writes.
  messages.vi = {
    electricity: "Điện (kWh)", water: "Nước (m³)", rep: "Nhận phiếu", previous: "Số cũ", now_plain: "Số hôm nay", cleared: "Đã xóa số", swap_link: "Đã thay đồng hồ?", all_in: "Đủ số", now_new: "Số đồng hồ mới hôm nay",
    pending: "%n số chưa lưu. Số vẫn giữ trên máy, có sóng sẽ tự lưu.",
    conflicts: "%n số cần chọn: máy khác đã ghi số khác ↓", at_move_in: "lúc vào ở",
    water_per_person: "Nước tính theo người: không có đồng hồ để ghi.",
    read_only: "Đã trả phòng và tính theo sổ ngày 10/01/2027. Không sửa được số của phòng này.",
    start_label: "Số đồng hồ ngày 01/01/2027 (nước tính theo đồng hồ từ tháng này)",
    start_prev: "Bắt đầu từ tháng này",
    saving: "Đang lưu…", saved: "Đã lưu", unsaved: "Chưa lưu",
    used: "Dùng",
    below: "Thấp hơn số cũ (%p). Sửa lại số, hoặc ghi đồng hồ mới nếu đã thay.",
    high: "Dùng %u, hơn gấp đôi tháng trước (%l). Kiểm tra lại số, hoặc giữ số này.",
    keep: "Đúng, giữ số này", swap: "Thay đồng hồ mới", swap_cancel: "Không phải đồng hồ mới",
    old_final: "Số cuối của đồng hồ cũ", new_start: "Số đầu của đồng hồ mới",
    swap_incomplete: "Nhập đủ hai số đồng hồ thì mới tính tiền tháng này được.",
    conflict: "Máy khác vừa ghi %s. Máy này đang có %y. Giữ số nào?", keep_mine: "Giữ %y", use_saved: "Lấy %s",
    kept: "Đã xác nhận"
  };
  document.querySelectorAll("[data-i18n]").forEach(function (el) { messages.vi[el.dataset.i18n] = el.textContent; });
  messages.vi["lang.switch_aria"] = "Chuyển sang tiếng Anh (English)";
  messages.vi["lang.switch"] = "English";

  // Invented rooms for 01/2027. e/w: previous reading (null: no meter), el/wl: last month's usage, done: saved before today.
  const rooms = [
    { id: "P101", rep: "Nguyễn Thị Thử", e: 1200, el: 60, w: 230, wl: 8 },
    { id: "P102", rep: "Trần Văn Mẫu", e: 2345, el: 70, w: 412, wl: 9 },
    { id: "P103", rep: "Lê Thị Ví Dụ", e: 875, el: 45, w: null },
    { id: "P104", rep: "Phạm Văn Thử", e: 3010, el: 80, w: 98, wl: 6, done: { e: 3092, w: 104 } },
    { id: "P105", rep: "Hoàng Thị Mẫu", e: 1560, el: 50, w: 300, wl: 8 },
    { id: "P201", rep: "Võ Văn Ví Dụ", e: 4120, el: 55, w: 155, wl: 7 },
    { id: "P202", rep: "Đặng Thị Thử", e: 640, el: 40, w: null },
    { id: "P203", rep: "Bùi Văn Mẫu", e: 3080, el: 50, w: 82, wl: 6 },
    { id: "P204", rep: "Đỗ Thị Ví Dụ", e: 1720, el: 60, w: 210, wl: 7, readOnly: true },
    { id: "P205", rep: "Ngô Văn Thử", e: 1980, el: 55, w: 510, wl: 8 },
    { id: "P301", rep: "Dương Thị Mẫu", e: 500, el: 0, w: 120, wl: 0, moveIn: "15/01" },
    { id: "P302", rep: "Lý Văn Ví Dụ", e: 2200, el: 65, w: null, wl: 0, waterStart: true }
  ];

  const params = new URLSearchParams(window.location.search);
  let state = params.get("state") || "list";
  let lang = params.get("lang") === "en" ? "en" : "vi";
  let offline = params.get("demo") === "offline";
  let storageBlocked = params.get("demo") === "storage";
  if (params.get("shot") === "1") { document.body.classList.remove("mockup-shell"); document.body.classList.add("shot-mode"); }
  if (params.get("text") === "200") document.documentElement.style.fontSize = "200%";

  const KEY = "mockup-readings-v1";
  let store = {};
  try { store = JSON.parse(localStorage.getItem(KEY) || "{}"); } catch (e) { store = {}; }
  function persist() { if (!storageBlocked) try { localStorage.setItem(KEY, JSON.stringify(store)); } catch (e) { /* the warning covers it */ } }

  // A screenshot demo fills a few cells.
  const demo = params.get("demo");
  if (demo) {
    store = {};
    if (demo === "warnings") {
      store["P101-e"] = { v: "1150", st: "saved" };
      store["P203-e"] = { v: "3250", st: "saved" };
      store["P102-e"] = { v: "40", st: "saved", swap: true, old: "2410", ns: "" };
    }
    if (demo === "conflict") store["P101-e"] = { v: "1280", st: "unsaved", conflict: "1250" };
    if (demo === "offline") { store["P101-e"] = { v: "1280", st: "unsaved" }; store["P101-w"] = { v: "238", st: "unsaved" }; }
  }

  function t(k) { return (messages[lang] && messages[lang][k] !== undefined) ? messages[lang][k] : messages.vi[k]; }
  function group(n) { return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, "."); }
  function parse(s) { s = String(s).trim(); return /^(\d{1,3}(\.\d{3})+|\d+)$/.test(s) ? Number(s.replace(/\./g, "")) : null; }

  // Rows with a missing value first, then by room name: computed once per load, never while she types (FR-1).
  function missing(r) {
    if (r.readOnly) return false;
    const e = store[r.id + "-e"], w = store[r.id + "-w"];
    const eDone = e && e.v && e.st === "saved";
    const wDone = r.w === null && !r.waterStart ? true : (w && w.v && w.st === "saved" && (!r.waterStart || parse(w.start) !== null));
    return !(eDone && wDone);
  }
  rooms.forEach(function (r) {
    if (r.done) ["e", "w"].forEach(function (k) { if (!store[r.id + "-" + k]) store[r.id + "-" + k] = { v: String(r.done[k]), st: "saved" }; });
  });
  const order = rooms.slice().sort(function (a, b) { return (missing(b) - missing(a)) || a.id.localeCompare(b.id); });

  const list = document.querySelector("[data-rows]");
  const tpl = document.getElementById("cell-template");
  const cells = [];

  function buildCell(room, kind) {
    const node = tpl.content.firstElementChild.cloneNode(true);
    const id = room.id + "-" + kind;
    const input = node.querySelector("[data-input]");
    input.id = "in-" + id;
    node.querySelector("[data-label]").htmlFor = input.id;
    const c = { room: room, kind: kind, id: id, node: node, input: input };
    const s = store[id] || {};
    input.value = s.v || "";
    if (room.readOnly) { input.disabled = true; input.value = group(kind === "e" ? room.e + 58 : room.w + 7); }
    if (kind === "w" && room.waterStart) {
      node.querySelector("[data-start-field]").hidden = false;
      const si = node.querySelector("[data-start-input]");
      si.id = "start-" + id;
      node.querySelector("[data-start-label]").htmlFor = si.id;
      si.value = s.start || "";
      si.addEventListener("input", function () { const st = store[id] = store[id] || {}; st.start = si.value; st.st = "unsaved"; persist(); paint(c); });
      si.addEventListener("change", function () { save(c); });
      c.start = si;
    }
    input.addEventListener("input", function () {
      const st = store[id] = store[id] || {};
      st.v = input.value; st.st = "unsaved"; delete st.accepted;
      persist(); paint(c);
    });
    input.addEventListener("change", function () { save(c); });
    ["old", "new"].forEach(function (f) {
      const el = node.querySelector("[data-" + f + "]");
      el.id = f + "-" + id;
      node.querySelector("[data-" + f + "-label]").htmlFor = el.id;
      el.value = s[f === "old" ? "old" : "ns"] || "";
      el.addEventListener("input", function () { (store[id] = store[id] || {})[f === "old" ? "old" : "ns"] = el.value; store[id].st = "unsaved"; persist(); paint(c); });
      el.addEventListener("change", function () { save(c); });
    });
    cells.push(c);
    return node;
  }

  function render_rows() {
    list.textContent = "";
    cells.length = 0;
    order.forEach(function (room) {
      const li = document.createElement("li");
      li.className = "reading-row" + (room.readOnly ? " is-read-only" : "");
      const head = document.createElement("div");
      head.className = "reading-row-head";
      head.innerHTML = '<h2 class="reading-room"></h2><p class="reading-rep"></p><p class="status status-on reading-all-in" data-all-in hidden><svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="m5 12.5 4.5 4.5L19 7.5"></path></svg><span data-t="all_in"></span></p>';
      li.dataset.room = room.id;
      head.querySelector("h2").textContent = room.id;
      head.querySelector("p").innerHTML = '<span data-t="rep"></span>: <span></span>';
      head.querySelector("p span:last-child").textContent = room.rep;
      li.appendChild(head);
      if (room.readOnly) {
        const p = document.createElement("p");
        p.className = "status status-off reading-ro";
        p.innerHTML = '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="5" y="11" width="14" height="10" rx="2"></rect><path d="M8 11V7a4 4 0 0 1 8 0v4"></path></svg><span data-t="read_only"></span>';
        li.appendChild(p);
      }
      const grid = document.createElement("div");
      grid.className = "reading-cells";
      grid.appendChild(buildCell(room, "e"));
      if (room.w !== null || room.waterStart) grid.appendChild(buildCell(room, "w"));
      else {
        const p = document.createElement("p");
        p.className = "reading-none";
        p.innerHTML = '<span data-t="water_per_person"></span>';
        grid.appendChild(p);
      }
      li.appendChild(grid);
      list.appendChild(li);
    });
    // "Next" on the keyboard: electricity → water → next room (FR-1, ux.md §3).
    const seq = Array.from(list.querySelectorAll("input:not([disabled])"));
    seq.forEach(function (el, i) {
      el.addEventListener("keydown", function (e) {
        if (e.key !== "Enter") return;
        e.preventDefault();
        const next = seq.slice(i + 1).find(function (n) { return n.offsetParent !== null; });
        if (next) next.focus(); else el.blur();
      });
    });
  }

  function usage(c) {
    const s = store[c.id] || {};
    const v = parse(s.v);
    const prev = c.kind === "e" ? c.room.e : (c.room.waterStart ? parse(s.start) : c.room.w);
    if (v === null || prev === null) return null;
    if (s.swap) {
      const o = parse(s.old), n = parse(s.ns);
      if (o === null || n === null) return { incomplete: true };
      if (o < prev || v < n) return { below: true, prev: prev };
      return { use: (o - prev) + (v - n) };
    }
    if (v < prev) return { below: true, prev: prev };
    return { use: v - prev };
  }

  function paint(c) {
    const s = store[c.id] || {};
    const room = c.room, kind = c.kind;
    c.node.querySelector("[data-label]").textContent = t(kind === "e" ? "electricity" : "water");
    const prevEl = c.node.querySelector("[data-prev]");
    if (kind === "w" && room.waterStart) prevEl.textContent = t("start_prev");
    else if (room.moveIn) prevEl.textContent = t("previous") + ": " + group(kind === "e" ? room.e : room.w) + " (" + t("at_move_in") + " " + room.moveIn + ")";
    else prevEl.textContent = t("previous") + ": " + group(kind === "e" ? room.e : room.w); // M−1: no month shown (SPEC-05 §3 Screens)
    const nowLabel = c.node.querySelector("[data-now-label]");
    nowLabel.hidden = !(s.swap || c.start);
    nowLabel.htmlFor = c.input.id;
    nowLabel.textContent = t(s.swap ? "now_new" : "now_plain");
    if (c.start) c.node.querySelector("[data-start-label]").textContent = t("start_label");
    c.node.querySelector("[data-old-label]").textContent = t("old_final");
    c.node.querySelector("[data-new-label]").textContent = t("new_start");
    c.input.setAttribute("aria-label", room.id + " " + t(kind === "e" ? "electricity" : "water"));

    const stEl = c.node.querySelector("[data-state]");
    const icons = {
      saving: '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M21 12a9 9 0 1 1-3-6.7"></path></svg>',
      saved: '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="m5 12.5 4.5 4.5L19 7.5"></path></svg>',
      unsaved: '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9.5"></circle><path d="M12 7v5l3 2"></path></svg>'
    };
    let text = "";
    if (!room.readOnly && s.st && (s.v || s.st === "saved" || s.start)) {
      text = s.st === "saved" && !s.v ? t("cleared") : t(s.st); // the page line explains why (offline, conflict)
      if (s.st === "saved" && s.accepted) text += " · " + t("kept");
      const u = usage(c);
      if (s.st === "saved" && u && u.use !== undefined) text += " · " + t("used") + " " + group(u.use);
      stEl.innerHTML = icons[s.st] + "<span></span>";
      stEl.querySelector("span").textContent = text;
      stEl.className = "reading-state state-" + s.st;
    } else { stEl.textContent = ""; stEl.className = "reading-state"; }

    // Warnings on the row (FR-5, FR-7), shown once the cell is saved.
    const warn = c.node.querySelector("[data-warn]");
    const swap = c.node.querySelector("[data-swap]");
    swap.hidden = !s.swap;
    warn.hidden = true;
    warn.textContent = "";
    const u = usage(c);
    const last = kind === "e" ? room.el : room.wl;
    if (!room.readOnly && s.st === "saved" && u) {
      let msg = "", actions = [];
      if (u.incomplete) msg = t("swap_incomplete");
      else if (u.below) { msg = t("below").replace("%p", group(u.prev)); actions.push(s.swap ? "swap_cancel" : "swap"); }
      else if (s.swap) actions.push("swap_cancel");
      if (u.incomplete) actions.push("swap_cancel");
      else if (last > 0 && u.use > 2 * last && !s.accepted) { msg = t("high").replace("%u", group(u.use)).replace("%l", group(last)); actions.push("keep", "swap"); }
      if (msg || actions.length) {
        warn.hidden = false;
        if (msg) {
          const p = document.createElement("div");
          p.className = "alert alert-warn";
          p.setAttribute("role", "note");
          p.innerHTML = '<svg class="alert-icon" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z"></path><path d="M12 9v4"></path><path d="M12 17h.01"></path></svg><p></p>';
          p.querySelector("p").textContent = msg;
          warn.appendChild(p);
        }
        const row = document.createElement("div");
        row.className = "reading-actions";
        actions.forEach(function (a) {
          const b = document.createElement("button");
          b.type = "button";
          b.className = "btn btn-secondary btn-small";
          b.textContent = t(a);
          b.addEventListener("click", function () {
            if (a === "keep") { s.accepted = true; store[c.id] = s; save(c); return; }
            if (a === "swap") { s.swap = true; s.st = "unsaved"; }
            if (a === "swap_cancel") { s.swap = false; delete s.old; delete s.ns; c.node.querySelector("[data-old]").value = ""; c.node.querySelector("[data-new]").value = ""; save(c); }
            store[c.id] = s; persist(); paint(c);
            if (a === "swap") c.node.querySelector("[data-old]").focus();
          });
          row.appendChild(b);
        });
        if (actions.length) warn.appendChild(row);
      }
    }

    if (!room.readOnly && !s.swap && warn.hidden && s.v) { // once she has typed a number, so empty rows stay short
      const b = document.createElement("button");
      b.type = "button";
      b.className = "reading-swap-link";
      b.textContent = t("swap_link");
      b.addEventListener("click", function () { s.swap = true; s.st = "unsaved"; store[c.id] = s; persist(); paint(c); c.node.querySelector("[data-old]").focus(); });
      warn.hidden = false;
      warn.appendChild(b);
    }

    // Another device saved a different number (FR-9): show both, keep hers, neither wins until she picks.
    const box = c.node.querySelector("[data-conflict]");
    box.hidden = !s.conflict;
    box.textContent = "";
    if (s.conflict) {
      const p = document.createElement("p");
      p.textContent = t("conflict").replace("%s", group(s.conflict)).replace("%y", group(parse(s.v) ?? s.v));
      box.appendChild(p);
      const row = document.createElement("div");
      row.className = "reading-actions";
      [["keep_mine", s.v], ["use_saved", s.conflict]].forEach(function (pair) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn btn-secondary btn-small";
        b.textContent = t(pair[0]).replace("%y", group(parse(s.v) ?? s.v)).replace("%s", group(s.conflict));
        b.addEventListener("click", function () { s.v = pair[1]; c.input.value = pair[1]; delete s.conflict; store[c.id] = s; save(c); });
        row.appendChild(b);
      });
      box.appendChild(row);
    }
  }

  function save(c) {
    const s = store[c.id];
    if (!s || s.conflict) { paint(c); return; }
    if (offline) { s.st = "unsaved"; persist(); paint(c); updateLeft(); return; }
    s.st = "saving"; paint(c);
    setTimeout(function () { if (s.st === "saving" && !offline) { s.st = "saved"; persist(); paint(c); updateLeft(); } }, 700);
  }

  function updateLeft() {
    const left = rooms.filter(missing).length;
    document.querySelector("[data-left]").textContent = left;
    if (lang === "en") document.querySelector("[data-i18n='readings.left_after']").textContent = t(left === 1 ? "left_after_one" : "readings.left_after");
    const plural = function (k, n) { return (n === 1 && messages[lang][k + "_one"] ? t(k + "_one") : t(k)).replace("%n", n); };
    const waiting = cells.filter(function (c) { const s = store[c.id]; return s && s.v && s.st !== "saved" && !s.conflict; }).length;
    const torn = cells.filter(function (c) { const s = store[c.id]; return s && s.conflict; });
    const p = document.querySelector("[data-pending]");
    p.hidden = waiting === 0;
    p.textContent = plural("pending", waiting);
    const q = document.querySelector("[data-conflicts]");
    q.hidden = torn.length === 0;
    q.querySelector("a").textContent = plural("conflicts", torn.length);
    q.querySelector("a").onclick = function (e) { e.preventDefault(); torn[0].node.scrollIntoView({ block: "center" }); torn[0].node.querySelector("[data-conflict] button").focus(); };
    document.querySelectorAll("[data-all-in]").forEach(function (el) {
      const r = rooms.find(function (x) { return x.id === el.closest("[data-room]").dataset.room; });
      el.hidden = r.readOnly || missing(r);
    });
  }

  function render() {
    const dict = lang === "en" ? messages.en : messages.vi;
    document.documentElement.lang = lang;
    document.querySelectorAll("[data-i18n]").forEach(function (el) {
      const k = el.getAttribute("data-i18n");
      if (dict[k] !== undefined) el.textContent = dict[k];
    });
    document.querySelectorAll("[data-t]").forEach(function (el) { el.textContent = t(el.dataset.t); });
    document.querySelectorAll("[data-show-in]").forEach(function (el) {
      el.hidden = !el.getAttribute("data-show-in").split(" ").includes(state);
    });
    document.querySelector("[data-storage-alert]").hidden = !storageBlocked;
    cells.forEach(paint);
    updateLeft();
    const other = lang === "vi" ? "en" : "vi";
    document.querySelectorAll("[data-lang-input]").forEach(function (i) { i.value = other; });
    document.querySelectorAll("[data-lang-btn]").forEach(function (b) { b.setAttribute("aria-label", dict["lang.switch_aria"]); });
    document.querySelectorAll("[data-lang-switch-label]").forEach(function (el) { el.setAttribute("lang", other); });
    document.querySelectorAll("[data-pick-state]").forEach(function (b) { b.setAttribute("aria-pressed", b.dataset.pickState === state ? "true" : "false"); });
    document.querySelector("[data-toggle=offline]").setAttribute("aria-pressed", String(offline));
    document.querySelector("[data-toggle=storage]").setAttribute("aria-pressed", String(storageBlocked));
  }

  document.querySelectorAll("[data-pick-state]").forEach(function (b) {
    b.addEventListener("click", function () { state = b.dataset.pickState; render(); window.scrollTo(0, 0); });
  });
  document.querySelectorAll("a[href^='?state=']").forEach(function (a) {
    a.addEventListener("click", function (e) { e.preventDefault(); state = new URLSearchParams(a.getAttribute("href")).get("state"); render(); window.scrollTo(0, 0); });
  });
  document.querySelector("[data-toggle=offline]").addEventListener("click", function () {
    offline = !offline;
    if (!offline) cells.forEach(function (c) { const s = store[c.id]; if (s && s.st === "unsaved" && s.v) save(c); });
    render();
  });
  document.querySelector("[data-toggle=storage]").addEventListener("click", function () { storageBlocked = !storageBlocked; render(); });
  document.querySelector("[data-action=conflict]").addEventListener("click", function () {
    const c = cells.find(function (x) { return x.id === "P101-e"; });
    const s = store[c.id] = store[c.id] || { v: c.input.value };
    s.conflict = "1250"; s.st = "unsaved"; state = "list"; render(); c.node.scrollIntoView({ block: "center" });
  });
  document.querySelector("[data-action=reset]").addEventListener("click", function () {
    store = {}; try { localStorage.removeItem(KEY); } catch (e) { /* nothing kept */ }
    window.location.search = "?state=list&lang=" + lang;
  });
  document.querySelector("[data-lang-form]").addEventListener("submit", function (e) { e.preventDefault(); lang = lang === "vi" ? "en" : "vi"; render(); });

  render_rows();
  render();
  // Numbers left unsaved when the page closed come back as "not saved yet", then save (FR-10).
  if (!demo) cells.forEach(function (c) { const s = store[c.id]; if (s && s.st !== "saved" && s.v) { s.st = "unsaved"; paint(c); setTimeout(function () { save(c); }, 900); } });

  if (params.get("check") === "1") {
    const de = document.documentElement;
    const clipped = Array.from(document.querySelectorAll("main:not([hidden]) *")).filter(function (el) {
      return el.offsetParent && el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).overflowX !== "visible";
    }).length;
    document.body.setAttribute("data-check", "sideways=" + (de.scrollWidth > de.clientWidth) + " clipped=" + clipped);
  }
})();
