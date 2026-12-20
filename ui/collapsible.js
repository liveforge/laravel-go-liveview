// Collapsible: a patch would close what the user opened, so it keeps
// their choice and follows Open only when the server changes it. The
// user's choice is written to Open where it's bound, or, when the caller
// has @toggle, sent to Toggle, which writes it and tells the caller.
export default ({ el, props, set, push, listens, onUpdate }) => {
  let open = el.open;
  let served = !!props.open;
  el.addEventListener("toggle", () => {
    if (el.open === open) return; // the server's, applied below
    open = el.open;
    if (listens("toggle")) return push("Toggle", { open });
    try {
      set("open", open);
    } catch {}
  });
  onUpdate(() => {
    if (!!props.open !== served) open = served = !!props.open;
    if (el.open !== open) el.open = open;
  });
};
