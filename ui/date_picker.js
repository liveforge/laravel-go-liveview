// DatePicker's browser side. The server draws the browser's own field; here
// it becomes a text box that takes what the user types, with a panel to
// pick from. The form still sends ISO: the box shows 15/12/2026 and the
// form's data carries 2026-12-15 (set as the form's data is gathered).

const MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
const DAYS = ["Mo", "Tu", "We", "Th", "Fr", "Sa", "Su"];
const pad = (n) => String(n).padStart(2, "0");
const daysIn = (y, m) => new Date(y, m, 0).getDate();
const today = () => {
  const d = new Date();
  return { y: d.getFullYear(), m: d.getMonth() + 1, d: d.getDate(), h: d.getHours(), i: d.getMinutes() };
};

const hasDate = (mode) => mode === "date" || mode === "datetime";
const hasTime = (mode) => mode === "time" || mode === "datetime";

// A value is {y, m, d, h, i}, with the parts its mode uses.
function valid(v) {
  if (v.m !== undefined && (v.m < 1 || v.m > 12)) return null;
  if (v.d !== undefined && (v.d < 1 || v.d > daysIn(v.y, v.m))) return null;
  if (v.h !== undefined && (v.h > 23 || v.i > 59)) return null;
  return v;
}

function fromISO(mode, s) {
  const t = (s || "").trim();
  let m;
  switch (mode) {
    case "date":
      m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(t);
      return m && valid({ y: +m[1], m: +m[2], d: +m[3] });
    case "datetime":
      m = /^(\d{4})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2})/.exec(t);
      return m && valid({ y: +m[1], m: +m[2], d: +m[3], h: +m[4], i: +m[5] });
    case "time":
      m = /^(\d{2}):(\d{2})/.exec(t);
      return m && valid({ h: +m[1], i: +m[2] });
    case "month":
      m = /^(\d{4})-(\d{2})$/.exec(t);
      return m && valid({ y: +m[1], m: +m[2] });
    case "year":
      m = /^(\d{4})$/.exec(t);
      return m && { y: +m[1] };
  }
  return null;
}

function toISO(mode, v) {
  const date = () => `${v.y}-${pad(v.m)}-${pad(v.d)}`;
  const time = () => `${pad(v.h)}:${pad(v.i)}`;
  switch (mode) {
    case "datetime": return `${date()}T${time()}`;
    case "time": return time();
    case "month": return `${v.y}-${pad(v.m)}`;
    case "year": return String(v.y);
  }
  return date();
}

function shown(mode, v) {
  const date = () => `${pad(v.d)}/${pad(v.m)}/${v.y}`;
  const time = () => `${pad(v.h)}:${pad(v.i)}`;
  switch (mode) {
    case "datetime": return `${date()} ${time()}`;
    case "time": return time();
    case "month": return `${MONTHS[v.m - 1]} ${v.y}`;
    case "year": return String(v.y);
  }
  return date();
}

// What the user typed: the shown form (15/12/2026, with / - or .), ISO,
// a 12-hour time (2:30 pm), or a month by name (Dec 2026).
function typed(mode, s) {
  const t = s.trim();
  if (!t) return null;
  const iso = fromISO(mode, t);
  if (iso) return iso;
  const time = (str) => {
    const m = /^(\d{1,2})(?:[:.](\d{2}))?\s*(am|pm)?$/i.exec(str.trim());
    if (!m || (!m[2] && !m[3])) return null;
    let h = +m[1];
    if (m[3]) {
      if (h < 1 || h > 12) return null;
      h = (h % 12) + (m[3].toLowerCase() === "pm" ? 12 : 0);
    }
    return valid({ h, i: m[2] ? +m[2] : 0 });
  };
  const date = (str) => {
    const m = /^(\d{1,2})[/.-](\d{1,2})[/.-](\d{4})$/.exec(str.trim());
    return m && valid({ y: +m[3], m: +m[2], d: +m[1] });
  };
  switch (mode) {
    case "date": return date(t);
    case "time": return time(t);
    case "datetime": {
      const m = /^(\S+)\s+(.+)$/.exec(t);
      const d = date(m ? m[1] : t);
      const h = m ? time(m[2]) : { h: 0, i: 0 };
      return d && h && { ...d, ...h };
    }
    case "month": {
      let m = /^(\d{1,2})[/.-](\d{4})$/.exec(t);
      if (m) return valid({ y: +m[2], m: +m[1] });
      m = /^([a-z]+)\.?\s+(\d{4})$/i.exec(t);
      const at = m ? MONTHS.findIndex((n) => n.toLowerCase().startsWith(m[1].toLowerCase().slice(0, 3))) : -1;
      return at >= 0 && m[1].length >= 3 ? { y: +m[2], m: at + 1 } : null;
    }
    case "year": return /^\d{4}$/.test(t) ? { y: +t } : null;
  }
  return null;
}

