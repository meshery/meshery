const toRestartCount = (value: unknown): number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : 0;

export function getPodRestarts(
  statusAttribute?: string | null,
  specAttribute?: string | null,
): number {
  const status = JSON.parse(statusAttribute ?? 'null');
  const apps: { restartCount?: unknown }[] = status?.containerStatuses ?? [];
  const appRestarts = apps.reduce(
    (sum, container) => sum + toRestartCount(container.restartCount),
    0,
  );
  const initStatuses = status?.initContainerStatuses ?? [];
  if (initStatuses.length === 0) return appRestarts;

  const initContainers: { name: string; restartPolicy?: string }[] =
    JSON.parse(specAttribute ?? 'null')?.initContainers ?? [];
  const sidecars = new Set(
    initContainers
      .filter((container) => container.restartPolicy === 'Always')
      .map((container) => container.name),
  );
  const initialized = status?.conditions?.some(
    (condition: { type: string; status: string }) =>
      condition.type === 'Initialized' && condition.status === 'True',
  );
  let initRestarts = 0;
  let sidecarRestarts = 0;
  for (const container of initStatuses) {
    const restarts = toRestartCount(container.restartCount);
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
