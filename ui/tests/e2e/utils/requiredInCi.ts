import { test } from '../fixtures/project';

/**
 * Report a failed precondition for a `@required-in-ci` test.
 *
 * In CI the precondition is provisioned by the job (Kind cluster, host
 * kubeconfig, running server), so failing to meet it is a broken flow and
 * the test must fail, not skip itself green. Locally the same precondition
 * may legitimately be absent - no cluster on a contributor's machine - so
 * the test self-skips there instead of blocking the run.
 *
 * Call this instead of `test.skip(true, reason)` at every precondition
 * check in a required-in-CI test, then return. In CI it throws; locally
 * `test.skip` throws Playwright's skip signal. Either way the lines after
 * the call do not run.
 */
export function requirePrecondition(reason: string): never {
  if (process.env.CI) {
    throw new Error(`Required-in-CI precondition failed: ${reason}`);
  }
  test.skip(true, reason);
  // test.skip(true, ...) always throws the skip signal; this only satisfies
  // the `never` return type if that ever changes.
  throw new Error(reason);
}