export default ({ el, props, onUpdate, onDestroy }) => {
  const mode = props.mode || "date";
  let value = fromISO(mode, el.getAttribute("value") || el.value);
  let served = props.value;

  // The box: text, showing the value the way it is typed.
  if (el.type !== "text") el.type = "text";
  el.removeAttribute("min");
  el.removeAttribute("max");
  el.removeAttribute("step");
  el.setAttribute("inputmode", mode === "month" ? "text" : "numeric");
  el.setAttribute("aria-haspopup", "dialog");
  el.setAttribute("aria-expanded", "false");
  el.setAttribute("data-picker", "");
  const show = () => {
    if (value) el.value = shown(mode, value);
    else if (fromISO(mode, el.value)) el.value = ""; // the server's ISO, unparsed above: not a value
  };
  show();

  // The ISO value: what the box holds, or what it says when that isn't a
  // value yet, for the server's validation to answer.
  const iso = () => {
    const v = typed(mode, el.value);
    return v ? toISO(mode, v) : el.value.trim();
  };
  const formdata = (ev) => {
    if (el.name && !el.disabled) ev.formData.set(el.name, iso());
  };
  const form = el.form;
  form?.addEventListener("formdata", formdata);

  const minISO = () => props.min || "";
  const maxISO = () => props.max || "";
  // Whether a unit (a day, a month, a year, a time) is outside Min..Max,
  // compared as ISO text cut to the unit's length.
  const outside = (unit) => {
    const lo = minISO(), hi = maxISO();
    if (mode === "time" || unit.length === 5 && unit[2] === ":") {
      const lt = lo.includes("T") ? "" : lo, ht = hi.includes("T") ? "" : hi;
      return (lt && unit < lt.slice(0, 5)) || (ht && unit > ht.slice(0, 5));
    }
    return (lo && unit < lo.slice(0, unit.length)) || (hi && unit > hi.slice(0, unit.length));
  };

  // The panel.
  const panel = document.createElement("div");
  panel.className = "lu-picker-panel lu-picker-panel-" + mode;
  panel.setAttribute("role", "dialog");
  panel.setAttribute("aria-label", { date: "Choose a date", datetime: "Choose a date and time", time: "Choose a time", month: "Choose a month", year: "Choose a year" }[mode]);
  // A popover: in the top layer, where no dialog or overflow clips it.
  panel.popover = "manual";
  let view = { date: "days", datetime: "days", time: "time", month: "months", year: "years" }[mode];
  let cursor; // the day, month or year the keyboard is on: {y, m, d}
  let draft;  // datetime and time: the value being built until Done

  const start = () => {
    const base = value || draft || today();
    const t = today();
    return { y: base.y ?? t.y, m: base.m ?? t.m, d: base.d ?? 1 };
  };

  const button = (cls, label, attrs = "") => `<button type="button" class="${cls}" ${attrs}>${label}</button>`;
  const chevron = (dir) => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${dir < 0 ? "M15 18l-6-6 6-6" : "M9 18l6-6-6-6"}"/></svg>`;

  function header() {
    const { y, m } = cursor;
    let caption, label;
    if (view === "days") [caption, label] = [`${MONTHS[m - 1]} ${y}`, "Choose a month"];
    else if (view === "months") [caption, label] = [String(y), "Choose a year"];
    else {
      const from = y - (y % 12);
      [caption, label] = [`${from} – ${from + 11}`, ""];
    }
    const step = { days: "month", months: "year", years: "12 years" }[view];
    return `<div class="lu-picker-head">
      ${button("lu-picker-nav", chevron(-1), `data-nav="-1" aria-label="Previous ${step}"`)}
      ${label ? button("lu-picker-caption", caption, `data-up aria-label="${caption}, ${label}"`) : `<span class="lu-picker-caption">${caption}</span>`}
      ${button("lu-picker-nav", chevron(1), `data-nav="1" aria-label="Next ${step}"`)}
    </div>`;
  }

  function days() {
    const { y, m } = cursor;
    const first = (new Date(y, m - 1, 1).getDay() + 6) % 7; // Monday first
    const now = today();
    const picked = mode === "datetime" ? draft : value;
    let cells = DAYS.map((d) => `<span class="lu-picker-weekday" aria-hidden="true">${d}</span>`).join("");
    for (let i = 0; i < first; i++) cells += `<span></span>`;
    for (let d = 1; d <= daysIn(y, m); d++) {
      const unit = `${y}-${pad(m)}-${pad(d)}`;
      const sel = picked && picked.y === y && picked.m === m && picked.d === d;
      const cls = ["lu-picker-cell", sel && "lu-picker-selected", now.y === y && now.m === m && now.d === d && "lu-picker-today"].filter(Boolean).join(" ");
      const label = new Date(y, m - 1, d).toLocaleDateString("en-GB", { weekday: "long", day: "numeric", month: "long", year: "numeric" });
      cells += button(cls, d, `data-day="${d}" aria-label="${label}" ${sel ? 'aria-pressed="true"' : ""} ${outside(unit) ? "disabled" : ""} tabindex="${d === cursor.d ? 0 : -1}"`);
    }
    return `<div class="lu-picker-grid lu-picker-days" role="group" aria-label="${MONTHS[m - 1]} ${y}">${cells}</div>`;
  }

  function months() {
    const { y } = cursor;
    const now = today();
    const picked = value;
    let cells = "";
    for (let m = 1; m <= 12; m++) {
      const sel = hasDate(mode) ? m === cursor.m : picked && picked.y === y && picked.m === m;
      const cls = ["lu-picker-cell", sel && "lu-picker-selected", now.y === y && now.m === m && "lu-picker-today"].filter(Boolean).join(" ");
      cells += button(cls, MONTHS[m - 1].slice(0, 3), `data-month="${m}" aria-label="${MONTHS[m - 1]} ${y}" ${outside(`${y}-${pad(m)}`) ? "disabled" : ""} tabindex="${m === cursor.m ? 0 : -1}"`);
    }
    return `<div class="lu-picker-grid lu-picker-months" role="group" aria-label="${y}">${cells}</div>`;
  }

  function years() {
    const from = cursor.y - (cursor.y % 12);
    const now = today();
    let cells = "";
    for (let y = from; y < from + 12; y++) {
      const sel = mode === "year" ? value && value.y === y : y === cursor.y;
      const cls = ["lu-picker-cell", sel && "lu-picker-selected", now.y === y && "lu-picker-today"].filter(Boolean).join(" ");
      cells += button(cls, y, `data-year="${y}" ${outside(String(y)) ? "disabled" : ""} tabindex="${y === cursor.y ? 0 : -1}"`);
    }
    return `<div class="lu-picker-grid lu-picker-years" role="group" aria-label="Years ${from} to ${from + 11}">${cells}</div>`;
  }

  function clock() {
    const v = draft || { h: 0, i: 0 };
    const step = Math.max(1, Math.min(30, props.minuteStep || 5));
    const col = (kind, n, by, on) => {
      let out = "";
      for (let x = 0; x < n; x += by) {
        const t = kind === "h" ? `${pad(x)}:${pad(v.i)}` : `${pad(v.h)}:${pad(x)}`;
        const off = mode === "time" && outside(t);
        out += button("lu-picker-tick" + (x === on ? " lu-picker-selected" : ""), pad(x), `data-${kind}="${x}" ${x === on ? 'aria-pressed="true"' : ""} ${off ? "disabled" : ""} tabindex="${x === on ? 0 : -1}"`);
      }
      return out;
    };
    return `<div class="lu-picker-clock">
      <div class="lu-picker-clock-head" aria-hidden="true"><span>Hour</span><span>Min</span></div>
      <div class="lu-picker-clock-cols">
        <div class="lu-picker-column" role="group" aria-label="Hour">${col("h", 24, 1, v.h)}</div>
        <div class="lu-picker-column" role="group" aria-label="Minute">${col("i", 60, step, v.i)}</div>
      </div>
    </div>`;
  }

  function footer() {
    const now = { date: "Today", datetime: "Now", time: "Now", month: "This month", year: "This year" }[mode];
    const done = hasTime(mode) ? button("lu-button lu-button-sm", "Done", "data-done") : "";
    return `<div class="lu-picker-foot">
      ${button("lu-button lu-button-ghost lu-button-sm", now, "data-now")}
      ${el.required ? "" : button("lu-button lu-button-ghost lu-button-sm", "Clear", "data-clear")}
      <span class="lu-picker-spacer"></span>${done}
    </div>`;
  }

  function draw(focus) {
    let body = "";
    if (view === "time") body = clock();
    else {
      body = header() + (view === "days" ? days() : view === "months" ? months() : years());
      if (mode === "datetime") body = `<div class="lu-picker-split"><div>${body}</div>${clock()}</div>`;
    }
    panel.innerHTML = body + footer();
    if (mode === "datetime") {
      // The clock goes under the calendar where the two don't fit side by side.
      // Measured at its natural width: the panel's max-width would hide it.
      panel.classList.remove("lu-picker-stacked");
      panel.style.maxWidth = "none";
      const wide = panel.offsetWidth;
      panel.style.maxWidth = "";
      if (wide > innerWidth - 16) panel.classList.add("lu-picker-stacked");
    }
    for (const c of panel.querySelectorAll(".lu-picker-column")) {
      const sel = c.querySelector(".lu-picker-selected");
      if (sel) c.scrollTop = sel.offsetTop - c.clientHeight / 2 + sel.offsetHeight / 2;
    }
    if (focus) focusCursor();
  }

  function focusCursor() {
    const at = panel.querySelector(".lu-picker-grid [tabindex='0'], .lu-picker-column [tabindex='0']");
    (at || panel.querySelector("button:not([disabled])"))?.focus({ preventScroll: true });
  }

  // Place the panel under the box, or over it when there's no room below.
  function place() {
    const r = el.closest(".lu-input")?.getBoundingClientRect() || el.getBoundingClientRect();
    const h = panel.offsetHeight, w = panel.offsetWidth;
    const below = innerHeight - r.bottom >= h + 8 || r.top < h + 8;
    panel.style.top = `${below ? r.bottom + 4 : r.top - h - 4}px`;
    panel.style.left = `${Math.max(8, Math.min(r.left, innerWidth - w - 8))}px`;
  }

  // Where the clock starts without a value: now, on a listed minute,
  // moved inside Min..Max.
  function startTime() {
    const t = today();
    const step = Math.max(1, Math.min(30, props.minuteStep || 5));
    let mins = Math.round((t.h * 60 + t.i) / step) * step;
    if (mode === "time") {
      const at = (iso) => (fromISO("time", iso) ? +iso.slice(0, 2) * 60 + +iso.slice(3, 5) : null);
      const lo = at(minISO()), hi = at(maxISO());
      if (lo !== null && mins < lo) mins = Math.ceil(lo / step) * step;
      if (hi !== null && mins > hi) mins = Math.floor(hi / step) * step;
    }
    mins = Math.min(mins, 23 * 60 + 59);
    return { ...t, h: Math.floor(mins / 60), i: mins % 60 };
  }

  const isOpen = () => panel.isConnected && panel.matches(":popover-open");
  function open(focus) {
    if (isOpen() || el.disabled || el.readOnly) return;
    const typedNow = typed(mode, el.value);
    if (typedNow) value = typedNow;
    draft = hasTime(mode) ? (value ? { ...value } : startTime()) : null;
    cursor = start();
    view = { date: "days", datetime: "days", time: "time", month: "months", year: "years" }[mode];
    (el.closest("dialog") || document.body).appendChild(panel);
    panel.showPopover();
    el.setAttribute("aria-expanded", "true");
    draw(focus);
    place();
    addEventListener("scroll", place, true);
    addEventListener("resize", place);
    document.addEventListener("pointerdown", outsideClick, true);
  }

  function close(refocus) {
    if (!isOpen()) return;
    panel.hidePopover();
    panel.remove();
    el.setAttribute("aria-expanded", "false");
    removeEventListener("scroll", place, true);
    removeEventListener("resize", place);
    document.removeEventListener("pointerdown", outsideClick, true);
    if (refocus) el.focus();
  }

  const outsideClick = (ev) => {
    if (!panel.contains(ev.target) && ev.target !== el) close(false);
  };

  // Set the value, show it, and tell the page as typing would.
  function commit(v) {
    value = v;
    el.value = v ? shown(mode, v) : "";
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  }

  function move(kind, by) {
    if (kind === "day") {
      const d = new Date(cursor.y, cursor.m - 1, cursor.d + by);
      cursor = { y: d.getFullYear(), m: d.getMonth() + 1, d: d.getDate() };
    } else if (kind === "month") {
      const d = new Date(cursor.y, cursor.m - 1 + by, 1);
      cursor = { y: d.getFullYear(), m: d.getMonth() + 1, d: Math.min(cursor.d, daysIn(d.getFullYear(), d.getMonth() + 1)) };
    } else cursor = { ...cursor, y: cursor.y + by, d: Math.min(cursor.d, daysIn(cursor.y + by, cursor.m)) };
    draw(true);
  }

  panel.addEventListener("click", (ev) => {
    const b = ev.target.closest("button");
    if (!b || b.disabled) return;
    const ds = b.dataset;
    if (ds.nav) {
      const by = +ds.nav;
      if (view === "days") move("month", by);
      else move("year", view === "years" ? 12 * by : by);
      panel.querySelector(`[data-nav="${ds.nav}"]`)?.focus();
    } else if ("up" in ds) {
      view = view === "days" ? "months" : "years";
      draw(true);
    } else if (ds.day) {
      cursor = { ...cursor, d: +ds.day };
      if (mode === "datetime") {
        draft = { ...draft, y: cursor.y, m: cursor.m, d: cursor.d };
        draw(false);
        panel.querySelector(`[data-day="${ds.day}"]`)?.focus();
      } else {
        commit({ y: cursor.y, m: cursor.m, d: cursor.d });
        close(true);
      }
    } else if (ds.month) {
      cursor = { ...cursor, m: +ds.month, d: Math.min(cursor.d, daysIn(cursor.y, +ds.month)) };
      if (mode === "month") {
        commit({ y: cursor.y, m: cursor.m });
        close(true);
      } else {
        view = "days";
        draw(true);
      }
    } else if (ds.year) {
      cursor = { ...cursor, y: +ds.year, d: Math.min(cursor.d, daysIn(+ds.year, cursor.m)) };
      if (mode === "year") {
        commit({ y: cursor.y });
        close(true);
      } else {
        view = "months";
        draw(true);
      }
    } else if (ds.h !== undefined || ds.i !== undefined) {
      draft = { ...draft, ...(ds.h !== undefined ? { h: +ds.h } : { i: +ds.i }) };
      const which = ds.h !== undefined ? "h" : "i";
      draw(false);
      panel.querySelector(`[data-${which}="${ds[which]}"]`)?.focus();
    } else if ("now" in ds) {
      const t = today();
      if (hasTime(mode)) {
        const n = startTime();
        draft = mode === "time" ? { h: n.h, i: n.i } : n;
        cursor = { y: t.y ?? cursor.y, m: t.m ?? cursor.m, d: t.d ?? cursor.d };
        draw(false);
      } else {
        commit(mode === "date" ? { y: t.y, m: t.m, d: t.d } : mode === "month" ? { y: t.y, m: t.m } : { y: t.y });
        close(true);
      }
    } else if ("clear" in ds) {
      commit(null);
      close(true);
    } else if ("done" in ds) {
      commit(mode === "time" ? { h: draft.h, i: draft.i } : { y: draft.y, m: draft.m, d: draft.d, h: draft.h, i: draft.i });
      close(true);
    }
  });

  panel.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape") {
      ev.preventDefault();
      ev.stopPropagation(); // a Dialog around it stays open
      close(true);
      return;
    }
    const grid = ev.target.closest(".lu-picker-grid");
    const column = ev.target.closest(".lu-picker-column");
    if (column && (ev.key === "ArrowUp" || ev.key === "ArrowDown")) {
      ev.preventDefault();
      const next = ev.key === "ArrowUp" ? ev.target.previousElementSibling : ev.target.nextElementSibling;
      if (next) {
        ev.target.tabIndex = -1;
        next.tabIndex = 0;
        next.focus({ preventScroll: true });
        const c = next.parentElement;
        if (next.offsetTop < c.scrollTop) c.scrollTop = next.offsetTop;
        else if (next.offsetTop + next.offsetHeight > c.scrollTop + c.clientHeight) c.scrollTop = next.offsetTop + next.offsetHeight - c.clientHeight;
      }
      return;
    }
    if (!grid) return;
    const cols = view === "days" ? 7 : 3;
    const step = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -cols, ArrowDown: cols }[ev.key];
    if (step !== undefined) {
      ev.preventDefault();
      if (view === "days") move("day", step);
      else if (view === "months") {
        const m = cursor.m + step;
        if (m < 1 || m > 12) move("year", m < 1 ? -1 : 1);
        cursor = { ...cursor, m: ((m - 1 + 12) % 12) + 1 };
        draw(true);
      } else move("year", step);
    } else if (ev.key === "PageUp" || ev.key === "PageDown") {
      ev.preventDefault();
      const by = ev.key === "PageUp" ? -1 : 1;
      if (view === "days") move(ev.shiftKey ? "year" : "month", by);
      else move("year", view === "years" ? 12 * by : by);
    } else if ((ev.key === "Home" || ev.key === "End") && view === "days") {
      ev.preventDefault();
      const wd = (new Date(cursor.y, cursor.m - 1, cursor.d).getDay() + 6) % 7;
      move("day", ev.key === "Home" ? -wd : 6 - wd);
    }
  });

  // Leaving the picker (box and panel) closes it.
  const focusout = (ev) => {
    const to = ev.relatedTarget;
    if (to && (to === el || panel.contains(to))) return;
    if (isOpen() && to) close(false);
  };
  panel.addEventListener("focusout", focusout);

  const keydown = (ev) => {
    if (ev.key === "ArrowDown" || (ev.altKey && ev.key === "ArrowDown")) {
      ev.preventDefault();
      if (isOpen()) focusCursor();
      else open(true);
    } else if (ev.key === "Escape" && isOpen()) {
      ev.preventDefault();
      ev.stopPropagation();
      close(false);
    }
  };
  const click = () => (isOpen() ? close(false) : open(false));
  // Typing: what parses becomes the value as the user leaves the box.
  const change = () => {
    const v = typed(mode, el.value);
    if (v) {
      value = v;
      el.value = shown(mode, v);
    } else if (!el.value.trim()) value = null;
  };
  el.addEventListener("keydown", keydown);
  el.addEventListener("click", click);
  el.addEventListener("blur", change);
  el.addEventListener("focusout", focusout);

  // A patch that brings a new value from the server shows it.
  onUpdate(() => {
    if (el.type !== "text") el.type = "text";
    if (props.value !== served) {
      served = props.value;
      value = fromISO(mode, served);
      el.value = value ? shown(mode, value) : served || "";
    } else if (fromISO(mode, el.value) && value) el.value = shown(mode, value);
  });

  onDestroy(() => {
    close(false);
    form?.removeEventListener("formdata", formdata);
  });
};
