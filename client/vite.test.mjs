// node client/vite.test.mjs
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import live, { islandName, islandMap, findIslands, islandsModule, findComponents, componentModule, goPackage, kitName, findKits, isScript, snakeName } from "./vite.js";

let failed = 0;
const check = (ok, what) => {
  if (!ok) {
    console.log("FAIL", what);
    failed++;
  }
};

check(islandName("date_picker.vue") === "DatePicker", "snake case");
check(islandName("DatePicker.vue") === "DatePicker", "pascal case");
check(islandName("stars.jsx") === "Stars", "lower case");
check(islandName("HTMLView.tsx") === "HtmlView", "acronym, as the server spells it");

const root = fs.mkdtempSync(path.join(os.tmpdir(), "live-vite-"));
fs.mkdirSync(path.join(root, "views/sub"), { recursive: true });
fs.writeFileSync(path.join(root, "views/stars.jsx"), "export default function Stars() {}");
fs.writeFileSync(path.join(root, "views/sub/DatePicker.vue"), "<script setup></script>");
fs.writeFileSync(path.join(root, "views/page.html"), "<p>page</p>");

check(findIslands(path.join(root, "views")).length === 2, "finds .jsx and .vue, not .html");
const plugin = live({ dir: "views", views: "templates" });
plugin.configResolved({ root });
check(plugin.resolveId("virtual:live-islands") === "\0virtual:live-islands", "resolves the virtual module");
const mod = plugin.load("\0virtual:live-islands");
check(mod.includes('register("Stars"') && mod.includes('import("react-dom/client")'), "a React island");
check(mod.includes('register("DatePicker"') && mod.includes('import("vue")'), "a Vue island");
check(plugin.transform("x", "/app/resources/js/app.ts").code.startsWith('import "virtual:live-islands";'), "the app entry imports it");
check(plugin.transform("x", "/app/resources/js/other.js") === undefined, "other modules are left alone");

let dup = "";
try {
  islandsModule(["/a/stars.jsx", "/b/Stars.vue"]);
} catch (e) {
  dup = e.message;
}
check(/both the island Stars/.test(dup), "two files, one island");

