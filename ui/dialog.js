// The browser side of Dialog and AlertDialog: opens the <dialog> as a
// modal and, on Escape, a [data-close] button or (with
// data-backdrop="close") a click outside, closes it and calls close, which
// sets its open State false, or, when the caller has @close, runs Close.

// A dialog stays open while something in it works (a form posting).
const working = (dialog) => dialog.querySelector('form[aria-busy="true"], [aria-busy="true"]') !== null;

export function openDialog(dialog, close) {
  // By element, not id: the client pairs elements by id, and an id the
  // server didn't send would make it draw the title anew.
  const title = dialog.querySelector(".lu-dialog-title");
  const desc = dialog.querySelector(".lu-dialog-description");
  dialog.ariaLabelledByElements = title ? [title] : null;
  dialog.ariaDescribedByElements = desc ? [desc] : null;

  const dismiss = () => {
    if (working(dialog)) return;
    dialog.setAttribute("data-closing", "");
    const done = () => {
      dialog.removeAttribute("data-closing");
      dialog.close();
      close();
    };
    // Waits for the closing animation, where there is one.
    if (getComputedStyle(dialog).animationName === "none" || matchMedia("(prefers-reduced-motion: reduce)").matches) done();
    else dialog.addEventListener("animationend", done, { once: true });
  };
  dialog.addEventListener("cancel", (e) => {
    e.preventDefault();
    dismiss();
  });
  dialog.addEventListener("click", (e) => {
    if (e.target.closest("[data-close]")) dismiss();
  });
  // A click outside counts only when it was pressed outside too: picking
  // from a list that hangs below a short dialog lands its click on the
  // backdrop. A static backdrop nudges the dialog instead.
  let pressedOutside = false;
  dialog.addEventListener("pointerdown", (e) => {
    pressedOutside = e.target === dialog;
  });
  dialog.addEventListener("click", (e) => {
    if (e.target === dialog && pressedOutside) {
      if (dialog.dataset.backdrop === "close") dismiss();
      else {
        dialog.removeAttribute("data-nudge");
        void dialog.offsetWidth; // restarts the animation
        dialog.setAttribute("data-nudge", "");
      }
    }
    pressedOutside = false;
  });
  show(dialog);
}

// Shows the dialog if a patch left it closed, focusing its first field,
// else what it marks autofocus, else its first button.
export function show(dialog) {
  if (dialog.open) return;
  dialog.showModal();
  const first =
    dialog.querySelector("[autofocus]") ||
    dialog.querySelector(".lu-dialog-body :is(input:not([type=hidden]), select, textarea, [role=combobox]):not(:disabled)") ||
    dialog.querySelector(".lu-alert-cancel");
  first?.focus();
}

// The setup of Dialog and AlertDialog.
export default ({ el, set, call, listens, onMount, onUpdate }) => {
  // What opened it gets the focus back once it's gone; an item of a menu
  // that has closed hands it to the menu's button.
  const opener = document.activeElement;
  // Closed by the user, and the server doesn't know yet: a patch that
  // comes meanwhile still has it open, and must not show it again.
  let closed = false;
  onMount(() => {
    // Closed in the browser already; Close tells the caller (one round
    // trip), else the State is written where it's held.
    openDialog(el, () => {
      closed = true;
      if (!listens("close")) return set("open", false);
      call("Close").then(() => {
        // The caller's @close may have kept it open.
        closed = false;
        if (el.isConnected) show(el);
      });
    });
    return () => {
      const to = opener?.closest?.(".lu-menu")?.querySelector(".lu-menu-trigger") || opener;
      if (to?.isConnected && !document.activeElement?.closest("dialog[open]")) to.focus({ preventScroll: true });
    };
  });
  onUpdate(() => closed || show(el));
};
