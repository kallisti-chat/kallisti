import { describe, expect, it } from "vitest";
import { addressPath, nextWrite, readAddress, viewPath } from "../src/lib/address";

describe("the address of a view", () => {
  it("is the chat for a text channel or its open thread", () => {
    expect(viewPath({ kind: "text", id: 4 }, null)).toBe("/channels/4");
    expect(viewPath({ kind: "text", id: 4 }, 9)).toBe("/channels/9");
  });

  it("is the user for a direct chat with a registered user, else none", () => {
    expect(viewPath({ kind: "dm", session: 3, name: "ann", userId: 12 }, null)).toBe("/dm/12");
    expect(viewPath({ kind: "dm", session: 3, name: "guest" }, null)).toBe("/");
    expect(viewPath({ kind: "voice" }, null)).toBe("/");
  });

  it("goes under /s/<host> for an added server", () => {
    expect(addressPath(null, "/channels/4")).toBe("/channels/4");
    expect(addressPath("chat.example:8443", "/channels/4")).toBe("/s/chat.example:8443/channels/4");
    expect(addressPath("chat.example", "/")).toBe("/s/chat.example");
  });
});

describe("reading the address", () => {
  const home = "https://home.example";

  it("reads the home server's path", () => {
    expect(readAddress("https://home.example/channels/4/77", home)).toEqual({ host: null, path: "/channels/4/77" });
    expect(readAddress("https://home.example/invite/abc?x=1", home)).toEqual({ host: null, path: "/invite/abc?x=1" });
    expect(readAddress("https://home.example/", home)).toEqual({ host: null, path: "/" });
  });

  it("reads an added server and its path", () => {
    expect(readAddress("https://home.example/s/chat.example:8443/dm/5", home)).toEqual({ host: "chat.example:8443", path: "/dm/5" });
    expect(readAddress("https://home.example/s/chat.example", home)).toEqual({ host: "chat.example", path: "/" });
    expect(readAddress(`https://home.example${addressPath("chat.example", "/channels/4")}`, home)).toEqual({ host: "chat.example", path: "/channels/4" });
  });

  it("takes no other site or bad host", () => {
    expect(readAddress("https://other.example/channels/4", home)).toBeNull();
    expect(readAddress("https://home.example/s/a@b/channels/4", home)).toBeNull();
    expect(readAddress("https://home.example/s/", home)).toBeNull();
  });
});

describe("nextWrite", () => {
  it("writes nothing when the address is already there, and still counts it as the start", () => {
    expect(nextWrite("/channels/4", "/channels/4", false, false)).toBeNull();
  });
  it("replaces at the start and for automatic changes, pushes for a move after the start", () => {
    expect(nextWrite("/channels/5", "/", false, true)).toBe("replace");
    expect(nextWrite("/channels/5", "/channels/4", true, false)).toBe("replace");
    expect(nextWrite("/channels/5", "/channels/4", true, true)).toBe("push");
  });
});

describe("readAddress hosts", () => {
  it("takes an uppercase host as the same server", () => {
    expect(readAddress("https://home.example/s/Chat.Example/channels/3", "https://home.example")).toEqual({ host: "chat.example", path: "/channels/3" });
  });
});
