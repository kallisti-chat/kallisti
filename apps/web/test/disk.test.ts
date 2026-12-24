// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { diskWarning } from "../src/lib/disk";
import { i18n } from "../src/lib/i18n.svelte";
import { initialTextState, parseServerEvent, reduceText } from "../src/lib/textChannels";
import { show } from "./helpers/composer.svelte";

const GiB = 1024 ** 3;
const MiB = 1024 ** 2;
// Intl may put a no-break space before the unit.
const warning = (free: number, reserve = GiB) => diskWarning({ free, reserve }).replace(/\u00a0|\u202f/g, " ");

describe("the server's disk is nearly full", () => {
  it("is parsed: on with numbers, off, anything else dropped", () => {
    expect(parseServerEvent('{"type":"disk","on":true,"free":5,"reserve":3}')).toEqual({ type: "disk", disk: { free: 5, reserve: 3 } });
    expect(parseServerEvent('{"type":"disk","on":false}')).toEqual({ type: "disk", disk: null });
    for (const bad of ['"on":true', '"on":true,"free":5', '"on":true,"reserve":3', '"on":true,"free":"5","reserve":3', '"free":5,"reserve":3'])
      expect(parseServerEvent(`{"type":"disk",${bad}}`)).toBeNull();
  });

  it("is kept until the server says off, or a new ready", () => {
    const send = (state: typeof initialTextState, json: string) => reduceText(state, parseServerEvent(json)!);
    expect(initialTextState.disk).toBeNull();
    let s = send(initialTextState, '{"type":"disk","on":true,"free":5,"reserve":3}');
    expect(s.disk).toEqual({ free: 5, reserve: 3 });
    s = send(s, '{"type":"disk","on":true,"free":4,"reserve":3}');
    expect(s.disk).toEqual({ free: 4, reserve: 3 });
    expect(send(s, '{"type":"disk","on":false}').disk).toBeNull();
    expect(send(s, '{"type":"ready","channels":[]}').disk).toBeNull();
  });

  it("says how much is free and where uploads stop", () => {
    expect(warning(1.5 * GiB)).toBe("Server disk nearly full: 1.5 GB free. Uploads stop at 1 GB.");
    expect(warning(1080 * MiB)).toBe("Server disk nearly full: 1.05 GB free. Uploads stop at 1 GB.");
    expect(warning(GiB)).toBe("Server disk nearly full: 1 GB free. Uploads are stopped.");
    expect(warning(30 * MiB, 20 * MiB)).toBe("Server disk nearly full: 30 MB free. Uploads stop at 20 MB.");
    expect(diskWarning({ free: GiB, reserve: GiB })).toContain("1\u00a0GB"); // stays on one line
  });

  it("rounds down", () => {
    expect(warning(GiB - 1)).toBe("Server disk nearly full: 1023 MB free. Uploads are stopped.");
    expect(warning(1.999 * GiB)).toContain(" 1.99 GB free");
    expect(warning(30 * MiB - 1, 20 * MiB)).toContain(" 29 MB free");
    expect(warning(1500 * GiB, 1000 * GiB)).toContain(" 1500 GB free");
  });

  it("uses the user's language", async () => {
    await i18n.setLanguage("de");
    expect(warning(1.8 * GiB + 1)).toBe("Speicherplatz des Servers fast voll: 1,8 GB frei. Uploads stoppen bei 1 GB.");
    await i18n.setLanguage("auto");
  });

  it("shows under the chat header, not while the connection is lost", () => {
    show({ diskWarning: "nearly full" });
    expect(document.querySelector("header + .disk")?.textContent).toBe("nearly full");
    document.body.replaceChildren();
    show({ diskWarning: "nearly full", lost: true });
    expect(document.querySelector(".disk")).toBeNull();
    document.body.replaceChildren();
    show();
    expect(document.querySelector(".disk")).toBeNull();
  });
});
