import type { IslandMount } from "./island";

export type { IslandInstance, IslandMount } from "./island";

/** Mounts a React component as a live island. Pass flushSync for a synchronous first render. */
export function reactIsland(
  react: { createElement: (...args: any[]) => any; createRoot: (el: Element) => any; flushSync?: (fn: () => void) => void },
  component: any,
): IslandMount;
