import { beforeEach, describe, expect, it } from 'vitest';
import {
  clearSelectedK8sContexts,
  ctxUrl,
  getDefaultSelectedK8sContexts,
  loadSelectedK8sContexts,
  persistSelectedK8sContexts,
  getK8sClusterIdsFromCtxId,
  getFirstCtxIdFromSelectedCtxIds,
  getK8sConfigIdsFromK8sConfig,
  getK8sClusterNamesFromCtxId,
  getK8sContextFromClusterId,
  getClusterNameFromClusterId,
  getClusterNameFromConnectionId,
  getConnectionIdFromClusterId,
  getClusterNameFromCtxId,
  getConnectionIDsFromContextIds,
  getControllerPollConnectionIDsFromContextIds,
} from '../multi-ctx';

const sampleConfig = [
  { id: 'ctx-1', name: 'minikube', kubernetesServerId: 'srv-1', connectionId: 'conn-1' },
  { id: 'ctx-2', name: 'gke-prod', kubernetesServerId: 'srv-2', connectionId: 'conn-2' },
  { id: 'ctx-3', name: 'eks-stage', kubernetesServerId: 'srv-3', connectionId: 'conn-3' },
];

describe('ctxUrl', () => {
  it('returns the URL unchanged when no contexts are supplied', () => {
    expect(ctxUrl('/api/foo', [])).toBe('/api/foo');
    expect(ctxUrl('/api/foo', null)).toBe('/api/foo');
    expect(ctxUrl('/api/foo', undefined)).toBe('/api/foo');
    expect(ctxUrl('/api/foo', {})).toBe('/api/foo');
    expect(ctxUrl('/api/foo', [null, undefined])).toBe('/api/foo');
    expect(ctxUrl('/api/foo', [{}] as any)).toBe('/api/foo');
    expect(ctxUrl('/api/foo', [null, {}, 123, 'ctx-1'] as any)).toBe('/api/foo?contexts=ctx-1');
  });

  it('appends each context as its own query parameter joined by &', () => {
    expect(ctxUrl('/api/foo', ['a', 'b'])).toBe('/api/foo?contexts=a&contexts=b');
  });

  it('handles a single context', () => {
    expect(ctxUrl('/api/foo', ['only'])).toBe('/api/foo?contexts=only');
  });

  it('appends with & when the URL already has query parameters', () => {
    expect(ctxUrl('/api/foo?bar=1', ['ctx-1'])).toBe('/api/foo?bar=1&contexts=ctx-1');
    expect(ctxUrl('/api/foo?bar=1&baz=2', ['a', 'b'])).toBe(
      '/api/foo?bar=1&baz=2&contexts=a&contexts=b',
    );
  });

  it('does not add a duplicate separator when the URL ends with ? or &', () => {
    expect(ctxUrl('/api/foo?', ['ctx-1'])).toBe('/api/foo?contexts=ctx-1');
    expect(ctxUrl('/api/foo?bar=1&', ['ctx-1'])).toBe('/api/foo?bar=1&contexts=ctx-1');
  });

  it('inserts context query parameters before hash fragments', () => {
    expect(ctxUrl('/api/foo#section', ['ctx-1'])).toBe('/api/foo?contexts=ctx-1#section');
    expect(ctxUrl('/api/foo?bar=1#section', ['ctx-1'])).toBe(
      '/api/foo?bar=1&contexts=ctx-1#section',
    );
    expect(ctxUrl('/api/foo#a?b=1', ['ctx-1'])).toBe('/api/foo?contexts=ctx-1#a?b=1');
  });

  it('encodes reserved URL characters in context IDs', () => {
    expect(ctxUrl('/api/foo', ['a&b=1#c+d e'])).toBe('/api/foo?contexts=a%26b%3D1%23c%2Bd%20e');
    expect(ctxUrl('/api/foo?bar=1', ['ctx/1', 'ctx?2'])).toBe(
      '/api/foo?bar=1&contexts=ctx%2F1&contexts=ctx%3F2',
    );
  });
});

