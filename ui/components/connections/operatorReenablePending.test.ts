import { afterEach, describe, expect, it } from 'vitest';
import {
  claimOperatorReenable,
  isOperatorReenablePending,
  releaseOperatorReenable,
  resetOperatorReenablePending,
} from './operatorReenablePending';

describe('operator re-enable pending registry', () => {
  afterEach(() => resetOperatorReenablePending());

  it('claims a target once and blocks a second claim for the same target', () => {
    const claim = claimOperatorReenable('ctx-1');
    expect(claim).not.toBeNull();
    expect(isOperatorReenablePending('ctx-1')).toBe(true);
    expect(claimOperatorReenable('ctx-1')).toBeNull();
  });

  it('tracks different targets independently', () => {
    expect(claimOperatorReenable('ctx-1')).not.toBeNull();
    expect(claimOperatorReenable('ctx-2')).not.toBeNull();
    expect(isOperatorReenablePending('ctx-1')).toBe(true);
    expect(isOperatorReenablePending('ctx-2')).toBe(true);
  });

  it('releases only the entry that claimed the target', () => {
    const first = claimOperatorReenable('ctx-1');
    releaseOperatorReenable('ctx-1', first);
    expect(isOperatorReenablePending('ctx-1')).toBe(false);

    const second = claimOperatorReenable('ctx-1');
    // A stale finally from the first request must not release the second.
    releaseOperatorReenable('ctx-1', first);
    expect(isOperatorReenablePending('ctx-1')).toBe(true);
    releaseOperatorReenable('ctx-1', second);
    expect(isOperatorReenablePending('ctx-1')).toBe(false);
  });

  it('does not claim an empty target', () => {
    expect(claimOperatorReenable('')).toBeNull();
    expect(isOperatorReenablePending('')).toBe(false);
  });
});