// Before live.js runs, registrations queue on window.__lvIslands.
globalThis.window = {};
new Function(mod.replace(/import\(/g, "Promise.resolve("))();
check(window.__lvIslands.length === 2, "registrations queue until live.js");

// Component scripts.
fs.mkdirSync(path.join(root, "templates/components"), { recursive: true });
fs.mkdirSync(path.join(root, "templates/islands"), { recursive: true });
fs.writeFileSync(path.join(root, "templates/islands/star-rating.vue"), "<script setup></script>");
fs.writeFileSync(path.join(root, "templates/components/product_card.html"), `<div><StarRating :value=".Rating" /></div>
<script setup lang="ts">
  import StarRating from "../islands/star-rating.vue";
  import { Chart } from "chart.js/auto";
  const c: number = 1;
  onDestroy(() => Chart);
</script>
<script>const shared = 1;</script>
<script inline>no()</script>
<script type="application/json">{}</script>`);
fs.writeFileSync(path.join(root, "templates/components/only_islands.html"), `<div><StarRating /></div>
<script setup>import StarRating from "../islands/star-rating.vue";</script>`);
fs.writeFileSync(path.join(root, "templates/page.html"), `<script setup>
  import ProductCard from "./components/product_card"; import OnlyIslands from "./components/only_islands"
</script>
<ProductCard /><OnlyIslands />`);
fs.writeFileSync(path.join(root, "templates/components/with_util.html"), `<i></i>
<script setup>import Util from "./util"; import ProductCard from "./product_card.html"; import Card from "@/components/only_islands"; import Lib from "@/lib/x"; Util(el); Lib()</script>`);
const comps = findComponents(path.join(root, "templates"));
check(comps.length === 3, "a page of component imports has no script");
const util = componentModule(fs.readFileSync(path.join(root, "templates/components/with_util.html"), "utf8"), path.join(root, "templates/components/with_util.html"), path.join(root, "templates")).code;
check(util.includes('import Util from "./util"') && !util.includes("product_card"), "drops component imports, keeps a script's");
check(!util.includes("only_islands") && util.includes('import Lib from "@/lib/x"'), "@/ is a component's from the root, else Vite's alias");
const card = comps.find((c) => c.tag === "product-card");
check(card && card.script && card.lang === "ts" && card.islands[0] === path.join(root, "templates/islands/star-rating.vue"), "reads a component");
const only = comps.find((c) => c.tag === "only-islands");
check(only && !only.script && only.islands.length === 1, "island imports alone are no script");

const cm = componentModule(fs.readFileSync(card.file, "utf8")).code;
check(cm.startsWith('import { Chart } from "chart.js/auto";\nconst shared = 1;\nexport default ({ el, props'), "hoists imports, then the plain script");
check(!cm.includes("star-rating") && !cm.includes("no()") && !cm.includes("application/json"), "leaves island imports, inline and data scripts out");

const idx = islandsModule([], comps);
check((idx.match(/register\("StarRating"/g) || []).length === 1, "an island two components import registers once");
check(idx.includes('"product-card": () => import(') && idx.includes('product_card.html?live-script&lang.ts'), "registers the component's script");
check(!idx.includes('"only-islands"'), "no loader for a template without code");

const id = card.file + "?live-script&lang.js";
check(plugin.resolveId(id) === id, "resolves a script id");
const loaded = plugin.load.call({ addWatchFile() {} }, path.join(root, "templates/components/only_islands.html") + "?live-script&lang.js");
check(loaded.code === "export default null;\n", "loads a script module");

const fromFile = componentModule(`<canvas></canvas>\n<script setup src="./chart.ts"></script>\n<script>const a = 1;</script>`).code;
check(fromFile === 'const a = 1;\nexport { default } from "./chart.ts";\n', "setup src re-exports the file");

// Co-located: a template beside Go files, anywhere in the app.
fs.mkdirSync(path.join(root, "handlers/pages"), { recursive: true });
fs.mkdirSync(path.join(root, "notes"), { recursive: true });
fs.writeFileSync(path.join(root, "handlers/pages/dashboard.go"), "package pages\n");
fs.writeFileSync(path.join(root, "handlers/pages/dashboard.html"), "<div><script setup>import Chart from \"../../islands/chart.vue\"\nconsole.log(1)</script></div>");
fs.writeFileSync(path.join(root, "notes/readme.html"), "<div><script setup>console.log(2)</script></div>");
const colo = findComponents(root, path.join(root, "templates"), true);
check(colo.length === 1 && colo[0].tag === "dashboard" && colo[0].script, "finds a template beside Go files");
check(colo[0].islands[0] === path.join(root, "islands/chart.vue"), "resolves its islands from its folder");
fs.mkdirSync(path.join(root, "handlers/components"), { recursive: true });
fs.writeFileSync(path.join(root, "handlers/components/card.go"), "package components\n");
fs.writeFileSync(path.join(root, "handlers/components/card.html"), "<i></i>");
fs.writeFileSync(path.join(root, "handlers/pages/orders.html"), "<div><script setup>import Card from \"@/handlers/components/card\"\nimport Chart from \"@/islands/chart.vue\"\nimport Lib from \"@/lib/x\"</script></div>");
const at = findComponents(root, [root, path.join(root, "templates")], true).find((c) => c.tag === "orders");
check(at.islands[0] === path.join(root, "islands/chart.vue"), "@/ islands from the app's root");
const atMod = componentModule(fs.readFileSync(path.join(root, "handlers/pages/orders.html"), "utf8"), path.join(root, "handlers/pages/orders.html"), [root]).code;
check(!atMod.includes("handlers/components/card") && atMod.includes('"@/lib/x"'), "@/ components from the app's root, other @/ left to Vite: " + atMod);

fs.rmSync(root, { recursive: true });
{
  const root = "/app";
  const map = islandMap(["/app/resources/js/islands/Crud.vue"], [{ islands: ["/app/handlers/pages/x/star_rating.jsx"] }], root);
  check(map.Crud === "/resources/js/islands/Crud.vue" && map.StarRating === "/handlers/pages/x/star_rating.jsx", "the dev island map: " + JSON.stringify(map));
}

{
  check(goPackage("github.com/liveforge/liveui/dialog") && !goPackage("lodash") && !goPackage("./x") && !goPackage("@scope/x"), "Go package paths");
  check(isScript("/c/x.html?live-script&lang.js") && isScript("/@fs/k/x.html?import&v=1a&live-script&lang.js") && !isScript("/c/x.html?import") && !isScript("/c/x.html?live-scripts"), "a component's script, with Vite's query before the marker");
  check(kitName("github.com/liveforge/liveui") === "liveui" && kitName("example.com/UI_Kit/v2") === "ui-kit", "kit names as the server spells them");

  // A kit npm installed: its components' tags carry its name, and a
  // template's Go-package import is the server's, not Vite's.
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "live-kit-"));
  const kit = path.join(root, "node_modules/liveui");
  fs.mkdirSync(path.join(kit, "dialog"), { recursive: true });
  fs.writeFileSync(path.join(kit, "live-kit.json"), '{"module": "github.com/liveforge/liveui"}');
  fs.writeFileSync(path.join(kit, "dialog/dialog.go"), "package dialog");
  fs.writeFileSync(path.join(kit, "dialog/dialog.html"), "<dialog><script setup>const open = 1</script></dialog>");
  fs.mkdirSync(path.join(root, "node_modules/other"));
  const kits = findKits(root);
  check(kits.length === 1 && kits[0].prefix === "liveui--", "finds kits by live-kit.json: " + JSON.stringify(kits));
  const kc = findComponents(kits[0].dir, [kits[0].dir], true, kits[0].prefix);
  check(kc.length === 1 && kc[0].tag === "liveui--dialog", "a kit component's tag: " + JSON.stringify(kc));
  const plugin = live({ dir: "views", views: "views" });
  plugin.configResolved({ root });
  check(plugin.load("\0virtual:live-islands").includes('"liveui--dialog"'), "kit scripts are registered");

  const src = '<div><script setup>import Dialog from "github.com/liveforge/liveui/dialog"\nimport x from "lodash"\nconst a = x</script></div>';
  const code = componentModule(src, path.join(root, "page.html"), [root]).code;
  check(!code.includes("github.com") && code.includes('"lodash"'), "Go-package imports go, npm ones stay: " + code);
  const named = componentModule('<div><script setup>import { Row, Col } from "github.com/liveforge/liveui/components"\nimport { ref } from "vue"\nconst a = ref(1)</script></div>', path.join(root, "page.html"), [root]).code;
  check(!named.includes("github.com") && named.includes('import { ref } from "vue"'), "named Go-package imports go, npm ones stay: " + named);
  check(snakeName("CartItem") === "cart_item" && snakeName("HTMLView") === "html_view" && snakeName("Row") === "row", "template names as the server spells them");
  fs.mkdirSync(path.join(root, "components"));
  fs.writeFileSync(path.join(root, "components/page_header.html"), "<h1></h1>");
  fs.writeFileSync(path.join(root, "components/empty_state.html"), "<p></p>");
  fs.writeFileSync(path.join(root, "components/util.js"), "export const a = 1;");
  const folder = componentModule('<div><script setup>import { PageHeader, EmptyState } from "@/components"\nimport { a } from "./components/util.js"\nimport { Missing } from "./components"\nconst b = a</script></div>', path.join(root, "page.html"), [root]).code;
  check(!folder.includes("PageHeader") && folder.includes('import { a } from "./components/util.js"') && folder.includes("Missing"), "braces from a folder of templates go, scripts' stay: " + folder);
  fs.mkdirSync(path.join(root, "format"));
  fs.writeFileSync(path.join(root, "format/format.go"), "package format");
  fs.mkdirSync(path.join(root, "js"));
  fs.writeFileSync(path.join(root, "js/index.js"), "export default 1;");
  const helpers = componentModule('<div><script setup>import { Commas, Tone } from "./format"\nimport format from "@/format"\nimport ui from "./components"\nimport kit from "github.com/acme/kit/components"\nimport lib from "./js"\nimport axios from "axios"\nimport { Chart } from "chart.js/auto"\nconst a = [lib, axios, Chart]</script></div>', path.join(root, "page.html"), [root]).code;
  check(!/Commas|import format|import ui|import kit/.test(helpers) && /import lib from "\.\/js"/.test(helpers) && /import axios/.test(helpers) && /chart\.js\/auto/.test(helpers), "Go helpers and namespaces go, scripts' stay: " + helpers);
  fs.mkdirSync(path.join(root, "node_modules/socket.io"));
  const kept = componentModule('<div><script setup>import Io from "socket.io/client"\nconst a = Io</script></div>', path.join(root, "page.html"), [root]).code;
  check(kept.includes('"socket.io/client"'), "an npm package with a dot stays: " + kept);
  fs.rmSync(root, { recursive: true });
}

