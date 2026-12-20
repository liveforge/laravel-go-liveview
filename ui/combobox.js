// Combobox: the <select> stays and carries the value (the form sends it,
// liveview reads it); a button shows the choice and opens a panel with a
// search box and the list, local or loaded from props.url.
export default ({ el, props, onUpdate, onDestroy }) => {
  // el is the element marked attrs: the select.
  const select = el.matches("select") ? el : el.querySelector("select.lu-combobox-native");
  const box = select.closest(".lu-combobox");
  const uid = select.id || "lu-cb-" + Math.random().toString(36).slice(2, 9);

  // The trigger, panel and check note are in the template, marked
  // lv-ignore: a patch leaves what the script puts in them. Anything the
  // script added elsewhere would make liveview redraw the field.
  const trigger = box.querySelector(":scope > .lu-combobox-trigger");
  trigger.setAttribute("role", "combobox");
  trigger.setAttribute("aria-haspopup", "listbox");
  trigger.setAttribute("aria-expanded", "false");
  trigger.setAttribute("aria-controls", uid + "-list");
  trigger.innerHTML =
    '<span class="lu-combobox-value"></span>' +
    '<span class="lu-combobox-clear" role="button" aria-label="Clear" hidden>' +
    svg('<path d="M18 6 6 18M6 6l12 12"/>') +
    "</span>" +
    svg('<path d="m7 15 5 5 5-5M7 9l5-5 5 5"/>', "lu-combobox-chevron");
  select.tabIndex = -1;
  select.setAttribute("aria-hidden", "true");
  // The label points at the select; send it to the button instead.
  const label = select.id && document.querySelector(`label[for="${CSS.escape(select.id)}"]`);
  const shown = trigger.querySelector(".lu-combobox-value");
  // By element, not id: the client pairs elements by id, and an id the
  // server didn't send would make it draw the field anew.
  if (label) {
    trigger.ariaLabelledByElements = [label, shown];
    label.addEventListener("click", (e) => (e.preventDefault(), trigger.focus()));
  }
  const clear = trigger.querySelector(".lu-combobox-clear");

  const panel = box.querySelector(":scope > .lu-combobox-panel");
  // A popover: in the top layer, where no dialog or overflow clips it.
  panel.popover = "manual";
  panel.innerHTML =
    '<div class="lu-combobox-search">' +
    svg('<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>') +
    `<input type="text" autocomplete="off" spellcheck="false" role="combobox" aria-autocomplete="list" aria-expanded="true" aria-controls="${uid}-list">` +
    "</div>" +
    `<ul class="lu-combobox-list" role="listbox" id="${uid}-list"></ul>` +
    '<p class="lu-combobox-status" aria-live="polite"></p>';
  const search = panel.querySelector("input");
  const list = panel.querySelector("ul");
  const status = panel.querySelector(".lu-combobox-status");

  let items = []; // the options shown
  let whole = null, wholeURL = ""; // with fetch "once", the list loaded and from where
  let active = -1;
  let label_ = ""; // the label of the chosen value
  let timer, request;

  function svg(paths, cls = "") {
    return `<svg class="${cls}" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${paths}</svg>`;
  }
  const local = () => props.options || [];
  // The fields the URL names as {name} (or %7Bname%7D, as a route helper
  // writes it), and the URL with their values; null while one is empty.
  const named = /(?:\{|%7b)(\w+)(?:\}|%7d)/gi;
  const follows = [...new Set([...(props.url || "").matchAll(named)].map((m) => m[1]))];
  function target() {
    let empty = false;
    const url = props.url.replace(named, (_, name) => {
      const v = select.form?.elements.namedItem(name)?.value ?? "";
      if (!v) empty = true;
      return encodeURIComponent(v);
    });
    return empty ? null : new URL(url, location.href);
  }
  const matches = (o, q) => !q || norm(o.label).includes(q) || norm(o.hint).includes(q);
  const norm = (s) => String(s ?? "").normalize("NFD").replace(/\p{Diacritic}/gu, "").toLowerCase();

  // The chosen option's label: from the list, else what the page said.
  function sync() {
    const v = select.value;
    const o = local().find((o) => o.value === v) || items.find((o) => o.value === v) || whole?.find((o) => o.value === v);
    if (o) label_ = o.label;
    else if (!v) label_ = "";
    else if (props.selected && v === props.value) label_ = props.selected;
    else label_ ||= select.selectedOptions[0]?.textContent || v;
    shown.textContent = v ? label_ : props.placeholder || "Select…";
    shown.classList.toggle("lu-combobox-placeholder", !v);
    clear.hidden = !(props.clearable && v && !select.disabled);
    trigger.disabled = select.disabled;
    trigger.setAttribute("aria-invalid", select.getAttribute("aria-invalid") || "false");
    const desc = select.getAttribute("aria-describedby");
    desc ? trigger.setAttribute("aria-describedby", desc) : trigger.removeAttribute("aria-describedby");
    search.placeholder = props.search || "Search…";
  }

  function choose(o) {
    let opt = [...select.options].find((x) => x.value === o.value);
    if (!opt) select.add((opt = new Option(o.label, o.value)));
    select.value = o.value;
    label_ = o.label;
    select.dispatchEvent(new Event("input", { bubbles: true }));
    select.dispatchEvent(new Event("change", { bubbles: true }));
    sync();
  }

  function draw() {
    list.replaceChildren(
      ...items.map((o, i) => {
        const li = document.createElement("li");
        li.id = `${uid}-opt-${i}`;
        li.className = "lu-combobox-option";
        li.setAttribute("role", "option");
        li.setAttribute("aria-selected", String(o.value === select.value));
        li.innerHTML = svg('<path d="M20 6 9 17l-5-5"/>', "lu-combobox-check") + '<span class="lu-combobox-text"></span>';
        li.querySelector(".lu-combobox-text").textContent = o.label;
        if (o.hint) {
          const h = document.createElement("span");
          h.className = "lu-combobox-hint";
          h.textContent = o.hint;
          li.querySelector(".lu-combobox-text").append(h);
        }
        li.addEventListener("pointerdown", (e) => e.preventDefault());
        li.addEventListener("click", () => (choose(o), close(true)));
        li.addEventListener("pointermove", () => highlight(i, false));
        return li;
      }),
    );
    highlight(Math.max(0, items.findIndex((o) => o.value === select.value)), true);
  }

  function highlight(i, scroll) {
    active = items.length ? Math.max(0, Math.min(i, items.length - 1)) : -1;
    list.querySelectorAll(".lu-combobox-option").forEach((li, j) => li.toggleAttribute("data-active", j === active));
    if (active < 0) return search.removeAttribute("aria-activedescendant");
    search.setAttribute("aria-activedescendant", `${uid}-opt-${active}`);
    if (scroll) {
      const li = list.children[active];
      if (li.offsetTop < list.scrollTop) list.scrollTop = li.offsetTop;
      else if (li.offsetTop + li.offsetHeight > list.scrollTop + list.clientHeight) list.scrollTop = li.offsetTop + li.offsetHeight - list.clientHeight;
    }
  }

  function say(text, busy) {
    status.textContent = text;
    status.hidden = !text;
    panel.toggleAttribute("aria-busy", !!busy);
  }

  function filter() {
    const q = norm(search.value.trim());
    const at = props.url && target();
    if (!props.url || (props.fetch === "once" && whole && at && String(at) === wholeURL)) {
      items = (props.url ? whole : local()).filter((o) => matches(o, q));
      draw();
      say(items.length ? "" : props.empty || "No results.");
      return;
    }
    if (!at) {
      items = [];
      draw();
      return say(props.waiting || "Choose the field above first.");
    }
    clearTimeout(timer);
    say("Searching…", true);
    timer = setTimeout(load, items.length ? 250 : 0);
  }

  async function load() {
    request?.abort();
    request = new AbortController();
    const url = target();
    if (!url) return;
    const once = props.fetch === "once";
    if (!once) url.searchParams.set("q", search.value.trim());
    try {
      const res = await fetch(url, { headers: { Accept: "application/json" }, signal: request.signal, credentials: "same-origin" });
      if (!res.ok) throw new Error(res.status);
      const body = await res.json();
      items = (Array.isArray(body) ? body : body.data || []).map((o) => ({ value: String(o.value), label: String(o.label ?? o.value), hint: o.hint }));
      if (once) {
        [whole, wholeURL] = [items, String(url)];
        const q = norm(search.value.trim());
        items = items.filter((o) => matches(o, q));
      }
      draw();
      say(items.length ? "" : props.empty || "No results.");
      place();
    } catch (e) {
      if (e.name !== "AbortError") say("Couldn't load the list. Try again.");
    }
  }

  function place() {
    const r = box.getBoundingClientRect();
    panel.style.width = `${Math.max(r.width, 200)}px`;
    const h = panel.offsetHeight, w = panel.offsetWidth;
    const below = innerHeight - r.bottom >= h + 8 || r.top < h + 8;
    panel.style.top = `${below ? r.bottom + 4 : r.top - h - 4}px`;
    panel.style.left = `${Math.max(8, Math.min(r.left, innerWidth - w - 8))}px`;
  }

  const isOpen = () => panel.matches(":popover-open");
  function open(typed = "") {
    if (isOpen() || select.disabled) return;
    panel.showPopover();
    trigger.setAttribute("aria-expanded", "true");
    search.value = typed;
    items = props.url ? items : local();
    filter();
    if (!props.url) draw();
    place();
    search.focus({ preventScroll: true });
  }
  function close(focus) {
    if (!isOpen()) return;
    panel.hidePopover();
    trigger.setAttribute("aria-expanded", "false");
    request?.abort();
    if (focus) trigger.focus({ preventScroll: true });
  }

  trigger.addEventListener("click", (e) => {
    if (e.target.closest(".lu-combobox-clear")) {
      choose({ value: "", label: "" });
      return trigger.focus();
    }
    isOpen() ? close(true) : open();
  });
  trigger.addEventListener("keydown", (e) => {
    if (["ArrowDown", "ArrowUp", "Enter", " "].includes(e.key)) {
      e.preventDefault();
      open();
    } else if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault();
      open(e.key);
    } else if ((e.key === "Backspace" || e.key === "Delete") && props.clearable && select.value) {
      choose({ value: "", label: "" });
    }
  });
  search.addEventListener("input", filter);
  search.addEventListener("keydown", (e) => {
    const page = Math.max(1, Math.floor(list.clientHeight / 36));
    const moves = { ArrowDown: active + 1, ArrowUp: active - 1, PageDown: active + page, PageUp: active - page, Home: 0, End: items.length - 1 };
    // Home and End stay the search box's own, unless with Ctrl.
    if (e.key in moves && (e.key.startsWith("Arrow") || e.key.startsWith("Page") || e.ctrlKey)) {
      e.preventDefault();
      highlight(moves[e.key], true);
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (items[active]) choose(items[active]);
      close(true);
    } else if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      close(true);
    } else if (e.key === "Tab") {
      close(false);
    }
  });
  const outside = (e) => isOpen() && !panel.contains(e.target) && !box.contains(e.target) && close(false);
  document.addEventListener("pointerdown", outside);
  const reflow = (e) => isOpen() && !panel.contains(e.target) && place();
  addEventListener("scroll", reflow, true);
  addEventListener("resize", reflow);

  // A patch leaves the select's options as the server drew them: keep a
  // chosen remote option, then show what is chosen now.
  onUpdate(() => {
    const v = props.value ?? select.value;
    if (props.url && v && ![...select.options].some((o) => o.value === v)) select.add(new Option(props.selected || label_ || v, v));
    if (isOpen() && !props.url) filter();
    sync();
  });
  // The browser's own check (required) would point its bubble at the
  // hidden select: show its message under the field and focus the button.
  const note = select.closest(".lu-field")?.querySelector(":scope > .lu-combobox-check");
  select.addEventListener("invalid", (e) => {
    e.preventDefault();
    box.classList.add("lu-input-invalid");
    trigger.setAttribute("aria-invalid", "true");
    if (note) {
      note.textContent = select.validationMessage;
      note.hidden = false;
      trigger.ariaDescribedByElements = [note];
    }
    const first = select.form && [...select.form.elements].find((x) => !x.validity?.valid);
    if (!first || first === select) trigger.focus();
  });
  // A value set from outside (a script filling the form) shows too.
  select.addEventListener("change", () => {
    if (note && !note.hidden && select.validity.valid) {
      note.hidden = true;
      box.classList.remove("lu-input-invalid");
    }
    sync();
  });
  // A field the URL names changed: what was chosen belonged to its old
  // value, so empty the choice (which may empty one that follows this).
  const followed = (e) => {
    if (!follows.includes(e.target?.name)) return;
    whole = null;
    items = [];
    if (select.value) choose({ value: "", label: "" });
  };
  if (follows.length) select.form?.addEventListener("change", followed);
  // A form reset puts the select back; show it.
  select.form?.addEventListener("reset", () => setTimeout(sync));
  onDestroy(() => {
    select.form?.removeEventListener("change", followed);
    document.removeEventListener("pointerdown", outside);
    removeEventListener("scroll", reflow, true);
    removeEventListener("resize", reflow);
  });
  sync();
};
