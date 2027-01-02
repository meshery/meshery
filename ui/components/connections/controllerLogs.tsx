import React, { useState } from 'react';
import { ArticleIcon, IconButton, Tooltip } from '@sistent/sistent';
import { useLazyGetConsoleCapabilitiesQuery } from '@meshery/schemas/mesheryApi';
import { useConsole } from '@/components/console/ConsoleProvider';
import { CONSOLE_ERROR_CODES } from 'lib/console/errors';
import type { ConsoleTarget } from 'lib/console/protocol';
import { hasMeshkitError } from '@/utils/helpers/meshkitError';
import { CONTROLLER_STATES } from '@/utils/Enum';

/**
 * The Meshery controllers of a Kubernetes connection whose logs can be tailed
 * from the connection's detail view.
 */
export type MesheryController = 'operator' | 'meshsync' | 'broker';

interface ControllerWorkload {
  /** The console resource kind, as the console driver addresses it. */
  resource: string;
  namespace: string;
  /**
   * Names the workload has gone by, newest first. All but the broker have only
   * ever had one.
   */
  names: string[];
  /** Human name, for the button's label. */
  label: string;
}

/**
 * Where each controller runs. The namespace is the one the server deploys the
 * operator into (`controllersNamespace` in server/models/controllers_config_apply.go)
 * and the names are the ones meshkit's controller status probes look up, so a
 * controller this view shows as present is one these targets resolve.
 *
 * The broker is the one that moved: operator < 1.0.2 created a StatefulSet named
 * after the Broker CR (`meshery-broker`); operator >= 1.0.2 renders the upstream
 * NATS chart, which names it `meshery-nats`. meshkit (`natsResourceNames` in
 * models/controllers/meshery_broker.go) probes both, and so does this view.
 *
 * No container is pinned: the console driver picks the pod's default container,
 * and the panel lets the user switch among the rest.
 */
export const CONTROLLER_WORKLOADS: Record<MesheryController, ControllerWorkload> = {
  operator: {
    resource: 'deployment',
    namespace: 'meshery',
    names: ['meshery-operator'],
    label: 'Operator',
  },
  meshsync: {
    resource: 'deployment',
    namespace: 'meshery',
    names: ['meshery-meshsync'],
    label: 'MeshSync',
  },
  broker: {
    resource: 'statefulset',
    namespace: 'meshery',
    names: ['meshery-nats', 'meshery-broker'],
    label: 'Broker',
  },
};

/** The console targets a controller may be found at, in the order to try them. */
export const controllerTargetCandidates = (controller: MesheryController): ConsoleTarget[] => {
  const { resource, namespace, names } = CONTROLLER_WORKLOADS[controller];
  return names.map((name) => ({ resource, namespace, name }));
};

/**
 * States in which a controller's workload is known not to exist, so there are no
 * logs to read. Every other state, unhealthy ones included, offers the logs:
 * a crash-looping MeshSync or a broker that will not connect is precisely when
 * its logs are wanted.
 */
const ABSENT_STATES = new Set<string>([
  CONTROLLER_STATES.UNDEPLOYED,
  CONTROLLER_STATES.NOTDEPLOYED,
  CONTROLLER_STATES.DISABLED,
]);

export const isControllerAbsent = (state: unknown): boolean =>
  typeof state === 'string' && ABSENT_STATES.has(state.toUpperCase());

export const controllerHasLogs = (state: unknown): boolean =>
  typeof state === 'string' && state !== '' && !isControllerAbsent(state);

/** Whether a capabilities request failed because the target does not exist. */
export const isTargetNotFound = (error: unknown): boolean => {
  if (!error || typeof error !== 'object') return false;
  if (hasMeshkitError(error) && error.meshkit.code === CONSOLE_ERROR_CODES.targetNotFound) {
    return true;
  }
  return (error as { status?: unknown }).status === 404;
};

/**
 * Picks the candidate a controller actually runs as. Each candidate is probed in
 * turn and the search moves on only past one the cluster says does not exist:
 * any other answer (supported, unsupported, forbidden, unreachable) belongs to
 * that candidate, and the console panel will show it.
 *
 * When none exists the first (newest) candidate is returned anyway, so the panel
 * reports the server's not-found error rather than this view inventing one.
 */
export const resolveControllerTarget = async (
  candidates: ConsoleTarget[],
  probe: (target: ConsoleTarget) => Promise<{ error?: unknown }>,
): Promise<ConsoleTarget> => {
  if (candidates.length === 0) {
    throw new Error('resolveControllerTarget requires at least one candidate');
  }
  if (candidates.length === 1) return candidates[0];

  for (const candidate of candidates) {
    const { error } = await probe(candidate);
    if (!isTargetNotFound(error)) return candidate;
  }
  return candidates[0];
};

export interface ControllerLogsButtonProps {
  connectionId: string;
  controller: MesheryController;
}

/**
 * Opens a log console on one of a connection's Meshery controllers, in the
 * shared console panel, the same one a pod row's "View logs" opens. The panel
 * docks, floats and minimizes, so the tail keeps running while the user moves
 * on.
 */
export const ControllerLogsButton: React.FC<ControllerLogsButtonProps> = ({
  connectionId,
  controller,
}) => {
  const { openConsole } = useConsole();
  const [probeCapabilities] = useLazyGetConsoleCapabilitiesQuery();
  const [resolving, setResolving] = useState(false);
  const { label } = CONTROLLER_WORKLOADS[controller];

  const handleClick = async () => {
    setResolving(true);
    try {
      const target = await resolveControllerTarget(
        controllerTargetCandidates(controller),
        async (candidate) => {
          // A probe that rejects is still an answer about this candidate: hand it
          // on as an error so the panel opens and reports the real failure.
          try {
            const { error } = await probeCapabilities({ connectionId, ...candidate });
            return { error };
          } catch (error) {
            return { error };
          }
        },
      );
      openConsole({ connectionId, kind: 'logs', target });
    } finally {
      setResolving(false);
    }
  };

  const title = `View ${label} logs`;

  return (
    <Tooltip title={title}>
      <span>
        <IconButton size="small" aria-label={title} disabled={resolving} onClick={handleClick}>
          {/* sistent icons carry no fill; inherit the button's colour in either theme. */}
          <ArticleIcon width={18} height={18} fill="currentColor" />
        </IconButton>
      </span>
    </Tooltip>
  );
};

export default ControllerLogsButton;
