// DropdownMenu: the panel stays inside the component, so its items'
// @click reach the server, and opens as a popover: in the top layer, where
// no overflow or transform clips it, placed under or over the button.
export default ({ el, props, onUpdate, onDestroy }) => {
  const button = el.querySelector(":scope > .lu-menu-trigger");
  const panel = el.querySelector(":scope > .lu-menu-panel");
  el.dataset.enhanced = "";
  // A patch keeps only the root's script-set attributes, so these are set
  // again after each one. No ids: the client pairs elements by id, and one
  // the server didn't send would make it draw them anew.
  const wire = () => {
    if (panel.popover !== "manual") panel.popover = "manual";
    button.ariaControlsElements = [panel];
    if (!panel.hasAttribute("aria-label")) panel.ariaLabelledByElements = [button];
    button.setAttribute("aria-expanded", String(isOpen()));
  };

  const items = () => [...panel.querySelectorAll('[role=menuitem]:not(:disabled):not([aria-disabled="true"])')];
  const isOpen = () => panel.popover === "manual" && panel.matches(":popover-open");
  wire();

  function place() {
    const r = button.getBoundingClientRect();
    panel.style.minWidth = `${Math.max(r.width, 160)}px`;
    const h = panel.offsetHeight, w = panel.offsetWidth;
    const below = innerHeight - r.bottom >= h + 8 || r.top < h + 8;
    const left = props.align === "end" ? r.right - w : r.left;
    panel.style.top = `${below ? r.bottom + 4 : r.top - h - 4}px`;
    panel.style.left = `${Math.max(8, Math.min(left, innerWidth - w - 8))}px`;
    panel.dataset.side = below ? "bottom" : "top";
  }

  function open(focus = "first") {
    if (isOpen()) return;
    wire();
    panel.showPopover();
    button.setAttribute("aria-expanded", "true");
    place();
    const list = items();
    (focus === "last" ? list.at(-1) : list[0])?.focus({ preventScroll: true });
  }

  function close(refocus) {
    if (!isOpen()) return;
    panel.hidePopover();
    button.setAttribute("aria-expanded", "false");
    if (refocus) button.focus({ preventScroll: true });
  }

  button.addEventListener("click", () => (isOpen() ? close(true) : open()));
  button.addEventListener("keydown", (e) => {
    if (e.key === "ArrowDown" || e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      open("first");
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      open("last");
    }
  });

  let typed = "", typedAt = 0;
  panel.addEventListener("keydown", (e) => {
    const list = items();
    const at = list.indexOf(document.activeElement);
    const go = (i) => list[(i + list.length) % list.length]?.focus({ preventScroll: true });
    if (e.key === "ArrowDown") go(at + 1);
    else if (e.key === "ArrowUp") go(at - 1);
    else if (e.key === "Home") go(0);
    else if (e.key === "End") go(list.length - 1);
    else if (e.key === "Escape") close(true);
    else if (e.key === "Tab") return close(false);
    else if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
      // Typing jumps to the next item starting with what was typed.
      typed = Date.now() - typedAt < 600 ? typed + e.key.toLowerCase() : e.key.toLowerCase();
      typedAt = Date.now();
      const from = typed.length === 1 ? at + 1 : at;
      const order = [...list.slice(from), ...list.slice(0, from)];
      order.find((x) => x.textContent.trim().toLowerCase().startsWith(typed))?.focus({ preventScroll: true });
    } else return;
    e.preventDefault();
  });
  panel.addEventListener("pointermove", (e) => {
    const item = e.target.closest("[role=menuitem]");
    if (item && items().includes(item) && document.activeElement !== item) item.focus({ preventScroll: true });
  });
  // An item's own click (its @click, its link) runs, then the menu closes.
  panel.addEventListener("click", (e) => {
    const item = e.target.closest("[role=menuitem]");
    if (item && items().includes(item)) setTimeout(() => close(true));
  });

  const outside = (e) => isOpen() && !panel.contains(e.target) && !el.contains(e.target) && close(false);
  document.addEventListener("pointerdown", outside);
  const reflow = (e) => isOpen() && !panel.contains(e.target) && place();
  addEventListener("scroll", reflow, true);
  addEventListener("resize", reflow);

  onUpdate(wire);
  onDestroy(() => {
    document.removeEventListener("pointerdown", outside);
    removeEventListener("scroll", reflow, true);
    removeEventListener("resize", reflow);
  });
};
