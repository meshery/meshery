import { beforeEach, describe, expect, it, vi } from 'vitest';

const commitMutationMock = vi.fn();

vi.mock('react-relay', () => ({
  graphql: () => ({}),
  commitMutation: (...args: any[]) => commitMutationMock(...args),
}));

vi.mock('lib/relayEnvironment', () => ({
  createRelayEnvironment: () => ({}),
}));

import changeOperatorState from './OperatorStatusMutation';

const variables = { status: 'ENABLED', contextID: 'ctx-1' };

describe('changeOperatorState', () => {
  beforeEach(() => {
    commitMutationMock.mockReset();
  });

  it('sends the target status and context id to changeOperatorStatus', () => {
    const promise = changeOperatorState(variables);
    // Keep the promise from surfacing as unhandled if the test fails first.
    promise.catch(() => {});

    expect(commitMutationMock).toHaveBeenCalledTimes(1);
    expect(commitMutationMock.mock.calls[0][1].variables).toEqual({
      input: { targetStatus: 'ENABLED', contextID: 'ctx-1' },
    });
  });

  it('resolves with the mutation response', async () => {
    const promise = changeOperatorState(variables);

    commitMutationMock.mock.calls[0][1].onCompleted({ operatorStatus: 'PROCESSING' }, null);

    await expect(promise).resolves.toEqual({ operatorStatus: 'PROCESSING' });
  });

  it('rejects on GraphQL errors reported through onCompleted', async () => {
    const promise = changeOperatorState(variables);
    promise.catch(() => {});

    commitMutationMock.mock.calls[0][1].onCompleted({ operatorStatus: 'UNKNOWN' }, [
      { message: 'operator deployment is explicitly disabled' },
    ]);

    await expect(promise).rejects.toThrow('operator deployment is explicitly disabled');
  });

  it('rejects on transport errors', async () => {
    const promise = changeOperatorState(variables);
    promise.catch(() => {});

    commitMutationMock.mock.calls[0][1].onError(new Error('network down'));

    await expect(promise).rejects.toThrow('network down');
  });
});
