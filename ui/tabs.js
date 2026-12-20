// Tabs: builds the tab row from the panels' labels, shows the chosen
// panel, and writes the choice to the value State where it's bound, or,
// when the caller has @select, runs Select, which writes it and tells
// the caller.
export default ({ el, props, set, push, listens, onUpdate }) => {
  const list = el.querySelector(":scope > .lu-tab-list");
  const uid = "lu-tabs-" + Math.random().toString(36).slice(2, 9);
  const panels = () => [...el.querySelectorAll(":scope > .lu-tab-panel")];
  let current = props.value || "";
  let served = props.value || "";

  function build() {
    const ps = panels();
    if (!ps.some((p) => p.dataset.tab === current && !p.hasAttribute("data-disabled"))) {
      current = ps.find((p) => !p.hasAttribute("data-disabled"))?.dataset.tab || "";
    }
    list.replaceChildren(
      ...ps.map((p) => {
        const tab = document.createElement("button");
        tab.type = "button";
        tab.className = "lu-tab";
        tab.setAttribute("role", "tab");
        tab.id = `${uid}-${p.dataset.tab}`;
        // The panel by element: an id the server didn't send would make
        // the client draw it anew.
        tab.ariaControlsElements = [p];
        p.ariaLabelledByElements = [tab];
        tab.dataset.tab = p.dataset.tab;
        tab.textContent = p.dataset.label;
        if (p.dataset.count) {
          const n = document.createElement("span");
          n.className = "lu-tab-count";
          n.textContent = p.dataset.count;
          tab.append(n);
        }
        tab.disabled = p.hasAttribute("data-disabled");
        const on = p.dataset.tab === current;
        tab.setAttribute("aria-selected", String(on));
        tab.tabIndex = on ? 0 : -1;
        p.hidden = !on;
        tab.addEventListener("click", () => choose(p.dataset.tab, false));
        return tab;
      }),
    );
    el.dataset.current = current;
    el.dataset.enhanced = "";
  }

  function choose(value, focus) {
    if (value === current) return;
    current = value;
    build();
    if (focus) list.querySelector(`[data-tab="${CSS.escape(value)}"]`)?.focus();
    if (listens("select")) return push("Select", { value });
    // Bound to a State, the page hears it; a plain value stays the tab's own.
    try {
      set("value", value);
    } catch {}
  }

  list.addEventListener("keydown", (e) => {
    const tabs = [...list.querySelectorAll(".lu-tab:not(:disabled)")];
    const at = tabs.indexOf(document.activeElement);
    const to = { ArrowRight: at + 1, ArrowLeft: at - 1, Home: 0, End: tabs.length - 1 }[e.key];
    if (to === undefined || at < 0) return;
    e.preventDefault();
    choose(tabs[(to + tabs.length) % tabs.length].dataset.tab, true);
  });

  build();
  // A patch redraws the panels shown: show the chosen one again, and
  // follow the server when it switched the tab.
  onUpdate(() => {
    if ((props.value || "") !== served) current = served = props.value || "";
    build();
  });
};
