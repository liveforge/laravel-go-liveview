// live.js: the browser half of a live page. It joins the page's session
// over a websocket, sends lv-* events and morphs the page with replies.
(() => {
  "use strict";
  const MAX_UPLOAD = Number("__LIVE_MAX_UPLOAD__");
  const PREFIX = "__LIVE_PREFIX__";
  // The page's Content-Security-Policy nonce (Config.Nonce), for the
  // <style> elements this script adds and the scripts a navigate brings.
  const NONCE = (document.currentScript || document.querySelector("script[nonce]") || {}).nonce || "";
  // DOM event listened for -> the lv-* name templates use.
  const EVENTS = {
    click: "click", dblclick: "dblclick", submit: "submit", change: "change", input: "input",
    keydown: "keydown", keyup: "keyup", focusin: "focus", focusout: "blur",
    mouseover: "mouseenter", mouseout: "mouseleave",
  };
  const KEYS = { enter: "Enter", escape: "Escape", esc: "Escape", space: " ", tab: "Tab",
    up: "ArrowUp", down: "ArrowDown", left: "ArrowLeft", right: "ArrowRight",
    delete: "Delete", backspace: "Backspace" };
  const timers = new WeakMap();

  // Islands: client components mounted where a template calls island.
  // Live.island(name, mount) registers one; mount(el, props, live)
  // returns {update(props), destroy()} (or nothing). Live.lazyIsland(name,
  // load) registers one whose mount load() resolves to, fetched only when
  // a page shows it. data-lv-load says when: eager (default), visible or
  // idle. The element's server-rendered children show until it mounts.
  const registry = new Map();
  // bodyServer is <body>'s children as the server sent them, so a visit
  // keeps what scripts appended there since.
  let bodyServer = null;
  const roots = [];
  const Live = (window.Live = window.Live || {});
  Live.island = (name, mount) => {
    registry.set(name, { mount });
    roots.forEach((r) => mountIslands(r));
  };
  Live.lazyIsland = (name, load) => {
    registry.set(name, { load });
    roots.forEach((r) => mountIslands(r));
  };
  // Component scripts: Live.components({tag: () => import(module)})
  // registers the loaders /_live/components.js lists. A module's default
  // export is its <script setup>, run for each element marked
  // data-lv-setup when it appears; importing it runs its plain script.
  const loaders = new Map();
  const modules = new Map(); // tag -> promise of the setup function
  // Messages the server sends with live.Send: Live.on(name, fn) hears
  // every one named name, whichever live root it reaches, and returns
  // a function that stops listening.
  const listeners = new Map(); // name -> Set of fns
  Live.on = (name, fn) => {
    if (typeof fn !== "function") throw new Error("live: Live.on(" + JSON.stringify(name) + ") takes a function");
    if (!listeners.has(name)) listeners.set(name, new Set());
    listeners.get(name).add(fn);
    return () => listeners.get(name).delete(fn);
  };
  Live.components = (map) => {
    for (const [tag, load] of Object.entries(map)) loaders.set(tag, load);
    roots.forEach((r) => {
      mountSetups(r);
      mountPage(r);
    });
  };
  // Live.scan() starts the component scripts of markup a page's own
  // script added (a row cloned from a <template>), and ends those of
  // markup it removed.
  Live.scan = () => roots.forEach((r) => mountSetups(r));
  for (const [tag, load] of Object.entries(window.__lvComponents || {})) loaders.set(tag, load);
  window.__lvComponents = {};

  // Islands registered before this script ran (the Vite plugin's).
  for (const [name, load] of window.__lvIslands || []) registry.set(name, { load });
  window.__lvIslands = [];

  function start(root) {
    const sid = root.getAttribute("data-lv-session");
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    // The page's transport: the server picks it by use (Config.Transport).
    // The messages and diffs are the same on each.
    let transport = root.getAttribute("data-lv-transport") || "websocket";
    let ws, es, conn = null;
    let ref = 0;
    // This load of the page: only it takes its session back from a
    // connection the server doesn't know is dead.
    const key = Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(16).padStart(2, "0")).join("");
    const queue = [];
    let joined = false;
    let retry = 0;
    let dropped = false;
    let stopped = false;
    let attempts = 0; // websockets tried in the background since one last worked
    let switching = false; // messages wait while a websocket takes over from HTTP
    let standIn = null; // starts that timer
    let connecting = null; // the websocket being tried
    let waiting = 0; // the timer until HTTP stands in for a websocket that isn't up
    let joinedOnce = false; // a join's reply came before: the next is a rejoin
    root.lvV = 0; // the version of the trees this page holds

    // eager says the first join is under way over HTTP: a message needn't
    // wait for its reply. It says so (j), and the server joins first if
    // the message is the one to arrive.
    const eager = () => !joined && !joinedOnce && conn === post;
    const send = (msg) => {
      msg.ref = ++ref;
      // Where the page is, for a handler that moves it: the server then
      // answers with the page there (see moved).
      if (msg.t === "event" && root === roots.find((r) => r.isConnected)) msg.at = new URL(here).pathname;
      if (msg.c === "ahead") return msg.ref; // of a component the server hasn't drawn
      if ((joined || eager()) && conn && !switching) conn(msg);
      else queue.push(msg);
      // Something to say and no websocket to say it on: HTTP takes it.
      if (!conn && transport === "websocket" && standIn) standIn(150);
      // A websocket slow to take over doesn't hold it up.
      if (switching && connecting) setTimeout(connecting.leave, 250);
      return msg.ref;
    };
    root.lvSend = send;
    // The page's delegated listeners, added to each <Teleport> outlet too.
    root.lvListeners = [];
    const aroundListeners = [];
    const listen = (t, fn) => {
      root.addEventListener(t, fn);
      // A live layout's own elements: what is around the root.
      const around = (ev) => { if (ev.target instanceof Element && inLayout(root, ev.target)) fn(ev); };
      document.body.addEventListener(t, around);
      aroundListeners.push([t, around]);
      root.lvListeners.push([t, fn]);
      for (const o of outlets) if (o.lvRoot === root) o.addEventListener(t, fn);
    };
    root.lvJoined = () => joined;
    root.lvIslands = new Map();
    root.lvSetups = new Map();
    root.lvAhead = new Map(); // place -> how a closed component looks open
    root.lvLater = []; // what the user did in one the server hasn't drawn or loaded yet
    root.lvFilled = new Set(); // the controls of those loading: see baseline
    root.lvPatches = new Map(); // ref -> how the address changes once its reply is applied
    root.lvWaiters = new Map(); // ref -> the resolve of a live.call
    root.lvSubmits = new Map(); // ref -> form, its lifetime and whether to focus
    const validateTimers = new WeakMap();
    const dismissals = new Set();
    const invalidForms = new Map(); // form -> fields marked by its current failure
    const dismiss = (id) => {
      if (!id || stopped) return;
      // The ref that closed it goes first: a reply drawn with the dialog
      // still open would show it again.
      if (root.lvPage && root.lvPage.ready) root.lvPage.flush();
      dismissals.add(send({ t: "event", name: "$dismissErrors", args: { id } }));
    };
    function resetValidation(form) {
      clearTimeout(validateTimers.get(form));
      form.lvTouched = null;
      form.lvLifetime = (form.lvLifetime || 0) + 1;
      const id = form.lvFailure;
      form.lvFailure = null;
      invalidForms.delete(form);
      for (const el of form.elements) {
        if (!el.hasAttribute("data-lv-invalid") && !el.hasAttribute("data-lv-edited")) continue;
        el.removeAttribute("data-lv-invalid");
        el.removeAttribute("data-lv-edited");
        el.removeAttribute("aria-invalid");
        for (const note of notes(el)) {
          note.hidden = true;
          note.setAttribute("data-lv-hidden", "");
        }
      }
      dismiss(id);
    }
    // Native dialog.close(), Escape, hidden branches and page refs can
    // dismiss a form without an event handler on the server. Observe only
    // visibility attributes, including in teleported dialogs.
    const closedForms = (changes) => {
      const closed = new Set();
      for (const { target, attributeName, oldValue } of changes) {
        if (attributeName === "open") {
          if (target.tagName !== "DIALOG" || oldValue === null) continue;
        } else if (oldValue !== null) continue;
        if (!owns(root, target)) continue;
        if (target.tagName === "FORM") closed.add(target);
        for (const form of target.querySelectorAll("form")) closed.add(form);
      }
      for (const form of closed) resetValidation(form);
    };
    const visibility = new MutationObserver(closedForms);
    visibility.observe(document.body, { subtree: true, attributes: true, attributeOldValue: true, attributeFilter: ["open", "hidden"] });
    listen("reset", (ev) => {
      if (!(ev.target instanceof HTMLFormElement)) return;
      queueMicrotask(() => {
        if (!ev.defaultPrevented) resetValidation(ev.target);
      });
    });
    root.lvLifetimeOf = (form) => {
      closedForms(visibility.takeRecords());
      return form.lvLifetime || 0;
    };
    root.lvTrackForm = (ref, form, focus, lifetime = root.lvLifetimeOf(form)) => {
      root.lvSubmits.set(ref, { form, focus, lifetime });
    };
    // Records what a patch changes, for the onUpdate of the instances
    // around it; read synchronously, so the callback has nothing to do.
    root.lvObs = new MutationObserver(() => {});
    root.lvObs.observe(root, { subtree: true, childList: true, attributes: true, characterData: true });
    root.lvTrees = { statics: {}, strs: {}, trees: {}, streams: {} };
    watchDrift(root);
    roots.push(root);
    teleport(root);
    trapFocus(root);
    mountIslands(root);
    mountSetups(root);
    mountPage(root);
    holdLoading(root, true);
    root.addEventListener("input", (ev) => modelInput(root, ev));
    root.addEventListener("change", (ev) => modelInput(root, ev));

    // Typed input outlives a lost session: before the reload a gone
    // session asks for, the root's bound fields and form values are kept
    // for this address; once the new page joins they go back: bound
    // fields by $set, each form to the page's Recover (if it has one),
    // then into the inputs, checked again where the form validates.
    // Passwords, files and hidden inputs are not kept.
    const recoverKey = () => "lv-recover:" + location.pathname + location.search + ":" + roots.indexOf(root);
    const secret = (el) => el.type === "password" || el.type === "file" || el.type === "hidden";
    const keepInput = () => {
      const binds = [], forms = [];
      for (const el of all(root, "[lv-bind]")) {
        if (secret(el) || (el.type === "radio" && !el.checked)) continue;
        let value = el.value;
        if (el.type === "checkbox") value = el.checked;
        else if (el.tagName === "SELECT" && el.multiple) value = [...el.selectedOptions].map((o) => o.value);
        binds.push({ c: scope(root, el), field: el.getAttribute("lv-bind"), value });
      }
      all(root, "form[lv-submit]").forEach((form, i) => {
        const data = formArgs(form);
        for (const el of form.elements) if (el.name && secret(el)) delete data[el.name];
        forms.push({ i, c: scope(root, form), handler: form.getAttribute("lv-submit"), data });
      });
      try { sessionStorage.setItem(recoverKey(), JSON.stringify({ binds, forms, at: Date.now() })); } catch (e) {}
    };
    const restoreInput = () => {
      let saved;
      try {
        saved = JSON.parse(sessionStorage.getItem(recoverKey()) || "null");
        sessionStorage.removeItem(recoverKey());
      } catch (e) {}
      if (!saved || Date.now() - saved.at > 10 * 60 * 1000) return;
      for (const b of saved.binds) {
        const set = () => send({ t: "event", c: b.c, name: "$set", args: { field: b.field, value: b.value } });
        loadingIn(root, b.c) ? later(root, b.c, b.field, set, true) : set();
      }
      const forms = all(root, "form[lv-submit]");
      for (const f of saved.forms) {
        const form = forms[f.i];
        if (!form || form.getAttribute("lv-submit") !== f.handler) continue;
        const recover = () => {
          const r = send({ t: "event", c: f.c, name: "$recover", args: { handler: f.handler, data: f.data } });
          root.lvWaiters.set(r, () => {
            for (const el of form.elements) {
              if (!el.name || !(el.name in f.data) || secret(el) || el.hasAttribute("lv-bind")) continue;
              const v = [].concat(f.data[el.name]).map(String);
              if (el.type === "checkbox" || el.type === "radio") el.checked = v.includes(el.value);
              else if (el.tagName === "SELECT" && el.multiple) for (const o of el.options) o.selected = v.includes(o.value);
              else el.value = v[0];
            }
            if (form.getAttribute("validate")) root.lvTrackForm(send({ t: "event", c: f.c, name: "$validate", args: { handler: f.handler, fields: Object.keys(f.data), data: formArgs(form) } }), form, false);
          });
        };
        loadingIn(root, f.c) ? later(root, f.c, form, () => form.isConnected && recover(), true) : recover();
      }
    };

    // What the event stream brings before the join's reply is read (a
    // Connected's patch can outrun it): applied right after it.
    let early = [];
    const pendingPosts = new Set();
    const receive = (root.lvReceive = (msg) => {
      if (stopped) return;
      if (msg.t === "reload") {
        keepInput();
        // A session the server lost (a restart, a deploy, a long sleep)
        // mounts again in place: the page is fetched and its root
        // swapped, keeping the scroll and what was typed. Anything else
        // (another user, a dropped connection) loads the page again.
        if ((msg.why === "unknown" || msg.why === "expired") && !root.lvRemounting && Date.now() - remounted > 10000) {
          root.lvRemounting = true;
          remounted = Date.now();
          stopped = true;
          if (msg.why) console.warn("live: the session is gone (" + msg.why + "); mounting the page again");
          return visit(new URL(location.href), { remount: true });
        }
        if (msg.why) console.warn("live: the session is gone (" + msg.why + "); reloading");
        return location.reload();
      }
      // The join's reply is every tree, as the server now has it.
      if (!joined && !pendingPosts.has(msg.ref)) {
        if (msg.t !== "render") {
          if (msg.t === "ok" && (!msg.ref || eager())) early.push(msg);
          return;
        }
        joined = true;
        retry = 0;
        clearTimeout(waiting);
        waiting = 0;
        root.classList.add("lv-connected");
        offline(root, false);
        if (dropped) setupCalls(root, "reconnect");
        dropped = false;
        queue.splice(0).forEach((m) => conn(m));
        seen(root);
      }
      const dismissed = dismissals.delete(msg.ref);
      const submitted = root.lvSubmits.get(msg.ref);
      root.lvSubmits.delete(msg.ref);
      // moved: the page at the address its handler moved it to, which the
      // server sends without being asked.
      const moved = msg.url && !msg.ref;
      const how = moved ? {} : root.lvPatches.get(msg.ref);
      root.lvPatches.delete(msg.ref);
      if (moved) remember();
      // An intervening join or resync may already include this save.
      // Keep its feedback and commands without rolling back newer trees.
      if (msg.v && msg.v <= root.lvV && pendingPosts.has(msg.ref)) {
        msg = { ...msg, trees: null, v: 0, base: 0 };
      } else if (msg.t === "render" && msg.v && msg.v < root.lvV) {
        send({ t: "resync" });
        return;
      }
      if (msg.base && msg.base !== root.lvV) {
        if (submitted && submitted.lifetime !== (submitted.form.lvLifetime || 0)) dismiss(msg.failureID);
        settle(root, msg.ref);
        send({ t: "resync" });
        return;
      }
      if (msg.ahead) takeAhead(root, msg.ahead);
      root.lvObs.takeRecords(); // the scripts' own changes: not a patch
      // What changed around the page, in a live layout.
      let around = [];
      if (msg.layout) {
        around = applyLayout(root, msg.layout);
        if (!around) {
          around = [];
          send({ t: "resync" });
        }
      }
      // Clearing validation changes feedback only. Keep drafts in the
      // dismissed form and in any sibling forms in the same patch.
      root.lvKeepValues = dismissed || !!msg.errors;
      let ok;
      try {
        ok = apply(root, msg, msg.held);
      } finally {
        root.lvKeepValues = false;
      }
      holdLoading(root);
      if (msg.v) root.lvV = msg.v;
      if (!ok && msg.t !== "render") send({ t: "resync" });
      if (msg.url && how) addressed(msg.url, how);
      // A morph may replace another form's invalid markers. Restore
      // only errors still held on the server, respecting local edits.
      if (msg.trees || msg.activeFailures || dismissed || msg.valid) {
        const active = new Set(msg.activeFailures || []);
        for (const [form, fields] of invalidForms) {
          if (!active.has(form.lvFailure) || !owns(root, form)) {
            if (active.has(form.lvFailure)) dismiss(form.lvFailure);
            invalidForms.delete(form);
            form.lvFailure = null;
            markInvalid(form, {});
          } else {
            for (const el of form.elements) {
              if (!fields.has(fieldKey(el.name)) || el.hasAttribute("data-lv-edited")) continue;
              el.setAttribute("aria-invalid", "true");
              el.setAttribute("data-lv-invalid", "");
            }
          }
        }
      }
      edited(root);
      if (submitted) {
        const { form, lifetime, focus } = submitted;
        if (lifetime !== (form.lvLifetime || 0) || !owns(root, form) || form.closest("[hidden],dialog:not([open])")) {
          dismiss(msg.failureID);
        } else if (msg.errors || msg.valid) {
          form.lvFailure = msg.failureID;
          if (msg.failureID) invalidForms.set(form, new Set(Object.keys(msg.errors).map(fieldKey)));
          markInvalid(form, msg.errors || {});
          if (focus && msg.errors && Object.keys(msg.errors).length) focusInvalid(form);
        }
      } else if (msg.errors || msg.valid) markInvalid(root, msg.errors || {});
      const waiter = root.lvWaiters.get(msg.ref);
      if (waiter) {
        root.lvWaiters.delete(msg.ref);
        const errors = msg.errors || {};
        waiter({ ok: !msg.error && !Object.keys(errors).length, errors, error: msg.error || null });
      }
      // The page started listening for what the server publishes.
      if (msg.listen && transport === "http") {
        transport = "sse";
        events();
      }
      const changed = root.lvObs.takeRecords().concat(around);
      syncBinds(root);
      settle(root, msg.ref);
      teleport(root);
      trapFocus(root);
      mountIslands(root);
      releaseParked();
      updateSetups(root, changed);
      mountSetups(root);
      if (msg.refs && root.lvPage && root.lvPage.ready) root.lvPage.fromServer(msg.refs);
      mountPage(root);
      // A join: the server may have lost the refs' mirror (a restart).
      if (msg.t === "render" && root.lvPage && root.lvPage.ready && joinedOnce) root.lvPage.resync();
      if (msg.t === "render") joinedOnce = true;
      watchViewports(root);
      baseline(root);
      flushLater(root);
      if (msg.t === "render") {
        early.splice(0).forEach(receive);
        restoreInput();
      }
    });

    const lost = () => {
      root.classList.remove("lv-connected");
      if (joined || dropped) offline(root, true);
      if (joined) {
        dropped = true;
        setupCalls(root, "disconnect");
      }
      // Replies in flight are lost: clear their busy state.
      // A form posted over HTTP isn't: its reply still comes.
      for (const r of [...root.lvBusy.keys()]) if (!pendingPosts.has(r)) settle(root, r);
      for (const r of [...root.lvSubmits.keys()]) if (!pendingPosts.has(r)) root.lvSubmits.delete(r);
      dismissals.clear();
      joined = false;
      early = [];
    };

    // post sends one message over HTTP; the reply is the messages a
    // socket would have sent back. Messages go one at a time, in order,
    // and a failed one is sent again with its ref, which the server
    // answers from its last reply instead of running it twice.
    let chain = Promise.resolve();
    let joining = chain; // the join, which the first messages don't wait for
    const post = (msg) => {
      if (msg.t === "join") return (joining = chain.then(() => exchange(msg)));
      if (eager()) msg.j = true;
      return (chain = (msg.j ? chain : Promise.all([joining, chain])).then(() => exchange(msg)));
    };
    const exchange = async (msg) => {
      for (let attempt = 0; !stopped; attempt++) {
        try {
          const res = await fetch(PREFIX + "/s/" + encodeURIComponent(sid), {
            method: "POST",
            headers: csrfHeaders({ "Content-Type": "application/json" }),
            body: JSON.stringify({ ...msg, k: key }),
            credentials: "same-origin",
          });
          if (!res.ok) throw Object.assign(new Error("live: " + res.status), { status: res.status });
          const msgs = await res.json();
          if (joined) root.classList.add("lv-connected");
          offline(root, false);
          if (conn === post) msgs.forEach(receive); // not once a socket took over
          return;
        } catch (e) {
          root.classList.remove("lv-connected");
          offline(root, true);
          // An answer that stays wrong loads the page again. No answer is
          // no network, or a server starting: a reload would only lose
          // the page, so it waits for them.
          if (e.status && attempt >= 5) return location.reload();
          await back(Math.min(10000, 250 * 2 ** attempt));
        }
      }
    };

    // back waits ms, or until the browser is online again.
    const back = (ms) => new Promise((done) => {
      const go = () => { clearTimeout(t); window.removeEventListener("online", go); done(); };
      const t = setTimeout(go, ms);
      window.addEventListener("online", go);
    });

    // events carries what the server sends outside a reply: server-sent
    // events, else long polling when a proxy holds them back.
    const events = () => {
      let opened = false;
      const stream = (es = new EventSource(PREFIX + "/s/" + encodeURIComponent(sid) + "/events"));
      stream.onopen = () => (opened = true);
      stream.onmessage = (ev) => { if (conn === post && es === stream) receive(JSON.parse(ev.data)); };
      // The browser opens a dropped stream again, but not a refused one.
      stream.onerror = () => {
        if (stream.readyState !== 2 || es !== stream) return;
        es = null;
        setTimeout(() => { if (!stopped && !es && conn === post && transport === "sse") events(); }, 3000);
      };
      setTimeout(() => {
        if (!opened && !stopped && es === stream) {
          stream.close();
          es = null;
          poll();
        }
      }, 10000);
    };
    const poll = async () => {
      while (!stopped && conn === post && transport === "sse") {
        try {
          const res = await fetch(PREFIX + "/s/" + encodeURIComponent(sid) + "/poll", { credentials: "same-origin" });
          const msgs = await res.json();
          if (conn === post) msgs.forEach(receive);
        } catch (e) {
          await sleep(2000);
        }
      }
    };

    // The stream opens once the join is answered: the session is this
    // page's again by then, whatever held it.
    const useHTTP = (kind) => {
      transport = kind;
      conn = post;
      post({ t: "join", s: sid, ref: 0 });
      if (eager()) queue.splice(0).forEach(post);
      if (kind === "sse") joining.then(() => { if (!stopped && conn === post && !es) events(); });
    };

    // standIn has HTTP and server-sent events carry the page if no
    // websocket is up in ms: while the first connects, when one can't
    // open or doesn't answer, and when one drops. A websocket that comes
    // up later takes over.
    let standBy = 0; // when waiting ends
    standIn = (ms) => {
      const at = Date.now() + ms;
      if (stopped || conn || (waiting && standBy <= at)) return;
      clearTimeout(waiting);
      standBy = at;
      waiting = setTimeout(() => {
        waiting = 0;
        if (stopped || conn) return;
        if (connecting) connecting.leave();
        useHTTP("sse");
      }, ms);
    };

    // socket joins the page's session over a websocket. After a dropped
    // connection it joins again (the server keeps the session for a
    // while) and asks for the page as the server now has it.
    const socket = () => {
      const w = new WebSocket(proto + "//" + location.host + PREFIX + "/ws");
      let asked = false, up = false, done = false;
      let timer = setTimeout(() => w.close(), 10000);
      const me = (connecting = {
        // HTTP takes the session: one already asked for is let go, and
        // one still opening goes on in the background.
        leave: () => { if (asked && !up) end(true); },
      });
      const join = () => {
        if (done || stopped || w.readyState !== 1) return;
        asked = true;
        clearTimeout(timer);
        timer = setTimeout(() => w.close(), 5000); // it opened, and nothing comes through
        w.send(JSON.stringify({ t: "join", s: sid, k: key, ref: 0 }));
      };
      const end = (again) => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        if (connecting === me) connecting = null;
        w.close();
        if (stopped) return;
        if (up) {
          lost();
          conn = null;
        } else if (switching) {
          switching = false; // HTTP goes on with what waited
          if (joined) queue.splice(0).forEach((m) => conn(m));
        }
        if (conn || again) setTimeout(() => { if (!stopped && !connecting) socket(); }, Math.min(60000, 5000 * 3 ** attempts++));
        else {
          setTimeout(() => { if (!stopped && !connecting) socket(); }, Math.min(10000, 250 * 2 ** retry++));
          standIn(!up ? 0 : queue.length ? 150 : 1000); // one that can't open is likely blocked
        }
      };
      w.onopen = () => {
        if (conn !== post) return join();
        // It takes over from HTTP between two messages: the last one's
        // reply comes first, and new ones wait for the websocket.
        switching = true;
        Promise.all([joining, chain]).then(join);
      };
      w.onmessage = (ev) => {
        if (done) return;
        if (!up) {
          up = true;
          attempts = 0;
          clearTimeout(timer);
          if (connecting === me) connecting = null;
          if (es) es.close();
          es = null;
          transport = "websocket";
          joined = false;
          switching = false;
          ws = w;
          conn = wsSend;
        }
        receive(JSON.parse(ev.data));
      };
      w.onclose = () => end(false);
    };
    const wsSend = (msg) => ws.send(JSON.stringify(msg));

    root.lvStop = () => {
      staleLine(root, null);
      visibility.disconnect();
      for (const [t, fn] of aroundListeners) document.body.removeEventListener(t, fn);
      stopped = true;
      for (const inst of root.lvIslands.values()) {
        try { if (inst && inst.destroy) inst.destroy(); } catch (e) { console.error("live:", e); }
      }
      if (ws) ws.close();
      if (es) es.close();
      const i = roots.indexOf(root);
      if (i >= 0) roots.splice(i, 1);
    };

    if (transport === "websocket" && "WebSocket" in window) {
      socket();
      standIn(queue.length ? 150 : 1000);
    } else useHTTP(transport === "http" ? "http" : "sse");

    // bind:value / bind:checked: write the field back as the user types.
    for (const domType of ["input", "change"]) {
      listen(domType, (ev) => {
        const el = ev.target.closest("[lv-bind]");
        if (!el || !owns(root, el)) return;
        const mods = (el.getAttribute("lv-bind-mods") || "").split(" ").filter(Boolean);
        const onChange = mods.includes("lazy") || el.type === "checkbox" || el.type === "radio" || el.tagName === "SELECT";
        if ((domType === "change") !== onChange) return;
        if (el.type === "radio" && !el.checked) return;
        const fire = () => {
          let value = el.value;
          if (el.type === "checkbox") value = el.checked;
          else if (el.tagName === "SELECT" && el.multiple) value = [...el.selectedOptions].map((o) => o.value);
          const c = scope(root, el);
          const set = () => send({ t: "event", c, name: "$set", args: { field: el.getAttribute("lv-bind"), value } });
          loadingIn(root, c) ? later(root, c, el, set, true) : set();
        };
        const timed = mods.find((m) => m.startsWith("debounce:") || m.startsWith("throttle:"));
        if (!timed) return fire();
        const [kind, ms] = timed.split(":");
        const t = timers.get(el) || {};
        timers.set(el, t);
        if (kind === "debounce") {
          clearTimeout(t.bind);
          t.bind = setTimeout(fire, +ms);
        } else if (!t.bind || Date.now() - t.bind >= +ms) {
          t.bind = Date.now();
          fire();
        }
      });
    }
    syncBinds(root);

    // bind:file: each file the user picks uploads as they pick it, its
    // progress on the field's lv-progress elements; the reply is a patch.
    root.lvUploading = new Map(); // field -> uploads running
    listen("change", (ev) => {
      const el = ev.target.closest("[lv-upload]");
      if (!el || !owns(root, el) || !el.files || !el.files.length) return;
      const files = [...el.files];
      el.value = "";
      uploadFiles(el, el.getAttribute("lv-upload"), files);
    });
    // bind:file on any other element: a drop zone. While files are
    // dragged over it, it has the lv-drag-over class.
    const dropZone = (ev) => {
      const el = ev.target.closest && ev.target.closest("[lv-drop]");
      return el && owns(root, el) && ev.dataTransfer && [...ev.dataTransfer.types].includes("Files") ? el : null;
    };
    listen("dragover", (ev) => {
      const el = dropZone(ev);
      if (!el) return;
      ev.preventDefault();
      el.classList.add("lv-drag-over");
    });
    listen("dragleave", (ev) => {
      const el = dropZone(ev);
      if (el && !el.contains(ev.relatedTarget)) el.classList.remove("lv-drag-over");
    });
    listen("drop", (ev) => {
      const el = dropZone(ev);
      if (!el) return;
      ev.preventDefault();
      el.classList.remove("lv-drag-over");
      const files = [...ev.dataTransfer.files];
      if (files.length) uploadFiles(el, el.getAttribute("lv-drop"), files);
    });
    const uploadFiles = async (el, field, files) => {
      root.lvUploading.set(field, (root.lvUploading.get(field) || 0) + 1);
      el.setAttribute("data-loading", "");
      loading(root);
      try {
        for (let i = 0; i < files.length; i++) {
          const msgs = await upload(root, sid, scope(root, el), field, files[i], (p) =>
            progress(root, field, (i + p) / files.length));
          for (const m of msgs) receive(m);
        }
      } finally {
        progress(root, field, null);
        const n = root.lvUploading.get(field) - 1;
        if (n) root.lvUploading.set(field, n);
        else { root.lvUploading.delete(field); el.removeAttribute("data-loading"); }
        loading(root);
      }
    };

    // validate="blur" (or "input") on a form with @submit checks the fields
    // the user has been through, with the handler's rules, as they go.
    const validate = (ev, on) => {
      const form = ev.target.form;
      if (!form || !owns(root, form) || !ev.target.name) return;
      const mode = form.getAttribute("validate");
      const handler = form.getAttribute("lv-submit");
      if (!handler || (mode !== on && !(mode === "input" && on === "blur"))) return;
      (form.lvTouched = form.lvTouched || new Set()).add(ev.target.name);
      const go = () => {
        if (!form.lvTouched || !owns(root, form) || form.closest("[hidden],dialog:not([open])")) return;
        if (loadingIn(root, scope(root, form))) return;
        root.lvTrackForm(send({ t: "event", c: scope(root, form), name: "$validate", args: { handler, fields: [...form.lvTouched], data: formArgs(form) } }), form, false);
      };
      clearTimeout(validateTimers.get(form));
      if (on === "blur") return go();
      validateTimers.set(form, setTimeout(go, 300));
    };
    listen("focusout", (ev) => validate(ev, "blur"));
    listen("input", (ev) => validate(ev, "input"));
    // A field the server marked invalid looks fixed as soon as it is
    // edited: its aria-invalid and its error (a role="alert" element its
    // aria-describedby names) go until a reply names it again.
    listen("input", (ev) => {
      const el = ev.target;
      if (!el.name || el.getAttribute("aria-invalid") !== "true" || !owns(root, el)) return;
      el.setAttribute("data-lv-edited", "");
      edited(root);
    });

    const busy = new Map(); // ref -> element
    root.lvBusy = busy;
    // lvSent marks el busy while event ref runs; a form's errors, when
    // a submit sent it, go to its fields.
    root.lvSent = (el, ref, name, submit) => {
      busy.set(ref, el);
      if (submit) {
        clearTimeout(validateTimers.get(el));
        root.lvTrackForm(ref, el, true);
      }
      el.lvEvents = (el.lvEvents || new Map()).set(ref, name);
      el.setAttribute("aria-busy", "true");
      el.setAttribute("data-loading", "");
      el.classList.add("lv-busy");
      loading(root);
    };
    // POST directly, even while the socket is reconnecting. The rendered
    // action is single-use. Never enqueue a second event or retry a write
    // with a fresh action after an uncertain network failure.
    const submitHTTP = async (form, name, ev) => {
      if (form.lvPosting) return;
      const action = new URL(form.getAttribute("action"), location.href);
      const body = new FormData(form, ev && ev.submitter || undefined);
      if (action.origin !== location.origin) return;
      const id = ++ref;
      form.lvPosting = true;
      pendingPosts.add(id);
      root.lvSent(form, id, name, true);
      try {
        const res = await fetch(action, {
          method: "POST", credentials: "same-origin", redirect: "error",
          headers: csrfHeaders({ Accept: "application/json", "X-Live-Version": String(root.lvV) }),
          body,
        });
        if (!res.ok) {
          if (!stopped) failed(root, { status: res.status, error: res.status === 413 ?
            "The form is too large." : "Could not submit this form. Reload the page and check your changes." });
          return;
        }
        const [msg] = await res.json();
        if (!msg.errors && !msg.error) form.lvPosting = false;
        receive({ ...msg, ref: id });
      } catch (err) {
        if (!stopped) failed(root, { error: "Save could not be confirmed. Check your changes before submitting again." });
      } finally {
        form.lvPosting = false;
        pendingPosts.delete(id);
        root.lvSubmits.delete(id);
        settle(root, id);
      }
    };

    // lvFire runs el's lv-<type> event for ev: its modifiers, client
    // commands and handler. Window, document, outside-click and viewport
    // events come here too.
    root.lvFire = (el, type, ev) => {
      const mods = (el.getAttribute("lv-" + type + "-mods") || "").split(" ").filter(Boolean);
      if (ev && mods.includes("self") && ev.target !== el) return;
      if (ev && ev.key !== undefined) {
        const keys = mods.filter((m) => KEYS[m] || m.length === 1).map((m) => KEYS[m] || m);
        if (keys.length && !keys.some((k) => k.toLowerCase() === ev.key.toLowerCase())) return;
      }
      if (ev && (type === "submit" || type === "click" || mods.includes("prevent"))) ev.preventDefault();
      if (ev && mods.includes("stop")) ev.stopPropagation();
      if (mods.includes("once")) {
        if (el.lvOnce && el.lvOnce[type]) return;
        (el.lvOnce = el.lvOnce || {})[type] = true;
      }
      let fire = () => {
        const calls = el.getAttribute("lv-" + type);
        if (calls && !/^\$(s:|h:|load$)/.test(calls) && !el.closest("[data-lv-early]")) {
          // Its component's Mount still runs: it gets this once loaded.
          const c = scope(root, el);
          if (loadingIn(root, c)) {
            if (type === "submit" || type === "click") later(root, c, el, () => el.isConnected && fired());
            return;
          }
        }
        fired();
      };
      const fired = () => {
        const js = el.getAttribute("lv-" + type + "-js");
        if (js) JSON.parse(js).forEach((cmd) => run(root, cmd));
        const name = el.getAttribute("lv-" + type);
        if (!name) return;
        if (!name.startsWith("$") && el.closest("[data-lv-early]")) {
          // The server hasn't drawn it yet: it gets this once it has.
          if (type === "submit") root.lvLater.push({ go: () => el.isConnected && el.requestSubmit(ev && ev.submitter && ev.submitter.isConnected ? ev.submitter : undefined) });
          else if (type === "click") root.lvLater.push({ go: () => el.isConnected && el.click() });
          return;
        }
        if (name.startsWith("$s:") || name.startsWith("$h:")) return scriptHandler(root, el, type, name, ev);
        if (type === "submit" && el.hasAttribute("data-lv-http")) return submitHTTP(el, name, ev);
        const pos = el.getAttribute("lv-" + type + "-args");
        const args = pos !== null ? { $args: JSON.parse(pos) } : eventArgs(el, type);
        const msg = { t: "event", c: scope(root, el), name, args };
        send(msg);
        root.lvSent(el, msg.ref, name, type === "submit");
      };
      const ask = el.getAttribute("lv-confirm");
      if (ask !== null) {
        const sure = fire;
        fire = () => confirmDialog({ text: ask, label: el.getAttribute("lv-confirm-label") || "", tone: el.getAttribute("lv-confirm-tone") || "" }).then((ok) => ok && sure());
      }
      const timed = mods.find((m) => m.startsWith("debounce:") || m.startsWith("throttle:"));
      if (!timed) return fire();
      const [kind, ms] = timed.split(":");
      const t = timers.get(el) || {};
      timers.set(el, t);
      if (kind === "debounce") {
        clearTimeout(t[type]);
        t[type] = setTimeout(fire, +ms);
      } else if (!t[type] || Date.now() - t[type] >= +ms) {
        t[type] = Date.now();
        fire();
      }
    };
    for (const [domType, type] of Object.entries(EVENTS)) {
      listen(domType, (ev) => {
        const el = ev.target.closest("[lv-" + type + "]");
        if (!el || !owns(root, el)) return;
        // mouseover/out fire for children too; act on entering and leaving el only
        if ((domType === "mouseover" || domType === "mouseout") && el.contains(ev.relatedTarget)) return;
        root.lvFire(el, type, ev);
      });
    }
  }

  // Events outside an element: @click.outside, @window:keydown,
  // @document:visibilitychange. One listener each for the whole page.
  const globalEvents = { window: ["keydown", "keyup", "resize", "scroll", "focus", "blur", "online", "offline"], document: ["visibilitychange", "keydown", "keyup", "click"] };
  for (const [where, types] of Object.entries(globalEvents)) {
    const target = where === "window" ? window : document;
    for (const t of types) {
      target.addEventListener(t, (ev) => {
        for (const root of roots) {
          for (const el of all(root, "[lv-" + where + "-" + t + "]")) root.lvFire && root.lvFire(el, where + "-" + t, ev);
        }
      }, { passive: t === "scroll" });
    }
  }
  document.addEventListener("click", (ev) => {
    for (const root of roots) {
      for (const el of all(root, "[lv-click-outside]")) {
        // A click inside, or on what the click removed, isn't outside.
        if (el.contains(ev.target) || !ev.target.isConnected) continue;
        root.lvFire && root.lvFire(el, "click-outside", null);
      }
    }
  }, true);

  // @viewport.bottom and @viewport.top: the event fires when the
  // element's last (first) child scrolls into view, once per child, as
  // a stream grows. Watched again after each patch.
  const viewportSeen = new WeakMap(); // container -> {bottom, top}: the child last fired for
  const viewportIO = "IntersectionObserver" in window ? new IntersectionObserver((entries) => {
    for (const e of entries) {
      if (!e.isIntersecting) continue;
      const { container, edge } = e.target.lvViewport || {};
      if (!container) continue;
      const seen = viewportSeen.get(container) || {};
      if (seen[edge] === e.target) continue;
      seen[edge] = e.target;
      viewportSeen.set(container, seen);
      const root = rootOf(container);
      if (root && root.lvFire) root.lvFire(container, "viewport-" + edge, null);
    }
  }) : null;
  function watchViewports(root) {
    if (!viewportIO) return;
    for (const edge of ["bottom", "top"]) {
      for (const c of all(root, "[lv-viewport-" + edge + "]")) {
        const child = edge === "bottom" ? c.lastElementChild : c.firstElementChild;
        if (!child || child.lvViewport) continue;
        child.lvViewport = { container: c, edge };
        viewportIO.observe(child);
      }
    }
  }

  // upload posts one file to a live.Upload field; onProgress gets 0..1.
  // upload sends one file to a live.Upload field: to the server, or,
  // for a field tagged upload:"direct", to the URL Config.Presign signs,
  // then tells the server it's there.
  async function upload(root, sid, c, field, file, onProgress) {
    if (root.hasAttribute("data-lv-presign")) {
      const base = PREFIX + "/s/" + encodeURIComponent(sid);
      const fail = [{ t: "ok", error: "The upload failed. Try again." }];
      let ps;
      try {
        const q = new URLSearchParams({ c, field, name: file.name, size: file.size, type: file.type });
        const r = await fetch(base + "/presign?" + q, { method: "POST", credentials: "same-origin" });
        ps = await r.json();
      } catch (e) {
        return fail;
      }
      if (Array.isArray(ps)) return ps; // the session is gone
      if (ps.error) return [{ t: "ok", error: ps.error }];
      if (!ps.plain) {
        const ok = await new Promise((resolve) => {
          const xhr = new XMLHttpRequest();
          xhr.open(ps.method, ps.url);
          for (const [k, v] of Object.entries(ps.headers || {})) xhr.setRequestHeader(k, v);
          xhr.upload.onprogress = (e) => e.lengthComputable && onProgress(e.loaded / e.total);
          xhr.onload = () => resolve(xhr.status >= 200 && xhr.status < 300);
          xhr.onerror = () => resolve(false);
          xhr.send(file);
        });
        if (!ok) return fail;
        try {
          const r = await fetch(base + "/upload?" + new URLSearchParams({ c, field, token: ps.token }), { method: "POST", credentials: "same-origin" });
          return await r.json();
        } catch (e) {
          return fail;
        }
      }
    }
    return new Promise((resolve) => {
      const xhr = new XMLHttpRequest();
      const q = new URLSearchParams({ c, field, name: file.name });
      xhr.open("POST", PREFIX + "/s/" + encodeURIComponent(sid) + "/upload?" + q);
      xhr.withCredentials = true;
      xhr.responseType = "json";
      xhr.upload.onprogress = (e) => e.lengthComputable && onProgress(e.loaded / e.total);
      const fail = () => resolve([{ t: "ok", error: "The upload failed. Try again." }]);
      xhr.onload = () => (xhr.status === 200 && Array.isArray(xhr.response) ? resolve(xhr.response) : fail());
      xhr.onerror = fail;
      xhr.setRequestHeader("Content-Type", "application/octet-stream");
      xhr.send(file);
    });
  }

  // progress shows an upload's share done (null: finished) on the
  // field's lv-progress elements: a <progress>'s value, else a --lv-progress
  // style property and data-progress.
  function progress(root, field, share) {
    for (const el of all(root, "[lv-progress]")) {
      if (el.getAttribute("lv-progress") !== field) continue;
      const pct = share === null ? null : Math.round(share * 100);
      if (el.tagName === "PROGRESS") {
        el.max = 100;
        if (pct === null) el.removeAttribute("value");
        else el.value = pct;
      }
      if (pct === null) {
        el.removeAttribute("data-progress");
        el.style.removeProperty("--lv-progress");
      } else {
        el.setAttribute("data-progress", pct);
        el.style.setProperty("--lv-progress", pct + "%");
      }
    }
  }

  // syncBinds sets bound fields to the server's value, except the one
  // the user is typing in.
  function syncBinds(root) {
    for (const el of all(root, "[lv-bind]")) {
      if (el === document.activeElement && el.type !== "checkbox" && el.type !== "radio") continue;
      const v = el.getAttribute("lv-bind-value");
      if (el.type === "checkbox") el.checked = v === "true";
      else if (el.type === "radio") el.checked = el.value === v;
      else if (el.tagName === "SELECT" && el.multiple) {
        let vals = [];
        try { vals = JSON.parse(v); } catch (e) { vals = v.replace(/^\[|\]$/g, "").split(" "); }
        for (const o of el.options) o.selected = vals.includes(o.value);
      } else if (el.value !== v) el.value = v;
    }
  }

  function settle(root, ref) {
    const el = root.lvBusy && root.lvBusy.get(ref);
    if (!el) return;
    root.lvBusy.delete(ref);
    if (el.lvEvents) el.lvEvents.delete(ref);
    if (![...root.lvBusy.values()].includes(el)) {
      el.removeAttribute("aria-busy");
      el.removeAttribute("data-loading");
      el.classList.remove("lv-busy");
      if (!el.className) el.removeAttribute("class");
    }
    loading(root);
  }

  // loading shows the root's lv-loading elements while their events run:
  // lv-loading="Save" for Save (several names: any of them), a bare
  // lv-loading for any event. lv-loading.class adds classes instead,
  // lv-loading.attr an attribute, lv-loading.remove hides the element.
  function loading(root) {
    const running = new Set();
    for (const el of root.lvBusy.values()) for (const n of (el.lvEvents || new Map()).values()) running.add(n);
    for (const f of (root.lvUploading || new Map()).keys()) running.add(f);
    for (const el of all(root, "[lv-loading]")) {
      const names = el.getAttribute("lv-loading").split(/[\s,]+/).filter(Boolean);
      const on = names.length ? names.some((n) => running.has(n)) : running.size > 0;
      if (el.lvLoading === on) continue;
      el.lvLoading = on;
      const cls = el.getAttribute("lv-loading.class");
      const attr = el.getAttribute("lv-loading.attr");
      if (cls !== null) for (const c of cls.split(/\s+/).filter(Boolean)) el.classList.toggle(c, on);
      if (attr !== null) on ? el.setAttribute(attr, "") : el.removeAttribute(attr);
      if (el.hasAttribute("lv-loading.remove")) el.hidden = on;
      else if (cls === null && attr === null) el.hidden = !on;
    }
  }

  function values(el) {
    const args = {};
    for (const a of el.attributes) {
      if (a.name.startsWith("lv-value-")) args[a.name.slice(9)] = a.value;
    }
    return args;
  }

  // markInvalid sets aria-invalid on the inputs a form's errors name, and
  // takes it off the ones they no longer do.
  // items[0].name, items.0.name and items[0][name] are one field.
  const fieldKey = (n) => n.replace(/\[([^\]]*)\]/g, ".$1").replace(/^\./, "");
  function markInvalid(root, errors) {
    const failing = new Set(Object.keys(errors).map(fieldKey));
    const fields = (sel) => root instanceof HTMLFormElement
      ? [...root.elements].filter((el) => el.matches(sel))
      : all(root, sel);
    for (const el of fields("[data-lv-edited]")) {
      if (!failing.has(fieldKey(el.name))) continue;
      el.removeAttribute("data-lv-edited");
      for (const note of notes(el)) if (note.hasAttribute("data-lv-hidden")) {
        note.hidden = false;
        note.removeAttribute("data-lv-hidden");
      }
    }
    for (const el of fields("[data-lv-invalid]")) {
      if (!failing.has(fieldKey(el.name))) {
        el.removeAttribute("aria-invalid");
        el.removeAttribute("data-lv-invalid");
      }
    }
    for (const name of failing) {
      for (const el of fields("[name]")) {
        if (fieldKey(el.name) !== name) continue;
        el.setAttribute("aria-invalid", "true");
        el.setAttribute("data-lv-invalid", "");
      }
    }
  }

  // The error messages a field's aria-describedby names.
  function notes(el) {
    const ids = (el.getAttribute("aria-describedby") || "").split(/\s+/).filter(Boolean);
    return ids.map((id) => document.getElementById(id)).filter((n) => n && n.getAttribute("role") === "alert");
  }

  // edited keeps the fields edited since the server marked them invalid
  // looking fixed, after a patch has drawn them again.
  function edited(root) {
    for (const el of all(root, "[data-lv-edited]")) {
      el.removeAttribute("aria-invalid");
      for (const note of notes(el)) {
        note.hidden = true;
        note.setAttribute("data-lv-hidden", "");
      }
    }
  }

  // focusInvalid moves to a submitted form's first invalid field, unless
  // the user is already in one.
  function focusInvalid(form) {
    if (!form.isConnected) return;
    const at = document.activeElement;
    if (at && form.contains(at) && at.getAttribute("aria-invalid") === "true") return;
    const el = form.querySelector('[aria-invalid="true"]:not([disabled])');
    if (el) el.focus();
  }

  // eventArgs is what el's lv-<type> event sends without (…): its
  // lv-value-* attributes, and a submit's form fields or a field's value.
  function eventArgs(el, type) {
    const args = values(el);
    if (type === "submit") Object.assign(args, formArgs(el));
    else if ((type === "change" || type === "input" || type === "keydown" || type === "keyup" || type === "focus" || type === "blur") && "value" in el && el.tagName !== "BUTTON") {
      args[el.name || "value"] = el.type === "checkbox" ? el.checked : el.value;
    }
    return args;
  }

  // eventCtx is the ctx a page script's function gets from the template
  // (@submit="save"): the event, the element it is on, that element's
  // form, the form's fields and the field's value. Passed to a Go call,
  // Save(ctx), it sends what @submit="Save" would. Frozen: a script
  // reads it, and its own fields are the browser's, as any event's.
  function eventCtx(el, type, ev) {
    const form = el instanceof HTMLFormElement ? el : el.form || el.closest("form");
    return Object.freeze({
      event: ev,
      el,
      form,
      get fields() { return form ? formArgs(form) : {}; },
      value: "value" in el && el.tagName !== "BUTTON" ? (el.type === "checkbox" ? el.checked : el.value) : undefined,
      [ctxSends]: () => ({ el, args: eventArgs(el, type), submit: type === "submit" }),
    });
  }
  const ctxSends = Symbol("lv.ctx");

  // sentForm is what a script's Go call sends for its one argument when
  // that is a ctx, a <form>, an event on one (a submit's) or a FormData:
  // the fields, as @submit="Save" sends them; null for other arguments.
  function sentForm(args) {
    if (!args || args.length !== 1 || !args[0] || typeof args[0] !== "object") return null;
    const a = args[0];
    if (a[ctxSends]) return a[ctxSends]();
    if (a instanceof FormData) return { el: null, args: formArgs(a), submit: true };
    const el = a instanceof HTMLFormElement ? a : a instanceof Event && a.target instanceof Element ? a.target.closest("form") : null;
    return el ? { el, args: Object.assign(values(el), formArgs(el)), submit: true } : null;
  }

  // formArgs is a form's fields (or a FormData's), a name given twice as
  // a list.
  function formArgs(form) {
    const args = {};
    for (const [k, v] of form instanceof FormData ? form : new FormData(form)) {
      if (k in args) args[k] = [].concat(args[k], v);
      else args[k] = v;
    }
    return args;
  }

  // apply applies a reply's trees; false means the browser's copy drifted
  // from the server's and the page needs a resync.
  // apply takes msg's trees and morphs the page to them; held, the page
  // shows them already (a join's msg.held), and only the trees are kept.
  function apply(root, msg, held) {
    let ok = true;
    if (msg.trees) {
      try {
        ok = applyTrees(root, msg.t === "render" || (!msg.base && !!msg.v), msg.trees, held);
      } catch (e) {
        console.error("live:", e);
        ok = false;
      }
    }
    if (msg.error || msg.page) failed(root, msg);
    else if (msg.ref) root.classList.remove("lv-error");
    for (const cmd of msg.js || []) run(root, cmd);
    return ok;
  }

  // Failures. A failed action marks its live root lv-error until the next
  // one succeeds, and fires lv:error (detail: the visitor's text; status
  // and page on the event). Unless a listener prevents it, the error's
  // page, when it has one (the framework's debug page, the app's 403
  // view), opens over the page; else its text shows in a toast. Both are
  // plain elements to restyle: .lv-error-page, .lv-toast.
  function failed(root, msg) {
    root.classList.add("lv-error");
    console.error("live:", msg.error || "error " + (msg.status || ""));
    const ev = new CustomEvent("lv:error", { detail: msg.error || "", bubbles: true, cancelable: true });
    ev.status = msg.status || 0;
    ev.page = msg.page || null;
    root.dispatchEvent(ev);
    if (ev.defaultPrevented) return;
    if (msg.page) errorPage(msg.page);
    else if (msg.error) toast(msg.error);
  }

  function errorStyles() {
    if (document.getElementById("lv-errors")) return;
    const style = document.createElement("style");
    style.id = "lv-errors";
    style.nonce = NONCE;
    style.textContent =
      ":where(.lv-toasts){position:fixed;z-index:2147483646;right:1rem;bottom:1rem;display:flex;flex-direction:column;gap:.5rem;max-width:min(24rem,calc(100vw - 2rem))}" +
      ":where(.lv-toast){display:flex;gap:.75rem;align-items:flex-start;padding:.75rem 1rem;border-radius:.5rem;background:#18181b;color:#fff;font:14px/1.4 system-ui,sans-serif;box-shadow:0 10px 25px rgba(0,0,0,.2)}" +
      ":where(.lv-toast button){all:unset;cursor:pointer;opacity:.7;margin-left:auto}" +
      ":where(.lv-error-page){position:fixed;inset:0;z-index:2147483647;background:rgba(0,0,0,.5);display:flex;padding:2rem}" +
      ":where(.lv-error-page iframe){flex:1;border:0;border-radius:.5rem;background:#fff}" +
      ":where(.lv-error-page button){all:unset;position:absolute;top:.5rem;right:.75rem;color:#fff;font:24px/1 system-ui,sans-serif;cursor:pointer}" +
      ":where(.lv-confirm){border:0;border-radius:.5rem;padding:1.25rem;max-width:min(28rem,calc(100vw - 2rem));font:14px/1.4 system-ui,sans-serif;box-shadow:0 10px 25px rgba(0,0,0,.2)}" +
      ":where(.lv-confirm h2){margin:0 0 .5rem;font-size:16px}:where(.lv-confirm div){display:flex;justify-content:flex-end;gap:.5rem;margin-top:1rem}" +
      ":where(.lv-stale){position:fixed;z-index:2147483645;left:50%;bottom:1rem;transform:translateX(-50%);display:flex;gap:.75rem;align-items:center;padding:.5rem .5rem .5rem 1rem;border-radius:9999px;background:#18181b;color:#fff;font:14px/1.4 system-ui,sans-serif;box-shadow:0 10px 25px rgba(0,0,0,.2);white-space:nowrap}" +
      ":where(.lv-stale button){all:unset;cursor:pointer;padding:.25rem .75rem;border-radius:9999px;background:#fff;color:#18181b;font-weight:600}:where(.lv-stale button:focus-visible){outline:2px solid #60a5fa;outline-offset:2px}" +
      ":where(.lv-offline-banner){position:fixed;z-index:2147483646;top:0;left:50%;transform:translateX(-50%);padding:.375rem .875rem;border-radius:0 0 .5rem .5rem;background:#b45309;color:#fff;font:13px/1.4 system-ui,sans-serif}";
    (document.head || document.documentElement).appendChild(style);
  }

  function toast(text, kind) {
    errorStyles();
    let box = document.querySelector(".lv-toasts");
    if (!box) {
      box = document.createElement("div");
      box.className = "lv-toasts";
      document.body.appendChild(box);
    }
    // The same text showing already, such as "Too many events.": once.
    for (const t of box.children) if (t.firstChild && t.firstChild.textContent === text) return;
    const el = document.createElement("div");
    el.className = "lv-toast" + (kind ? " lv-flash-" + String(kind).replace(/[^\w-]/g, "") : "");
    el.setAttribute("role", "alert");
    const span = document.createElement("span");
    span.textContent = text;
    const close = document.createElement("button");
    close.type = "button";
    close.setAttribute("aria-label", "Dismiss");
    close.textContent = "\u00d7";
    close.onclick = () => el.remove();
    el.append(span, close);
    box.appendChild(el);
    setTimeout(() => el.remove(), 6000);
  }

  // holdLoading keeps what says a component loads (:if="Loading") out of
  // sight until the load has taken its delay, so a quick one shows none.
  // An animation does it: it leaves the element's attributes, which a
  // patch writes, alone. first: the page's own first paint shows it.
  function holdLoading(root, first) {
    const held = (root.lvHeld = root.lvHeld || new Map());
    const now = new Set(all(root, "[data-lv-wait]"));
    for (const [el, wait] of held) {
      if (now.has(el) && el.closest("[data-lv-loading]")) continue;
      if (wait) wait.cancel(); // it is something else now
      held.delete(el);
    }
    for (const el of now) {
      const box = el.closest("[data-lv-delay]");
      if (held.has(el) || !box) continue;
      const duration = +box.getAttribute("data-lv-delay");
      held.set(el, first || !el.animate ? null : el.animate([{ visibility: "hidden" }, { visibility: "hidden" }], duration));
    }
  }

  // seen tells the server whether anyone looks at a page that watches a
  // model: a hidden tab loads what changed once it is shown.
  function seen(root) {
    if (!root.lvWatch && !root.hasAttribute("data-lv-watch")) return;
    const hidden = document.hidden;
    if (hidden === !!root.lvHidden) return;
    root.lvHidden = hidden;
    root.lvSend({ t: "seen", args: { hidden } });
  }
  document.addEventListener("visibilitychange", () => roots.forEach((r) => r.lvJoined() && seen(r)));

  // staleLine is the line that says a list the page shows part of has
  // changed, with a button that loads it: <div class="lv-stale">, as
  // plain an element as the toasts. set changes which of the page's
  // watchers are behind; null forgets them. An lv:stale event asks first,
  // for a page that says it its own way: detail.refresh() loads it.
  function staleLine(root, set) {
    const behind = (root.lvStale = root.lvStale || new Set());
    const was = behind.size;
    if (set) set(behind);
    else behind.clear();
    if (!behind.size) {
      if (root.lvStaleLine) root.lvStaleLine.remove();
      root.lvStaleLine = null;
      return;
    }
    if (was) return;
    const refresh = () => root.lvSend({ t: "event", c: "", name: "$refresh", args: {} });
    const ev = new CustomEvent("lv:stale", { detail: { refresh }, bubbles: true, cancelable: true });
    root.dispatchEvent(ev);
    if (ev.defaultPrevented) return;
    errorStyles();
    const el = (root.lvStaleLine = document.createElement("div"));
    el.className = "lv-stale";
    el.setAttribute("role", "status");
    const text = document.createElement("span");
    text.textContent = "This list has changed.";
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = "Refresh";
    button.onclick = refresh;
    el.append(text, button);
    document.body.appendChild(el);
  }

  // confirmDialog asks a yes-or-no question in a modal <dialog
  // class="lv-confirm"> (title, text, a cancel and a confirm button,
  // restyled as plain elements); it resolves true when confirmed.
  function confirmDialog({ title, text, label, tone }) {
    errorStyles();
    return new Promise((resolve) => {
      const d = document.createElement("dialog");
      d.className = "lv-confirm";
      if (title) {
        const h = document.createElement("h2");
        h.textContent = title;
        d.appendChild(h);
      }
      const p = document.createElement("p");
      p.textContent = text || "Are you sure?";
      const no = document.createElement("button");
      no.type = "button";
      no.textContent = "Cancel";
      no.value = "";
      const yes = document.createElement("button");
      yes.type = "button";
      yes.className = "lv-confirm-ok" + (tone ? " lv-confirm-" + tone.replace(/[^\w-]/g, "") : "");
      yes.textContent = label || "OK";
      const row = document.createElement("div");
      row.append(no, yes);
      d.append(p, row);
      let ok = false;
      no.onclick = () => d.close();
      yes.onclick = () => { ok = true; d.close(); };
      d.addEventListener("close", () => { d.remove(); resolve(ok); });
      document.body.appendChild(d);
      d.showModal();
      yes.focus();
    });
  }

  // errorPage opens src, or html when src is null, over the page.
  function errorPage(src, html) {
    errorStyles();
    document.querySelectorAll(".lv-error-page").forEach((el) => el.remove());
    const el = document.createElement("div");
    el.className = "lv-error-page";
    const frame = document.createElement("iframe");
    if (src) frame.src = src;
    else frame.srcdoc = html;
    frame.title = "Error";
    const close = document.createElement("button");
    close.type = "button";
    close.setAttribute("aria-label", "Close");
    close.textContent = "\u00d7";
    const done = () => {
      el.remove();
      document.removeEventListener("keydown", esc);
    };
    const esc = (e) => e.key === "Escape" && done();
    close.onclick = done;
    el.onclick = (e) => e.target === el && done();
    document.addEventListener("keydown", esc);
    el.append(frame, close);
    document.body.appendChild(el);
  }

  // scriptError is an error in the browser: an island that failed to
  // mount or render, a component script, one of its hooks. It is logged
  // and fires lv:error (with script set); in development (Config.Dev)
  // it opens over the page too, as a server error does, rather than
  // leaving a blank where the island should be.
  function scriptError(root, where, err) {
    console.error("live: " + where + ":", err);
    tellServer(where, err);
    if (!root || !root.dispatchEvent) return;
    const text = (err && err.message) || String(err);
    const ev = new CustomEvent("lv:error", { detail: text, bubbles: true, cancelable: true });
    ev.status = 0;
    ev.page = null;
    ev.script = where;
    root.dispatchEvent(ev);
    if (ev.defaultPrevented || !root.hasAttribute("data-lv-dev")) return;
    import(PREFIX + "/errors.js")
      .then((m) => m.page(where, err, NONCE))
      .then((html) => errorPage(null, html))
      .catch((e) => console.error("live: the error page:", e));
  }

  // tellServer reports a script's error to the server in development, for
  // its log: whoever reads the terminal doesn't see this console.
  const told = new Set();
  function tellServer(where, err) {
    if (!document.querySelector("[data-lv-dev]")) return;
    const message = (err && err.message) || String(err), stack = String((err && err.stack) || "").slice(0, 8000);
    if (told.has(where + message + stack) || told.size > 50) return;
    told.add(where + message + stack);
    fetch(PREFIX + "/browser-error", {
      method: "POST", credentials: "same-origin", keepalive: true,
      headers: csrfHeaders({ "Content-Type": "application/json" }),
      body: JSON.stringify({ where, message, stack, url: location.pathname }),
    }).catch(() => {});
  }
  window.addEventListener("error", (e) => { if (e.error) tellServer("uncaught", e.error); });
  window.addEventListener("unhandledrejection", (e) => tellServer("unhandled rejection", e.reason));

  // offline marks a live root lv-offline, with a banner, once its
  // connection has been gone a second; back online clears both.
  function offline(root, gone) {
    clearTimeout(root.lvOffline);
    if (!gone) {
      root.classList.remove("lv-offline");
      if (!document.querySelector(".lv-offline")) document.querySelectorAll(".lv-offline-banner").forEach((el) => el.remove());
      return;
    }
    root.lvOffline = setTimeout(() => {
      root.classList.add("lv-offline");
      if (document.querySelector(".lv-offline-banner")) return;
      errorStyles();
      const el = document.createElement("div");
      el.className = "lv-offline-banner";
      el.setAttribute("role", "status");
      el.textContent = "Reconnecting\u2026";
      document.body.appendChild(el);
    }, 1000);
  }

  // Render trees. The browser keeps each live instance's tree (the page
  // is "c0"), the statics and the long strings it was sent, applies the
  // server's changes to them, and morphs the instances that changed.
  //
  //   frame   {t, s?, d}   statics id (s the first time), dynamics
  //   block   {c: [frame]} a loop's items
  //   ref     {id}         a live instance, rendered from its own tree
  //   string  "…" or {r, v?} (a long string kept by id)
  //   change  {u: {i: x}}  dynamics i changed
  //           {k: steps}   a loop: n keep, -n skip, frame new,
  //                        {u} changed, {m: i, u?} the old item i moved
  //           {p: steps}   a long string by tokens: n keep, -n skip, "…"
  //   stream  {st, it?: [[at, key, frame]], dx?: [key], rs?, lm?}
  //           a list the browser keeps (across rejoins too): reset,
  //           deletes, then items added at 0 or the end (-1), or in
  //           place of the item with their key
  function applyTrees(root, full, entries, held) {
    const st = root.lvTrees;
    if (full) {
      st.statics = {};
      st.strs = {};
      st.trees = {};
    }
    const changed = [];
    const prev = new Map(); // id -> its tree before a diff, null before another
    for (const e of entries) {
      if (st.trees[e.id]) prev.set(e.id, null);
      if (e.html != null) st.trees[e.id] = { html: e.html };
      else if (e.full || full || !e.tree.u) st.trees[e.id] = decode(st, e.tree); // a whole frame: another template
      else {
        const old = st.trees[e.id];
        if (!old || !old.d) return false;
        st.trees[e.id] = change(st, old, e.tree);
        prev.set(e.id, old);
      }
      changed.push(e.id);
    }
    if (held) return true;
    noteDrift(root, root.lvDrift.obs.takeRecords());
    try {
      return morphTrees(root, st, full, changed, prev);
    } finally {
      root.lvDrift.obs.takeRecords(); // the patch's own
    }
  }

  function morphTrees(root, st, full, changed, prev) {
    // A diff that changed only some loop items morphs those items alone,
    // found by their id: the rest of the instance isn't parsed again.
    const inPlace = (id) => {
      const old = prev.get(id);
      const steps = [];
      if (!old || !itemSteps(root, st, old, st.trees[id], steps) || !steps.length) return false;
      for (const [el, next] of steps) {
        morph(el, next, root);
        forgetDrift(root, el);
      }
      return true;
    };
    const drawn = new Set(); // the instances a smaller patch drew whole
    if (full || (changed.includes("c0") && !inPlace("c0") && !patchPart(root, st, "c0", root, prev, drawn))) {
      morphChildren(root, frag(treeHTML(st, "c0")), root);
      forgetDrift(root, root);
      return true;
    }
    // Parents come first; a parent's morph already brought its children.
    const done = new Set();
    for (const id of changed) {
      if (id === "c0" || drawn.has(id)) continue;
      const el = one(root, '[data-lv-c="' + id + '"]');
      if (!el || done.has(el)) continue;
      if (inPlace(id) || patchPart(root, st, id, el, prev, drawn)) continue;
      const next = frag(treeHTML(st, id)).firstElementChild;
      if (!next) return false;
      morph(el, next, root);
      forgetDrift(root, el);
      for (const c of el.querySelectorAll("[data-lv-c]")) done.add(c);
    }
    return true;
  }

  // A smaller patch. Most changes are a text here and a class there, and
  // drawing an instance again means parsing and walking all of it. What
  // didn't change keeps its frame (change), so it stands in the markup as
  // one empty element, <tr data-lv-k="3">, before and after: the markup
  // before, laid along the document, says which nodes that is (align), and
  // the morph to the markup after leaves those alone (pins).
  //
  // That is all a whole morph would do only while the document is what the
  // server drew. What scripts, the user or a transition changed since
  // (drift) a whole morph puts back, so then there is one. Anything else
  // that doesn't fit, such as markup the parser moves, does the same.
  const misfit = {}; // thrown

  function patchPart(root, st, id, el, prev, drawn) {
    const old = prev.get(id);
    if (!old || !st.trees[id].d || drifted(root, el)) return false;
    const here = new Set();
    const pins = { at: new Map(), nodes: new Set() };
    try {
      const two = bothHTML(st, old, st.trees[id], prev, here);
      if (!two) return false;
      const was = frag(two.old), now = frag(two.now);
      if (id === "c0") align(root, el, was, pins);
      else if (!was.firstElementChild || !now.firstElementChild || !same(el, was.firstElementChild)) return false;
      else align(root, el, was.firstElementChild, pins);
      if (pins.at.size !== two.kept) return false;
      root.lvPins = pins;
      if (id === "c0") morphChildren(el, now, root);
      else morph(el, now.firstElementChild, root);
    } catch (e) {
      if (e !== misfit) throw e;
      return false; // the whole morph that follows puts all of it right
    } finally {
      root.lvPins = null;
    }
    for (const d of here) drawn.add(d);
    return true;
  }

  // align finds the nodes each stand-in of to, the markup before a
  // change, is for among from's children.
  function align(root, from, to, pins) {
    if (root.lvDrift.nodes.has(from)) throw misfit;
    from = from.lvOutlet || from;
    let cur = from.firstChild;
    for (const want of to.childNodes) {
      if (!cur || cur.lvLeaving || cur.nodeName !== want.nodeName) throw misfit;
      const k = want.nodeType === 1 && want.getAttribute("data-lv-k");
      if (k) {
        const first = cur;
        for (let left = +want.getAttribute("data-lv-n"); ; cur = cur.nextSibling) {
          if (!cur || cur.lvLeaving) throw misfit;
          pins.nodes.add(cur);
          if (cur.nodeType === 1 && !--left) break;
        }
        pins.at.set(k, [first, cur]);
      } else if (want.nodeType === 1) {
        if (!same(cur, want)) throw misfit;
        // What is inside these is the browser's.
        if (want.nodeName !== "LV-T" && !cur.hasAttribute("lv-ignore")) align(root, cur, want, pins);
      }
      cur = cur.nextSibling;
    }
    if (cur) throw misfit;
  }

  // bothHTML is the markup of an instance before and after a change, with
  // stand-ins for what it left alone, and how many there are; null when
  // that is most of it.
  function bothHTML(st, before, after, prev, drawn) {
    const old = [], now = [];
    let kept = 0, keptSize = 0, size = 0;
    const whole = (out, n, was) => {
      if (typeof n === "string") {
        out.push(n);
        size += n.length;
      } else if (n.html != null) whole(out, n.html);
      else if (n.ref != null) {
        if (!was) drawn.add(n.ref);
        const t = was && prev.has(n.ref) ? prev.get(n.ref) : st.trees[n.ref];
        if (!t) throw misfit; // drawn from another template before
        whole(out, t, was);
      } else if (n.c) for (const f of n.c) whole(out, f, was);
      else if (n.st != null) {
        if (was) throw misfit; // its items are gone
        for (const f of (st.streams[n.st] || { items: [] }).items) whole(out, f);
      } else {
        for (let i = 0; i < n.d.length; i++) {
          whole(out, n.s[i]);
          whole(out, n.d[i], was);
        }
        whole(out, n.s[n.d.length]);
      }
    };
    // stand puts one element in the place of parts that follow each other.
    const stand = (name, parts) => {
      const a = parts[0], z = parts[parts.length - 1];
      let n = 0;
      for (const p of parts) {
        n += p.n;
        keptSize += p.size;
      }
      const tag = a.lead + "<" + name + ' data-lv-k="' + ++kept + '" data-lv-n="' + n + '"></' + name + ">" + z.trail;
      old.push(tag);
      now.push(tag);
    };
    const keep = (o, n, text) => {
      const p = text && typeof n !== "string" && shape(st, n);
      const name = p && nameOf(st, p.first);
      if (name) return stand(name, [p]);
      whole(old, o, true);
      whole(now, n);
    };
    const both = (o, n, text) => {
      if (o === n || (o.ref != null && o.ref === n.ref)) return keep(o, n, text);
      if (o.c && n.c) return items(o.c, n.c, text);
      if (!o.d || !n.d || o.s !== n.s) {
        whole(old, o, true);
        whole(now, n);
        return;
      }
      const at = text ? textAt(n.s) : [];
      for (let i = 0; i < n.d.length; i++) {
        old.push(n.s[i]);
        now.push(n.s[i]);
        size += 2 * n.s[i].length;
        both(o.d[i], n.d[i], at[i]);
      }
      old.push(n.s[n.d.length]);
      now.push(n.s[n.d.length]);
    };
    // A loop's items: runs it kept in their order, and what is between.
    const items = (o, n, text) => {
      const was = new Map(o.map((f, i) => [f, i]));
      let i = 0, j = 0;
      const between = (to, upto) => {
        if (to - i === upto - j) for (; i < to; i++, j++) both(o[i], n[j], text);
        for (; i < to; i++) whole(old, o[i], true);
        for (; j < upto; j++) whole(now, n[j]);
      };
      for (let k = 0; k < n.length; k++) {
        const at = was.get(n[k]);
        if (at === undefined || at < i) continue;
        between(at, k);
        let run = [], name = "";
        for (; j < n.length && o[i] === n[j]; i++, j++) {
          const p = text && typeof n[j] !== "string" && shape(st, n[j]);
          const first = p && nameOf(st, p.first);
          if (first) {
            name = name || first;
            run.push(p);
            continue;
          }
          if (run.length) stand(name, run);
          run = [];
          name = "";
          whole(old, o[i], true);
          whole(now, n[j]);
        }
        if (run.length) stand(name, run);
        k = j - 1;
      }
      between(o.length, n.length);
    };
    both(before, after, true);
    return kept && keptSize > size ? { old: old.join(""), now: now.join(""), kept } : null;
  }

  // shape is what a part draws from outside: the text around its elements,
  // how many there are and what the first is called, or null when it is
  // no whole elements. An instance in it is one element.
  const shapes = new WeakMap();
  function shape(st, n) {
    let p = shapes.get(n);
    if (p !== undefined) return p;
    const parts = [];
    let lasts = true, ref = null, more = 0;
    const write = (n) => {
      if (typeof n === "string") parts.push(n);
      else if (n.html != null) parts.push(n.html);
      else if (n.ref != null) {
        ref = ref || n;
        const t = st.trees[n.ref];
        more += ((t && shape(st, t)) || { size: 0 }).size;
        parts.push("<lv-r></lv-r>");
      } else if (n.c) n.c.forEach(write);
      else if (n.st != null) {
        lasts = false; // its items change in their place
        (st.streams[n.st] || { items: [] }).items.forEach(write);
      } else {
        for (let i = 0; i < n.d.length; i++) {
          parts.push(n.s[i]);
          write(n.d[i]);
        }
        parts.push(n.s[n.d.length]);
      }
    };
    write(n);
    p = outline(parts.join(""));
    if (p) {
      p.size += more;
      p.first = p.name === "lv-r" ? ref : p.name;
    }
    if (lasts) shapes.set(n, p);
    return p;
  }

  // nameOf is the element a shape's first is: an instance's own root.
  function nameOf(st, first) {
    if (!first || typeof first === "string") return first;
    const t = st.trees[first.ref];
    const m = t && /^\s*<([a-zA-Z][\w-]*)/.exec(t.html != null ? t.html : t.s ? t.s[0] : "");
    return m ? m[1].toLowerCase() : "";
  }

  const voids = new Set("area base br col embed hr img input link meta source track wbr".split(" "));
  const rawTags = new Set("script style textarea title template noscript iframe xmp".split(" "));
  const tagRE = () => /<!--[\s\S]*?-->|<(\/?)([a-zA-Z][^\s\/>]*)((?:"[^"]*"|'[^']*'|[^"'>])*)>/g;

  // outline finds the top elements of markup; null when one isn't closed
  // or is closed by another's start, or when there is none.
  function outline(html) {
    const re = tagRE(), open = [];
    let n = 0, name = "", from = 0, to = 0, drawing = 0;
    for (let m; (m = re.exec(html)); ) {
      if (!m[2]) continue;
      const tag = m[2].toLowerCase();
      if (m[1]) {
        if (open.pop() !== tag) return null;
        if (tag === "svg" || tag === "math") drawing--;
      } else {
        if (!open.length) {
          if (!n++) {
            name = tag;
            from = m.index;
          }
        }
        if (rawTags.has(tag)) {
          const end = html.toLowerCase().indexOf("</" + tag, re.lastIndex);
          if (end < 0) return null;
          re.lastIndex = end;
        }
        if (tag === "svg" || tag === "math") drawing++;
        if (!voids.has(tag) && !(drawing && m[3].endsWith("/"))) open.push(tag);
        else if (drawing && (tag === "svg" || tag === "math")) drawing--;
      }
      if (!open.length) to = re.lastIndex;
    }
    // A stand-in is empty, so what can't be, or reads its content its own way, isn't one.
    if (open.length || !n || voids.has(name) || rawTags.has(name)) return null;
    return { n, name, lead: html.slice(0, from), trail: html.slice(to), size: html.length };
  }

  // textAt says, of each value between the statics s, whether it stands
  // where elements can: not in a tag, a comment or a script.
  const texts = new WeakMap();
  function textAt(s) {
    let at = texts.get(s);
    if (at) return at;
    at = [];
    let until = "", tag = ""; // what ends the place it is in; "" among elements
    for (let i = 0; i < s.length - 1; i++) {
      for (let p = 0, h = s[i]; p < h.length; ) {
        if (until === ">") {
          const m = /["'>]/.exec(h.slice(p));
          if (!m) break;
          p += m.index + 1;
          until = m[0] === ">" ? (rawTags.has(tag) ? "</" + tag : "") : m[0];
        } else if (until) {
          const e = (until[1] === "/" ? h.toLowerCase() : h).indexOf(until, p);
          if (e < 0) break;
          p = e + until.length;
          if (until[1] === "/") tag = ""; // the one that closes it
          until = until === "-->" ? "" : ">";
        } else {
          const m = /<(?:!--|([a-zA-Z][^\s\/>]*)|[\/!?])/.exec(h.slice(p));
          if (!m) break;
          p += m.index + m[0].length;
          tag = (m[1] || "").toLowerCase();
          until = m[0] === "<!--" ? "-->" : ">";
        }
      }
      at.push(!until);
    }
    texts.set(s, at);
    return at;
  }

  // Drift is what changed in the document since the server drew it, other
  // than by its patches: nodes, and attributes with their value before.
  const drifts = { subtree: true, childList: true, characterData: true, attributes: true, attributeOldValue: true };
  function watchDrift(root) {
    const obs = new MutationObserver((records) => noteDrift(root, records));
    root.lvDrift = { obs, nodes: new Set(), attrs: new Map() };
    obs.observe(root, drifts);
  }

  function noteDrift(root, records) {
    const { nodes, attrs } = root.lvDrift;
    for (const r of records) {
      const t = r.target, el = t.nodeType === 1 ? t : t.parentElement;
      if (r.type === "attributes") {
        if (t === root || (attrs.has(t) && attrs.get(t).has(r.attributeName)) || t.closest("[lv-ignore]")) continue;
        if (!attrs.has(t)) attrs.set(t, new Map());
        attrs.get(t).set(r.attributeName, r.oldValue);
      } else if (!nodes.has(t) && el && el.nodeName !== "LV-T" && el.nodeName !== "LV-TELEPORT" && !el.closest("[lv-ignore]")) nodes.add(t);
    }
  }

  // within is el.contains(n), with what el teleported.
  function within(el, n) {
    while (!el.contains(n)) {
      const o = (n.nodeType === 1 ? n : n.parentElement || el).closest("[data-lv-teleported]");
      if (!o || !o.lvSource) return false;
      n = o.lvSource;
    }
    return true;
  }

  // forgetDrift follows a whole morph of el, which put back what was in it.
  function forgetDrift(root, el) {
    const { nodes, attrs } = root.lvDrift;
    for (const n of nodes) if (el === root || !n.isConnected || within(el, n)) nodes.delete(n);
    for (const n of attrs.keys()) if (el === root || !n.isConnected || within(el, n)) attrs.delete(n);
  }

  // drifted reports whether a whole morph of el would put something back.
  function drifted(root, el) {
    const { nodes, attrs } = root.lvDrift;
    for (const n of nodes) {
      if (!n.isConnected) nodes.delete(n);
      else if ((el === root || within(el, n)) && !scripted(n)) return true;
    }
    for (const [n, olds] of attrs) {
      if (!n.isConnected) attrs.delete(n);
      else if (el === root || within(el, n)) for (const [name, old] of olds) if (moved(n, name, old)) return true;
    }
    if (root.lvKeepValues) return false;
    return all(root, "input,textarea,select").some((f) => (el === root || within(el, f)) && typed(f));
  }

  // scripted reports whether n is in a component with a script. What that
  // adds to its own markup it would add again after a whole morph, so it
  // may as well stay, unless the patch is for the same nodes (align).
  const scripted = (n) => !!(n.nodeType === 1 ? n : n.parentElement).closest("[data-lv-setup]");

  // moved reports whether the attribute is another than it was, and not
  // one the runtime sets again after each patch.
  function moved(el, name, old) {
    const v = el.getAttribute(name);
    if (v === old || el.lvServerAttrs || scripted(el)) return false;
    if (name === "aria-busy" || name === "data-loading" || el.hasAttribute("lv-loading")) return false; // until its event is answered
    if (name === "open" && el.nodeName === "DIALOG") return false;
    if (name === "hidden" && el.hasAttribute("data-lv-show")) return false;
    if (name === "style" && el.nodeName === "LV-FOCUS-TRAP") return false;
    const bound = " " + el.getAttribute("data-lv-b");
    if (bound.includes(" " + name + ":") || (name === "class" && bound.includes(" class*:"))) return false;
    const but = (c) => (c || "").split(/\s+/).filter((x) => x && x !== "lv-busy").join(" ");
    return name !== "class" || but(v) !== but(old);
  }

  // typed reports whether a control holds another value than the server
  // drew, which a morph gives it back.
  function typed(f) {
    if (f.lvWas !== undefined) return true;
    if (f === document.activeElement || (f.form && f.form.lvPosting) || f.hasAttribute("lv-bind") || f.hasAttribute("data-lv-model")) return false;
    if (f.type === "checkbox" || f.type === "radio") return f.checked !== f.defaultChecked;
    if (f.nodeName !== "SELECT") return f.value !== f.defaultValue;
    const drawn = [...f.options].some((o) => o.defaultSelected);
    if (!drawn && !f.multiple) return f.selectedIndex > 0;
    return [...f.options].some((o) => o.selected !== o.defaultSelected);
  }

  // itemSteps finds the elements of the loop items a diff changed, when
  // nothing else changed; false when something did, or when there are too
  // many for it to pay. change() keeps the frames it didn't touch, so
  // identity tells. A change in a loop or a condition within an item is
  // the inner item's when that is an element with an id, else the outer's.
  const maxSteps = 250;
  function itemSteps(root, st, o, n, out) {
    if (o === n) return true;
    if (!o || !n || !o.d || !n.d || o.t !== n.t || o.d.length !== n.d.length) return false;
    for (let i = 0; i < n.d.length; i++) {
      const a = o.d[i], b = n.d[i];
      if (a === b) continue;
      if (a && b && a.c && b.c) {
        if (a.c.length !== b.c.length) return false;
        for (let j = 0; j < b.c.length; j++) {
          if (a.c[j] === b.c[j]) continue;
          const at = out.length;
          if (itemSteps(root, st, a.c[j], b.c[j], out)) continue;
          if (at >= maxSteps) return false;
          out.length = at;
          const step = itemStep(root, st, a.c[j], b.c[j]);
          if (!step) return false;
          out.push(step);
        }
      } else if (!(a && b && a.d && b.d && itemSteps(root, st, a, b, out))) return false;
    }
    return true;
  }

  // itemStep is the element an item drew and the one it draws now, when
  // the item is one element with an id, alone in the document, and the
  // text around it is the same; else null.
  function itemStep(root, st, o, n) {
    const oh = nodeHTML(st, o), nh = nodeHTML(st, n);
    const a = oh.indexOf("<"), b = nh.indexOf("<");
    if (a < 0 || b < 0 || oh.slice(0, a) !== nh.slice(0, b) || oh.slice(oh.lastIndexOf(">") + 1) !== nh.slice(nh.lastIndexOf(">") + 1)) return null;
    const m = /^<[\w-]+[^>]*?\sid="([^"]+)"/.exec(oh.slice(a));
    const f = frag(nh);
    const next = f.firstElementChild;
    if (!m || !next || f.childElementCount !== 1 || idOf(next) !== m[1].replace(/&#34;/g, '"').replace(/&amp;/g, "&")) return null;
    if (document.querySelectorAll("#" + CSS.escape(idOf(next))).length !== 1) return null;
    const el = one(root, "#" + CSS.escape(idOf(next)));
    if (!el || el.tagName !== next.tagName) return null;
    return [el, next];
  }

  function nodeHTML(st, n) {
    return treeHTML(st, null, n);
  }

  function decode(st, v) {
    if (typeof v === "string") return v;
    if (v.st != null) return stream(st, v);
    if (v.id != null) return { ref: v.id };
    if (v.r != null) {
      if (v.v != null) st.strs[v.r] = v.v;
      if (!(v.r in st.strs)) throw new Error("live: unknown string " + v.r);
      return st.strs[v.r];
    }
    if (v.c) return { c: v.c.map((x) => decode(st, x)) };
    if (v.s) st.statics[v.t] = v.s;
    const s = st.statics[v.t];
    if (!s || s.length !== v.d.length + 1) throw new Error("live: unknown statics " + v.t);
    return { t: v.t, s, d: v.d.map((x) => decode(st, x)) };
  }

  function stream(st, v) {
    let s = st.streams[v.st];
    if (!s || v.rs) s = st.streams[v.st] = { keys: [], items: [], limit: s ? s.limit : 0 };
    if (v.lm) s.limit = v.lm;
    for (const k of v.dx || []) {
      const i = s.keys.indexOf(k);
      if (i >= 0) {
        s.keys.splice(i, 1);
        s.items.splice(i, 1);
      }
    }
    let front = false;
    for (const [at, key, f] of v.it || []) {
      const item = decode(st, f);
      const i = key ? s.keys.indexOf(key) : -1;
      if (i >= 0) s.items[i] = item;
      else if (at >= 0) {
        const j = Math.min(at, s.items.length);
        s.keys.splice(j, 0, key);
        s.items.splice(j, 0, item);
        front = j === 0;
      } else {
        s.keys.push(key);
        s.items.push(item);
        front = false;
      }
    }
    while (s.limit > 0 && s.items.length > s.limit) {
      if (front) {
        s.keys.pop();
        s.items.pop();
      } else {
        s.keys.shift();
        s.items.shift();
      }
    }
    return { st: v.st };
  }

  function change(st, f, v) {
    const d = f.d.slice();
    for (const [i, x] of Object.entries(v.u)) d[i] = changeDyn(st, d[i], x);
    return { t: f.t, s: f.s, d };
  }

  function changeDyn(st, old, x) {
    if (typeof x === "string") return x;
    if (x.u) return change(st, old, x);
    if (x.k) return loop(st, old, x.k);
    if (x.p) return applyTokens(old, x.p);
    return decode(st, x);
  }

  function loop(st, old, steps) {
    const items = [];
    let cur = 0;
    for (const step of steps) {
      if (typeof step === "number") {
        if (step > 0) items.push(...old.c.slice(cur, cur + step));
        cur += Math.abs(step);
      } else if (step.m != null) {
        const it = old.c[step.m];
        items.push(step.u ? change(st, it, step) : it);
      } else if (step.u) {
        items.push(change(st, old.c[cur++], step));
      } else {
        items.push(decode(st, step));
      }
    }
    return { c: items };
  }

  // tokens splits markup after each > and " (or &#34;) and before each <;
  // the server splits the same way.
  function tokens(s) {
    const out = [];
    let start = 0;
    for (let i = 0; i < s.length; i++) {
      const ch = s[i];
      if (ch === "<" && i > start) {
        out.push(s.slice(start, i));
        start = i;
      } else if (ch === ">" || ch === '"') {
        out.push(s.slice(start, i + 1));
        start = i + 1;
      } else if (s.startsWith("&#34;", i)) {
        out.push(s.slice(start, i + 5));
        start = i + 5;
        i += 4;
      }
    }
    if (start < s.length) out.push(s.slice(start));
    return out;
  }

  function applyTokens(old, steps) {
    if (typeof old !== "string") throw new Error("live: token patch on a non-string");
    const toks = tokens(old);
    let out = "";
    let cur = 0;
    for (const step of steps) {
      if (typeof step === "string") out += step;
      else {
        if (step > 0) out += toks.slice(cur, cur + step).join("");
        cur += Math.abs(step);
      }
    }
    return out;
  }

  function treeHTML(st, id, node) {
    const parts = [];
    const write = (n) => {
      if (typeof n === "string") parts.push(n);
      else if (n.html != null) parts.push(n.html);
      else if (n.ref != null) {
        const t = st.trees[n.ref];
        if (!t) throw new Error("live: unknown instance " + n.ref);
        write(t);
      } else if (n.c) n.c.forEach(write);
      else if (n.st != null) (st.streams[n.st] || { items: [] }).items.forEach(write);
      else {
        for (let i = 0; i < n.d.length; i++) {
          parts.push(n.s[i]);
          write(n.d[i]);
        }
        parts.push(n.s[n.d.length]);
      }
    };
    const t = node || st.trees[id];
    if (!t) throw new Error("live: unknown instance " + id);
    write(t);
    return parts.join("");
  }

  function parse(el, attr) {
    try {
      return JSON.parse(el.getAttribute(attr) || "{}");
    } catch (e) {
      return {};
    }
  }

  // islandProps is an island's props, with each event prop a function
  // that sends its event.
  function islandProps(root, el) {
    const props = parse(el, "data-lv-props");
    for (const [prop, name] of Object.entries(parse(el, "data-lv-events"))) {
      props[prop] = (args) => {
        if (args === undefined) args = {};
        else if (typeof args !== "object" || args === null || Array.isArray(args)) args = { value: args };
        root.lvSend({ t: "event", c: scope(root, el), name, args });
      };
    }
    return props;
  }

  // Mounted islands a navigation took off the page, by name, for the
  // next page to keep where it shows the same island (see adopt).
  let parked = [];

  // park takes root's mounted islands, before the root stops.
  function park(root) {
    for (const [el, inst] of root.lvIslands) {
      if (inst.pending) continue;
      parked.push({ name: el.getAttribute("data-lv-island"), el, inst });
      root.lvIslands.delete(el);
    }
  }

  function destroyIsland(inst) {
    // A component that fails to unmount must not stop the new ones.
    try { if (inst.destroy) inst.destroy(); } catch (e) { scriptError(null, "island", e); }
    inst.gone = true;
  }

  // A navigation holds removed islands for a while: the new page may show
  // the same island once its <Suspense> content arrives.
  const holdFor = 10000;
  let holdUntil = 0;

  // unpark destroys the parked islands no page took.
  function unpark() {
    holdUntil = 0;
    for (const p of parked.splice(0)) destroyIsland(p.inst);
  }

  // releaseParked unparks once the page shows no <Suspense> fallback, or the hold
  // is over.
  function releaseParked() {
    if (parked.length && (Date.now() >= holdUntil || !document.querySelector("lv-fallback"))) unpark();
  }

  // adopt puts a mounted island of the same name in el's place: the
  // island keeps its state and its DOM, and hears el's props.
  function adopt(root, el, pool) {
    const name = el.getAttribute("data-lv-island");
    const i = pool.findIndex((p) => p.name === name);
    if (i < 0) return false;
    const [{ el: kept, inst }] = pool.splice(i, 1);
    const server = kept.lvServerAttrs || new Map();
    for (const [a] of server) if (!el.hasAttribute(a)) kept.removeAttribute(a);
    for (const a of el.attributes) if (server.get(a.name) !== a.value) kept.setAttribute(a.name, a.value);
    kept.lvServerAttrs = new Map([...el.attributes].map((a) => [a.name, a.value]));
    el.replaceWith(kept);
    root.lvIslands.set(kept, inst);
    if (inst.update) {
      try { inst.update(islandProps(root, kept)); } catch (e) { scriptError(root, "island " + kept.getAttribute("data-lv-island"), e); }
    }
    return true;
  }

  // The height an island last had, per page and place, kept for the
  // session: an island without a fallback holds it until it mounts, so
  // the page doesn't jump.
  const heightKey = (el, n) => "lv-island:" + location.pathname + ":" + el.getAttribute("data-lv-island") + ":" + n;
  function rememberHeights() {
    const count = {};
    for (const el of document.querySelectorAll("[data-lv-island]")) {
      const name = el.getAttribute("data-lv-island");
      count[name] = (count[name] || 0) + 1;
      const h = el.offsetHeight;
      try { if (h > 0) sessionStorage.setItem(heightKey(el, count[name]), String(h)); } catch (e) {}
    }
  }
  addEventListener("pagehide", rememberHeights);

  function mountIslands(root) {
    const gone = [];
    for (const [el, inst] of root.lvIslands) {
      if (!owns(root, el)) {
        root.lvIslands.delete(el);
        if (inst.pending) inst.gone = true;
        else gone.push({ name: el.getAttribute("data-lv-island"), el, inst });
      }
    }
    const count = {};
    for (const el of all(root, "[data-lv-island]")) {
      const name = el.getAttribute("data-lv-island");
      count[name] = (count[name] || 0) + 1;
      if (root.lvIslands.has(el) || inEarly(el)) continue;
      // The same island moved, or came with a navigation: keep it.
      if (adopt(root, el, gone) || adopt(root, el, parked)) continue;
      const entry = registry.get(name);
      if (!entry) continue;
      // Held until mounted, so a morph still updates its props, and
      // leaves the attributes its framework adds (Vue's data-v-app).
      el.lvServerAttrs = new Map([...el.attributes].map((a) => [a.name, a.value]));
      const pending = { pending: true };
      root.lvIslands.set(el, pending);
      let held = false;
      if (!entry.mount && !el.firstChild) {
        let h = null;
        try { h = sessionStorage.getItem(heightKey(el, count[name])); } catch (e) {}
        if (h) {
          el.style.minHeight = h + "px";
          held = true;
        }
      }
      when(el, async () => {
        let mount = entry.mount;
        if (!mount) mount = entry.mount = await entry.load();
        if (mount && typeof mount === "object" && mount.default) mount = mount.default;
        if (pending.gone || root.lvIslands.get(el) !== pending) return;
        el.replaceChildren();
        let inst = mount(el, islandProps(root, el), islandLive(root, el));
        if (typeof inst === "function") inst = { destroy: inst };
        root.lvIslands.set(el, inst || {});
        if (held) requestAnimationFrame(() => el.style.removeProperty("min-height"));
      });
    }
    // During a navigation, the next page may show them yet.
    if (Date.now() < holdUntil) parked.push(...gone);
    else for (const g of gone) destroyIsland(g.inst);
  }

  // mountSetups runs <script setup> for each new data-lv-setup element,
  // and onDestroy for each one a patch removed.
  // outside reports whether el is in a plain layout around the pages: the
  // first live root runs its component's script (a Toaster beside the page).
  const outside = (root, el) => root === roots[0] && el.isConnected && !el.closest("[data-lv-root]") && !roots.some((r) => owns(r, el));

  function mountSetups(root) {
    if (!root.lvSetups) return;
    for (const [el, inst] of root.lvSetups) {
      if (owns(root, el) || outside(root, el)) continue;
      inst.gone = true;
      root.lvSetups.delete(el);
      call(inst, "destroy");
    }
    const around = [...document.querySelectorAll("[data-lv-setup]")].filter((el) => outside(root, el));
    for (const el of all(root, "[data-lv-setup]").concat(around)) {
      if (root.lvSetups.has(el) || inEarly(el)) continue;
      const tag = el.getAttribute("data-lv-setup");
      const load = loaders.get(tag);
      if (!load) continue;
      const inst = { el, props: {}, mount: [], update: [], destroy: [], disconnect: [], reconnect: [], heard: new Map(), ready: false };
      root.lvSetups.set(el, inst);
      // What the server rendered, so a patch leaves what the script set.
      el.lvServerAttrs = new Map([...el.attributes].map((a) => [a.name, a.value]));
      if (!modules.has(tag)) modules.set(tag, load().then((m) => m.default));
      modules.get(tag).then((setup) => {
        if (inst.gone || !setup) return;
        Object.assign(inst.props, parse(el, "data-lv-props"));
        delete inst.props.$states;
        delete inst.props.$on;
        const on = (kind) => (fn) => {
          if (typeof fn !== "function") throw new Error("live: " + tag + ": on" + kind[0].toUpperCase() + kind.slice(1) + " takes a function");
          inst[kind].push(fn);
        };
        setup({
          el,
          props: inst.props,
          onMount: on("mount"),
          onUpdate: on("update"),
          onDestroy: on("destroy"),
          onDisconnect: on("disconnect"),
          onReconnect: on("reconnect"),
          // on(name, fn): fn gets the data of each live.Send of a type
          // named name, sent from the page or this instance's component.
          on: (name, fn) => {
            if (typeof fn !== "function") throw new Error("live: " + tag + ": on(" + JSON.stringify(name) + ") takes a function");
            if (!inst.heard.has(name)) inst.heard.set(name, []);
            inst.heard.get(name).push(fn);
          },
          push: (name, args) => root.lvSend({ t: "event", c: scope(root, el), name, args: args || {} }),
          call: (name, args) => new Promise((resolve) => {
            root.lvWaiters.set(root.lvSend({ t: "event", c: scope(root, el), name, args: args || {} }), resolve);
          }),
          // set(prop, value) writes a live.State prop where its owner
          // holds it, which draws again: a dialog's set("open", false).
          set: (prop, value) => {
            const to = (parse(el, "data-lv-props").$states || {})[prop];
            if (!to) throw new Error("live: " + tag + ": set(" + JSON.stringify(prop) + "): no live.State prop " + prop + " was passed to it");
            inst.props[prop] = value;
            // A page script's ref: set it, and the mirror follows.
            const page = root.lvPage;
            const r = to.f.startsWith("$ref:") && page && page.ready && page.scope[to.f.slice(5)];
            if (r && r.__lvRef) {
              r.value = value;
              return;
            }
            root.lvSend({ t: "event", c: to.c, name: "$set", args: { field: to.f, value } });
          },
          // listens(name) says the caller handles the event name this live
          // component emits (<Dialog @close="Reset">), so a script sends
          // it only when someone gets it.
          listens: (name) => (parse(el, "data-lv-props").$on || []).includes(name),
        });
        inst.ready = true;
        // onMount runs once setup is done; a function it returns runs
        // on destroy.
        for (const fn of inst.mount) {
          try {
            const undo = fn();
            if (typeof undo === "function") inst.destroy.push(undo);
          } catch (e) {
            scriptError(root, tag + " onMount", e);
          }
        }
      }).catch((e) => scriptError(root, "the script of component " + tag, e));
    }
  }

  // Page scripts (#147): a page's <script setup> declares browser state
  // as Vue's (ref, computed, watch) and functions, any JavaScript. The
  // server draws the first paint and mirrors each ref ($refs), so a patch
  // never sets one back; bindings the template marked change at once.
  let activeEffect = null;
  const track = (subs) => {
    if (activeEffect) {
      subs.add(activeEffect);
      activeEffect.deps.add(subs);
    }
  };
  const trigger = (subs) => {
    for (const e of [...subs]) e.schedule ? e.schedule() : e.run();
  };
  function makeEffect(fn, schedule) {
    const e = {
      deps: new Set(),
      stopped: false,
      schedule,
      run() {
        if (e.stopped) return;
        for (const d of e.deps) d.delete(e);
        e.deps.clear();
        const prev = activeEffect;
        activeEffect = e;
        try {
          return fn();
        } finally {
          activeEffect = prev;
        }
      },
      stop() {
        e.stopped = true;
        for (const d of e.deps) d.delete(e);
        e.deps.clear();
      },
    };
    return e;
  }
  // deep makes an object or array a ref holds notify it when changed
  // (list.value.push(x)), as Vue's refs are deep.
  const raws = new WeakMap(); // proxy -> its object
  function deep(v, notify, cache) {
    if (v === null || typeof v !== "object" || raws.has(v)) return v;
    if (cache.has(v)) return cache.get(v);
    const p = new Proxy(v, {
      get: (t, k, r) => deep(Reflect.get(t, k, r), notify, cache),
      set: (t, k, val, r) => {
        const old = t[k];
        const ok = Reflect.set(t, k, raws.get(val) || val, r);
        if (!Object.is(old, val) || k === "length") notify();
        return ok;
      },
      deleteProperty: (t, k) => {
        const ok = Reflect.deleteProperty(t, k);
        notify();
        return ok;
      },
    });
    raws.set(p, v);
    cache.set(v, p);
    return p;
  }
  function makeRef(v, isDeep, onSet) {
    const subs = new Set();
    let cache = new WeakMap();
    const changed = () => {
      if (r.onSet) r.onSet(v);
      trigger(subs);
    };
    const r = {
      __lvRef: true,
      onSet,
      get value() {
        track(subs);
        return isDeep ? deep(v, changed, cache) : v;
      },
      set value(n) {
        n = raws.get(n) || n;
        if (Object.is(n, v)) return;
        v = n;
        cache = new WeakMap();
        changed();
      },
      // quiet sets it without telling the server (a value from it).
      quiet(n) {
        if (Object.is(n, v)) return;
        v = n;
        cache = new WeakMap();
        trigger(subs);
      },
      raw: () => v,
    };
    return r;
  }
  function makeComputed(fn) {
    const subs = new Set();
    let v, dirty = true;
    const e = makeEffect(() => { v = fn(); }, () => {
      if (!dirty) {
        dirty = true;
        trigger(subs);
      }
    });
    return {
      __lvRef: true,
      get value() {
        track(subs);
        if (dirty) {
          dirty = false;
          e.run();
        }
        return v;
      },
    };
  }
  const unref = (x) => (x && x.__lvRef ? x.value : x);
  // The page's ref values as plain data, for the server.
  const plain = (v) => (v === undefined ? null : JSON.parse(JSON.stringify(v)));

  // URL attributes a binding sets take only safe schemes, as
  // html/template's do; event handler attributes are never set.
  const urlAttrs = new Set(["href", "src", "action", "formaction", "poster", "xlink:href", "ping", "background", "cite", "data"]);
  const safeURL = (v) => {
    const s = String(v).trim();
    return /^(?:https?:|mailto:|tel:|[^:]*$|[^:]*[/?#])/i.test(s) && !/^(?:javascript|data|vbscript):/i.test(s.replace(/[\s\u0000-\u001f]/g, "")) ? s : "#unsafe";
  };
  function setBound(el, attr, v) {
    if (/^on/i.test(attr)) return;
    if (attr === "class*") {
      for (const [k, on] of Object.entries(v || {})) for (const c of k.split(/\s+/).filter(Boolean)) el.classList.toggle(c, !!on);
      return;
    }
    if (v === false || v == null) {
      if (el.hasAttribute(attr)) el.removeAttribute(attr);
      return;
    }
    let s = v === true ? "" : String(v);
    if (urlAttrs.has(attr.toLowerCase())) s = safeURL(s);
    if (el.getAttribute(attr) !== s) el.setAttribute(attr, s);
    if (attr === "value" && "value" in el && el !== document.activeElement && el.value !== s) el.value = s;
  }

  // mountPage starts the page's script, or, the same page, takes the
  // fields the patch brought and binds the markup again.
  function mountPage(root) {
    const m = one(root, "template[data-lv-page]");
    const tag = m && m.getAttribute("data-lv-page");
    const page = root.lvPage;
    if (page && page.tag === tag) {
      if (page.ready) {
        page.fieldsData = parse(m, "data-lv-fields");
        for (const fn of page.fieldFns) fn();
        bindPage(root);
      }
      return;
    }
    if (page) {
      page.gone = true;
      for (const e of page.effects) e.stop();
      root.lvPage = null;
    }
    if (!tag) return;
    const load = loaders.get(tag);
    if (!load) return; // components.js registers it, then calls again
    const next = { tag, marker: m, effects: [], fieldFns: [], mounts: [], pending: {}, ready: false };
    root.lvPage = next;
    if (!modules.has(tag)) modules.set(tag, load());
    modules.get(tag).then((mod) => {
      if (next.gone || root.lvPage !== next) return;
      setupPage(root, next, mod);
    }).catch((e) => scriptError(root, "the script of " + tag.slice(5), e));
  }

  function setupPage(root, page, mod) {
    const m = page.marker;
    page.fieldsData = parse(m, "data-lv-fields");
    page.bindings = mod.bindings || [];
    page.handlers = mod.handlers || [];
    let queued = false;
    // The refs the browser changed go to the server's mirror, a batch
    // per task, before any call of a Go method.
    page.flush = () => {
      queued = false;
      const names = Object.keys(page.pending);
      if (!names.length || page.gone) return;
      const args = {};
      for (const n of names) args[n] = plain(page.pending[n]);
      page.pending = {};
      root.lvSend({ t: "event", c: scope(root, m), name: "$refs", args });
    };
    const changed = (name) => (v) => {
      page.pending[name] = v;
      if (!queued) {
        queued = true;
        queueMicrotask(page.flush);
      }
    };
    const lv = {
      ref: (v) => makeRef(v, true),
      shallowRef: (v) => makeRef(v, false),
      computed: makeComputed,
      watch: (src, cb, opts = {}) => {
        const get = typeof src === "function" ? src : Array.isArray(src) ? () => src.map(unref) : () => unref(src);
        let old, first = true;
        const e = makeEffect(() => {
          const v = get();
          if (opts.deep) JSON.stringify(v); // reads every key
          if (first) {
            first = false;
            old = v;
            if (opts.immediate) cb(v, undefined);
            return;
          }
          const was = old;
          old = v;
          cb(v, was);
        });
        e.run();
        return () => e.stop();
      },
      watchEffect: (fn) => {
        const e = makeEffect(fn);
        e.run();
        return () => e.stop();
      },
      onMount: (fn) => page.mounts.push(fn),
      nextTick: (fn) => Promise.resolve().then(fn),
      u: unref,
      call: (fn) => fn(page.scope, lv),
      field: (name) => (page.fieldsData || {})[name],
      fields: (fn) => page.fieldFns.push(fn),
      // go(name, args) calls the page's Go method: it resolves to null,
      // or to { error, errors } when it failed. Given a form, its submit
      // event or a FormData, it sends the form's fields, as
      // @submit="Save" does: the form is busy meanwhile and its fields
      // show the errors.
      go: (name, args) => {
        page.flush();
        const form = sentForm(args);
        return new Promise((resolve) => {
          const el = form && form.el;
          const ref = root.lvSend({ t: "event", c: scope(root, el || m), name, args: form ? form.args : { $args: plain(args) } });
          if (el) root.lvSent(el, ref, name, form.submit);
          root.lvWaiters.set(ref, (r) => resolve(r.ok ? null : { error: r.error, errors: r.errors }));
        });
      },
    };
    page.lv = lv;
    try {
      page.scope = mod.default(lv) || {};
    } catch (e) {
      return scriptError(root, "the script of " + page.tag.slice(5), e);
    }
    // The refs take the server's values (a reload kept them), then send
    // what changes.
    const held = parse(m, "data-lv-refs");
    for (const [name, r] of Object.entries(page.scope)) {
      if (!r || !r.__lvRef || !("quiet" in r)) continue;
      if (Object.prototype.hasOwnProperty.call(held, name)) r.quiet(held[name]);
      r.onSet = changed(name);
    }
    // resync sends every ref, for a server that lost its mirror.
    page.resync = () => {
      for (const [name, r] of Object.entries(page.scope)) if (r && r.__lvRef && "quiet" in r) page.pending[name] = r.raw();
      page.flush();
    };
    // fromServer takes refs the server set (live.SetRef).
    page.fromServer = (refs) => {
      for (const [name, v] of Object.entries(refs)) {
        const r = page.scope[name];
        if (r && r.__lvRef && "quiet" in r) r.quiet(v);
      }
    };
    page.ready = true;
    bindPage(root);
    for (const fn of page.mounts) {
      try {
        const undo = fn();
        if (typeof undo === "function") page.effects.push({ stop: undo, keep: true }); // until the page goes
      } catch (e) {
        scriptError(root, page.tag.slice(5) + " onMount", e);
      }
    }
  }

  // bindPage binds the marked markup to the refs, again after each
  // patch: <lv-t> text, data-lv-b attributes, data-lv-show branches and
  // data-lv-model fields.
  function bindPage(root) {
    const page = root.lvPage;
    if (!page || !page.ready) return;
    for (const e of page.effects) if (!e.keep) e.stop();
    page.effects = page.effects.filter((e) => e.keep);
    const run = (n) => {
      const fn = page.bindings[+n];
      return fn ? fn(page.scope, page.lv) : undefined;
    };
    const add = (f) => {
      const e = makeEffect(() => {
        try {
          f();
        } catch (err) {
          scriptError(root, page.tag.slice(5) + " (a binding)", err);
        }
      });
      e.run();
      page.effects.push(e);
    };
    for (const el of all(root, "lv-t[n]")) {
      add(() => {
        const v = run(el.getAttribute("n"));
        const s = v == null ? "" : String(v);
        if (el.textContent !== s) el.textContent = s;
      });
    }
    for (const el of all(root, "template[data-lv-ahead],[data-lv-early]")) add(() => showAhead(root, page, el));
    for (const el of all(root, "[data-lv-show]")) {
      add(() => {
        const on = !!run(el.getAttribute("data-lv-show"));
        if (el.hidden === on) el.hidden = !on;
      });
    }
    for (const el of all(root, "[data-lv-b]")) {
      for (const spec of el.getAttribute("data-lv-b").split(" ").filter(Boolean)) {
        const i = spec.lastIndexOf(":");
        const attr = spec.slice(0, i), n = spec.slice(i + 1);
        add(() => setBound(el, attr, run(n)));
      }
    }
    for (const el of all(root, "[data-lv-model]")) {
      add(() => {
        const r = page.scope[el.getAttribute("data-lv-model")];
        const v = r && r.__lvRef ? r.value : undefined;
        if (el === document.activeElement) return;
        if (el.type === "checkbox") el.checked = !!v;
        else if (el.type === "radio") el.checked = String(v) === el.value;
        else {
          const s = v == null ? "" : String(v);
          if (el.value !== s) el.value = s;
        }
      });
    }
  }

  // Components a ref shows (<Dialog :open="open">) open here first: the
  // server sent how each looks open, and draws it once it hears of the
  // ref, which takes the early one's place (ahead.go).
  function takeAhead(root, ahead) {
    for (const [place, html] of Object.entries(ahead)) {
      root.lvAhead.set(place, html);
      for (const m of html.matchAll(/ data-lv-setup="([^"]+)"/g)) {
        const load = loaders.get(m[1]);
        if (load && !modules.has(m[1])) modules.set(m[1], load().then((mod) => mod.default));
      }
    }
  }
  const refOf = (page, place) => page.scope[place.slice(0, place.lastIndexOf(":"))];
  // inEarly reports whether el is inside an early component, not its root.
  const inEarly = (el) => !!(el.parentElement && el.parentElement.closest("[data-lv-early]"));

  function showAhead(root, page, el) {
    const early = el.getAttribute("data-lv-early");
    const place = early || el.getAttribute("data-lv-ahead");
    const r = refOf(page, place);
    const on = !!(r && r.__lvRef && r.value);
    if (early) {
      // Closed before the server drew it, and perhaps opened again.
      if (el.tagName === "DIALOG" && el.isConnected && !on && el.open) el.close();
      return;
    }
    const html = on && el.isConnected && root.lvAhead.get(place);
    if (!html) return;
    const next = frag(html).firstElementChild;
    if (!next) return;
    next.setAttribute("data-lv-early", place);
    fillForms(page, next);
    el.replaceWith(next);
    // After the click's own code: it may set other refs yet.
    queueMicrotask(() => {
      if (!next.isConnected || page.gone) return;
      fillForms(page, next);
      mountSetups(root);
      bindPage(root);
    });
  }

  // fillForms gives an early form's inputs the values of the ref its props
  // come from (<LevelForm v-bind="editing"/>), as the server will: those
  // that show a field, by data-lv-shown, and no other.
  const plainName = (s) => s.replace(/\[\]$/, "").replace(/[-_]/g, "").toLowerCase();
  function fillForms(page, early) {
    for (const el of early.querySelectorAll("[data-lv-from]")) {
      const r = page.scope[el.getAttribute("data-lv-from")];
      const from = r && r.__lvRef && plain(r.value);
      if (!from || typeof from !== "object") continue;
      const values = new Map(Object.entries(from).map(([k, v]) => [plainName(k), v]));
      const shown = parse(el, "data-lv-shown");
      for (const f of el.querySelectorAll("input[name],textarea[name],select[name]")) {
        const name = plainName(shown[f.name.replace(/\[\]$/, "")] || "");
        if (!name || !values.has(name) || f.lvWas !== undefined && f.lvWas !== held(f) || f.type === "password" || f.type === "file") continue;
        f.lvWas = undefined;
        const v = values.get(name);
        if (f.type === "checkbox" && typeof v === "boolean") f.checked = v;
        else if (f.type === "checkbox") f.checked = [].concat(v).map(String).includes(f.value);
        else if (f.type === "radio") f.checked = String(v) === f.value;
        else if (f.multiple) for (const o of f.options) o.selected = [].concat(v).map(String).includes(o.value);
        else {
          f.value = v == null ? "" : String(v);
          if (f.tagName === "SELECT" && f.selectedIndex < 0) f.value = "";
        }
      }
    }
    for (const f of early.querySelectorAll(controls)) if (f.lvWas === undefined) f.lvWas = held(f);
  }
  // loadingIn is component c's root while its Mount runs in the background
  // (async on its tag), or after it failed.
  const loadingIn = (root, c) => c ? one(root, `[data-lv-loading][data-lv-c="${c}"]`) : null;
  // later runs go once c has loaded; again from el, it replaces the first.
  // One that failed drops it, but what keep says (typing).
  function later(root, c, el, go, keep) {
    const box = loadingIn(root, c);
    if (!keep && box.hasAttribute("data-lv-failed")) return;
    root.lvLater = root.lvLater.filter((l) => l.el !== el || l.c !== c);
    root.lvLater.push({ c, el, go, keep });
  }
  function flushLater(root) {
    if (!root.lvLater.length) return;
    const early = one(root, "[data-lv-early]"), wait = [], run = [];
    for (const l of root.lvLater) {
      const box = loadingIn(root, l.c);
      if (l.c ? !box : !early) run.push(l);
      else if (!box || l.keep || !box.hasAttribute("data-lv-failed")) wait.push(l);
    }
    root.lvLater = wait;
    for (const l of run) l.go();
  }
  // baseline notes what the controls of a loading component hold, so the
  // values its Mount found leave those the user changed (see morph).
  function baseline(root) {
    for (const f of root.lvFilled) if (!f.isConnected || !f.closest("[data-lv-loading]")) {
      f.lvWas = undefined;
      root.lvFilled.delete(f);
    }
    for (const box of all(root, "[data-lv-loading]")) for (const f of box.querySelectorAll("input,textarea,select")) {
      if (f.lvWas === undefined) f.lvWas = held(f);
      root.lvFilled.add(f);
    }
  }
  // held is what a control holds, to tell what the user changed.
  const held = (f) => (f.type === "checkbox" || f.type === "radio" ? String(f.checked) : f.multiple ? [...f.selectedOptions].map((o) => o.value).join("\n") : f.value);

  // modelInput writes a v-model field's ref as it is typed in.
  function modelInput(root, ev) {
    const el = ev.target.closest && ev.target.closest("[data-lv-model]");
    const page = root.lvPage;
    if (!el || !page || !page.ready || !owns(root, el)) return;
    const r = page.scope[el.getAttribute("data-lv-model")];
    if (!r || !r.__lvRef) return;
    if (el.type === "checkbox") r.value = el.checked;
    else if (el.type === "radio") {
      if (el.checked) r.value = el.value;
    } else if (el.type === "number" || el.type === "range") r.value = el.value === "" ? null : +el.value;
    else r.value = el.value;
  }

  // scriptHandler runs a page script's function ("$s:name", given a
  // ctx (eventCtx), or the arguments the server wrote) or an inline handler
  // ("$h:n"): the browser's, sent nowhere.
  function scriptHandler(root, el, type, name, ev) {
    const page = root.lvPage;
    if (!page || !page.ready) return;
    const fail = (e) => scriptError(root, page.tag.slice(5) + " " + name.slice(3), e);
    try {
      let out;
      if (name.startsWith("$h:")) {
        const fn = page.handlers[+name.slice(3)];
        if (fn) out = fn(page.scope, ev, page.lv);
      } else {
        const fn = page.scope[name.slice(3)];
        if (typeof fn !== "function") throw new Error("the script has no function " + name.slice(3));
        const pos = el.getAttribute("lv-" + type + "-args");
        out = pos !== null ? fn(...JSON.parse(pos)) : fn(eventCtx(el, type, ev));
      }
      if (out && typeof out.catch === "function") out.catch(fail);
    } catch (e) {
      fail(e);
    }
  }

  // updateSetups runs onUpdate for each instance a patch changed: its
  // props or anything inside it.
  function updateSetups(root, records) {
    if (!root.lvSetups || !root.lvSetups.size || !records.length) return;
    const hit = new Set();
    for (const r of records) {
      let n = r.target.nodeType === 1 ? r.target : r.target.parentElement;
      for (; n && n !== root.parentElement; n = n.parentElement) {
        if (n.hasAttribute && n.hasAttribute("data-lv-setup")) hit.add(n);
      }
    }
    for (const el of hit) if (owns(root, el)) updateSetup(root.lvSetups.get(el), el);
  }
  // updateAround does so for a plain layout's components, after a move
  // to another page drew the layout again.
  function updateAround() {
    const root = roots[0];
    if (root && root.lvSetups) for (const [el, inst] of root.lvSetups) if (outside(root, el)) updateSetup(inst, el);
  }
  function updateSetup(inst, el) {
    if (inst && inst.ready) {
      const props = parse(el, "data-lv-props");
      for (const k of Object.keys(inst.props)) if (!(k in props)) delete inst.props[k];
      Object.assign(inst.props, props);
      delete inst.props.$states;
      call(inst, "update");
    }
  }

  function setupCalls(root, kind) {
    if (root.lvSetups) for (const inst of root.lvSetups.values()) if (inst.ready) call(inst, kind);
  }

  function call(inst, kind) {
    for (const fn of inst[kind]) {
      try {
        fn();
      } catch (e) {
        scriptError(inst.el && inst.el.closest("[data-lv-root]"), (inst.el ? inst.el.getAttribute("data-lv-setup") + " " : "") + "on" + kind[0].toUpperCase() + kind.slice(1), e);
      }
    }
  }

  // when runs mount as the element's data-lv-load asks.
  function when(el, mount) {
    const run = () => mount().catch((e) => scriptError(el.closest("[data-lv-root]"), "island " + el.getAttribute("data-lv-island"), e));
    const load = el.getAttribute("data-lv-load");
    if (load === "visible" && "IntersectionObserver" in window) {
      const io = new IntersectionObserver((entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          io.disconnect();
          run();
        }
      });
      io.observe(el);
    } else if (load === "idle") {
      (window.requestIdleCallback || ((f) => setTimeout(f, 200)))(run);
    } else run();
  }

  function islandLive(first, el) {
    // The root the island is in now: a navigation may move it to another.
    const at = () => {
      const r = el.closest("[data-lv-root]");
      return r && r.lvSend ? r : first;
    };
    return {
      // error reports an error the island's framework caught, such as
      // one in a later render: it shows as a failed mount does.
      error(err, info) {
        scriptError(at(), "island " + el.getAttribute("data-lv-island") + (info ? " (" + info + ")" : ""), err);
      },
      set(prop, value) {
        const field = parse(el, "data-lv-bind")[prop];
        if (!field) throw new Error("live: island prop " + prop + " is not bound; use bind in the template");
        const root = at();
        root.lvSend({ t: "event", c: scope(root, el), name: "$set", args: { field, value } });
      },
      push(name, args) {
        const root = at();
        root.lvSend({ t: "event", c: scope(root, el), name, args: args || {} });
      },
      // call runs handler name with args and resolves with {ok, errors,
      // error} once its reply is applied: a form's failing fields, or the
      // event's error text.
      call(name, args) {
        const root = at();
        return new Promise((resolve) => {
          const ref = root.lvSend({ t: "event", c: scope(root, el), name, args: args || {} });
          root.lvWaiters.set(ref, resolve);
        });
      },
    };
  }

  function frag(html) {
    const t = document.createElement("template");
    t.innerHTML = html;
    return t.content;
  }

  // <Teleport to="body">: the server writes <lv-teleport to="body">; its
  // children move to an outlet at the end of the target, where patches
  // keep them (morph sends them there) and the page's listeners hear them.
  const outlets = new Set();
  function teleport(root) {
    for (const o of [...outlets]) {
      if (o.lvSource.isConnected && o.lvRoot.isConnected) continue;
      outlets.delete(o);
      o.remove();
    }
    for (const el of all(root, "lv-teleport")) {
      if (el.lvOutlet) continue;
      const to = el.getAttribute("to");
      const target = document.querySelector(to);
      if (!target) {
        console.error("live: <Teleport to=\"" + to + "\">: no element matches");
        continue;
      }
      const o = document.createElement("div");
      o.setAttribute("data-lv-teleported", "");
      o.style.display = "contents";
      o.lvSource = el;
      o.lvRoot = root;
      el.lvOutlet = o;
      o.append(...el.childNodes);
      target.appendChild(o);
      outlets.add(o);
      for (const [t, fn] of root.lvListeners || []) o.addEventListener(t, fn);
      root.lvDrift.obs.observe(o, drifts);
    }
  }
  // owns, all and one are contains and querySelector(All) over a live
  // root and what it teleported.
  function owns(root, el) {
    if (root.contains(el)) return true;
    for (const o of outlets) if (o.lvRoot === root && o.contains(el)) return true;
    return inLayout(root, el);
  }
  // inLayout reports whether el is a live layout's own: in a <body> the
  // server marked data-lv-layout, outside the page's root and what it
  // teleported. root is the page's, which carries the layout's events.
  function inLayout(root, el) {
    return document.body.hasAttribute("data-lv-layout") && root === roots[0] && document.body.contains(el) &&
      !el.closest("[data-lv-root],[data-lv-teleported]");
  }
  function all(root, sel) {
    const found = [...root.querySelectorAll(sel)];
    for (const o of outlets) if (o.lvRoot === root) found.push(...o.querySelectorAll(sel));
    if (document.body.hasAttribute("data-lv-layout")) for (const el of document.body.querySelectorAll(sel)) if (inLayout(root, el)) found.push(el);
    return found;
  }
  function one(root, sel) {
    const el = root.querySelector(sel);
    if (el) return el;
    for (const o of outlets) {
      const f = o.lvRoot === root && o.querySelector(sel);
      if (f) return f;
    }
    if (document.body.hasAttribute("data-lv-layout")) for (const f of document.body.querySelectorAll(sel)) if (inLayout(root, f)) return f;
    return null;
  }
  function rootOf(el) {
    const o = el.closest("[data-lv-teleported]");
    if (o && o.lvRoot) return o.lvRoot;
    return el.closest("[data-lv-root]") || roots.find((r) => inLayout(r, el)) || null;
  }

  // scope is the live component an element's events go to: the nearest
  // data-lv-c, or the caller's scope on slot contents; "" is the page,
  // or around it the live layout's own id.
  function scope(root, el) {
    const sel = "[lv-scope],[data-lv-c],[data-lv-teleported]";
    let s = el.closest(sel);
    while (s && s.lvSource) { // teleported: scoped where it was written
      el = s.lvSource;
      s = el.closest(sel);
    }
    const around = inLayout(root, el);
    // The root may stand in a component of the layout's: not the page's.
    if (!s || !owns(root, s) || inLayout(root, s) !== around) return around ? document.body.getAttribute("data-lv-layout") : "";
    return s.hasAttribute("lv-scope") ? s.getAttribute("lv-scope") : s.getAttribute("data-lv-c");
  }

  // heard delivers a live.Send to the setups inside its target (the
  // sending component, or the whole root) and to Live.on's listeners.
  function heard(root, cmd) {
    const { name, data } = cmd.arg || {};
    const within = cmd.target ? one(root, cmd.target) : root;
    if (within && root.lvSetups) {
      for (const inst of root.lvSetups.values()) {
        if (!inst.ready || inst.gone || !(within === root ? owns(root, inst.el) : within.contains(inst.el))) continue;
        for (const fn of inst.heard.get(name) || []) {
          try { fn(data); } catch (e) { scriptError(root, inst.el.getAttribute("data-lv-setup") + " on(" + JSON.stringify(name) + ")", e); }
        }
      }
    }
    for (const fn of [...(listeners.get(name) || [])]) {
      try { fn(data); } catch (e) { scriptError(root, "Live.on(" + JSON.stringify(name) + ")", e); }
    }
  }

  // show shows or hides el, playing transition name if given.
  function show(el, on, name) {
    if (!name) return void (el.hidden = !on);
    if (on) {
      el.hidden = false;
      play(el, name, "enter");
    } else play(el, name, "leave", () => { el.hidden = true; });
  }

  // play plays CSS transition name on el, Vue's way: name-enter-from
  // and name-enter-active, then name-enter-to for the transition's length
  // (name-leave-* on the way out); done runs at the end.
  function play(el, name, phase, done) {
    const c = (s) => name + "-" + phase + "-" + s;
    const on = [c("from"), c("active")];
    el.lvTx = on;
    el.classList.add(...on);
    requestAnimationFrame(() => requestAnimationFrame(() => {
      el.classList.remove(c("from"));
      el.classList.add(c("to"));
      el.lvTx = [c("active"), c("to")];
      const cs = getComputedStyle(el);
      const ms = (v) => Math.max(0, ...v.split(",").map((x) => (parseFloat(x) || 0) * (x.trim().endsWith("ms") ? 1 : 1000)));
      const total = Math.max(ms(cs.transitionDuration) + ms(cs.transitionDelay), ms(cs.animationDuration) + ms(cs.animationDelay));
      setTimeout(() => {
        el.classList.remove(c("active"), c("to"));
        el.lvTx = null;
        if (done) done();
      }, total);
    }));
  }

  // lv-enter="fade": an element a patch adds plays fade's enter
  // transition; lv-leave="fade": one a patch removes plays its leave
  // transition first.
  function entered(node) {
    if (node.nodeType !== 1) return;
    const els = node.matches("[lv-enter]") ? [node] : [];
    els.push(...node.querySelectorAll("[lv-enter]"));
    for (const el of els) play(el, el.getAttribute("lv-enter"), "enter");
  }
  function leave(parent, node) {
    if (node.nodeType === 1 && node.hasAttribute("lv-leave")) {
      if (node.lvLeaving) return;
      node.lvLeaving = true;
      return play(node, node.getAttribute("lv-leave"), "leave", () => node.remove());
    }
    parent.removeChild(node);
  }

  // <FocusTrap>: while it is on the page, Tab stays inside it. It
  // focuses its first focusable element (or [autofocus]) when it shows,
  // and gives focus back to where it was when it goes.
  const traps = [];
  const FOCUSABLE = "a[href],button:not([disabled]),input:not([disabled]):not([type=hidden]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex='-1']),[contenteditable=true]";
  function focusables(el) {
    return [...el.querySelectorAll(FOCUSABLE)].filter((f) => !f.closest("[hidden]") && f.getClientRects().length);
  }
  function trapFocus(root) {
    for (let i = traps.length - 1; i >= 0; i--) {
      const t = traps[i];
      if (t.el.isConnected) continue;
      traps.splice(i, 1);
      if (t.back && t.back.isConnected && i === traps.length) t.back.focus();
    }
    for (const el of all(root, "lv-focus-trap")) {
      if (traps.some((t) => t.el === el)) continue;
      el.style.display = "contents";
      traps.push({ el, back: document.activeElement });
      const first = el.querySelector("[autofocus]") || focusables(el)[0];
      if (first) first.focus();
    }
  }
  document.addEventListener("keydown", (ev) => {
    const t = traps[traps.length - 1];
    if (ev.key !== "Tab" || !t || !t.el.isConnected) return;
    const fs = focusables(t.el);
    if (!fs.length) return ev.preventDefault();
    const i = fs.indexOf(document.activeElement);
    if (ev.shiftKey && i <= 0) {
      ev.preventDefault();
      fs[fs.length - 1].focus();
    } else if (!ev.shiftKey && (i === -1 || i === fs.length - 1)) {
      ev.preventDefault();
      fs[0].focus();
    }
  });
  document.addEventListener("focusin", (ev) => {
    const t = traps[traps.length - 1];
    if (!t || !t.el.isConnected || t.el.contains(ev.target)) return;
    const f = focusables(t.el)[0];
    if (f) f.focus();
  });

  function run(root, cmd) {
    if (cmd.op === "event") return heard(root, cmd);
    if (cmd.op === "confirm") {
      const a = cmd.arg || {};
      return void confirmDialog(a).then((ok) => ok && root.lvSend({ t: "event", c: a.c || "", name: a.name, args: { $args: a.args || [] } }));
    }
    if (cmd.op === "watch") return void ((root.lvWatch = true), seen(root));
    if (cmd.op === "stale") return staleLine(root, (s) => s.add(cmd.arg));
    if (cmd.op === "fresh") return staleLine(root, (s) => s.delete(cmd.arg));
    if (cmd.op === "flash") {
      const { kind, text } = cmd.arg || {};
      const ev = new CustomEvent("lv:flash", { detail: { kind, text }, bubbles: true, cancelable: true });
      root.dispatchEvent(ev);
      if (!ev.defaultPrevented) toast(text, kind);
      return;
    }
    // A live:"url" field changed: the address follows, in place.
    if (cmd.op === "url") return history.replaceState(Object.assign({}, history.state, { lv: true }), "", cmd.arg);
    const targets = cmd.target ? all(root, cmd.target) : [root];
    for (const el of targets) {
      switch (cmd.op) {
        case "show": show(el, true, cmd.arg); break;
        case "hide": show(el, false, cmd.arg); break;
        case "toggle": show(el, el.hidden, cmd.arg); break;
        case "focus": el.focus(); break;
        case "open": if (el.showModal && !el.open) el.showModal(); break;
        case "close": if (el.close && el.open) el.close(); break;
        case "focus_first": { const f = focusables(el)[0]; if (f) f.focus(); break; }
        case "add_class": el.classList.add(cmd.arg); break;
        case "remove_class": el.classList.remove(cmd.arg); break;
        case "toggle_class": el.classList.toggle(cmd.arg); break;
        case "text": el.textContent = cmd.arg; break;
        case "set_attr": setBound(el, String(cmd.arg[0]), cmd.arg[1] == null ? "" : String(cmd.arg[1])); break;
        case "remove_attr": el.removeAttribute(cmd.arg); break;
        case "toggle_attr": el.toggleAttribute(cmd.arg); break;
        case "dispatch": el.dispatchEvent(new CustomEvent(cmd.arg, { bubbles: true })); break;
        case "navigate": { const u = followable(cmd.arg); if (u) location.assign(u.href); return; }
        case "patch": go(cmd.arg, {}); return;
        case "visit": go(cmd.arg, { visit: true }); return;
      }
    }
  }


  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  // Forms outside a live root (including stateless pages and layouts)
  // use ordinary HTML responses. A root also owns its teleport outlets.
  document.addEventListener("submit", (ev) => {
    const form = ev.target;
    if (ev.defaultPrevented || !(form instanceof HTMLFormElement) || !form.hasAttribute("lv-form") || (form.getAttribute("method") || "").toLowerCase() !== "post") return;
    const button = ev.submitter;
    if (button && (button.hasAttribute("formtarget") || button.hasAttribute("formmethod"))) return;
    const u = new URL(button && button.hasAttribute("formaction") ? button.formAction : form.getAttribute("action") || "", location.href);
    if (u.origin !== location.origin) return;
    ev.preventDefault();
    if (form.lvPosting) return;
    const post = () => postForm(roots.find((r) => owns(r, form)), form, u, button);
    const ask = form.getAttribute("lv-confirm");
    if (ask === null) return post();
    confirmDialog({ text: ask, label: form.getAttribute("lv-confirm-label") || "", tone: form.getAttribute("lv-confirm-tone") || "" }).then((ok) => ok && post());
  });

  async function postForm(root, form, u, submitter) {
    const lifetime = root ? root.lvLifetimeOf(form) : 0;
    form.lvPosting = true;
    form.setAttribute("aria-busy", "true");
    form.setAttribute("data-loading", "");
    const multipart = (form.getAttribute("enctype") || "").toLowerCase() === "multipart/form-data";
    try {
      const data = new FormData(form, submitter);
      if (multipart && MAX_UPLOAD > 0) {
        for (const file of data.values()) {
          if (file instanceof File && file.size > MAX_UPLOAD) {
            return toast("The file exceeds the upload limit of " + MAX_UPLOAD + " bytes.", "error");
          }
        }
      }
      const post = (token) => {
        if (token) data.set("_token", token);
        const headers = csrfHeaders(root ? {
          Accept: "application/json", "X-Requested-With": "XMLHttpRequest",
          "X-Live-Form": form.getAttribute("lv-form"), "X-Live-Session": root.getAttribute("data-lv-session"),
        } : { Accept: "text/html" });
        return multipart ? uploadForm(form, u, data, headers) : fetch(u.href, { method: "POST", body: new URLSearchParams(data), headers, credentials: "same-origin" });
      };
      let res = await post();
      if (res.status === 403 && res.headers.get("X-CSRF-Error") === "token-mismatch") {
        // The token was renewed (a sign-in or sign-out elsewhere): once
        // more with the cookie's, which is always the current one.
        const m = document.cookie.match(/(?:^|;\s*)XSRF-TOKEN=([^;]*)/);
        res = m ? await post(decodeURIComponent(m[1])) : res;
        if (res.status === 403 && res.headers.get("X-CSRF-Error") === "token-mismatch") return expired();
      }
      const disposition = res.headers.get("Content-Disposition") || "";
      if (/^\s*attachment/i.test(disposition)) return download(await res.blob(), disposition);
      const body = await res.text();
      if (!root) {
        // fetch already followed the redirect. A second GET would lose
        // the flash, validation errors and old input from the first one.
        if (!form.isConnected || res.status === 204) return;
        if (!(res.headers.get("Content-Type") || "").includes("text/html")) {
          if (!res.ok) toast(formError(res.status, body), "error");
          return;
        }
        const final = new URL(res.url || u.href);
        if (final.origin !== location.origin) return location.assign(final.href);
        const doc = new DOMParser().parseFromString(body, "text/html");
        const active = document.activeElement;
        const replace = final.pathname === location.pathname && final.search === location.search;
        await visit(final, { formPage: { res, doc }, replace, keepScroll: true });
        if (active && !active.isConnected && active.id) document.getElementById(active.id)?.focus({ preventScroll: true });
        return;
      }
      const receipt = res.headers.get("X-Live-Receipt");
      if (!receipt) {
        // A route the app doesn't sign: as the browser would have it.
        if (res.redirected) go(res.url, { visit: true });
        else if (!res.ok) toast(formError(res.status, body), "error");
        return;
      }
      let rc = {};
      try {
        rc = JSON.parse(atob(receipt.split(".")[0].replace(/-/g, "+").replace(/_/g, "/")));
      } catch (e) {}
      if (rc.status < 400 && rc.redirect && !form.hasAttribute("lv-success")) {
        const to = new URL(rc.redirect, location.href);
        const same = to.pathname === location.pathname && to.search === location.search;
        return go(to.href, { visit: true, receipt, replace: same, keepScroll: same });
      }
      const msg = { t: "event", c: scope(root, form), name: "$action", args: { receipt, body, bag: form.getAttribute("name") || "" } };
      root.lvTrackForm(root.lvSend(msg), form, true, lifetime);
    } catch (e) {
      toast("live: the form failed: " + e.message, "error");
    } finally {
      form.lvPosting = false;
      form.removeAttribute("aria-busy");
      form.removeAttribute("data-loading");
      form.removeAttribute("data-progress");
    }
  }

  // uploadForm posts a multipart form with XMLHttpRequest, for its
  // progress: data-progress (0-100) on the form. It answers as fetch.
  function uploadForm(form, u, data, headers) {
    return new Promise((resolve, reject) => {
      const x = new XMLHttpRequest();
      x.open("POST", u.href);
      x.withCredentials = true;
      for (const [k, v] of Object.entries(headers)) x.setRequestHeader(k, v);
      x.responseType = "blob";
      x.upload.onprogress = (e) => e.lengthComputable && form.setAttribute("data-progress", String(Math.round((e.loaded / e.total) * 100)));
      x.onerror = () => reject(new Error("network error"));
      x.onload = () => {
        const h = new Headers();
        x.getAllResponseHeaders().trim().split(/[\r\n]+/).forEach((line) => {
          const i = line.indexOf(":");
          if (i > 0) h.append(line.slice(0, i).trim(), line.slice(i + 1).trim());
        });
        const res = new Response(x.status === 204 ? null : x.response, { status: x.status, headers: h });
        Object.defineProperty(res, "redirected", { value: x.responseURL && x.responseURL !== u.href });
        Object.defineProperty(res, "url", { value: x.responseURL });
        resolve(res);
      };
      x.send(data);
    });
  }

  // formError is a failed form's message: the route's JSON "message".
  function formError(status, body) {
    try {
      const m = JSON.parse(body).message;
      if (m) return m;
    } catch (e) {}
    return "live: the form's route answered " + status;
  }

  // download saves a form's file answer (Content-Disposition: attachment).
  function download(blob, disposition) {
    const m = disposition.match(/filename\*=UTF-8''([^;]+)|filename="?([^";]+)"?/i);
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = m ? decodeURIComponent(m[1] || m[2]) : "";
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }

  // expired tells the visitor the page's session ended (the token
  // couldn't be renewed), with a button to load it again.
  function expired() {
    errorStyles();
    if (document.querySelector(".lv-expired")) return;
    const el = document.createElement("div");
    el.className = "lv-toast lv-expired";
    el.setAttribute("role", "alert");
    el.textContent = "This page has expired. ";
    const b = document.createElement("button");
    b.type = "button";
    b.textContent = "Reload";
    b.onclick = () => location.reload();
    el.appendChild(b);
    let box = document.querySelector(".lv-toasts");
    if (!box) {
      box = document.createElement("div");
      box.className = "lv-toasts";
      document.body.appendChild(box);
    }
    box.appendChild(el);
  }

  // csrfHeaders adds the XSRF-TOKEN cookie's value, as Axios does, for
  // apps whose middleware checks POSTs for it.
  function csrfHeaders(h) {
    const m = document.cookie.match(/(?:^|;\s*)XSRF-TOKEN=([^;]*)/);
    if (m) h["X-XSRF-TOKEN"] = decodeURIComponent(m[1]);
    return h;
  }

  // Navigation. A link or a GET form inside lv-navigate moves without a
  // page load: to the same path it is a patch (the page stays and hears
  // the new address in HandleParams), to another live page with the same
  // scripts and styles a visit (the body is swapped), anywhere else a
  // full load. lv-navigate="replace" replaces the history entry instead
  // of adding one; lv-navigate="off" opts a subtree out.
  function navigable(el) {
    const n = el.closest("[lv-navigate]");
    if (!n) return null;
    const v = n.getAttribute("lv-navigate");
    return v === "off" ? null : { replace: v === "replace" };
  }

  document.addEventListener("click", (ev) => {
    if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
    const a = ev.target.closest && ev.target.closest("a[href]");
    if (!a || a.hasAttribute("download") || (a.target && a.target !== "_self")) return;
    const how = navigable(a);
    if (!how) return;
    const u = new URL(a.href, location.href);
    if (u.origin !== location.origin) return;
    if (u.pathname === location.pathname && u.search === location.search && u.hash) return; // the browser scrolls
    ev.preventDefault();
    go(u.href, how);
  });

  document.addEventListener("submit", (ev) => {
    const f = ev.target;
    if (ev.defaultPrevented || !(f instanceof HTMLFormElement) || (f.getAttribute("method") || "get").toLowerCase() !== "get") return;
    const how = navigable(f);
    if (!how) return;
    const u = new URL(f.getAttribute("action") || location.href, location.href);
    if (u.origin !== location.origin) return;
    u.search = new URLSearchParams(new FormData(f, ev.submitter)).toString();
    ev.preventDefault();
    go(u.href, how);
  });

  window.addEventListener("popstate", (ev) => {
    if (!ev.state || !ev.state.lv) return; // a hash change, or not ours
    go(location.href, { pop: true, scroll: ev.state.scroll });
  });
  let here = location.href;
  history.replaceState(Object.assign({}, history.state, { lv: true }), "");

  // go moves to url: a patch when the first live root's page has its
  // path, else a visit.
  // followable is url resolved, when it is an address to go to: http(s),
  // mailto or tel, never javascript: or data:, whoever sent it.
  function followable(url) {
    let u;
    try {
      u = new URL(String(url), location.href);
    } catch (e) {
      return null;
    }
    if (/^(?:https?|mailto|tel):$/.test(u.protocol)) return u;
    console.warn("live: refused to go to " + u.protocol + " address");
    return null;
  }

  function go(url, how) {
    const u = followable(url);
    if (!u) return;
    if (u.origin !== location.origin) return location.assign(u.href);
    const root = roots.find((r) => r.isConnected);
    const from = new URL(here);
    if (!how.visit && root && u.pathname === from.pathname) {
      remember();
      const r = root.lvSend({ t: "patch", url: u.pathname + u.search });
      root.lvPatches.set(r, Object.assign({ hash: u.hash }, how));
      return;
    }
    visit(u, how);
  }

  // remember keeps the scroll position in the current history entry,
  // for back and forward.
  function remember() {
    history.replaceState(Object.assign({}, history.state, { lv: true, scroll: scrollY }), "");
  }

  // addressed updates the address once a patch's reply is applied.
  function addressed(url, how) {
    const u = new URL(url, location.href);
    u.hash = how.hash || "";
    here = u.href;
    if (how.pop) {
      if (how.scroll != null) scrollTo(0, how.scroll);
      return;
    }
    if (how.replace) history.replaceState({ lv: true }, "", u.href);
    else history.pushState({ lv: true }, "", u.href);
  }

  let busyBar;
  function progress(on) {
    clearTimeout(progress.t);
    if (!on) {
      document.documentElement.classList.remove("lv-navigating");
      if (busyBar) busyBar.remove();
      return;
    }
    progress.t = setTimeout(() => {
      document.documentElement.classList.add("lv-navigating");
      busyBar = busyBar || Object.assign(document.createElement("div"), { className: "lv-progress" });
      busyBar.style.cssText = "position:fixed;top:0;left:0;height:2px;width:100%;z-index:2147483647;background:currentColor;opacity:.6";
      document.body.appendChild(busyBar);
    }, 150);
  }

  // assets are the scripts and styles a document loads.
  function assets(doc) {
    const out = new Set();
    for (const el of doc.querySelectorAll("script[src]")) out.add(new URL(el.getAttribute("src"), location.href).href);
    for (const el of doc.querySelectorAll('link[rel="stylesheet"][href]')) out.add(new URL(el.getAttribute("href"), location.href).href);
    return out;
  }

  // The layout the browser holds: the document around the page's root,
  // as the server cut it out, so a navigate's reply can be its changes.
  let layout = { key: "", text: null };

  // fetchPage asks for u as a navigate and returns the parsed document,
  // or null when it is not a live page. A page whose one root is joined
  // names its session: the server may render the new page into it, and
  // the reply is then the change to the trees this root holds (patch),
  // the document having a bare copy of the root in its place.
  // lv-prefetch on a link, or around links, fetches another page while
  // the pointer rests on it (or a finger touches it), so the visit that
  // follows starts with the page in hand. The current page's session
  // isn't involved: only a visit runs the page.
  const prefetched = new Map(); // href -> {at, p}
  let remounted = 0; // when a lost session last mounted its page again
  const prefetchFor = 10000;
  function prefetchLink(a) {
    if (!a.closest("[lv-prefetch]") || !navigable(a)) return;
    const u = new URL(a.href, location.href);
    if (u.origin !== location.origin || u.pathname === new URL(here).pathname) return;
    const hit = prefetched.get(u.href);
    if (hit && Date.now() - hit.at < prefetchFor) return;
    prefetched.set(u.href, { at: Date.now(), p: fetchPage(u, null).catch(() => null) });
  }
  document.addEventListener("mouseover", (ev) => {
    const a = ev.target.closest && ev.target.closest("a[href]");
    if (!a || a.lvPrefetch) return;
    a.lvPrefetch = setTimeout(() => prefetchLink(a), 65);
    a.addEventListener("mouseleave", () => { clearTimeout(a.lvPrefetch); a.lvPrefetch = 0; }, { once: true });
  });
  document.addEventListener("touchstart", (ev) => {
    const a = ev.target.closest && ev.target.closest("a[href]");
    if (a) prefetchLink(a);
  }, { passive: true });

  async function fetchPage(u, held, receipt) {
    const headers = { Accept: "application/vnd.live+json, text/html", "X-Live-Navigate": "1" };
    // A form's redirect: the page shows what its route flashed.
    if (receipt) headers["X-Live-Receipt"] = receipt;
    const base = layout; // a live layout may change while this loads
    if (base.text != null) headers["X-Live-Layout"] = base.key;
    if (held) headers["X-Live-Session"] = held.getAttribute("data-lv-session");
    const res = await fetch(u.href, { headers, credentials: "same-origin" });
    const type = res.headers.get("Content-Type") || "";
    if (!res.ok) return null;
    let html, next = null, patch = null;
    if (type.includes("application/vnd.live+json")) {
      const r = await res.json();
      const text = r.text != null ? r.text : r.ops ? applyTokens(base.text, r.ops) : base.text;
      if (text == null || !text.includes("\0")) return null;
      patch = r.patch || null;
      if (patch && !held) return null;
      // The server marks the request's nonce (\x01), so the text stays
      // the same from one navigate to the next.
      const full = r.nonce ? text.replaceAll("\x01", r.nonce) : text;
      html = full.replace("\0", () => (patch ? held.cloneNode(false).outerHTML : r.root));
      next = { key: r.layout, text };
    } else if (type.includes("text/html")) html = await res.text();
    else return null;
    const doc = new DOMParser().parseFromString(html, "text/html");
    return { res, doc, next, patch };
  }

  // keepRoot puts a live root back where a layout's markup around it is
  // new: the copy there marks the place.
  function keepRoot(root) {
    if (root.isConnected) return;
    const copy = document.querySelector('[data-lv-session="' + root.getAttribute("data-lv-session") + '"]');
    if (copy) copy.replaceWith(root);
    else document.body.appendChild(root);
  }

  // applyLayout brings a live layout up to date after an event: the
  // body morphs around the page's root, which stays as it is, with its
  // form's text and focus. It returns what changed, for the scripts of
  // the layout's components, or null when this page holds another text.
  function applyLayout(root, change) {
    if (change.base && change.base !== layout.key || !change.base && change.text == null) return null;
    const text = change.text || applyTokens(layout.text, change.ops);
    if (!text.includes("\0")) return null;
    const shown = change.was ? applyTokens(text, change.was) : change.base ? layout.text : null;
    const parse = (t) => new DOMParser().parseFromString((change.nonce ? t.replaceAll("\x01", change.nonce) : t).replace("\0", () => root.cloneNode(false).outerHTML), "text/html");
    const doc = parse(text);
    const old = shown && parse(shown);
    layout = { key: change.key, text };
    // A title a script or js command set since stays.
    if (!old || old.title !== doc.title) document.title = doc.title;
    // What the server left as it was keeps what scripts did to it.
    const keep = { nodes: new Set(), attrs: new Set() };
    const pair = (was, now) => {
      if (was.isEqualNode(now)) return void keep.nodes.add(now);
      if (!same(was, now)) return;
      if (now.nodeType === 1 && was.cloneNode(false).isEqualNode(now.cloneNode(false))) keep.attrs.add(now);
      for (let a = was.firstChild, b = now.firstChild; a && b; a = a.nextSibling, b = b.nextSibling) pair(a, b);
    };
    if (old) pair(old.body, doc.body);
    const obs = new MutationObserver(() => {});
    obs.observe(document.body, { subtree: true, childList: true, attributes: true, characterData: true });
    const added = new Set(bodyServer ? [...document.body.childNodes].filter((n) => !bodyServer.has(n)) : []);
    morph(document.body, document.adoptNode(doc.body), { lvIslands: root.lvIslands, lvKeepValues: true, lvKeep: root, lvBody: bodyServer, lvUnchanged: keep });
    keepRoot(root);
    bodyServer = new WeakSet([...document.body.childNodes].filter((n) => !added.has(n)));
    const changed = obs.takeRecords();
    obs.disconnect();
    return changed;
  }

  // visit fetches another page and morphs the body into it when it is a
  // live page loading nothing this one doesn't; else it loads it in full.
  // The layout's nodes stay (a sidebar keeps its scroll, an input its
  // text); the live roots are swapped whole.
  // Page transitions, as Vue's <Transition> spells them: a navigation's
  // leave runs on the live roots while the next page loads, its enter on
  // the roots it brings. The name is the nearest lv-transition attribute
  // (on the page's top element, or around its root, in the layout):
  // NAME-leave-from/active/to and NAME-enter-from/active/to classes, or
  // Live.transition(NAME, {leave(el, done), enter(el, done)}) hooks.
  // The default, lv-page, keeps the old page on screen until the next one
  // is in hand, dimmed once the wait shows (as the progress bar does), and
  // fades the new one in from that; a quick reply swaps with no fade.
  // lv-transition="none" turns it off.
  const transitions = new Map();
  Live.transition = (name, hooks) => transitions.set(name, hooks);
  // A <Suspense> fallback shows after 200ms, as the server's first paint
  // styles it (fallbackStyle in suspense.go), for one a later render brings.
  // <lv-c> stands around a component whose template's root is another
  // component (wrapperStyle in componentroot.go), and draws no box.
  if (!document.getElementById("lv-fallbacks")) {
    const style = document.createElement("style");
    style.id = "lv-fallbacks";
    style.nonce = NONCE;
    style.textContent =
      "lv-c{display:contents}lv-fallback{display:contents}lv-fallback>*{animation:lv-fallback 0s 200ms backwards}@keyframes lv-fallback{from,to{visibility:hidden}}";
    (document.head || document.documentElement).appendChild(style);
  }
  if (!document.getElementById("lv-transitions")) {
    const style = document.createElement("style");
    style.id = "lv-transitions";
    style.nonce = NONCE;
    style.textContent =
      ".lv-navigating .lv-page-wait{opacity:.6}" +
      ".lv-page-wait,.lv-page-enter-active{transition:opacity .15s ease}" +
      ".lv-page-enter-from{opacity:.6}" +
      "@media (prefers-reduced-motion:reduce){.lv-page-wait,.lv-page-enter-active{transition:none}}";
    (document.head || document.documentElement).appendChild(style);
  }

  function transitionName(el) {
    const top = el.firstElementChild;
    if (top && top.hasAttribute("lv-transition")) return top.getAttribute("lv-transition");
    const around = el.closest("[lv-transition]");
    return around ? around.getAttribute("lv-transition") : "lv-page";
  }

  // transitionMs is how long el's CSS transitions and animations run.
  function transitionMs(el) {
    const cs = getComputedStyle(el);
    const ms = (v) => v.split(",").map((s) => parseFloat(s) * (s.trim().endsWith("ms") ? 1 : 1000) || 0);
    const longest = (durations, delays) => Math.max(0, ...ms(durations).map((d, i) => d + (ms(delays)[i] || 0)));
    return Math.max(longest(cs.transitionDuration, cs.transitionDelay), longest(cs.animationDuration, cs.animationDelay));
  }

  // transition runs el's leave or enter; it resolves when it is over. A
  // leave stays at its -to classes until the enter that follows. waited
  // says the visit took long enough to show it waited: the default lv-page
  // enters with a fade only then.
  function transition(el, dir, waited) {
    const name = transitionName(el);
    for (const c of el.lvTransition || []) el.classList.remove(c);
    el.lvTransition = [];
    if (!name || name === "none") return Promise.resolve();
    if (name === "lv-page") {
      if (dir === "leave") {
        // The page stays: html.lv-navigating dims it once the wait shows.
        el.classList.add("lv-page-wait");
        el.lvTransition = ["lv-page-wait"];
        return Promise.resolve();
      }
      if (!waited || matchMedia("(prefers-reduced-motion: reduce)").matches) return Promise.resolve();
    }
    const hooks = transitions.get(name);
    if (hooks) {
      const fn = hooks[dir];
      if (!fn) return Promise.resolve();
      const run = fn.length >= 2 ? new Promise((done) => fn(el, done)) : Promise.resolve(fn(el));
      return run.catch((e) => console.error("live: transition " + name, e));
    }
    const [from, active, to] = ["from", "active", "to"].map((s) => name + "-" + dir + "-" + s);
    el.classList.add(from, active);
    el.lvTransition = [from, active];
    void el.offsetWidth; // the -from state applies before the change
    return new Promise((done) => {
      requestAnimationFrame(() => {
        el.classList.remove(from);
        el.classList.add(to);
        el.lvTransition = [active, to];
        setTimeout(() => {
          el.classList.remove(active);
          el.lvTransition = [to];
          if (dir === "enter") {
            el.classList.remove(to);
            el.lvTransition = [];
          }
          done();
        }, transitionMs(el));
      });
    });
  }

  async function visit(u, how) {
    const kept0 = scrollY; // a form's page refreshing in place stays put
    progress(true);
    const live = roots.filter((r) => r.isConnected);
    const held = !how.remount && live.length === 1 && live[0].lvJoined() ? live[0] : null;
    const leaving = how.remount ? Promise.resolve() : Promise.all(live.map((r) => transition(r, "leave")));
    let got;
    const pre = prefetched.get(u.href);
    prefetched.delete(u.href);
    try {
      got = how.formPage || (!how.receipt && pre && Date.now() - pre.at < prefetchFor ? await pre.p : null);
      if (!got) got = await fetchPage(u, held, how.receipt);
    } catch (e) {
      got = null;
    }
    if (!got) {
      progress(false);
      return location.assign(u.href);
    }
    const { res, doc, next, patch } = got;
    const final = new URL(res.url || u.href);
    final.hash = u.hash;
    const have = assets(document);
    const fresh = patch ? [] : [...doc.querySelectorAll("[data-lv-root]")];
    const fits = (patch ? held.isConnected : fresh.length || how.formPage) && [...assets(doc)].every((a) => have.has(a));
    if (!fits || final.origin !== location.origin) {
      progress(false);
      return location.assign(final.href);
    }
    await leaving;
    if (!how.pop) remember();
    rememberHeights();
    holdUntil = Date.now() + holdFor;
    setTimeout(releaseParked, holdFor);
    for (const r of [...roots]) {
      if (patch && r === held) continue;
      setupCalls(r, "destroy");
      park(r);
      r.lvStop();
    }
    document.title = doc.title;
    const kept = new Set(document.body.querySelectorAll("script"));
    const added = new Set(bodyServer ? [...document.body.childNodes].filter((n) => !bodyServer.has(n)) : []);
    if (patch) {
      // The root stays where the layout keeps it; its page changes below.
      morph(document.body, document.adoptNode(doc.body), { lvIslands: held.lvIslands, lvKeepValues: true, lvKeep: held, lvBody: bodyServer });
      keepRoot(held);
    } else {
      // Roots swap whole: each becomes a slot while the layout morphs.
      for (const r of document.querySelectorAll("[data-lv-root]")) r.replaceWith(document.createElement("lv-slot"));
      for (const r of fresh) r.replaceWith(doc.createElement("lv-slot"));
      morph(document.body, document.adoptNode(doc.body), { lvIslands: new Map(), lvKeepValues: !how.formPage, lvBody: bodyServer });
      const slots = [...document.querySelectorAll("lv-slot")];
      slots.forEach((s, i) => (fresh[i] ? s.replaceWith(document.adoptNode(fresh[i])) : s.remove()));
      for (const r of fresh.slice(slots.length)) document.body.appendChild(document.adoptNode(r));
    }
    // Parsed scripts don't run: run the new ones, but not twice a file.
    // One carrying the reply's nonce gets this page's, which the policy
    // allows; one without stays blocked under it.
    const runtime = doc.querySelector('script[src*="' + PREFIX + '/live.js"]');
    const theirs = runtime ? runtime.nonce || runtime.getAttribute("nonce") : "";
    for (const old of document.body.querySelectorAll("script")) {
      if (kept.has(old) || (held && held.contains(old))) continue;
      if (old.src && have.has(new URL(old.getAttribute("src"), location.href).href)) continue;
      const el = document.createElement("script");
      for (const a of old.attributes) el.setAttribute(a.name, a.value);
      if (NONCE && theirs && (old.nonce || old.getAttribute("nonce")) === theirs) el.nonce = NONCE;
      el.textContent = old.textContent;
      old.replaceWith(el);
    }
    bodyServer = new WeakSet([...document.body.childNodes].filter((n) => !added.has(n)));
    layout = next || { key: "", text: null };
    here = final.href;
    if (how.remount) {
      if (final.href !== location.href) history.replaceState({ lv: true }, "", final.href);
      progress(false);
      boot();
      releaseParked();
      return;
    }
    if (!how.pop) {
      if (how.replace) history.replaceState({ lv: true }, "", final.href);
      else history.pushState({ lv: true }, "", final.href);
    }
    if (patch) held.lvReceive(patch);
    updateAround();
    const waited = document.documentElement.classList.contains("lv-navigating");
    progress(false);
    boot();
    releaseParked();
    for (const r of roots) if (r.isConnected) transition(r, "enter", waited);
    const target = final.hash && document.getElementById(decodeURIComponent(final.hash.slice(1)));
    if (how.pop && how.scroll != null) scrollTo(0, how.scroll);
    else if (how.keepScroll) scrollTo(0, kept0);
    else if (target) target.scrollIntoView();
    else scrollTo(0, 0);
    const root = document.querySelector("[data-lv-root]");
    if (root && !how.pop && !how.keepScroll) {
      if (!root.hasAttribute("tabindex")) root.setAttribute("tabindex", "-1");
      root.focus({ preventScroll: true });
    }
  }
  Live.navigate = (url, opts) => go(url, opts || {});

  // morphChildren makes from's children match to's, keeping nodes in
  // place where it can so focus, selection and listeners survive.
  function morphChildren(from, to, root) {
    const keyed = new Map();
    const pins = root.lvPins; // what a smaller patch leaves alone: see patchPart
    const pinned = (n) => !!pins && pins.nodes.has(n);
    for (const c of from.children) if (idOf(c) && !c.lvLeaving && !pinned(c)) keyed.set(idOf(c), c);
    let cur = from.firstChild;
    const live = () => { while (cur && cur.lvLeaving) cur = cur.nextSibling; };
    // What scripts added to <body> (a dialog an island teleported there)
    // stays: its owner removes it when it unmounts.
    const drop = (c) => { if (!(from === document.body && root.lvBody && !root.lvBody.has(c))) leave(from, c); };
    // The child around the live root a layout keeps, which is only ever
    // that: what comes and goes before it (a dialog) is not in its place.
    const around = root.lvKeep && from !== root.lvKeep && from.contains(root.lvKeep) ? [...from.children].find((c) => c.contains(root.lvKeep)) : null;
    const wants = Array.from(to.childNodes);
    // In a long list most rows are as they were: telling so at once saves
    // walking each. Not everywhere, as each level would compare again.
    const long = wants.length > 16;
    let ids = null; // what to's children are called, once it matters
    const wanted = (id) => (ids = ids || new Set(wants.map((w) => (w.nodeType === 1 ? idOf(w) : "")))).has(id);
    for (const want of wants) {
      live();
      const kept = pins && want.nodeType === 1 && want.hasAttribute("data-lv-k") && pins.at.get(want.getAttribute("data-lv-k"));
      if (kept) {
        // What stands before it, no longer drawn, goes.
        if (kept[0].parentNode !== from) throw misfit;
        while (cur !== kept[0]) {
          if (!cur || pinned(cur)) throw misfit;
          const next = cur.nextSibling;
          if (!cur.lvLeaving) drop(cur);
          cur = next;
        }
        cur = kept[1].nextSibling;
        continue;
      }
      let match = null;
      if (around && want.nodeType === 1 && (want.matches("[data-lv-root]") || want.querySelector("[data-lv-root]")) && same(around, want)) {
        // Never moved, which would lose its focus and scroll: what stands
        // between goes instead.
        while (cur && cur !== around) {
          const next = cur.nextSibling;
          if (!cur.lvLeaving) drop(cur);
          cur = next;
        }
        match = around;
      } else if (cur && cur.nodeType === 1 && want.nodeType === 1 && cur.hasAttribute("data-lv-early") && want.getAttribute("data-lv-ahead") === cur.getAttribute("data-lv-early") && staysEarly(root, cur)) {
        // A reply sent before the server heard of the ref.
        cur = cur.nextSibling;
        continue;
      } else if (want.nodeType === 1 && idOf(want) && keyed.has(idOf(want))) match = keyed.get(idOf(want));
      else if (cur && cur !== around && !pinned(cur) && same(cur, want)) match = cur;
      else if (cur && !around && !pinned(cur) && want.nodeType === 1 && cur.nodeType === 1 && !(idOf(cur) && wanted(idOf(cur))) && !cur.matches(controls) && !cur.querySelector(controls)) {
        // What stood here is gone (a "Loading…" line): the next one is
        // this one, not to be drawn anew with what was typed in it.
        const next = cur.nextElementSibling;
        if (next && !next.lvLeaving && !pinned(next) && same(next, want) && (next.matches(controls) || next.querySelector(controls))) {
          while (cur !== next) {
            const after = cur.nextSibling;
            if (!cur.lvLeaving) drop(cur);
            cur = after;
          }
          match = next;
        }
      }
      if (match) {
        if (match !== cur) from.insertBefore(match, cur);
        if (!(long && unchangedRow(match, want))) morph(match, want, root);
        cur = match.nextSibling;
      } else {
        if (pins && want.nodeType === 1 && want.querySelector("[data-lv-k]")) throw misfit; // it would stay empty
        from.insertBefore(want, cur);
        if (root.lvTrees) entered(want); // a patch, not a page visit
      }
    }
    while (cur) {
      const next = cur.nextSibling;
      if (cur.lvLeaving) {
        cur = next;
        continue;
      }
      drop(cur);
      cur = next;
    }
  }

  const staysEarly = (root, el) => {
    const page = root.lvPage;
    const r = page && page.ready && refOf(page, el.getAttribute("data-lv-early"));
    return !!(r && r.__lvRef && r.value);
  };

  // unchangedRow reports whether a and b are the same markup, with nothing
  // in it that a morph does more for: a control's value, which the user may
  // have changed, children teleported elsewhere, or a transition playing.
  const controls = "input,textarea,select,lv-teleport";
  const unchangedRow = (a, b) => a.nodeType === 1 && !a.lvTx && a.isEqualNode(b) && !a.matches(controls) && !a.querySelector(controls);

  // idOf is an element's id. A form's own property isn't: a field named
  // "id" (a record's hidden one) stands in its place, as it does for
  // action, method and the rest.
  const idOf = (el) => el.getAttribute("id") || "";

  function same(a, b) {
    if (a.nodeType !== b.nodeType || a.nodeName !== b.nodeName) return false;
    if (a.nodeType !== 1) return true;
    if (idOf(a) !== idOf(b)) return false; // an id pairs only with itself
    // An island or a script's root pairs only with the same one: another
    // element in its place is a new mount, not new props.
    if (a.getAttribute("data-lv-island") !== b.getAttribute("data-lv-island")) return false;
    if (a.getAttribute("data-lv-setup") !== b.getAttribute("data-lv-setup")) return false;
    // A live root pairs only with its own session's.
    return !(a.hasAttribute("data-lv-root") || b.hasAttribute("data-lv-root")) || a.getAttribute("data-lv-session") === b.getAttribute("data-lv-session");
  }

  function morph(from, to, root) {
    if (from.nodeType !== 1) {
      if (from.nodeValue !== to.nodeValue) from.nodeValue = to.nodeValue;
      return;
    }
    if (from === root.lvKeep) return; // a live root the layout keeps
    if (root.lvDrift) root.lvDrift.attrs.delete(from);
    const unchanged = root.lvUnchanged; // a live layout's event: see applyLayout
    if (unchanged && unchanged.nodes.has(to)) return;
    if (from.lvOutlet) {
      // <Teleport>: the children live in the outlet.
      for (const a of to.attributes) if (from.getAttribute(a.name) !== a.value) from.setAttribute(a.name, a.value);
      return morphChildren(from.lvOutlet, to, root);
    }
    const island = root.lvIslands.get(from);
    const server = from.lvServerAttrs; // a script's or island's root: what the server last sent
    if (from.hasAttribute("lv-ignore") && !island && !server) return;
    const props = from.getAttribute("data-lv-props"), loadingAs = from.getAttribute("data-lv-loading");
    if (unchanged && unchanged.attrs.has(to)) {
      // Only its children changed.
    } else if (server) {
      // Only what the server changes: a script's own attributes stay.
      for (const [name] of server) if (!to.hasAttribute(name)) from.removeAttribute(name);
      for (const a of to.attributes) if (server.get(a.name) !== a.value) from.setAttribute(a.name, a.value);
      from.lvServerAttrs = new Map([...to.attributes].map((a) => [a.name, a.value]));
    } else if (from.tagName === "DIALOG") {
      // Open or closed is the browser's (js.open, Escape), unless the
      // server renders the dialog open.
      for (const a of Array.from(from.attributes)) if (a.name !== "open" && !to.hasAttribute(a.name)) from.removeAttribute(a.name);
      for (const a of to.attributes) if (a.name !== "open" && from.getAttribute(a.name) !== a.value) from.setAttribute(a.name, a.value);
      if (to.hasAttribute("open") && !from.open) from.isConnected ? from.showModal() : from.setAttribute("open", "");
    } else {
      for (const a of Array.from(from.attributes)) if (!to.hasAttribute(a.name)) from.removeAttribute(a.name);
      for (const a of to.attributes) if (from.getAttribute(a.name) !== a.value) from.setAttribute(a.name, a.value);
    }
    if (from.lvTx) from.classList.add(...from.lvTx); // a transition playing
    // An island owns its children: it hears new props, nothing more. So
    // does a script's root marked lv-ignore.
    if (from.hasAttribute("lv-ignore")) {
      if (island && island.update && from.getAttribute("data-lv-props") !== props) island.update(islandProps(root, from));
      return;
    }
    const gen = to.getAttribute("data-lv-loading");
    if (gen !== null && loadingAs !== null && gen !== loadingAs) {
      // Another record: what was typed was the last one's.
      for (const f of from.querySelectorAll("input,textarea,select")) f.lvWas = undefined;
    }
    let focused = from === document.activeElement, picked;
    if (focused && root.lvFilled && root.lvFilled.has(from) && from.lvWas === held(from)) focused = false; // not typed in yet: takes what was loaded
    if ((from.tagName === "INPUT" || from.tagName === "TEXTAREA" || from.tagName === "SELECT") && !focused && !root.lvKeepValues && !from.form?.lvPosting) {
      const was = from.lvWas;
      from.lvWas = undefined;
      if (was !== undefined && was !== held(from)) { // changed before the server drew or loaded it: kept, once
        if (to.closest("[data-lv-loading]")) from.lvWas = was;
        if (from.tagName === "SELECT" && !from.multiple) picked = from.value;
      }
      else if (from.type === "checkbox" || from.type === "radio") from.checked = to.hasAttribute("checked");
      else from.value = to.getAttribute("value") ?? to.value ?? "";
    }
    morphChildren(from, to, root);
    if (picked !== undefined && from.value !== picked && [...from.options].some((o) => o.value === picked)) from.value = picked;
  }

  const boot = () => {
    if (!bodyServer && document.body) bodyServer = new WeakSet(document.body.childNodes);
    document.querySelectorAll("[data-lv-root]").forEach((r) => { if (!roots.includes(r)) start(r); });
  };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot);
  else boot();
})();
