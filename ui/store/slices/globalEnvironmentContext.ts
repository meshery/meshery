import { createSlice, isPlainObject, type PayloadAction } from '@reduxjs/toolkit';

interface SelectEnvPayload {
  environment: { id: string; [key: string]: any };
  selectedConnections?: any[];
}

interface UnselectEnvPayload {
  envId: string;
}

interface SelectConnectionPayload {
  env: { id: string; [key: string]: any };
  connection: { id: string; [key: string]: any };
}

interface UnselectConnectionPayload {
  envId: string;
  connectionId: string;
}

export const globalEnvironmentContextSlice = createSlice({
  name: 'globalEnvironmentContext',
  initialState: {
    selectedEnvs: {
      // envId : {
      //   // selectedConnections : [connection]
      // }
    },
  },

  reducers: {
    selectEnv: (state, action: PayloadAction<SelectEnvPayload>) => {
      if (!isPlainObject(action.payload) || !action.payload.environment?.id) {
        return;
      }
      const { environment, selectedConnections = [] } = action.payload;
      state.selectedEnvs[environment.id] = {
        ...environment,
        selectedConnections: Array.isArray(selectedConnections) ? selectedConnections : [],
      };
    },
    unselectEnv: (state, action: PayloadAction<UnselectEnvPayload>) => {
      if (!isPlainObject(action.payload) || !action.payload.envId) {
        return;
      }
      const { envId } = action.payload;
      delete state.selectedEnvs[envId];
    },

    selectConnection: (state, action: PayloadAction<SelectConnectionPayload>) => {
      if (
        !isPlainObject(action.payload) ||
        !action.payload.env?.id ||
        !action.payload.connection?.id
      ) {
        return;
      }
      const { env, connection } = action.payload;
      const isEnvSelected = selectIsEnvSelected({ globalEnvironmentContext: state }, env.id);
      if (!isEnvSelected) {
        state.selectedEnvs[env.id] = {
          ...env,
          selectedConnections: [connection],
        };
        return;
      }
      if (!Array.isArray(state.selectedEnvs[env.id].selectedConnections)) {
        state.selectedEnvs[env.id].selectedConnections = [];
      }
      state.selectedEnvs[env.id].selectedConnections.push(connection);
    },

    unselectConnection: (state, action: PayloadAction<UnselectConnectionPayload>) => {
      if (!isPlainObject(action.payload) || !action.payload.envId || !action.payload.connectionId) {
        return;
      }
      const { envId, connectionId } = action.payload;
      const envEntry = state.selectedEnvs[envId];
      if (!envEntry || !Array.isArray(envEntry.selectedConnections)) {
        return;
      }
      envEntry.selectedConnections = envEntry.selectedConnections.filter(
        (connection) => connection?.id !== connectionId,
      );
    },
  },
});

export const { selectEnv, unselectEnv, selectConnection, unselectConnection } =
  globalEnvironmentContextSlice.actions;

export const toggleConnection = (env, connection) => (dispatch, getState) => {
  const envId = env?.id;
  const connectionId = connection?.id;
  if (!envId || !connectionId) {
    return;
  }
  const isSelected = selectIsConnectionSelected(getState(), envId, connection.id);
  if (isSelected) {
    dispatch(unselectConnection({ envId, connectionId }));
  } else {
    dispatch(selectConnection({ env, connection }));
  }
};

export const toggleEnvSelection = (environment, selectedConnections) => (dispatch, getState) => {
  const envId = environment?.id;
  if (!envId) {
    return;
  }
  const isSelected = selectIsEnvSelected(getState(), envId);
  if (isSelected) {
    dispatch(unselectEnv({ envId }));
    return;
  }
  dispatch(selectEnv({ environment, selectedConnections }));
};

export default globalEnvironmentContextSlice.reducer;

// selectors

const selectIsConnectionSelected = (state, envId, connectionId) => {
  if (!selectIsEnvSelected(state, envId)) {
    return false;
  }
  return selectSelectedConnections(state, envId)
    .map((connection) => connection?.id)
    .includes(connectionId);
};

// Shared fallback so selectors return a stable reference when the slice is missing
// (e.g. a component rendered under a different Redux store).
const EMPTY_SELECTED_ENVS = {};

const selectSelectedEnvs = (state) => {
  const envs = state?.globalEnvironmentContext?.selectedEnvs;
  return isPlainObject(envs) ? envs : EMPTY_SELECTED_ENVS;
};

const selectIsEnvSelected = (state, envId) => Boolean(selectSelectedEnvs(state)[envId]);

const selectSelectedConnections = (state, envId) => {
  const conns = selectSelectedEnvs(state)[envId]?.selectedConnections;
  return Array.isArray(conns) ? conns : [];
};

const selectAllSelectedConnections = (state) => {
  const selectedEnvs = selectSelectedEnvs(state);
  return Object.values(selectedEnvs).reduce((acc, env) => {
    const connections = Array.isArray(env?.selectedConnections) ? env.selectedConnections : [];
    return [...acc, ...connections];
  }, []);
};

const selectSelectedK8sConnections = (state, envId) =>
  selectSelectedConnections(state, envId).filter((connection) => connection?.kind === 'kubernetes');

const selectAllSelectedK8sConnections = (state) =>
  selectAllSelectedConnections(state).filter((connection) => connection?.kind === 'kubernetes');

export {
  selectIsConnectionSelected,
  selectIsEnvSelected,
  selectSelectedEnvs,
  selectSelectedConnections,
  selectAllSelectedConnections,
  selectAllSelectedK8sConnections,
  selectSelectedK8sConnections,
};
