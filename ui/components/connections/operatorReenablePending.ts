/**
 * Module-level registry of operator re-enable requests in flight.
 *
 * The guard lives outside any mounted component on purpose: closing the
 * controllers dialog unmounts it, but the `changeOperatorStatus` request
 * (and the status watcher that follows it) keeps running server-side.
 * A component-local ref would reset on reopen and allow a second,
 * duplicate cluster-wide install for the same target.
 *
 * Entries are keyed by the cluster identity (`resolveOperatorPendingKey`:
 * the physical cluster's `kubernetesServerId` when known, else the
 * context id, else the connection id) because the operator is
 * cluster-scoped: two connections to the same cluster share one install,
 * so a pending install for either must block the other — keying on the
 * context id alone would miss connections whose context ids differ.
 */

type PendingEntry = { token: number };

const pendingByTarget = new Map<string, PendingEntry>();
let nextToken = 1;

/**
 * Marks `targetKey` as having a re-enable request in flight. Returns the
 * entry's token when the claim was made, or `null` when a request for the
 * same target is already pending (the caller must not submit another).
 */
export const claimOperatorReenable = (targetKey: string): PendingEntry | null => {
  if (!targetKey || pendingByTarget.has(targetKey)) return null;
  const entry: PendingEntry = { token: nextToken };
  nextToken += 1;
  pendingByTarget.set(targetKey, entry);
  return entry;
};

/**
 * Clears the pending entry for `targetKey`, but only when `entry` is the
 * entry that claimed it — a stale finally block from an older request
 * must not release a newer request's guard.
 */
export const releaseOperatorReenable = (targetKey: string, entry: PendingEntry | null) => {
  if (!entry) return;
  if (pendingByTarget.get(targetKey) === entry) {
    pendingByTarget.delete(targetKey);
  }
};

export const isOperatorReenablePending = (targetKey: string): boolean =>
  Boolean(targetKey) && pendingByTarget.has(targetKey);

/** Test-only: clears every pending entry between tests. */
export const resetOperatorReenablePending = () => {
  pendingByTarget.clear();
};
