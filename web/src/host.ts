/** What the Rabbit Ears admin hands the element. */
export interface Host {
  version: 1;
  /** Calls the bridge's /api; path is relative to it. */
  fetch(path: string, init?: RequestInit): Promise<Response>;
  /** The sub-path after /admin/x/bridge/. */
  path: string;
  navigate(path: string): void;
}
