// node client/errors.test.mjs: the dev error page's stack and source map reading.
import assert from "node:assert/strict";
import { frames, own, original } from "./errors.js";

const chrome = frames(`TypeError: no
    at setup (http://localhost:5173/resources/js/components/Form.vue?t=1:67:5)
    at callWithErrorHandling (http://localhost:5173/node_modules/.vite/deps/vue.js:199:1)
    at http://localhost:8000/_live/live.js:984:20`);
assert.equal(chrome.length, 3);
assert.deepEqual(chrome[0], { fn: "setup", url: "http://localhost:5173/resources/js/components/Form.vue?t=1", line: 67, col: 5 });
assert.equal(chrome.filter(own).length, 1);

const firefox = frames("setup@http://localhost:5173/resources/js/components/Form.vue:12:3\nmount@http://localhost:8000/_live/live.js:9:1");
assert.deepEqual(firefox[0], { fn: "setup", url: "http://localhost:5173/resources/js/components/Form.vue", line: 12, col: 3 });

// generated line 3, column 1 is original line 67 of source 0.
assert.deepEqual(original({ mappings: ";;AAkEA" }, 3, 1), { source: 0, line: 67 });
assert.equal(original({ mappings: ";;AAkEA" }, 2, 1), null);
console.log("ok");
