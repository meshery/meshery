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

export function formatWorkloadPods(val: unknown): string | undefined {
  const parsedStatus = parseWorkloadAttribute(val);
  if (!hasObservedAttribute(parsedStatus)) {
    return undefined;
  }

  const availableReplicas = parsedStatus.availableReplicas ?? 0;
  const totalReplicas = parsedStatus.replicas ?? 0;
  return `${String(availableReplicas)} / ${String(totalReplicas)}`;
}

export function formatReplicaCount(val: unknown, field = 'replicas'): number | undefined {
  const parsed = parseWorkloadAttribute(val);
  if (!hasObservedAttribute(parsed)) {
    return undefined;
  }

  const value = parsed[field];
  if (value === undefined || value === null) {
    return 0;
  }

  return typeof value === 'number' ? value : Number(value);
}
