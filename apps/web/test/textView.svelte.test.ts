// @vitest-environment jsdom
import { flushSync } from "svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Connection } from "../src/lib/connection.svelte";
import { initialTextState, type TextState } from "../src/lib/textChannels";
import { createTextView } from "../src/lib/textView.svelte";

// A chat with a message read up to 4: opening it reads 5.
const state = {
  ...initialTextState,
  channels: [{ id: 1, name: "general" }],
  messages: { 1: [{ id: 5, channel: 1, author: "bob", text: "hi", at: 1 }] },
  loaded: { 1: true },
  reads: { 1: 4 },
} as unknown as TextState;

const view = (start = true) => {
  const markRead = vi.fn();
  const connection = { text: state, markRead, markUnread: vi.fn(), requestHistory: vi.fn() } as unknown as Connection;
  let visible = $state(start);
  const end = $effect.root(() => {
    createTextView(() => connection, () => [1], () => "me", () => false, () => visible);
  });
  flushSync();
  return { markRead, end, show: (on: boolean) => { visible = on; flushSync(); } };
};

beforeEach(() => { vi.useFakeTimers(); });
afterEach(() => { vi.useRealTimers(); });

describe("read marks go to the server", () => {
  it("after a wait, once", () => {
    const v = view();
    expect(v.markRead).not.toHaveBeenCalled();
    vi.advanceTimersByTime(2000);
    expect(v.markRead.mock.calls).toEqual([[1, 5]]);
    window.dispatchEvent(new Event("pagehide"));
    v.show(false);
    expect(v.markRead).toHaveBeenCalledOnce();
    v.end();
    expect(v.markRead).toHaveBeenCalledOnce();
  });

  it("at once when the page goes (a close, a reload)", () => {
    const v = view();
    window.dispatchEvent(new Event("pagehide"));
    expect(v.markRead.mock.calls).toEqual([[1, 5]]);
    vi.advanceTimersByTime(2000);
    expect(v.markRead).toHaveBeenCalledOnce();
    v.end();
  });

  it("at once when the view is hidden", () => {
    const v = view();
    v.show(false);
    expect(v.markRead.mock.calls).toEqual([[1, 5]]);
    v.end();
  });

  it("at once when the view ends, and no more after", () => {
    const v = view();
    v.end();
    expect(v.markRead.mock.calls).toEqual([[1, 5]]);
    window.dispatchEvent(new Event("pagehide"));
    vi.advanceTimersByTime(2000);
    expect(v.markRead).toHaveBeenCalledOnce();
  });

  it("not from a hidden view: nothing was read", () => {
    const v = view(false);
    window.dispatchEvent(new Event("pagehide"));
    expect(v.markRead).not.toHaveBeenCalled();
    v.end();
  });
});