{
  // laravel-go-liveview is a kit too: its ui folder, tagged live--.
  check(kitName("github.com/liveforge/laravel-go-liveview") === "live", "liveview's own kit is live");
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "live-ui-"));
  const pkg = path.join(root, "node_modules/laravel-go-liveview");
  fs.mkdirSync(path.join(pkg, "ui"), { recursive: true });
  fs.mkdirSync(path.join(pkg, "examples/shop"), { recursive: true });
  fs.writeFileSync(path.join(pkg, "live-kit.json"), '{"module": "github.com/liveforge/laravel-go-liveview", "dir": "ui"}');
  fs.writeFileSync(path.join(pkg, "ui/dialog.go"), "package ui");
  fs.writeFileSync(path.join(pkg, "ui/dialog.html"), '<dialog><script setup src="./dialog.js"></script></dialog>');
  fs.writeFileSync(path.join(pkg, "examples/shop/cart.go"), "package shop");
  fs.writeFileSync(path.join(pkg, "examples/shop/cart.html"), "<div><script setup>const a = 1</script></div>");
  const kits = findKits(root);
  const kc = kits.length === 1 ? findComponents(kits[0].dir, [kits[0].dir], true, kits[0].prefix) : [];
  check(kc.length === 1 && kc[0].tag === "live--dialog", "the ui folder alone, tagged live--: " + JSON.stringify(kc));
  const code = componentModule('<div><script setup>import {\n  Button,\n  Dialog,\n} from "live/ui"\nimport Card from "live/ui"\nimport { ref } from "vue"\nconst a = ref(1)</script></div>', path.join(root, "page.html"), [root]).code;
  check(!code.includes("live/ui") && code.includes('import { ref } from "vue"'), "live/ui imports are the server's: " + code);
  fs.rmSync(root, { recursive: true });
}

console.log(failed ? `${failed} failed` : "ok");
process.exit(failed ? 1 : 0);
