import type { Plugin } from "vite";

export interface LiveOptions {
  /** The entry module the islands are added to. Default: resources/js/app.(js|ts|jsx|tsx). */
  entry?: RegExp;
  /** Where islands are found. Default: resources/views. */
  dir?: string;
  /** Where templates are read. Default: resources/views. */
  views?: string;
  /** The public folder live-islands.json is written to in dev. Default: public. */
  public?: string;
}

/** The Vite plugin for laravel-go-liveview: islands, component scripts and their chunks. */
export default function live(options?: LiveOptions): Plugin;
