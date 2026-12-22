import { createElement } from "react";
import { LUCIDE_ICONS, type LucideIconName } from "./lucide-icons.gen.ts";

/** A Lucide icon, stroked in the current color. Add a name with `make icons`. */
export function Icon({ name, size = 20 }: { name: LucideIconName; size?: number }) {
  return (
    <svg
      viewBox="0 0 24 24"
      width={size}
      height={size}
      aria-hidden="true"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      {LUCIDE_ICONS[name].map(([tag, attrs], i) => createElement(tag, { key: i, ...attrs }))}
    </svg>
  );
}
