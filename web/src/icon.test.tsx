import { render } from "@testing-library/react";
import { expect, test } from "vitest";
import { Icon } from "./icon.tsx";

test("a Lucide icon draws its elements, stroked in the current color", () => {
  const { container } = render(<Icon name="external-link" />);
  const svg = container.querySelector("svg")!;
  expect(svg.getAttribute("viewBox")).toBe("0 0 24 24");
  expect(svg.getAttribute("fill")).toBe("none");
  expect(svg.getAttribute("stroke")).toBe("currentColor");
  expect(svg.getAttribute("stroke-width")).toBe("2");
  expect(svg.getAttribute("stroke-linecap")).toBe("round");
  expect(svg.getAttribute("stroke-linejoin")).toBe("round");
  expect([...svg.children].map((e) => [e.tagName, e.getAttribute("d")])).toEqual([
    ["path", "M15 3h6v6"],
    ["path", "M10 14 21 3"],
    ["path", "M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"],
  ]);
});
