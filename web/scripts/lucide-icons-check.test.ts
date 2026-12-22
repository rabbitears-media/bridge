import { expect, test } from "vitest";
import { problems } from "./lucide-icons-check.ts";

const list = { version: "1.95.0", icons: ["chevron-right", "house"] };

test("the check reports stale output and, when asked, unused icons", () => {
  expect(problems(list, { version: "1.95.0", icons: ["chevron-right", "x"] }, [], false)).toEqual([
    "house: listed but not generated",
    "x: generated but not listed",
  ]);
  expect(problems(list, { version: "1.94.0", icons: list.icons }, [], false)).toEqual([
    "generated from Lucide 1.94.0",
  ]);
  const used = ['<Icon name="house" />'];
  expect(problems(list, { version: "1.95.0", icons: list.icons }, used, false)).toEqual([]);
  expect(problems(list, { version: "1.95.0", icons: list.icons }, used, true)).toEqual([
    "chevron-right: unused",
  ]);
});
