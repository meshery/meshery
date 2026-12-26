import { describe, expect, it } from 'vitest';
import {
  isOperatorDeployed,
  isOperatorNotDeployed,
  resolveOperatorContextId,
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

describe('isOperatorDeployed', () => {
  it.each(['DEPLOYED', 'DEPLOYING', 'ENABLED', 'RUNNING', 'CONNECTED', 'deployed'])(
    'treats %s as deployed',
    (status) => {
      expect(isOperatorDeployed(status)).toBe(true);
    },
  );

  it.each(['UNDEPLOYED', 'NOTDEPLOYED', 'UNKNOWN', 'UNKOWN'])(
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
