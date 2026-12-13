// @vitest-environment jsdom
import { flushSync, mount, unmount } from "svelte";
import { afterEach, expect, it } from "vitest";
import AudioPlayer from "../src/components/AudioPlayer.svelte";

let shown: ReturnType<typeof mount> | undefined;
afterEach(async () => {
  if (shown) await unmount(shown);
  shown = undefined;
});

const card = (props: Record<string, unknown>) => {
  shown = mount(AudioPlayer, { target: document.body, props: { url: "/files/k/a.mp3", name: "a.mp3", size: 3, ...props } });
  flushSync();
  return document.body;
};

it("shows the cover and the tags, with the file name below", () => {
  const body = card({ cover: "/files/k/a.mp3?preview", title: "Song", artist: "Band" });
  expect(body.querySelector("img.cover")?.getAttribute("src")).toBe("/files/k/a.mp3?preview");
  expect(body.querySelector(".kind")).toBeNull();
  expect(body.querySelector(".heading")?.textContent).toBe("Band – Song");
  expect(body.querySelector("a.name")?.textContent).toBe("a.mp3");
});

it("without tags: the extension and the file name", () => {
  const body = card({});
  expect(body.querySelector(".kind")?.textContent).toBe("MP3");
  expect(body.querySelector(".heading")).toBeNull();
});
