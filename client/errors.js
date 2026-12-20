// errors.js: the development page of an error in the browser (an island
// that failed to mount or render, a component script), laid out as the
// framework's debug page is: the error, the source around the line that
// threw (read through the module's source map, so a .vue file shows as
// written) and the stack. live.js loads it only under Config.Dev.

const esc = (t) => String(t).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

// frames parses a stack, Chrome's (at fn (url:line:col)) or Firefox's and
// Safari's (fn@url:line:col).
export function frames(stack) {
  const out = [];
  for (const raw of String(stack || "").split("\n")) {
    const line = raw.trim();
    let m = /^at (?:(.*?) \()?(.+?):(\d+):(\d+)\)?$/.exec(line);
    if (!m) m = /^(.*?)@(.+?):(\d+):(\d+)$/.exec(line);
    if (m) out.push({ fn: m[1] || "", url: m[2], line: +m[3], col: +m[4] });
  }
  return out;
}

// own reports whether a frame is the app's code, not the runtime's or a
// dependency's.
export function own(f) {
  return /^https?:/.test(f.url) && !/\/_live\/|\/node_modules\/|\/\.vite\/deps\/|\/@vite\/|\/@id\/|runtime-(core|dom)|chunk-/.test(f.url);
}

const B64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

// original maps a generated line and column (1-based line, 1-based col)
// through a source map to {source, line} (1-based), or null.
export function original(map, line, col) {
  const lines = map.mappings.split(";");
  let src = 0, oline = 0, ocol = 0, best = null;
  for (let i = 0; i < lines.length; i++) {
    let gcol = 0;
    for (const seg of lines[i].split(",")) {
      if (!seg) continue;
      const v = [];
      let shift = 0, n = 0;
      for (const ch of seg) {
        const d = B64.indexOf(ch);
        n += (d & 31) << shift;
        if (d & 32) shift += 5;
        else {
          v.push(n & 1 ? -(n >> 1) : n >> 1);
          n = shift = 0;
        }
      }
      gcol += v[0];
      if (v.length >= 4) {
        src += v[1];
        oline += v[2];
        ocol += v[3];
        if (i === line - 1 && gcol <= col - 1) best = { source: src, line: oline + 1 };
      }
    }
    if (i === line - 1) break;
  }
  return best;
}