describe('getK8sClusterIdsFromCtxId', () => {
  it('returns an empty array for empty or missing inputs', () => {
    expect(getK8sClusterIdsFromCtxId([], sampleConfig)).toEqual([]);
    expect(getK8sClusterIdsFromCtxId(null, sampleConfig)).toEqual([]);
    expect(getK8sClusterIdsFromCtxId(['ctx-1'], null)).toEqual([]);
    expect(getK8sClusterIdsFromCtxId({}, sampleConfig)).toEqual([]);
    expect(getK8sClusterIdsFromCtxId(['all'], {})).toEqual([]);
    expect(getK8sClusterIdsFromCtxId(['all'], null)).toEqual([]);
  });

  it('returns every cluster id when "all" is selected', () => {
    expect(getK8sClusterIdsFromCtxId(['all'], sampleConfig)).toEqual(['srv-1', 'srv-2', 'srv-3']);
  });

  it('returns the cluster ids for the selected context ids', () => {
    expect(getK8sClusterIdsFromCtxId(['ctx-1', 'ctx-3'], sampleConfig)).toEqual(['srv-1', 'srv-3']);
  });

  it('skips contexts not found in the config', () => {
    expect(getK8sClusterIdsFromCtxId(['ctx-1', 'missing'], sampleConfig)).toEqual(['srv-1']);
  });

  it('skips nullish entries in contexts and configuration', () => {
    expect(
      getK8sClusterIdsFromCtxId(
        [null, 'ctx-2', undefined] as any,
        [null, sampleConfig[1], undefined] as any,
      ),
    ).toEqual(['srv-2']);
  });

  it('omits configs without a resolved kubernetesServerId under "all"', () => {
    // A connection registered while its cluster was unreachable has no server id
    // yet; it must not contribute a junk cluster id to the query.
    const configWithUnresolved = [
      { id: 'ctx-1', name: 'minikube', kubernetesServerId: 'srv-1', connectionId: 'conn-1' },
      { id: 'ctx-2', name: 'pending', kubernetesServerId: undefined, connectionId: 'conn-2' },
      { id: 'ctx-3', name: 'empty', kubernetesServerId: '', connectionId: 'conn-3' },
      { id: 'ctx-4', name: 'gke-prod', kubernetesServerId: 'srv-4', connectionId: 'conn-4' },
    ];
    expect(getK8sClusterIdsFromCtxId(['all'], configWithUnresolved)).toEqual(['srv-1', 'srv-4']);
  });
});

describe('getFirstCtxIdFromSelectedCtxIds', () => {
  it('returns an empty string when no contexts are selected', () => {
    expect(getFirstCtxIdFromSelectedCtxIds([], sampleConfig)).toBe('');
    expect(getFirstCtxIdFromSelectedCtxIds(undefined, sampleConfig)).toBe('');
    expect(getFirstCtxIdFromSelectedCtxIds({}, sampleConfig)).toBe('');
  });

  it('returns an empty string for invalid configuration or nullish selected entries', () => {
    expect(getFirstCtxIdFromSelectedCtxIds(['all'], null)).toBe('');
    expect(getFirstCtxIdFromSelectedCtxIds(['all'], {})).toBe('');
    expect(getFirstCtxIdFromSelectedCtxIds(['all'], undefined)).toBe('');
    expect(getFirstCtxIdFromSelectedCtxIds([null] as any, sampleConfig)).toBe('');
    expect(getFirstCtxIdFromSelectedCtxIds([null, 'ctx-2'] as any, sampleConfig)).toBe('ctx-2');
    expect(getFirstCtxIdFromSelectedCtxIds(['all'], [null] as any)).toBe('');
    expect(getFirstCtxIdFromSelectedCtxIds(['all'], [null, sampleConfig[1]] as any)).toBe('ctx-2');
    expect(
      getFirstCtxIdFromSelectedCtxIds(['all'], [null, { id: null }, { id: 'ctx-3' }] as any),
    ).toBe('ctx-3');
    expect(getFirstCtxIdFromSelectedCtxIds([null, '', 'ctx-2'] as any, sampleConfig)).toBe('ctx-2');
  });

  it('preserves a non-all selection even when k8sConfig is not loaded yet', () => {
    expect(getFirstCtxIdFromSelectedCtxIds(['ctx-1'], undefined)).toBe('ctx-1');
    expect(getFirstCtxIdFromSelectedCtxIds(['ctx-1'], null)).toBe('ctx-1');
  });

  it('returns the first config id when "all" is selected', () => {
    expect(getFirstCtxIdFromSelectedCtxIds(['all'], sampleConfig)).toBe('ctx-1');
  });

  it('returns the first selected context otherwise', () => {
    expect(getFirstCtxIdFromSelectedCtxIds(['ctx-2', 'ctx-3'], sampleConfig)).toBe('ctx-2');
  });
});

