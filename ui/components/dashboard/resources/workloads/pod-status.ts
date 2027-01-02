import { parseAttribute } from './parse-attribute';

type ContainerStatus = {
  name?: string;
  ready?: boolean;
  started?: boolean;
  state?: {
    running?: object;
    waiting?: { reason?: string };
    terminated?: { exitCode?: number; signal?: number; reason?: string };
  };
};

type PodCondition = { type?: string; status?: string; reason?: string };

type PodSummary = { ready: string; status: string };

const TERMINAL_PHASES = ['Succeeded', 'Failed'];

/** Returns the objects in a list that may be missing, null or malformed. */
const objectsIn = <T>(list: unknown): T[] =>
  Array.isArray(list) ? list.filter((item) => item && typeof item === 'object') : [];

const terminatedReason = ({
  reason,
  signal,
  exitCode = 0,
}: {
  reason?: string;
  signal?: number;
  exitCode?: number;
}): string => reason || (signal ? `Signal:${signal}` : `ExitCode:${exitCode}`);

/**
 * Returns the READY and STATUS values of `kubectl get pods`, or blank values when
 * the Pod's spec or status is missing or invalid.
 *
 * Follows printPod in kubernetes/pkg/printers/internalversion/printers.go. The phase
 * alone is not enough: it can be Running while a container is crash looping.
 */
export function getPodSummary(
  specAttribute?: string | null,
  statusAttribute?: string | null,
  deletionTimestamp?: string | null,
): PodSummary {
  const spec = parseAttribute(specAttribute);
  const status = parseAttribute(statusAttribute);
  if (!spec || !status) return { ready: '', status: '' };

  const conditions = objectsIn<PodCondition>(status.conditions);
  const isConditionTrue = (type: string) =>
    conditions.some((condition) => condition.type === type && condition.status === 'True');

  const initContainers = objectsIn<{ name?: string; restartPolicy?: string }>(spec.initContainers);
  const sidecars = new Set(
    initContainers
      .filter(({ restartPolicy }) => restartPolicy === 'Always')
      .map(({ name }) => name),
  );
  const total = objectsIn(spec.containers).length + sidecars.size;

  let readyCount = 0;
  let reason: string = status.reason || status.phase || '';
  if (conditions.some((c) => c.type === 'PodScheduled' && c.reason === 'SchedulingGated')) {
    reason = 'SchedulingGated';
  }

  let initializing = false;
  for (const [index, container] of objectsIn<ContainerStatus>(
    status.initContainerStatuses,
  ).entries()) {
    const { waiting, terminated } = container.state ?? {};
    if (terminated && !terminated.exitCode) continue;
    if (sidecars.has(container.name) && container.started) {
      if (container.ready) readyCount += 1;
      continue;
    }

    // This init container is the one blocking startup.
    if (terminated) {
      reason = `Init:${terminatedReason(terminated)}`;
    } else if (waiting?.reason && waiting.reason !== 'PodInitializing') {
      reason = `Init:${waiting.reason}`;
    } else {
      reason = `Init:${index}/${initContainers.length}`;
    }
    initializing = true;
    break;
  }

  if (!initializing || isConditionTrue('Initialized')) {
    let hasRunning = false;
    let errorReason = '';
    // Last to first, so the first container with a reason decides the status.
    for (const { state, ready } of objectsIn<ContainerStatus>(status.containerStatuses).reverse()) {
      if (state?.waiting?.reason) {
        reason = state.waiting.reason;
      } else if (state?.terminated) {
        reason = terminatedReason(state.terminated);
        if (state.terminated.exitCode) errorReason = reason;
      } else if (ready && state?.running) {
        hasRunning = true;
        readyCount += 1;
      }
    }

    // One completed container does not mean that the whole Pod completed.
    if (reason === 'Completed') {
      if (hasRunning && isConditionTrue('Ready')) reason = 'Running';
      else if (errorReason) reason = errorReason;
      else if (hasRunning) reason = 'NotReady';
    }
  }

  if (deletionTimestamp) {
    if (status.reason === 'NodeLost') reason = 'Unknown';
    else if (!TERMINAL_PHASES.includes(status.phase)) reason = 'Terminating';
  }

  return { ready: `${readyCount}/${total}`, status: reason };
}