// source finds the text around frame f: the original file's when the
// module carries a source map, else the module's own.
async function source(f) {
  const text = await fetch(f.url, { credentials: "same-origin" }).then((r) => (r.ok ? r.text() : null)).catch(() => null);
  if (text == null) return null;
  const path = new URL(f.url, location.href).pathname.replace(/^\//, "");
  const m = /\/\/# sourceMappingURL=data:application\/json;(?:charset=utf-8;)?base64,([A-Za-z0-9+/=]+)\s*$/.exec(text);
  if (m) {
    try {
      const map = JSON.parse(decodeURIComponent(escape(atob(m[1]))));
      const at = original(map, f.line, f.col);
      if (at && map.sourcesContent && map.sourcesContent[at.source] != null) {
        return { path, line: at.line, lines: map.sourcesContent[at.source].split("\n") };
      }
    } catch (e) {}
  }
  return { path, line: f.line, lines: text.split("\n") };
}

// page is the error's page, as HTML.
export async function page(where, err, nonce) {
  const name = (err && err.name) || "Error";
  const message = (err && err.message) || String(err);
  const stack = (err && err.stack) || "";
  const fs = frames(stack);
  const at = fs.find(own) || fs[0];
  const src = at ? await source(at) : null;
  const location_ = src ? src.path + ":" + src.line : at ? at.url + ":" + at.line : "";
  let code = "";
  if (src) {
    const from = Math.max(1, src.line - 8), to = Math.min(src.lines.length, src.line + 8);
    for (let n = from; n <= to; n++) {
      code += '<span class="line' + (n === src.line ? " current" : "") + '"><span class="no">' + n + "</span>" + esc(src.lines[n - 1]) + "</span>";
    }
  }
  const row = (k, v) => '<div class="row"><dt>' + esc(k) + '</dt><i></i><dd>' + esc(v) + "</dd></div>";
  return (
    '<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>' + esc(message) + "</title><style" + (nonce ? ' nonce="' + esc(nonce) + '"' : "") + ">" + STYLE + "</style></head><body>" +
    '<div class="bar"><span class="dot">!</span>Script Error</div>' +
    '<section class="head"><h1>' + esc(name) + '</h1><div class="loc">' + esc(location_) + '</div><p class="msg">' + esc(message) + "</p>" +
    '<div class="badge">LIVE <b>' + esc(where) + "</b></div>" +
    '<div class="url"><span class="pill red">JS</span>' + esc(location.href) + "</div></section>" +
    '<section class="diag">' +
    (src ? '<h2>Source</h2><details open><summary><span class="sdot"></span>' + esc(location_) + "</summary><pre><code>" + code + "</code></pre></details>" : "") +
    (stack ? "<details><summary>Stack trace</summary><pre class=\"stack\">" + esc(stack) + "</pre></details>" : "") +
    "</section>" +
    '<section class="ctx"><h2>Context</h2><dl>' + row("Where", where) + row("URL", location.href) + row("User agent", navigator.userAgent) + "</dl></section>" +
    "</body></html>"
  );
}

const STYLE =
  "*{box-sizing:border-box}body{margin:0;background:#fafafa;color:#0a0a0a;font:14px/1.5 ui-sans-serif,system-ui,-apple-system,sans-serif}" +
  "section,.bar{max-width:80rem;margin:0 auto;border-left:1px dashed #d4d4d4;border-right:1px dashed #d4d4d4}" +
  ".bar{display:flex;align-items:center;gap:.5rem;height:56px;padding:0 1.5rem;font-weight:500;border-bottom:1px dashed #d4d4d4;max-width:none}" +
  ".dot{display:inline-flex;align-items:center;justify-content:center;width:18px;height:18px;border-radius:6px;background:#f43f5e;color:#fff;font-size:11px;font-weight:700}" +
  "section{padding:3.5rem;border-bottom:1px dashed #d4d4d4}h1{font-size:1.875rem;font-weight:600;margin:0 0 1.25rem}" +
  ".loc{font:12px ui-monospace,monospace;color:#737373;margin-bottom:1.25rem}.msg{font-size:1.25rem;font-weight:300;color:#262626;margin:0 0 2rem}" +
  ".badge{display:inline-block;font:13px ui-monospace,monospace;color:#a3a3a3;background:#fff;border:1px solid #e5e5e5;border-radius:6px;padding:2px 6px;margin-bottom:2rem}.badge b{color:#737373;font-weight:400}" +
  ".url{display:flex;align-items:center;gap:.75rem;background:#fff;border:1px solid #e5e5e5;border-radius:.5rem;padding:.5rem;font-weight:300;word-break:break-all}" +
  ".pill{font:600 12px ui-monospace,monospace;padding:2px 6px;border-radius:4px;background:rgba(0,0,0,.08)}.pill.red{background:#e11d48;color:#fff}" +
  "h2{font-size:1.125rem;font-weight:600;margin:0 0 .75rem}.diag{display:flex;flex-direction:column;gap:1rem}" +
  "details{border:1px solid #e5e5e5;border-radius:.5rem;overflow:hidden;background:#fff}summary{display:flex;align-items:center;gap:.75rem;padding:.75rem 1rem;font:12px ui-monospace,monospace;cursor:pointer}" +
  ".sdot{width:8px;height:8px;border-radius:50%;background:#f43f5e}pre{margin:0;background:#fafafa;border-top:1px solid #f5f5f5;overflow:auto;font:13px/1.7 ui-monospace,monospace}" +
  "code{display:block;padding:.75rem 0}.line{display:block;padding:0 1rem;white-space:pre}.line.current{background:#ffe4e6}.no{display:inline-block;width:3rem;color:#a3a3a3;user-select:none}" +
  ".stack{padding:1rem;font-size:12px}dl{margin:0}.row{display:flex;align-items:baseline;gap:.5rem;font:13px ui-monospace,monospace}" +
  "dt{text-transform:uppercase;color:#737373}.row i{flex:1;border-bottom:2px dotted #d4d4d4}dd{margin:0;max-width:60%;text-align:right;word-break:break-all}";
