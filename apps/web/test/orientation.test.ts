import { describe, expect, it } from "vitest";
import { nextTurn, turned } from "../src/lib/stream/orientation";

describe("turned", () => {
  it("is a frame the browser says is rotated or flipped (a tablet's camera)", () => {
    expect(turned({ rotation: 180, flip: false })).toBe(true);
    expect(turned({ rotation: 0, flip: true })).toBe(true);
    expect(turned({ rotation: 0, flip: false })).toBe(false);
    expect(turned({})).toBe(false); // a browser without them
  });
});

describe("nextTurn", () => {
  it("turns a tile a quarter clockwise, back to upright after four", () => {
    expect([0, 90, 180, 270].map(nextTurn)).toEqual([90, 180, 270, 0]);
  });
});