describe('getK8sConfigIdsFromK8sConfig', () => {
  it('returns all config ids', () => {
    expect(getK8sConfigIdsFromK8sConfig(sampleConfig)).toEqual(['ctx-1', 'ctx-2', 'ctx-3']);
  });

  it('returns an empty array for empty/missing config', () => {
    expect(getK8sConfigIdsFromK8sConfig([])).toEqual([]);
    expect(getK8sConfigIdsFromK8sConfig(null)).toEqual([]);
    expect(getK8sConfigIdsFromK8sConfig(undefined)).toEqual([]);
    expect(getK8sConfigIdsFromK8sConfig({})).toEqual([]);
    expect(getK8sConfigIdsFromK8sConfig([null, sampleConfig[1], undefined] as any)).toEqual([
      'ctx-2',
    ]);
    expect(
      getK8sConfigIdsFromK8sConfig([
        null,
        { id: null },
        { id: '' },
        sampleConfig[1],
        undefined,
      ] as any),
    ).toEqual(['ctx-2']);
  });
});

describe('getK8sClusterNamesFromCtxId', () => {
  it('returns an empty array when no contexts are selected', () => {
    expect(getK8sClusterNamesFromCtxId([], sampleConfig)).toEqual([]);
  });

  it('returns ["all"] when "all" is included in selection', () => {
    expect(getK8sClusterNamesFromCtxId(['all'], sampleConfig)).toEqual(['all']);
  });

  it('returns ["all"] for an all selection when k8sconfig is unavailable', () => {
    expect(getK8sClusterNamesFromCtxId(['all'], null)).toEqual(['all']);
    expect(getK8sClusterNamesFromCtxId(['all'], undefined)).toEqual(['all']);
    expect(getK8sClusterNamesFromCtxId(['all'], {})).toEqual(['all']);
  });

  it('returns an empty array for invalid selected context inputs', () => {
    expect(getK8sClusterNamesFromCtxId(null, sampleConfig)).toEqual([]);
    expect(getK8sClusterNamesFromCtxId(undefined, sampleConfig)).toEqual([]);
    expect(getK8sClusterNamesFromCtxId({}, sampleConfig)).toEqual([]);
  });

  it('returns an empty array for invalid k8sconfig inputs', () => {
    expect(getK8sClusterNamesFromCtxId(['ctx-1'], null)).toEqual([]);
    expect(getK8sClusterNamesFromCtxId(['ctx-1'], undefined)).toEqual([]);
    expect(getK8sClusterNamesFromCtxId(['ctx-1'], {})).toEqual([]);
  });

  it('returns the names of the matched contexts', () => {
    expect(getK8sClusterNamesFromCtxId(['ctx-1', 'ctx-3'], sampleConfig)).toEqual([
      'minikube',
      'eks-stage',
    ]);
  });

  it('skips unmatched context ids', () => {
    expect(getK8sClusterNamesFromCtxId(['ctx-1', 'bogus'], sampleConfig)).toEqual(['minikube']);
  });

  it('skips nullish entries in context selections and k8sconfig', () => {
    expect(
      getK8sClusterNamesFromCtxId(
        [null, 'ctx-2', undefined] as any,
        [null, sampleConfig[1], undefined] as any,
      ),
    ).toEqual(['gke-prod']);
  });
});

describe('getK8sContextFromClusterId', () => {
  it('returns the matching cluster config object', () => {
    expect(getK8sContextFromClusterId('srv-2', sampleConfig)).toBe(sampleConfig[1]);
  });

  it('returns an empty object when no match is found', () => {
    expect(getK8sContextFromClusterId('does-not-exist', sampleConfig)).toEqual({});
  });

  it('returns an empty object when k8sConfig is not an array', () => {
    expect(getK8sContextFromClusterId('srv-1', undefined)).toEqual({});
    expect(getK8sContextFromClusterId('srv-1', null)).toEqual({});
    expect(getK8sContextFromClusterId('srv-1', {})).toEqual({});
    expect(getK8sContextFromClusterId(null, [{ kubernetesServerId: null }])).toEqual({});
    expect(getK8sContextFromClusterId(undefined, [{ kubernetesServerId: undefined }])).toEqual({});
  });

  it('skips nullish config entries', () => {
    expect(getK8sContextFromClusterId('srv-2', [null, sampleConfig[1]] as any)).toBe(
      sampleConfig[1],
    );
  });
});

