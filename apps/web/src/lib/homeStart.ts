// wait for the room decision before publishing the home login. applying both
// owner-known and account in one callback prevents a provisional logged-out owner.
export const restoreHome = <T>(check: Promise<T>, ready: () => Promise<unknown>, current: () => boolean, apply: (answer: T) => void, stale: () => void): Promise<void> =>
  check.then(async (answer) => {
    if (!current()) return stale();
    await ready();
    if (current()) apply(answer);
    else stale();
  });
