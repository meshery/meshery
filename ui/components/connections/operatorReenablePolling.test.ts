import { describe, expect, it, vi } from 'vitest';
import { waitForOperatorInstall } from './operatorReenablePolling';

const noSleep = () => Promise.resolve();
const options = { intervalMs: 0, maxAttempts: 10, sleep: noSleep };

/** readStatus returning each status in order, then repeating the last. */
const sequence = (statuses: Array<string | null>) => {
  let index = 0;
  return vi.fn(async () => {
    const status = statuses[Math.min(index, statuses.length - 1)];
    index += 1;
    return status;
  });
};

describe('waitForOperatorInstall', () => {
  it('reports installed on a terminal status', async () => {
    await expect(waitForOperatorInstall(sequence(['DEPLOYED']), options)).resolves.toBe(
      'installed',
    );
    await expect(waitForOperatorInstall(sequence(['CONNECTED']), options)).resolves.toBe(
      'installed',
    );
  });

  it('keeps polling through DEPLOYING until a terminal status arrives', async () => {
    const readStatus = sequence(['DEPLOYING', 'DEPLOYING', 'DEPLOYED']);
    await expect(waitForOperatorInstall(readStatus, options)).resolves.toBe('installed');
    expect(readStatus).toHaveBeenCalledTimes(3);
  });

  it('does not report success on DEPLOYING alone', async () => {
    const readStatus = sequence(['DEPLOYING']);
    await expect(waitForOperatorInstall(readStatus, { ...options, maxAttempts: 2 })).resolves.toBe(
      'unconfirmed',
    );
    expect(readStatus).toHaveBeenCalledTimes(2);
  });

  it('reports failed when the status falls back to not-deployed after DEPLOYING', async () => {
    await expect(
      waitForOperatorInstall(sequence(['DEPLOYING', 'NOTDEPLOYED']), options),
    ).resolves.toBe('failed');
  });

  it('keeps polling through failed reads and unknown statuses before a terminal one', async () => {
    await expect(
      waitForOperatorInstall(sequence([null, 'UNKOWN', 'UNDEPLOYED', 'ENABLED']), options),
    ).resolves.toBe('installed');
  });

  it('reports unconfirmed when the cap is reached without a settled state', async () => {
    const readStatus = sequence(['UNDEPLOYED']);
    await expect(waitForOperatorInstall(readStatus, { ...options, maxAttempts: 3 })).resolves.toBe(
      'unconfirmed',
    );
    expect(readStatus).toHaveBeenCalledTimes(3);
  });
});