describe('getClusterNameFromClusterId', () => {
  it('returns the cluster name for a matching server id', () => {
    expect(getClusterNameFromClusterId('srv-1', sampleConfig)).toBe('minikube');
  });

  it('returns an empty string when no match is found', () => {
    expect(getClusterNameFromClusterId('missing', sampleConfig)).toBe('');
  });

  it('returns an empty string when k8sConfig is not an array', () => {
    expect(getClusterNameFromClusterId('srv-1', undefined)).toBe('');
    expect(getClusterNameFromClusterId('srv-1', {})).toBe('');
  });

  it('skips nullish config entries', () => {
    expect(getClusterNameFromClusterId('srv-2', [null, sampleConfig[1]] as any)).toBe('gke-prod');
    expect(
      getClusterNameFromClusterId(null, [{ kubernetesServerId: null, name: 'unexpected' }]),
    ).toBe('');
    expect(
      getClusterNameFromClusterId('srv-missing-name', [
        { kubernetesServerId: 'srv-missing-name', name: null },
      ] as any),
    ).toBe('');
  });
});

describe('getClusterNameFromConnectionId', () => {
  it('returns the cluster name for a matching connection id', () => {
    expect(getClusterNameFromConnectionId('conn-2', sampleConfig)).toBe('gke-prod');
  });

  it('returns an empty string when no match is found', () => {
    expect(getClusterNameFromConnectionId('nope', sampleConfig)).toBe('');
  });

  it('returns an empty string for invalid k8sconfig inputs and null entries', () => {
    expect(getClusterNameFromConnectionId('conn-1', null)).toBe('');
    expect(getClusterNameFromConnectionId('conn-1', undefined)).toBe('');
    expect(getClusterNameFromConnectionId('conn-1', {})).toBe('');
    expect(
      getClusterNameFromConnectionId(null, [{ connectionId: null, name: 'unexpected' }] as any),
    ).toBe('');
    expect(getClusterNameFromConnectionId('conn-1', [null, undefined] as any)).toBe('');
    expect(
      getClusterNameFromConnectionId('conn-missing-name', [
        { connectionId: 'conn-missing-name', name: null },
      ] as any),
    ).toBe('');
  });
});

describe('getConnectionIdFromClusterId', () => {
  it('returns the connection id for a matching server id', () => {
    expect(getConnectionIdFromClusterId('srv-3', sampleConfig)).toBe('conn-3');
  });

  it('returns an empty string when no match is found', () => {
    expect(getConnectionIdFromClusterId('missing', sampleConfig)).toBe('');
  });

  it('returns an empty string for invalid k8sconfig inputs and null entries', () => {
    expect(getConnectionIdFromClusterId('srv-1', null)).toBe('');
    expect(getConnectionIdFromClusterId('srv-1', undefined)).toBe('');
    expect(getConnectionIdFromClusterId('srv-1', {})).toBe('');
    expect(
      getConnectionIdFromClusterId(null, [
        { kubernetesServerId: null, connectionId: 'unexpected' },
      ] as any),
    ).toBe('');
    expect(getConnectionIdFromClusterId('srv-1', [null, undefined] as any)).toBe('');
    expect(
      getConnectionIdFromClusterId('srv-missing-id', [
        { kubernetesServerId: 'srv-missing-id', connectionId: null },
      ] as any),
    ).toBe('');
  });
});

describe('getClusterNameFromCtxId', () => {
  it('returns the cluster name for a matching context id', () => {
    expect(getClusterNameFromCtxId('ctx-1', sampleConfig)).toBe('minikube');
  });

  it('returns an empty string when no match is found', () => {
    expect(getClusterNameFromCtxId('missing', sampleConfig)).toBe('');
  });

  it('returns an empty string for invalid k8sconfig inputs and null entries', () => {
    expect(getClusterNameFromCtxId('ctx-1', null)).toBe('');
    expect(getClusterNameFromCtxId('ctx-1', undefined)).toBe('');
    expect(getClusterNameFromCtxId('ctx-1', {})).toBe('');
    expect(getClusterNameFromCtxId(null, [{ id: null, name: 'unexpected' }] as any)).toBe('');
    expect(getClusterNameFromCtxId('ctx-1', [null, undefined] as any)).toBe('');
    expect(
      getClusterNameFromCtxId('ctx-missing-name', [{ id: 'ctx-missing-name', name: null }] as any),
    ).toBe('');
  });
});

