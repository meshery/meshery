type WorkloadAttributeRecord = Record<string, unknown>;

export function parseWorkloadAttribute(val: unknown): WorkloadAttributeRecord | null {
  if (typeof val === 'object' && val !== null && !Array.isArray(val)) {
    return val as WorkloadAttributeRecord;
  }

  if (typeof val !== 'string' || val.trim() === '') {
    return null;
  }

  try {
    const parsed = JSON.parse(val);
    if (typeof parsed === 'object' && parsed !== null && !Array.isArray(parsed)) {
      return parsed as WorkloadAttributeRecord;
    }
    return null;
  } catch {
    return null;
  }
}

export function hasObservedAttribute(
  parsed: WorkloadAttributeRecord | null,
): parsed is WorkloadAttributeRecord {
  return Boolean(parsed && Object.keys(parsed).length > 0);
}

function toFiniteReplicaCount(value: unknown): number | undefined {
  if (value === undefined || value === null) {
    return 0;
  }
  if (
    typeof value === 'boolean' ||
    typeof value === 'object' ||
    (typeof value === 'string' && value.trim() === '')
  ) {
    return undefined;
  }
  const count = typeof value === 'number' ? value : Number(value);
  return Number.isFinite(count) ? count : undefined;
}

export function formatWorkloadPods(val: unknown): string | undefined {
  const parsedStatus = parseWorkloadAttribute(val);
  if (!hasObservedAttribute(parsedStatus)) {
    return undefined;
  }

  const availableReplicas = toFiniteReplicaCount(parsedStatus.availableReplicas);
  const totalReplicas = toFiniteReplicaCount(parsedStatus.replicas);
  if (availableReplicas === undefined || totalReplicas === undefined) {
    return undefined;
  }

  return `${availableReplicas} / ${totalReplicas}`;
}

export function formatReplicaCount(val: unknown, field = 'replicas'): number | undefined {
  const parsed = parseWorkloadAttribute(val);
  if (!hasObservedAttribute(parsed)) {
    return undefined;
  }

  return toFiniteReplicaCount(parsed[field]);
}
