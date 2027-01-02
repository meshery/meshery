import { describe, expect, it } from 'vitest';
import {
  isOperatorDeployed,
  isOperatorDeploying,
  isOperatorNotDeployed,
  resolveOperatorContextId,
  resolveOperatorPendingKey,
} from './operatorContextId';

describe('resolveOperatorContextId', () => {
  it('prefers an explicit contextId metadata key over the connection id', () => {
    expect(resolveOperatorContextId({ id: 'conn-1', metadata: { contextId: 'ctx-1' } })).toBe(
      'ctx-1',
    );
  });

  it('reads the context id from the K8sContext `id` field in metadata', () => {
    expect(
      resolveOperatorContextId({ id: 'conn-1', metadata: { id: 'ctx-1', name: 'prod' } }),
    ).toBe('ctx-1');
  });

  it('prefers the canonical `id` over a conflicting alias, which may name another cluster', () => {
    expect(
      resolveOperatorContextId({
        id: 'conn-1',
        metadata: { id: 'ctx-own', contextId: 'ctx-other-cluster' },
      }),
    ).toBe('ctx-own');
  });

  it('accepts the snake_case and k8sContextId spellings', () => {
    expect(resolveOperatorContextId({ id: 'conn-1', metadata: { context_id: 'ctx-2' } })).toBe(
      'ctx-2',
    );
    expect(resolveOperatorContextId({ id: 'conn-1', metadata: { k8sContextId: 'ctx-3' } })).toBe(
      'ctx-3',
    );
    expect(resolveOperatorContextId({ id: 'conn-1', metadata: { k8s_context_id: 'ctx-4' } })).toBe(
      'ctx-4',
    );
  });

  it('falls back to the connection id when metadata records no context id', () => {
    expect(resolveOperatorContextId({ id: 'conn-1', metadata: { name: 'prod' } })).toBe('conn-1');
    expect(resolveOperatorContextId({ id: 'conn-1' })).toBe('conn-1');
    expect(resolveOperatorContextId({ id: 'conn-1', metadata: null })).toBe('conn-1');
  });

  it('ignores empty and non-string metadata values', () => {
    expect(resolveOperatorContextId({ id: 'conn-1', metadata: { contextId: '  ', id: 42 } })).toBe(
      'conn-1',
    );
  });

  it('returns an empty string when there is nothing to resolve from', () => {
    expect(resolveOperatorContextId(null)).toBe('');
    expect(resolveOperatorContextId(undefined)).toBe('');
    expect(resolveOperatorContextId({})).toBe('');
  });
});

describe('resolveOperatorPendingKey', () => {
  it('keys on the physical cluster so different context ids for one cluster share a guard', () => {
    const keyA = resolveOperatorPendingKey({
      id: 'conn-a',
      metadata: { id: 'ctx-a', kubernetesServerId: 'server-1' },
    });
    const keyB = resolveOperatorPendingKey({
      id: 'conn-b',
      metadata: { id: 'ctx-b', kubernetesServerId: 'server-1' },
    });
    expect(keyA).toBe('server-1');
    expect(keyB).toBe(keyA);
  });

  it('falls back to the context id when no cluster server id is recorded', () => {
    expect(resolveOperatorPendingKey({ id: 'conn-1', metadata: { contextId: 'ctx-1' } })).toBe(
      'ctx-1',
    );
    expect(resolveOperatorPendingKey({ id: 'conn-1', metadata: { name: 'prod' } })).toBe('conn-1');
  });

  it('ignores empty kubernetesServerId values', () => {
    expect(
      resolveOperatorPendingKey({
        id: 'conn-1',
        metadata: { id: 'ctx-1', kubernetesServerId: '  ' },
      }),
    ).toBe('ctx-1');
  });

  it('returns an empty string when there is nothing to resolve from', () => {
    expect(resolveOperatorPendingKey(null)).toBe('');
    expect(resolveOperatorPendingKey({})).toBe('');
  });
});

describe('isOperatorNotDeployed', () => {
  it.each(['UNDEPLOYED', 'undeployed', ' NOTDEPLOYED '])('treats %s as not deployed', (status) => {
    expect(isOperatorNotDeployed(status)).toBe(true);
  });

  it.each(['DEPLOYED', 'DEPLOYING', 'ENABLED', 'RUNNING', 'CONNECTED', 'UNKNOWN', 'UNKOWN'])(
    'does not treat %s as not deployed',
    (status) => {
      expect(isOperatorNotDeployed(status)).toBe(false);
    },
  );

  it('does not treat a missing status as not deployed', () => {
    expect(isOperatorNotDeployed(undefined)).toBe(false);
    expect(isOperatorNotDeployed(null)).toBe(false);
    expect(isOperatorNotDeployed('')).toBe(false);
  });
});

describe('isOperatorDeploying', () => {
  it('treats DEPLOYING (any casing/whitespace) as in progress', () => {
    expect(isOperatorDeploying('DEPLOYING')).toBe(true);
    expect(isOperatorDeploying(' deploying ')).toBe(true);
  });

  it('does not treat other statuses as deploying', () => {
    expect(isOperatorDeploying('DEPLOYED')).toBe(false);
    expect(isOperatorDeploying('UNDEPLOYED')).toBe(false);
    expect(isOperatorDeploying(undefined)).toBe(false);
    expect(isOperatorDeploying(null)).toBe(false);
  });
});

describe('isOperatorDeployed', () => {
  it.each(['DEPLOYED', 'ENABLED', 'RUNNING', 'CONNECTED', 'deployed'])(
    'treats %s as deployed',
    (status) => {
      expect(isOperatorDeployed(status)).toBe(true);
    },
  );

  it.each(['DEPLOYING', 'UNDEPLOYED', 'NOTDEPLOYED', 'UNKNOWN', 'UNKOWN'])(
    'does not treat %s as deployed',
    (status) => {
      expect(isOperatorDeployed(status)).toBe(false);
    },
  );

  it('does not treat a missing status as deployed', () => {
    expect(isOperatorDeployed(undefined)).toBe(false);
    expect(isOperatorDeployed(null)).toBe(false);
  });
});
