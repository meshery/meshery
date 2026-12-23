/**
 * Resolving the Kubernetes context id a `changeOperatorStatus` call needs.
 *
 * The mutation is keyed on the context id (`OperatorStatusInput.contextID`,
 * matched against `K8sContext.ID` server-side), not on the connection id.
 * The two are distinct ids: a connection's metadata carries the context
 * fields verbatim (it is unmarshalled into `K8sContext` server-side, where
 * `id` is `K8sContext.ID`), and some flows also record the context id under
 * an explicit `contextId`-style key. The connection id is only a fallback:
 * the server resolves a context by connection id when the context id is not
 * separately recorded (the Local provider hashes the context into the
 * connection id, so the fallback names the same context there).
 */

const CONTEXT_ID_METADATA_KEYS = [
  'contextId',
  'context_id',
  'k8sContextId',
  'k8s_context_id',
  // Connection metadata is a K8sContext document, so its `id` is the context id.
  'id',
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

/** Statuses the operator reaches once an install has taken effect. */
export const isOperatorDeployed = (status?: string | null): boolean => {
  const normalized = typeof status === 'string' ? status.trim().toUpperCase() : '';
  return (
    normalized === 'DEPLOYED' ||
    normalized === 'DEPLOYING' ||
    normalized === 'ENABLED' ||
    normalized === 'RUNNING' ||
    normalized === 'CONNECTED'
  );
};
