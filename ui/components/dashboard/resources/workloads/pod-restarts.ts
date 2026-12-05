function parseAttribute(value?: string) {
  try {
    return JSON.parse(value ?? '{}');
  } catch {
    return {};
  }
}

function count(container: { restartCount?: number } | null) {
  const value = container?.restartCount;
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : 0;
}

export function getPodRestarts(statusAttribute?: string, specAttribute?: string): number {
  const status = parseAttribute(statusAttribute);
  const apps: Array<{ restartCount?: number } | null> = Array.isArray(status?.containerStatuses)
    ? status.containerStatuses
    : [];
  const appRestarts = apps.reduce((sum, container) => sum + count(container), 0);
  if (!Array.isArray(status?.initContainerStatuses)) return appRestarts;

  const initSpec = parseAttribute(specAttribute)?.initContainers;
  const sidecars = new Set(
    (Array.isArray(initSpec) ? initSpec : [])
      .filter((container) => container?.restartPolicy === 'Always' && container.name)
      .map((container) => container.name),
  );
  const initialized =
    Array.isArray(status.conditions) &&
    status.conditions.some(
      (condition: { type?: string; status?: string } | null) =>
        condition?.type === 'Initialized' && condition.status === 'True',
    );
  let initRestarts = 0;
  let sidecarRestarts = 0;
  for (const container of status.initContainerStatuses) {
    if (!container || typeof container !== 'object') continue;
    const restarts = count(container);
    initRestarts += restarts;
    const sidecar = sidecars.has(container.name);
    if (sidecar) sidecarRestarts += restarts;
    if (container.state?.terminated?.exitCode === 0 || (sidecar && container.started === true))
      continue;
    // Kubernetes' Pod printer stops at the first init container blocking startup.
    if (!initialized) return initRestarts;
    break;
  }
  return appRestarts + sidecarRestarts;
}