describe('getConnectionIDsFromContextIds', () => {
  it('returns connection ids whose config id is in the context list', () => {
    expect(getConnectionIDsFromContextIds(['ctx-1', 'ctx-3'], sampleConfig)).toEqual([
      'conn-1',
      'conn-3',
    ]);
  });

  it('returns an empty array when no contexts are matched', () => {
    expect(getConnectionIDsFromContextIds(['missing'], sampleConfig)).toEqual([]);
  });

  it('returns an empty array when contexts list is empty', () => {
    expect(getConnectionIDsFromContextIds([], sampleConfig)).toEqual([]);
  });

  it('returns an empty array for invalid array inputs', () => {
    expect(getConnectionIDsFromContextIds(null, sampleConfig)).toEqual([]);
    expect(getConnectionIDsFromContextIds(undefined, sampleConfig)).toEqual([]);
    expect(getConnectionIDsFromContextIds({}, sampleConfig)).toEqual([]);
    expect(getConnectionIDsFromContextIds(['ctx-1'], null)).toEqual([]);
    expect(getConnectionIDsFromContextIds(['ctx-1'], undefined)).toEqual([]);
    expect(getConnectionIDsFromContextIds(['ctx-1'], {})).toEqual([]);
  });

  it('skips nullish context and k8sconfig entries', () => {
    expect(
      getConnectionIDsFromContextIds(
        [null, 'ctx-2', undefined] as any,
        [null, sampleConfig[1], undefined] as any,
      ),
    ).toEqual(['conn-2']);
    expect(
      getConnectionIDsFromContextIds(
        [null, '', 'ctx-2'] as any,
        [
          { id: null, connectionId: 'unexpected' },
          { id: '', connectionId: 'unexpected-empty' },
          sampleConfig[1],
        ] as any,
      ),
    ).toEqual(['conn-2']);
  });

  it('omits missing or falsy connection ids from matching configs', () => {
    expect(
      getConnectionIDsFromContextIds(['ctx-2', 'ctx-4', 'ctx-5', 'ctx-6'], [
        sampleConfig[1],
        { id: 'ctx-4' },
        { id: 'ctx-5', connectionId: null },
        { id: 'ctx-6', connectionId: '' },
      ] as any),
    ).toEqual(['conn-2']);
  });
});

describe('getControllerPollConnectionIDsFromContextIds', () => {
  const pollConfig = [
    // operator + connected → eligible
    {
      id: 'ctx-1',
      connectionId: 'conn-1',
      meshsync_deployment_mode: 'operator',
      connectionStatus: 'connected',
    },
    // operator + connected (camelCase mode) → eligible
    {
      id: 'ctx-2',
      connectionId: 'conn-2',
      meshsyncDeploymentMode: 'operator',
      connectionStatus: 'connected',
    },
    // operator but not connected → excluded
    {
      id: 'ctx-3',
      connectionId: 'conn-3',
      meshsync_deployment_mode: 'operator',
      connectionStatus: 'registered',
    },
    // embedded but connected → excluded
    {
      id: 'ctx-4',
      connectionId: 'conn-4',
      meshsync_deployment_mode: 'embedded',
      connectionStatus: 'connected',
    },
    // operator + connected, but no status field → excluded (missing = not connected)
    { id: 'ctx-5', connectionId: 'conn-5', meshsync_deployment_mode: 'operator' },
  ];

  it('returns only connections that are operator-mode AND connected', () => {
    expect(
      getControllerPollConnectionIDsFromContextIds(
        ['ctx-1', 'ctx-2', 'ctx-3', 'ctx-4', 'ctx-5'],
        pollConfig,
      ),
    ).toEqual(['conn-1', 'conn-2']);
  });

  it('excludes not-connected, embedded, and status-less connections', () => {
    expect(
      getControllerPollConnectionIDsFromContextIds(['ctx-3', 'ctx-4', 'ctx-5'], pollConfig),
    ).toEqual([]);
  });

  it('respects the context filter', () => {
    expect(getControllerPollConnectionIDsFromContextIds(['ctx-1'], pollConfig)).toEqual(['conn-1']);
  });

  it('returns an empty array for invalid inputs and skips nullish entries', () => {
    expect(getControllerPollConnectionIDsFromContextIds(null, pollConfig)).toEqual([]);
    expect(getControllerPollConnectionIDsFromContextIds(['ctx-1'], {})).toEqual([]);
    expect(
      getControllerPollConnectionIDsFromContextIds(
        [null, '', 'ctx-1'] as any,
        [
          {
            id: null,
            connectionId: 'unexpected',
            meshsync_deployment_mode: 'operator',
            connectionStatus: 'connected',
          },
          {
            id: '',
            connectionId: 'unexpected-empty',
            meshsync_deployment_mode: 'operator',
            connectionStatus: 'connected',
          },
          pollConfig[0],
        ] as any,
      ),
    ).toEqual(['conn-1']);
    expect(
      getControllerPollConnectionIDsFromContextIds(
        [null, 'ctx-1', undefined] as any,
        [null, pollConfig[0], undefined] as any,
      ),
    ).toEqual(['conn-1']);
    expect(
      getControllerPollConnectionIDsFromContextIds(['ctx-missing-id'], [
        {
          id: 'ctx-missing-id',
          connectionId: null,
          meshsync_deployment_mode: 'operator',
          connectionStatus: 'connected',
        },
      ] as any),
    ).toEqual([]);
  });
});

