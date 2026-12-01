import { describe, expect, it, vi } from 'vitest';
import globalEnvironmentContextReducer, {
  selectEnv,
  unselectEnv,
  selectConnection,
  unselectConnection,
  toggleConnection,
  toggleEnvSelection,
  selectIsConnectionSelected,
  selectIsEnvSelected,
  selectSelectedEnvs,
  selectSelectedConnections,
  selectAllSelectedConnections,
  selectAllSelectedK8sConnections,
  selectSelectedK8sConnections,
} from '../globalEnvironmentContext';

const env1 = { id: 'env-1', name: 'Production' };
const env2 = { id: 'env-2', name: 'Staging' };
const k8sConn = { id: 'c-1', kind: 'kubernetes', name: 'cluster-a' };
const k8sConn2 = { id: 'c-2', kind: 'kubernetes', name: 'cluster-b' };
const dockerConn = { id: 'd-1', kind: 'docker', name: 'docker-host' };

describe('globalEnvironmentContext slice', () => {
  it('returns the initial state for unknown actions', () => {
    const state = globalEnvironmentContextReducer(undefined, { type: 'init' } as any);
    expect(state).toEqual({ selectedEnvs: {} });
  });

  describe('selectEnv', () => {
    it('adds an environment with no selected connections by default', () => {
      const state = globalEnvironmentContextReducer(undefined, selectEnv({ environment: env1 }));
      expect(state.selectedEnvs[env1.id]).toEqual({
        ...env1,
        selectedConnections: [],
      });
    });

    it('adds an environment with provided connections', () => {
      const state = globalEnvironmentContextReducer(
        undefined,
        selectEnv({ environment: env1, selectedConnections: [k8sConn] }),
      );
      expect(state.selectedEnvs[env1.id].selectedConnections).toEqual([k8sConn]);
    });

    it('overwrites a previously selected environment with the same id', () => {
      let state = globalEnvironmentContextReducer(
        undefined,
        selectEnv({ environment: env1, selectedConnections: [k8sConn] }),
      );
      state = globalEnvironmentContextReducer(
        state,
        selectEnv({ environment: env1, selectedConnections: [k8sConn2] }),
      );
      expect(state.selectedEnvs[env1.id].selectedConnections).toEqual([k8sConn2]);
    });

    it('supports multiple environments at once', () => {
      let state = globalEnvironmentContextReducer(
        undefined,
        selectEnv({ environment: env1, selectedConnections: [k8sConn] }),
      );
      state = globalEnvironmentContextReducer(
        state,
        selectEnv({ environment: env2, selectedConnections: [k8sConn2] }),
      );
      expect(Object.keys(state.selectedEnvs)).toHaveLength(2);
    });
  });

  describe('unselectEnv', () => {
    it('removes an environment from selectedEnvs', () => {
      let state = globalEnvironmentContextReducer(undefined, selectEnv({ environment: env1 }));
      state = globalEnvironmentContextReducer(state, unselectEnv({ envId: env1.id }));
      expect(state.selectedEnvs[env1.id]).toBeUndefined();
    });

    it('is a no-op when env was not previously selected', () => {
      const initial = globalEnvironmentContextReducer(undefined, { type: 'init' } as any);
      const state = globalEnvironmentContextReducer(initial, unselectEnv({ envId: 'missing' }));
      expect(state.selectedEnvs).toEqual({});
    });
  });

  describe('selectConnection', () => {
    it('creates the env entry if it does not exist yet', () => {
      const state = globalEnvironmentContextReducer(
        undefined,
        selectConnection({ env: env1, connection: k8sConn }),
      );
      expect(state.selectedEnvs[env1.id].selectedConnections).toEqual([k8sConn]);
    });

    it('appends to existing selectedConnections', () => {
      let state = globalEnvironmentContextReducer(
        undefined,
        selectEnv({ environment: env1, selectedConnections: [k8sConn] }),
      );
      state = globalEnvironmentContextReducer(
        state,
        selectConnection({ env: env1, connection: k8sConn2 }),
      );
      expect(state.selectedEnvs[env1.id].selectedConnections).toEqual([k8sConn, k8sConn2]);
    });
  });

  describe('unselectConnection', () => {
    it('removes a connection by id', () => {
      let state = globalEnvironmentContextReducer(
        undefined,
        selectEnv({ environment: env1, selectedConnections: [k8sConn, k8sConn2] }),
      );
      state = globalEnvironmentContextReducer(
        state,
        unselectConnection({ envId: env1.id, connectionId: k8sConn.id }),
      );
      expect(state.selectedEnvs[env1.id].selectedConnections).toEqual([k8sConn2]);
    });

    it('leaves the env entry behind even when the last connection is removed', () => {
      let state = globalEnvironmentContextReducer(
        undefined,
        selectEnv({ environment: env1, selectedConnections: [k8sConn] }),
      );
      state = globalEnvironmentContextReducer(
        state,
        unselectConnection({ envId: env1.id, connectionId: k8sConn.id }),
      );
      expect(state.selectedEnvs[env1.id].selectedConnections).toEqual([]);
    });

    it('does not throw and is a no-op when the environment does not exist in selectedEnvs', () => {
      const initial = globalEnvironmentContextReducer(undefined, { type: 'init' } as any);
      expect(() =>
        globalEnvironmentContextReducer(
          initial,
          unselectConnection({ envId: 'missing-env', connectionId: k8sConn.id }),
        ),
      ).not.toThrow();
      const state = globalEnvironmentContextReducer(
        initial,
        unselectConnection({ envId: 'missing-env', connectionId: k8sConn.id }),
      );
      expect(state.selectedEnvs).toEqual({});
    });

    it('does not throw when selectedConnections on the env is not an array', () => {
      const stateWithBadConnections = {
        selectedEnvs: {
          [env1.id]: { ...env1, selectedConnections: null as any },
        },
      };
      expect(() =>
        globalEnvironmentContextReducer(
          stateWithBadConnections as any,
          unselectConnection({ envId: env1.id, connectionId: k8sConn.id }),
        ),
      ).not.toThrow();
    });
  });

  describe('toggleConnection thunk', () => {
    it('dispatches selectConnection when not previously selected', () => {
      const dispatch = vi.fn();
      const getState = () => ({ globalEnvironmentContext: { selectedEnvs: {} } }) as any;
      toggleConnection(env1, k8sConn)(dispatch, getState);
      expect(dispatch).toHaveBeenCalledWith(selectConnection({ env: env1, connection: k8sConn }));
    });

    it('dispatches unselectConnection when already selected', () => {
      const dispatch = vi.fn();
      const getState = () =>
        ({
          globalEnvironmentContext: {
            selectedEnvs: {
              [env1.id]: { ...env1, selectedConnections: [k8sConn] },
            },
          },
        }) as any;
      toggleConnection(env1, k8sConn)(dispatch, getState);
      expect(dispatch).toHaveBeenCalledWith(
        unselectConnection({ envId: env1.id, connectionId: k8sConn.id }),
      );
    });
  });

  describe('toggleEnvSelection thunk', () => {
    it('dispatches selectEnv when env was not selected', () => {
      const dispatch = vi.fn();
      const getState = () => ({ globalEnvironmentContext: { selectedEnvs: {} } }) as any;
      toggleEnvSelection(env1, [k8sConn])(dispatch, getState);
      expect(dispatch).toHaveBeenCalledWith(
        selectEnv({ environment: env1, selectedConnections: [k8sConn] }),
      );
    });

    it('dispatches unselectEnv when env was selected', () => {
      const dispatch = vi.fn();
      const getState = () =>
        ({
          globalEnvironmentContext: {
            selectedEnvs: {
              [env1.id]: { ...env1, selectedConnections: [] },
            },
          },
        }) as any;
      toggleEnvSelection(env1, [])(dispatch, getState);
      expect(dispatch).toHaveBeenCalledWith(unselectEnv({ envId: env1.id }));
    });
  });

  describe('selectors', () => {
    const stateWith = (envs: Record<string, any>) =>
      ({ globalEnvironmentContext: { selectedEnvs: envs } }) as any;

    it('selectIsEnvSelected returns true when env is in state', () => {
      expect(
        selectIsEnvSelected(
          stateWith({ [env1.id]: { ...env1, selectedConnections: [] } }),
          env1.id,
        ),
      ).toBe(true);
    });

    it('selectIsEnvSelected returns false when env is missing', () => {
      expect(selectIsEnvSelected(stateWith({}), env1.id)).toBe(false);
    });

    it('selectIsConnectionSelected returns false when env is not selected', () => {
      expect(selectIsConnectionSelected(stateWith({}), env1.id, k8sConn.id)).toBe(false);
    });

    it('selectIsConnectionSelected returns true for selected connection in selected env', () => {
      const state = stateWith({
        [env1.id]: { ...env1, selectedConnections: [k8sConn] },
      });
      expect(selectIsConnectionSelected(state, env1.id, k8sConn.id)).toBe(true);
    });

    it('selectIsConnectionSelected returns false when connection is not selected', () => {
      const state = stateWith({
        [env1.id]: { ...env1, selectedConnections: [k8sConn] },
      });
      expect(selectIsConnectionSelected(state, env1.id, 'other-conn-id')).toBe(false);
    });

    it('selectSelectedEnvs returns the selectedEnvs map', () => {
      const envs = { [env1.id]: { ...env1, selectedConnections: [] } };
      expect(selectSelectedEnvs(stateWith(envs))).toBe(envs);
    });

    it('selectSelectedConnections returns connections for a selected env', () => {
      const state = stateWith({
        [env1.id]: { ...env1, selectedConnections: [k8sConn, dockerConn] },
      });
      expect(selectSelectedConnections(state, env1.id)).toEqual([k8sConn, dockerConn]);
    });

    it('selectSelectedConnections returns [] for unknown env', () => {
      expect(selectSelectedConnections(stateWith({}), 'missing')).toEqual([]);
    });

    it('selectAllSelectedConnections aggregates from every env', () => {
      const state = stateWith({
        [env1.id]: { ...env1, selectedConnections: [k8sConn] },
        [env2.id]: { ...env2, selectedConnections: [dockerConn, k8sConn2] },
      });
      const all = selectAllSelectedConnections(state);
      expect(all).toHaveLength(3);
      expect(all).toEqual(expect.arrayContaining([k8sConn, k8sConn2, dockerConn]));
    });

    it('selectAllSelectedConnections returns [] for empty state', () => {
      expect(selectAllSelectedConnections(stateWith({}))).toEqual([]);
    });

    it('selectSelectedK8sConnections returns only kubernetes connections for an env', () => {
      const state = stateWith({
        [env1.id]: { ...env1, selectedConnections: [k8sConn, dockerConn] },
      });
      expect(selectSelectedK8sConnections(state, env1.id)).toEqual([k8sConn]);
    });

    it('selectAllSelectedK8sConnections filters out non-kubernetes connections', () => {
      const state = stateWith({
        [env1.id]: { ...env1, selectedConnections: [k8sConn, dockerConn] },
        [env2.id]: { ...env2, selectedConnections: [k8sConn2] },
      });
      const all = selectAllSelectedK8sConnections(state);
      expect(all).toHaveLength(2);
      expect(all).toEqual(expect.arrayContaining([k8sConn, k8sConn2]));
      expect(all).not.toContain(dockerConn);
    });

    describe('when the globalEnvironmentContext slice is missing from the store', () => {
      // e.g. a component rendered under a different Redux Provider (#24217)
      const stateWithoutSlice = { ui: {} } as any;

      it('selectSelectedEnvs returns an empty map', () => {
        expect(selectSelectedEnvs(stateWithoutSlice)).toEqual({});
      });

      it('selectSelectedEnvs returns a stable reference across calls', () => {
        expect(selectSelectedEnvs(stateWithoutSlice)).toBe(selectSelectedEnvs(stateWithoutSlice));
      });

      it('selectSelectedEnvs does not throw for an undefined state', () => {
        expect(() => selectSelectedEnvs(undefined)).not.toThrow();
      });

      it('selectIsEnvSelected returns false', () => {
        expect(selectIsEnvSelected(stateWithoutSlice, env1.id)).toBe(false);
      });

      it('selectIsConnectionSelected returns false', () => {
        expect(selectIsConnectionSelected(stateWithoutSlice, env1.id, k8sConn.id)).toBe(false);
      });

      it('selectSelectedConnections returns []', () => {
        expect(selectSelectedConnections(stateWithoutSlice, env1.id)).toEqual([]);
      });

      it('selectAllSelectedConnections returns []', () => {
        expect(selectAllSelectedConnections(stateWithoutSlice)).toEqual([]);
      });

      it('selectAllSelectedK8sConnections returns []', () => {
        expect(selectAllSelectedK8sConnections(stateWithoutSlice)).toEqual([]);
      });
    });
  });

  it('action types have the expected slice prefix', () => {
    expect(selectEnv({ environment: env1 }).type).toBe('globalEnvironmentContext/selectEnv');
    expect(unselectEnv({ envId: 'x' }).type).toBe('globalEnvironmentContext/unselectEnv');
    expect(selectConnection({ env: env1, connection: k8sConn }).type).toBe(
      'globalEnvironmentContext/selectConnection',
    );
    expect(unselectConnection({ envId: 'x', connectionId: 'y' }).type).toBe(
      'globalEnvironmentContext/unselectConnection',
    );
  });

  describe('defensive guards for nullish and malformed payloads', () => {
    const initial = globalEnvironmentContextReducer(undefined, { type: 'init' } as any);

    it('selectEnv ignores nullish, non-plain-object, and missing id payloads', () => {
      expect(globalEnvironmentContextReducer(initial, selectEnv(undefined as never))).toBe(initial);
      expect(globalEnvironmentContextReducer(initial, selectEnv(null as never))).toBe(initial);
      expect(globalEnvironmentContextReducer(initial, selectEnv([] as never))).toBe(initial);
      expect(
        globalEnvironmentContextReducer(initial, selectEnv({ environment: null } as never)),
      ).toBe(initial);
      expect(
        globalEnvironmentContextReducer(initial, selectEnv({ environment: {} } as never)),
      ).toBe(initial);
    });

    it('unselectEnv ignores nullish, non-plain-object, and missing envId payloads', () => {
      expect(globalEnvironmentContextReducer(initial, unselectEnv(undefined as never))).toBe(
        initial,
      );
      expect(globalEnvironmentContextReducer(initial, unselectEnv(null as never))).toBe(initial);
      expect(globalEnvironmentContextReducer(initial, unselectEnv({} as never))).toBe(initial);
      expect(globalEnvironmentContextReducer(initial, unselectEnv({ envId: '' } as never))).toBe(
        initial,
      );
    });

    it('selectConnection ignores nullish and malformed payloads', () => {
      expect(globalEnvironmentContextReducer(initial, selectConnection(undefined as never))).toBe(
        initial,
      );
      expect(globalEnvironmentContextReducer(initial, selectConnection(null as never))).toBe(
        initial,
      );
      expect(
        globalEnvironmentContextReducer(
          initial,
          selectConnection({ env: null, connection: k8sConn } as never),
        ),
      ).toBe(initial);
      expect(
        globalEnvironmentContextReducer(
          initial,
          selectConnection({ env: env1, connection: null } as never),
        ),
      ).toBe(initial);
    });

    it('unselectConnection ignores nullish and malformed payloads', () => {
      expect(globalEnvironmentContextReducer(initial, unselectConnection(undefined as never))).toBe(
        initial,
      );
      expect(globalEnvironmentContextReducer(initial, unselectConnection(null as never))).toBe(
        initial,
      );
      expect(globalEnvironmentContextReducer(initial, unselectConnection({} as never))).toBe(
        initial,
      );
      expect(
        globalEnvironmentContextReducer(initial, unselectConnection({ envId: env1.id } as never)),
      ).toBe(initial);
      expect(
        globalEnvironmentContextReducer(
          initial,
          unselectConnection({ connectionId: k8sConn.id } as never),
        ),
      ).toBe(initial);

      // Verify populated state with null entry is left untouched when connectionId is missing
      const stateWithNullEntry = {
        selectedEnvs: {
          [env1.id]: {
            ...env1,
            selectedConnections: [null as any, k8sConn],
          },
        },
      };
      const res = globalEnvironmentContextReducer(
        stateWithNullEntry as any,
        unselectConnection({ envId: env1.id } as never),
      );
      expect(res.selectedEnvs[env1.id].selectedConnections).toEqual([null, k8sConn]);
    });

    it('selectSelectedEnvs and selectors fall back safely when selectedEnvs is missing or malformed', () => {
      const stateWithoutEnvs = {
        globalEnvironmentContext: {},
      } as any;
      const stateWithNullEnvs = {
        globalEnvironmentContext: { selectedEnvs: null },
      } as any;
      expect(selectSelectedEnvs(stateWithoutEnvs)).toEqual({});
      expect(selectSelectedEnvs(stateWithNullEnvs)).toEqual({});
      expect(selectIsEnvSelected(stateWithoutEnvs, env1.id)).toBe(false);
      expect(selectIsEnvSelected(stateWithNullEnvs, env1.id)).toBe(false);
      expect(selectSelectedConnections(stateWithoutEnvs, env1.id)).toEqual([]);
      expect(selectSelectedConnections(stateWithNullEnvs, env1.id)).toEqual([]);
      expect(selectAllSelectedConnections(stateWithoutEnvs)).toEqual([]);
      expect(selectAllSelectedConnections(stateWithNullEnvs)).toEqual([]);
    });

    it('selectAllSelectedConnections handles environments with missing, null, or non-array selectedConnections', () => {
      const state = {
        globalEnvironmentContext: {
          selectedEnvs: {
            [env1.id]: { id: env1.id, name: 'Env Without Conns' },
            [env2.id]: {
              id: env2.id,
              name: 'Env Bad Conns',
              selectedConnections: 'not-array' as any,
            },
            'env-null': {
              id: 'env-null',
              name: 'Env Null Conns',
              selectedConnections: null as any,
            },
            'env-valid': {
              id: 'env-valid',
              name: 'Env Valid Conns',
              selectedConnections: [k8sConn],
            },
          },
        },
      } as any;
      expect(() => selectAllSelectedConnections(state)).not.toThrow();
      expect(selectAllSelectedConnections(state)).toEqual([k8sConn]);
    });

    it('toggleConnection thunk safely no-ops on nullish env or connection', () => {
      const dispatch = vi.fn();
      const getState = () => ({ globalEnvironmentContext: { selectedEnvs: {} } }) as any;
      toggleConnection(null, null)(dispatch, getState);
      toggleConnection(env1, null)(dispatch, getState);
      toggleConnection(null, k8sConn)(dispatch, getState);
      expect(dispatch).not.toHaveBeenCalled();
    });

    it('toggleEnvSelection thunk safely no-ops on nullish environment', () => {
      const dispatch = vi.fn();
      const getState = () => ({ globalEnvironmentContext: { selectedEnvs: {} } }) as any;
      toggleEnvSelection(null, [])(dispatch, getState);
      expect(dispatch).not.toHaveBeenCalled();
    });
  });
});
