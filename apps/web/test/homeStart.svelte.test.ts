// @vitest-environment jsdom
import { restoreHome } from "../src/lib/homeStart";
import { untrack } from "svelte";
import { describe, expect, it } from "vitest";
import { createServerHub } from "../src/lib/serverHub.svelte";
import { loadTokens, saveTokens } from "../src/lib/serverList";

type Acc = { name: string; temporary?: boolean };
type Answer = Acc | null | "unknown";
const A = "https://afterdark.example";
const memory = () => {
  const m = new Map<string, string>();
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), removeItem: (k: string) => void m.delete(k) } as Storage;
};
const deferred = () => {
  let resolve!: () => void;
  const p = new Promise<void>((r) => (resolve = r));
  return { p, resolve };
};
const settle = () => new Promise((r) => setTimeout(r, 0));

const boot = (answer: Answer, roomKnown: Promise<void>, consent = false) => {
  const storage = memory();
  saveTokens(storage, "home alice", { [A]: { token: "ta", name: "alice" } });
  const revoked: string[] = [];
  const opened: string[] = [];
  let sync = async () => {};
  const follows: (string | null)[] = [];
  let gen = 0;
  const state = { account: null as Acc | null, checking: true, started: false };
  const stop = $effect.root(() => {
    let account = $state<Acc | null>(null);
    let ownerKnown = $state(false);
    const owner = $derived(account && !account.temporary ? `home ${account.name}` : null);
    const hub = createServerHub({
      storage: () => storage,
      allowed: () => true,
      list: () => ({ load: async () => [{ origin: A, name: "alice" }], add: async () => {}, remove: async () => {} }),
      owner: () => owner,
      open: (_origin, _name, token) => { opened.push(token); return { leave() {}, dispose() {}, close() {} }; },
      revoke: async (_o, tok) => void revoked.push(tok),
    });
    sync = hub.sync;
    $effect(() => {
      const now = owner;
      if (ownerKnown) untrack(() => (follows.push(now), hub.follow(now)));
    });
    const autoLogin = (acc: Acc | null) => {
      if (!acc || account !== null) return;
      account = acc;
      state.account = acc;
      if (consent) return void (state.checking = false);
      state.started = true;
    };
    const mine = gen;
    void restoreHome(Promise.resolve(answer), () => roomKnown, () => mine === gen, (answer) => {
      if (answer !== "unknown") ownerKnown = true;
      autoLogin(answer === "unknown" ? null : answer);
    }, () => void (state.checking = false));
  });
  return { storage, revoked, follows, opened, sync: () => sync(), stop, state, bump: () => void gen++ };
};

const resolved = () => Promise.resolve();

describe("issue 84 startup ordering", () => {
  for (const delayed of [false, true]) {
    it(`valid home login keeps the token (${delayed ? "delayed" : "resolved"} roomKnown)`, async () => {
      const d = deferred();
      const b = boot({ name: "alice" }, delayed ? d.p : resolved());
      await settle();
      if (delayed) {
        expect(b.follows).toEqual([]);
        d.resolve();
        await settle();
      }
      await b.sync();
      expect(b.opened).toEqual(["ta"]);
      expect(b.follows).toEqual(["home alice"]);
      expect(b.revoked).toEqual([]);
      expect(loadTokens(b.storage)).toEqual({ owner: "home alice", tokens: { [A]: { token: "ta", name: "alice" } } });
      b.stop();
    });
  }
  it("a consent-page refresh preserves remote tokens when login stops before connecting", async () => {
    const b = boot({ name: "alice" }, resolved(), true);
    await settle();
    expect(b.follows).toEqual(["home alice"]);
    expect(b.revoked).toEqual([]);
    expect(b.state.started).toBe(false);
    expect(b.state.checking).toBe(false);
    expect(loadTokens(b.storage).tokens[A]?.token).toBe("ta");
    b.stop();
  });
  it("a login/logout during a delayed room lookup makes the old answer count for nothing", async () => {
    const d = deferred();
    const b = boot({ name: "alice" }, d.p);
    await settle();
    b.bump();
    d.resolve();
    await settle();
    expect(b.follows).toEqual([]);
    expect(b.revoked).toEqual([]);
    expect(b.state.account).toBe(null);
    expect(b.state.checking).toBe(false);
    b.stop();
  });
  it("unknown home answer ends nothing", async () => {
    const b = boot("unknown", resolved());
    await settle();
    expect(b.follows).toEqual([]);
    expect(b.revoked).toEqual([]);
    expect(loadTokens(b.storage).tokens[A]?.token).toBe("ta");
    b.stop();
  });
  it("a confirmed logged-out home still ends the old login's tokens", async () => {
    const b = boot(null, resolved());
    await settle();
    expect(b.follows).toEqual([null]);
    expect(b.revoked).toEqual(["ta"]);
    b.stop();
  });
  it("a guest home answer (temporary) is not an owner and ends the tokens", async () => {
    const b = boot({ name: "g1", temporary: true }, resolved());
    await settle();
    expect(b.follows).toEqual([null]);
    expect(b.revoked).toEqual(["ta"]);
    b.stop();
  });
  it("a different home account ends the old owner's tokens", async () => {
    const b = boot({ name: "bob" }, resolved());
    await settle();
    expect(b.follows).toEqual(["home bob"]);
    expect(b.revoked).toEqual(["ta"]);
    b.stop();
  });
});
