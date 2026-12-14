/** A mounted island: the live runtime sends it new props and unmounts it. */
export interface IslandInstance {
  update(props: Record<string, unknown>): void;
  destroy(): void;
}

/** Mounts an island on its element with the props the server sent. */
export type IslandMount = (el: Element, props: Record<string, unknown>, live: unknown) => IslandInstance;
