// vue.js: mount a Vue 3 component as a live island.
//
//   import { createApp, h, shallowReactive } from "vue";
//   import { vueIsland } from "laravel-go-liveview/vue";
//   import Week from "./Week.vue";
//   Live.island("Week", vueIsland({ createApp, h, shallowReactive }, Week));
//
// A bound prop works with v-model: the component's update:<prop> event
// writes the live field. Event props arrive as functions (onBook).
//
// Props stay the plain values the server sent (shallowReactive): a deep
// reactive() would hand the component proxies, which structuredClone
// refuses. reactive still works, for older callers. An error in the
// component goes to the page's error handling (live.error).
export function vueIsland({ createApp, h, reactive, shallowReactive }, component) {
  return (el, props, live) => {
    const state = (shallowReactive || reactive)({ ...props });
    const bound = JSON.parse(el.getAttribute("data-lv-bind") || "{}");
    const app = createApp({
      render() {
        const p = { ...state };
        for (const prop of Object.keys(bound)) {
          p["onUpdate:" + prop] = (v) => {
            state[prop] = v;
            live.set(prop, v);
          };
        }
        return h(component, p);
      },
    });
    if (live && live.error) app.config.errorHandler = (err, _, info) => live.error(err, info);
    app.mount(el);
    return {
      update(next) {
        for (const k of Object.keys(state)) if (!(k in next)) delete state[k];
        Object.assign(state, next);
      },
      destroy() {
        app.unmount();
      },
    };
  };
}
