import { createRoot, type Root } from "react-dom/client";
import type { Host } from "./host.ts";
import { Page } from "./page.tsx";

export type { Host };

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
    this.#root?.render(this.#host ? <Page host={this.#host} /> : null);
  }
}

if (!customElements.get("re-ext-bridge")) {
  customElements.define("re-ext-bridge", BridgeElement);
}
