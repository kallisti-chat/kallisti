import { describe, expect, it } from "vitest";
import { apiWithToken, createAccountsApi, modeForError, whipUrl } from "../src/lib/accounts";

type Call = { url: string; init: RequestInit };
const fakeFetch = (status: number, body: unknown, calls: Call[]) =>
  (async (url: string, init: RequestInit) => {
    calls.push({ url, init });
    // 204 has no body, like the real server's answer.
    return new Response(status === 204 ? null : JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json" },
    });
  }) as unknown as typeof fetch;

describe("accounts API", () => {
  it("asks whether an invite link is a call (an older server: no)", async () => {
    const calls: Call[] = [];
    expect(await createAccountsApi("http://srv", fakeFetch(200, { call: true }, calls)).inviteIsCall("abc")).toBe(true);
    expect(calls[0]?.url).toBe("http://srv/api/invite/abc");
    expect(await createAccountsApi("http://srv", fakeFetch(404, "not found", [])).inviteIsCall("abc")).toBe(false);
  });

  it("reads and changes the account's server list", async () => {
    const calls: Call[] = [];
    const list = { servers: [{ origin: "https://b.example", name: "lain" }, { origin: "not an origin", name: "x" }, { origin: "https://c.example" }] };
    const api = createAccountsApi("http://srv", fakeFetch(200, list, calls));
    expect(await api.servers("al ice")).toEqual([{ origin: "https://b.example", name: "lain" }]);
    await api.addServer({ origin: "https://b.example", name: "lain" }, "alice");
    await api.removeServer("https://b.example", "alice");
    expect(calls.map((c) => [c.url, c.init.method, c.init.body && JSON.parse(String(c.init.body))])).toEqual([
      ["http://srv/api/servers?account=al%20ice", "GET", undefined],
      ["http://srv/api/servers", "POST", { origin: "https://b.example", name: "lain", account: "alice" }],
      ["http://srv/api/servers", "DELETE", { origin: "https://b.example", account: "alice" }],
    ]);
  });

  it("reads and changes the account's friends list", async () => {
    const calls: Call[] = [];
    const bob = { origin: "https://b.example", user: 7, name: "bob" };
    const api = createAccountsApi("http://srv", fakeFetch(200, { friends: [bob, { origin: "x" }] }, calls));
    expect(await api.friends("al ice")).toEqual([bob]);
    await api.addFriend(bob, "alice");
    await api.removeFriend("https://b.example", 7, "alice");
    expect(calls.map((c) => [c.url, c.init.method, c.init.body && JSON.parse(String(c.init.body))])).toEqual([
      ["http://srv/api/friends?account=al%20ice", "GET", undefined],
      ["http://srv/api/friends", "POST", { ...bob, account: "alice" }],
      ["http://srv/api/friends", "DELETE", { origin: "https://b.example", user: 7, account: "alice" }],
    ]);
  });

  it("logs in with the cookie included", async () => {
    const calls: Call[] = [];
    const api = createAccountsApi("http://srv:8080", fakeFetch(200, { name: "Alice" }, calls));
    expect(await api.login("alice", "secret pw")).toEqual({ name: "Alice", mumble: false });
    expect(calls[0]?.url).toBe("http://srv:8080/api/login");
    expect(calls[0]?.init).toMatchObject({ method: "POST", credentials: "include" });
    expect(JSON.parse(String(calls[0]?.init.body))).toEqual({ name: "alice", password: "secret pw" });
  });

  it("tells a Mumble registration's login apart", async () => {
    const api = createAccountsApi("http://srv", fakeFetch(200, { name: "SuperUser", mumble: true }, []));
    expect(await api.login("superuser", "pw")).toEqual({ name: "SuperUser", mumble: true });
  });

  it("creates an account", async () => {
    const calls: Call[] = [];
    const api = createAccountsApi("http://srv", fakeFetch(201, { name: "bob" }, calls));
    expect(await api.create("bob", "longpassword")).toBe("bob");
    expect(calls[0]?.url).toBe("http://srv/api/accounts");
  });

  it("throws the server's error message", async () => {
    const api = createAccountsApi("http://srv", fakeFetch(401, { error: "wrong name or password" }, []));
    await expect(api.login("x", "y")).rejects.toThrow("wrong name or password");
  });

  it("returns null from me when not logged in", async () => {
    const api = createAccountsApi("http://srv", fakeFetch(401, { error: "not logged in" }, []));
    expect(await api.me()).toBeNull();
    const api2 = createAccountsApi("http://srv", fakeFetch(200, { name: "carol" }, []));
    expect(await api2.me()).toEqual({ name: "carol", temporary: false });
    const api3 = createAccountsApi("http://srv", fakeFetch(200, { name: "visitor", temporary: true }, []));
    expect(await api3.me()).toEqual({ name: "visitor", temporary: true });
  });

  it("joins as a guest account where the server has them", async () => {
    const calls: Call[] = [];
    const api = createAccountsApi("http://srv", fakeFetch(201, { name: "visitor", temporary: true }, calls));
    expect(await api.guest(" visitor")).toEqual({ name: "visitor", temporary: true });
    expect(calls[0]?.url).toBe("http://srv/api/guest");
    // No guest accounts (an external Murmur): a classic guest.
    const none = createAccountsApi("http://srv", fakeFetch(404, {}, []));
    expect(await none.guest("visitor")).toBeNull();
    const taken = createAccountsApi("http://srv", fakeFetch(409, { error: "this name is already taken" }, []));
    await expect(taken.guest("visitor")).rejects.toThrow("this name is already taken");
    // Too many guests, or no answer: a classic guest still works.
    for (const status of [429, 503]) {
      const busy = createAccountsApi("http://srv", fakeFetch(status, { error: "busy" }, []));
      expect(await busy.guest("visitor")).toBeNull();
    }
    const offline = createAccountsApi("http://srv", (async () => {
      throw new TypeError("Failed to fetch");
    }) as unknown as typeof fetch);
    expect(await offline.guest("visitor")).toBeNull();
  });

  it("treats a server without accounts as not logged in", async () => {
    const api = createAccountsApi("http://srv", (async () => {
      throw new TypeError("Failed to fetch");
    }) as unknown as typeof fetch);
    expect(await api.me()).toBeNull();
  });
});

