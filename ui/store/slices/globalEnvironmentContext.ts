// selectors

const selectIsConnectionSelected = (state, envId, connectionId) => {
  if (!selectIsEnvSelected(state, envId)) {
    return false;
  }

  return selectSelectedConnections(state, envId)
    .map((connection) => connection.id)
    .includes(connectionId);
};

// Shared fallback so selectors return a stable reference when the slice is missing
// (e.g. a component rendered under a different Redux store).
const EMPTY_SELECTED_ENVS = {};

const selectSelectedEnvs = (state) =>
  state?.globalEnvironmentContext?.selectedEnvs ?? EMPTY_SELECTED_ENVS;

const selectIsEnvSelected = (state, envId) =>
  Boolean(selectSelectedEnvs(state)[envId]);

const selectSelectedConnections = (state, envId) =>
  selectSelectedEnvs(state)[envId]?.selectedConnections || [];

const selectAllSelectedConnections = (state) => {
  const selectedEnvs = selectSelectedEnvs(state);

  return Object.values(selectedEnvs).reduce((acc, { selectedConnections }) => {
    return [...acc, ...(selectedConnections || [])];
  }, []);
};

const selectSelectedK8sConnections = (state, envId) =>
  selectSelectedConnections(state, envId).filter(
    (connection) => connection.kind === 'kubernetes'
  );

const selectAllSelectedK8sConnections = (state) =>
  selectAllSelectedConnections(state).filter(
    (connection) => connection.kind === 'kubernetes'
  );

export {
  selectIsConnectionSelected,
  selectIsEnvSelected,
  selectSelectedEnvs,
  selectSelectedConnections,
  selectAllSelectedConnections,
  selectAllSelectedK8sConnections,
  selectSelectedK8sConnections,
};