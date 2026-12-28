const $ = (sel, at = document) => at.querySelector(sel);

$("[data-theme-toggle]").addEventListener("click", () => {
  const root = document.documentElement;
  const dark = root.dataset.theme ? root.dataset.theme === "dark" : matchMedia("(prefers-color-scheme: dark)").matches;
  root.dataset.theme = dark ? "light" : "dark";
  try { localStorage.setItem("theme", root.dataset.theme); } catch (e) {}
});

const menu = $(".menu");
if (menu) {
  const narrow = matchMedia("(max-width: 52rem)");
  const fit = () => { menu.open = !narrow.matches; };
  narrow.addEventListener("change", fit);
  fit();
  const at = $("[aria-current]", menu);
  if (at && !narrow.matches) menu.scrollTop = at.getBoundingClientRect().top - menu.getBoundingClientRect().top - menu.clientHeight / 2;
}

for (const block of document.querySelectorAll(".code")) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "copy";
  button.textContent = "Copy";
  button.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText($("code", block).textContent.trimEnd());
      button.textContent = "Copied";
    } catch (e) {
      getSelection().selectAllChildren($("code", block));
      button.textContent = "Selected";
    }
    setTimeout(() => { button.textContent = "Copy"; }, 1500);
  });
  block.append(button);
}

const demo = $("[data-demo]");
if (demo) {
  let n = 0;
  const count = $("[data-count]", demo);
  $("[data-add]", demo).addEventListener("click", () => {
    n++;
    count.textContent = n;
    count.classList.remove("flash");
    void count.offsetWidth; // starts the animation again
    count.classList.add("flash");
    $("[data-sent]", demo).textContent = `{"t":"event","name":"Add","args":{"$args":[1]},"ref":${n}}`;
    const changed = document.createElement("mark");
    changed.textContent = `"${n}"`;
    $("[data-got]", demo).replaceChildren(`[{"t":"ok","ref":${n},"trees":[{"id":"c0","tree":{"u":{"0":`, changed, `}}}],"v":${n + 1},"base":${n}}]`);
  });
}

const tabs = $("[data-tabs]");
if (tabs) {
  const panels = [...tabs.querySelectorAll(".tab")];
  const bar = document.createElement("div");
  bar.setAttribute("role", "tablist");
  bar.setAttribute("aria-label", "The parts of an app");
  const show = (i, focus) => panels.forEach((panel, j) => {
    const tab = bar.children[j];
    panel.hidden = i !== j;
    tab.setAttribute("aria-selected", i === j);
    tab.tabIndex = i === j ? 0 : -1;
    if (focus && i === j) tab.focus();
  });
  panels.forEach((panel, i) => {
    const tab = document.createElement("button");
    tab.type = "button";
    tab.id = "tab-" + i;
    tab.textContent = $("h3", panel).textContent;
    tab.setAttribute("role", "tab");
    tab.setAttribute("aria-controls", panel.id = "panel-" + i);
    panel.setAttribute("role", "tabpanel");
    panel.setAttribute("aria-labelledby", tab.id);
    tab.addEventListener("click", () => show(i));
    tab.addEventListener("keydown", (e) => {
      const by = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
      if (by) show((i + by + panels.length) % panels.length, true);
    });
    bar.append(tab);
  });
  tabs.prepend(bar);
  tabs.classList.add("on");
  show(0);
}

const toc = [...document.querySelectorAll(".toc a")];
if (toc.length) {
  const heads = toc.map((a) => document.getElementById(decodeURIComponent(a.hash.slice(1))));
  const mark = () => {
    const end = innerHeight + scrollY >= document.documentElement.scrollHeight - 4;
    const at = end ? heads.length - 1 : heads.findLastIndex((h) => h.getBoundingClientRect().top < 120);
    toc.forEach((a, i) => i === at ? a.setAttribute("aria-current", "true") : a.removeAttribute("aria-current"));
  };
  addEventListener("scroll", mark, { passive: true });
  mark();
}

const search = $(".search");
const input = $("input", search);
const list = $("ul", search);
const status = $("p", search);
const hint = status.textContent;
let index, on = 0;

const open = async () => {
  if (!search.open) search.showModal();
  input.select();
  if (index) return;
  try {
    index = (await (await fetch("search.json")).json()).map((e) => ({ ...e, low: e.t.toLowerCase(), title: (e.h || e.p).toLowerCase(), page: e.p.toLowerCase() }));
    find();
  } catch (e) {
    status.hidden = false;
    status.textContent = "The search didn't load. Reload the page to try again.";
  }
};

const find = () => {
  const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
  on = 0;
  if (!index || !words.length) {
    list.replaceChildren();
    status.hidden = false;
    status.textContent = hint;
    return;
  }
  const hits = [];
  for (const e of index) {
    let score = 0;
    for (const w of words) {
      const s = (e.title.startsWith(w) ? 30 : e.title.includes(w) ? 20 : 0) + (e.page.includes(w) ? 5 : 0) + Math.min(5, e.low.split(w).length - 1);
      if (!s) { score = 0; break; }
      score += s;
    }
    if (score) hits.push({ e, score });
  }
  hits.sort((a, b) => b.score - a.score);
  list.replaceChildren(...hits.slice(0, 12).map(({ e }, i) => {
    const li = document.createElement("li");
    const a = document.createElement("a");
    const title = document.createElement("b");
    const text = document.createElement("small");
    a.href = e.u;
    title.textContent = e.h ? `${e.p}: ${e.h}` : e.p;
    const at = Math.max(0, e.low.indexOf(words[0]) - 40);
    text.textContent = (at ? "…" : "") + e.t.slice(at, at + 130).trim() + "…";
    a.append(title, text);
    li.append(a);
    li.classList.toggle("on", i === 0);
    return li;
  }));
  status.hidden = hits.length > 0;
  status.textContent = `Nothing found for “${input.value}”.`;
};

$("[data-search-open]").addEventListener("click", open);
input.addEventListener("input", find);
search.addEventListener("click", (e) => {
  if (e.target === search || e.target.closest("a")) search.close();
});
search.addEventListener("keydown", (e) => {
  const items = [...list.children];
  if (e.key === "Enter" && e.target === input && items[on]) {
    e.preventDefault();
    $("a", items[on]).click();
  }
  if ((e.key !== "ArrowDown" && e.key !== "ArrowUp") || !items.length) return;
  e.preventDefault();
  on = (on + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length;
  items.forEach((li, i) => li.classList.toggle("on", i === on));
  items[on].scrollIntoView({ block: "nearest" });
});
document.addEventListener("keydown", (e) => {
  if (search.open || e.target.closest("input, textarea, select")) return;
  if (e.key === "/" || (e.key === "k" && (e.metaKey || e.ctrlKey))) {
    e.preventDefault();
    open();
  }
});
