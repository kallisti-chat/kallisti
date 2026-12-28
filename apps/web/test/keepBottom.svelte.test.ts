// @vitest-environment jsdom
import { flushSync } from "svelte";
import { expect, it, vi } from "vitest";
import type { LinkPreview } from "../src/lib/linkPreview";
import { show } from "./helpers/composer.svelte";

it("a link card that comes later keeps a reader at the bottom there", () => {
  // jsdom has no layout: a list of 1000 px, 100 more with the card.
  const observers: { seen: Element[]; run: () => void }[] = [];
  vi.stubGlobal("ResizeObserver", class {
    seen: Element[] = [];
    constructor(public run: () => void) { observers.push(this); }
    observe(el: Element) { this.seen.push(el); }
    disconnect() {}
  });
  let preview = $state<LinkPreview | null>(null);
  show({ previewOf: (id) => (id === 2 ? preview : null) });
  const list = document.querySelector<HTMLElement>(".scroller")!;
  Object.defineProperties(list, {
    clientHeight: { value: 500 },
    scrollHeight: { get: () => (list.querySelector("a.preview") ? 1100 : 1000) },
  });
  const resized = (el: Element) => observers.filter((o) => o.seen.includes(el)).forEach((o) => o.run());
  const comes = () => {
    preview = { url: "https://example.com/", title: "Example" };
    flushSync();
    resized(list.querySelector(".messages")!);
  };
  const scrollTo = (top: number) => { list.scrollTop = top; list.dispatchEvent(new Event("scroll")); };

  scrollTo(500);
  comes();
  expect(list.scrollTop).toBe(1100); // the end (a browser stops at 600)

  preview = null;
  flushSync();
  scrollTo(200); // up in the history: the place stays
  comes();
  expect(list.scrollTop).toBe(200);
});
