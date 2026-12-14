import type { IslandMount } from "./island";

export type { IslandInstance, IslandMount } from "./island";

/** Mounts a Vue 3 component as a live island. */
export function vueIsland(
  vue: { createApp: (...args: any[]) => any; h: (...args: any[]) => any; reactive?: <T extends object>(v: T) => T; shallowReactive?: <T extends object>(v: T) => T },
  component: any,
): IslandMount;
