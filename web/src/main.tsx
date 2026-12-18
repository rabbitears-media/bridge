import { createRoot, type Root } from "react-dom/client";

/** What the Rabbit Ears admin hands the element. */
export interface Host {
  version: 1;
  /** Calls the bridge's /api; path is relative to it. */
  fetch(path: string, init?: RequestInit): Promise<Response>;
  /** The sub-path after /admin/x/bridge/. */
  path: string;
  navigate(path: string): void;
}

function Page({ host }: { host: Host | null }) {
  return <p>Media managers{host ? "" : " (waiting for the admin)"}</p>;
}

/** The bridge's admin page, rendered into its own light DOM. */
export class BridgeElement extends HTMLElement {
  #host: Host | null = null;
  #root: Root | null = null;

  get host(): Host | null {
    return this.#host;
  }

  set host(host: Host | null) {
    this.#host = host;
    this.#render();
  }

  connectedCallback() {
    this.#root = createRoot(this);
    this.#render();
  }

  disconnectedCallback() {
    this.#root?.unmount();
    this.#root = null;
  }

  #render() {
    this.#root?.render(<Page host={this.#host} />);
  }
}

if (!customElements.get("re-ext-bridge")) {
  customElements.define("re-ext-bridge", BridgeElement);
}