describe('selected k8s contexts session persistence', () => {
  beforeEach(() => {
    window.sessionStorage.clear();
  });

  it('round-trips a selection through sessionStorage', () => {
    persistSelectedK8sContexts(['ctx-1', 'ctx-2']);
    expect(loadSelectedK8sContexts()).toEqual(['ctx-1', 'ctx-2']);
  });

  it('round-trips the sentinel and empty selections', () => {
    persistSelectedK8sContexts(['all']);
    expect(loadSelectedK8sContexts()).toEqual(['all']);

    persistSelectedK8sContexts([]);
    expect(loadSelectedK8sContexts()).toEqual([]);
  });

  it('returns null when nothing is persisted', () => {
    expect(loadSelectedK8sContexts()).toBeNull();
  });

  it('returns null for corrupt or non-array persisted values', () => {
    window.sessionStorage.setItem('selectedK8sContexts', 'not-json');
    expect(loadSelectedK8sContexts()).toBeNull();

    window.sessionStorage.setItem('selectedK8sContexts', JSON.stringify({ ctx: true }));
    expect(loadSelectedK8sContexts()).toBeNull();

    window.sessionStorage.setItem('selectedK8sContexts', JSON.stringify([1, 2]));
    expect(loadSelectedK8sContexts()).toBeNull();
  });

  it('ignores non-array input on persist', () => {
    persistSelectedK8sContexts('all' as unknown as string[]);
    expect(loadSelectedK8sContexts()).toBeNull();
  });

  it('clears persisted selection from sessionStorage', () => {
    persistSelectedK8sContexts(['ctx-1']);
    clearSelectedK8sContexts();
    expect(loadSelectedK8sContexts()).toBeNull();
  });
});

describe('getDefaultSelectedK8sContexts', () => {
  it('returns an empty array when contexts are empty or missing', () => {
    expect(getDefaultSelectedK8sContexts([])).toEqual([]);
    expect(getDefaultSelectedK8sContexts(undefined)).toEqual([]);
  });

  it('selects all contexts and appends "all" when every context is connected', () => {
    expect(
      getDefaultSelectedK8sContexts([
        { id: 'ctx-1', connectionStatus: 'connected' },
        { id: 'ctx-2', connectionStatus: 'connected' },
      ]),
    ).toEqual(['ctx-1', 'ctx-2', 'all']);
  });

  it('excludes non-connected contexts and omits "all" when connections are mixed', () => {
    expect(
      getDefaultSelectedK8sContexts([
        { id: 'ctx-1', connectionStatus: 'connected' },
        { id: 'ctx-2', connectionStatus: 'disconnected' },
        { id: 'ctx-3', connectionStatus: 'registered' },
        { id: 'ctx-4', connectionStatus: 'discovered' },
        { id: 'ctx-5' },
      ]),
    ).toEqual(['ctx-1']);
  });

  it('returns an empty array when no contexts are connected', () => {
    expect(
      getDefaultSelectedK8sContexts([
        { id: 'ctx-1', connectionStatus: 'disconnected' },
        { id: 'ctx-2', connectionStatus: 'registered' },
      ]),
    ).toEqual([]);
  });

  it('falls back to status when connectionStatus is omitted', () => {
    expect(
      getDefaultSelectedK8sContexts([
        { id: 'ctx-1', status: 'connected' },
        { id: 'ctx-2', status: 'disconnected' },
      ]),
    ).toEqual(['ctx-1']);
  });

  it('ignores connected contexts with missing or empty ids', () => {
    expect(
      getDefaultSelectedK8sContexts([
        { id: '', connectionStatus: 'connected' },
        { connectionStatus: 'connected' },
      ]),
    ).toEqual([]);
    expect(
      getDefaultSelectedK8sContexts([
        { id: 'ctx-1', connectionStatus: 'connected' },
        { connectionStatus: 'connected' },
      ]),
    ).toEqual(['ctx-1']);
  });
});