describe("modeForError", () => {
  it("opens the login tab when a name belongs to an account", () => {
    expect(modeForError("This name belongs to an account. Log in to use it.")).toBe("login");
    expect(modeForError("This name is already in use.")).toBe("guest");
    expect(modeForError(null)).toBe("login");
  });
});

describe("password change and logout everywhere", () => {
  it("calls the API", async () => {
    const calls: Call[] = [];
    const api = createAccountsApi("http://srv", fakeFetch(204, {}, calls));
    await api.changePassword("old pw", "new password");
    await api.logoutAll();
    expect(calls.map((c) => c.url)).toEqual(["http://srv/api/password", "http://srv/api/logout-all"]);
    expect(JSON.parse(String(calls[0]?.init.body))).toEqual({ old: "old pw", new: "new password" });
  });

  it("reports a failed logout", async () => {
    const api = createAccountsApi("http://srv", fakeFetch(500, { error: "boom" }, []));
    expect(await api.logout()).toBe(false);
  });
});

describe("the desktop app's session token", () => {
  const store = () => {
    let token: string | null = null;
    return { get: () => token, set: (t: string | null) => (token = t) };
  };

  it("asks for a token, keeps it and sends it, without cookies", async () => {
    const calls: Call[] = [];
    const session = store();
    const api = createAccountsApi("https://chat.example", fakeFetch(200, { name: "lain", token: "abc" }, calls), session);
    await api.login("lain", "secret pw");
    expect(session.get()).toBe("abc");
    expect(calls[0]?.init.credentials).toBe("omit");
    expect((calls[0]?.init.headers as Record<string, string>)["X-Kallisti-Session"]).toBe("token");
    await api.me();
    expect((calls[1]?.init.headers as Record<string, string>).Authorization).toBe("Bearer abc");
  });

  it("forgets it on logout and when the server no longer knows it", async () => {
    const session = store();
    session.set("abc");
    await createAccountsApi("https://chat.example", fakeFetch(204, null, []), session).logout();
    expect(session.get()).toBeNull();
    session.set("abc");
    await createAccountsApi("https://chat.example", fakeFetch(401, { error: "not logged in" }, []), session).me();
    expect(session.get()).toBeNull();
  });

  it("keeps it when only a password was wrong", async () => {
    const session = store();
    session.set("abc");
    await createAccountsApi("https://chat.example", fakeFetch(401, { error: "wrong password" }, []), session)
      .changePassword("bad", "new password")
      .catch(() => {});
    expect(session.get()).toBe("abc");
  });
});

describe("stream keys (OBS)", () => {
  it("reads whether there is one, makes one and removes it", async () => {
    const calls: Call[] = [];
    const api = createAccountsApi("https://chat.example", fakeFetch(200, { enabled: true, exists: false }, calls));
    expect(await api.streamKey()).toEqual({ enabled: true, exists: false });
    expect(calls[0]?.url).toBe("https://chat.example/api/stream-key");
    const make = createAccountsApi("https://chat.example", fakeFetch(200, { key: "k".repeat(64) }, calls));
    expect(await make.newStreamKey()).toBe("k".repeat(64));
    expect(calls[1]?.init.method).toBe("POST");
    await createAccountsApi("https://chat.example", fakeFetch(204, null, calls)).removeStreamKey();
    expect(calls[2]?.init.method).toBe("DELETE");
  });

  it("counts a server without them, or a guest account, as off", async () => {
    const off = { enabled: false, exists: false };
    expect(await createAccountsApi("http://srv", fakeFetch(404, {}, [])).streamKey()).toEqual(off);
    expect(await createAccountsApi("http://srv", fakeFetch(403, { error: "set a password first" }, [])).streamKey()).toEqual(off);
  });

  it("gives OBS the server's WHIP address", () => {
    expect(whipUrl("https://chat.example")).toBe("https://chat.example/api/whip");
  });
});

describe("allowed sites", () => {
  it("lists the sites the account allowed, and takes one back", async () => {
    const calls: Call[] = [];
    const sites = [{ site: "https://b.example", redirect: "https://b.example/api/fedi/callback", since: "2026-10-28T12:00:00Z" }];
    const api = createAccountsApi("http://srv", fakeFetch(200, { sites }, calls));
    expect(await api.allowedSites()).toEqual(sites);
    await api.revokeSite("https://b.example/api/fedi/callback");
    expect(calls.map((c) => [c.url, c.init.method, c.init.body && JSON.parse(String(c.init.body))])).toEqual([
      ["http://srv/api/oauth/grants", "GET", undefined],
      ["http://srv/api/oauth/grants", "DELETE", { redirect: "https://b.example/api/fedi/callback" }],
    ]);
  });
});

describe("apiWithToken", () => {
  it("sends its own token, and forgets it after a logout", async () => {
    const calls: Call[] = [];
    const api = apiWithToken("http://srv", "tok", fakeFetch(204, null, calls));
    await api.logout();
    await api.logout();
    expect(calls.map((c) => (c.init.headers as Record<string, string>).Authorization)).toEqual(["Bearer tok", undefined]);
  });
});
