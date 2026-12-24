import {
  isOperatorDeployed,
  isOperatorDeploying,
  isOperatorNotDeployed,
} from './operatorContextId';

export type OperatorInstallOutcome = 'installed' | 'failed' | 'unconfirmed';

export type WaitForOperatorInstallOptions = {
  /** Delay between status reads. */
  intervalMs: number;
  /** Hard cap on status reads; reaching it without a settled state is `unconfirmed`. */
  maxAttempts: number;
  /** Injectable sleep so tests can drive the loop with fake timers. */
  sleep?: (ms: number) => Promise<void>;
};

const defaultSleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

/**
 * Waits for a `changeOperatorStatus` install (accepted synchronously,
 * executed asynchronously server-side) to settle.
 *
 * - A terminal status (`DEPLOYED`/`ENABLED`/`RUNNING`/`CONNECTED`) is
 *   `installed` — the only outcome that may be reported as success.
 * - `DEPLOYING` means the install is still in progress, so polling
 *   continues through it.
 * - Returning to a not-deployed status after having been seen
 *   `DEPLOYING` means the worker finished without the operator present:
 *   `failed`.
 * - A failed status read (`null`) or `UNKNOWN`/`UNKOWN` proves nothing,
 *   so polling continues; exhausting `maxAttempts` is `unconfirmed`,
 *   which callers must report as unverified rather than "still installing".
 */
export const waitForOperatorInstall = async (
  readStatus: () => Promise<string | null>,
  options: WaitForOperatorInstallOptions,
): Promise<OperatorInstallOutcome> => {
  const sleep = options.sleep ?? defaultSleep;
  let seenDeploying = false;

  for (let attempt = 0; attempt < options.maxAttempts; attempt += 1) {
    await sleep(options.intervalMs);
    const status = await readStatus();

    if (isOperatorDeployed(status)) return 'installed';
    if (isOperatorDeploying(status)) {
      seenDeploying = true;
      continue;
    }
    if (seenDeploying && isOperatorNotDeployed(status)) return 'failed';
    // Not-deployed before any DEPLOYING sighting, a failed read, or an
    // unknown status: the worker may not have surfaced yet. Keep polling
    // rather than guessing.
  }
  return 'unconfirmed';
};
