/**
 * Resolving the Kubernetes context id a `changeOperatorStatus` call needs.
 *
 * The mutation is keyed on the context id (`OperatorStatusInput.contextID`,
 * matched against `K8sContext.ID` server-side), not on the connection id.
 * The two are distinct ids: a connection's metadata carries the context
 * fields verbatim (it is unmarshalled into `K8sContext` server-side, where
 * `id` is `K8sContext.ID`), so the canonical `id` field is authoritative.
 * The `contextId`-style keys are only a fallback for rows whose metadata
 * records the context id without the canonical document. The connection id
 * is the last resort: the mutation resolver matches `K8sContext.ID` only,
 * so a connection-id submission is refused, not resolved to a context —
 * it exists only so the UI never fabricates a context id from nothing.
 *
 * Aliases must never win over the canonical `id`: the resolver installs
 * through the context named by `contextID` and acts on that context's
 * `ConnectionID`, so an alias naming another connection's context would
 * install on the wrong cluster while the dialog reports on this one. The
 * mutation input carries no connection id, so the server cannot verify
 * the submitted context belongs to the confirmed connection; that binding
 * is a backend follow-up, and the UI side of it is this ordering.
 */

const CONTEXT_ID_METADATA_KEYS = [
  // Connection metadata is a K8sContext document, so its `id` is the context id.
  'id',
  'contextId',
  'context_id',
  'k8sContextId',
  'k8s_context_id',
] as const;

type ConnectionLike =
  | {
      id?: unknown;
      metadata?: unknown;
    }
  | null
  | undefined;

const firstNonEmptyString = (values: unknown[]): string | undefined =>
  values.find((value): value is string => typeof value === 'string' && value.trim() !== '');

/**
 * The Kubernetes context id for `connection`, or the connection id itself
 * when the metadata records no context id. Returns `''` when neither is
 * available.
 */
export const resolveOperatorContextId = (connection: ConnectionLike): string => {
  if (!connection) return '';
  const metadata =
    connection.metadata && typeof connection.metadata === 'object'
      ? (connection.metadata as Record<string, unknown>)
      : {};
  return (
    firstNonEmptyString(CONTEXT_ID_METADATA_KEYS.map((key) => metadata[key])) ??
    firstNonEmptyString([connection.id]) ??
    ''
  );
};

/**
 * The identity a pending re-enable guard must be keyed on.
 *
 * The operator is cluster-scoped, but a context id is not a cluster id:
 * `K8sContextGenerateID` hashes cluster + auth + name, so two connections
 * to the same physical cluster can carry different context ids. Keying
 * the duplicate-install guard on the context id would then let a second
 * connection submit a second install while the first is still running.
 * The kube-system namespace UID (`kubernetesServerId`, written by
 * `SaveK8sContext`) identifies the physical cluster, so it wins when
 * present; otherwise fall back to the context id, then the connection id.
 */
export const resolveOperatorPendingKey = (connection: ConnectionLike): string => {
  if (!connection) return '';
  const metadata =
    connection.metadata && typeof connection.metadata === 'object'
      ? (connection.metadata as Record<string, unknown>)
      : {};
  return firstNonEmptyString([metadata.kubernetesServerId]) ?? resolveOperatorContextId(connection);
};

/**
 * Operator statuses that mean "the operator is not installed on the
 * cluster", as reported by the operator-status endpoint:
 *
 * - `UNDEPLOYED`: a user explicitly removed the operator; later attaches
 *   must not reinstall it.
 * - `NOTDEPLOYED`: the operator was never installed, or was not found.
 *
 * Anything else (deployed, deploying, running, connected, enabled) means
 * an install is already in flight or complete, and re-enabling would be a
 * no-op; `UNKNOWN`/`UNKOWN` means no observation was made, so the UI must
 * not assert the operator is absent either.
 */
export const isOperatorNotDeployed = (status?: string | null): boolean => {
  const normalized = typeof status === 'string' ? status.trim().toUpperCase() : '';
  return normalized === 'UNDEPLOYED' || normalized === 'NOTDEPLOYED';
};

/** True while an install is still in progress: not success, not absence. */
export const isOperatorDeploying = (status?: string | null): boolean => {
  const normalized = typeof status === 'string' ? status.trim().toUpperCase() : '';
  return normalized === 'DEPLOYING';
};

/**
 * Terminal statuses that prove an install has taken effect. `DEPLOYING`
 * is deliberately excluded: the install may yet fail, so polling must
 * continue through it and success may only be reported on one of these.
 */
export const isOperatorDeployed = (status?: string | null): boolean => {
  const normalized = typeof status === 'string' ? status.trim().toUpperCase() : '';
  return (
    normalized === 'DEPLOYED' ||
    normalized === 'ENABLED' ||
    normalized === 'RUNNING' ||
    normalized === 'CONNECTED'
  );
};
