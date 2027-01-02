import { useState } from 'react';
import type { ConsoleKind, ConsoleTarget } from 'lib/console/protocol';

export interface ConsoleContainerProps {
  connectionId: string;
  target: ConsoleTarget;
  /** Containers the user may switch between; from the capabilities endpoint. */
  containers?: string[] | undefined;
  defaultContainer?: string | undefined;
  awaitingCapabilities?: boolean;
  active?: boolean;
}

export function useConsoleContainer(
  kind: ConsoleKind,
  {
    connectionId,
    target,
    containers = [],
    defaultContainer,
    awaitingCapabilities,
    active = true,
  }: ConsoleContainerProps,
) {
  const { resource, namespace, name } = target;
  const address = JSON.stringify([connectionId, resource, namespace ?? '', name]);
  const resourceKey = kind === 'terminal' && !active ? null : address;
  const targetKey = JSON.stringify([address, target.container ?? '']);
  const [selection, setSelection] = useState<{ targetKey: string; container: string } | null>(null);
  const selected =
    selection?.targetKey === targetKey &&
    (awaitingCapabilities || containers.includes(selection.container));
  if (selection && !selected) setSelection(null);
  const requested = selected ? selection.container : target.container || '';
  const pendingDefault = !requested && awaitingCapabilities;
  const resolvedDefault =
    defaultContainer || (kind === 'logs' && containers.length === 1 ? containers[0] : '');
  const next = {
    resourceKey,
    requested,
    container: requested || (!awaitingCapabilities && resolvedDefault) || '',
  };
  const [attachment, setAttachment] = useState(next);
  if (
    attachment.resourceKey !== resourceKey ||
    (!pendingDefault &&
      (attachment.requested !== requested ||
        (kind === 'logs' && attachment.container !== next.container)))
  ) {
    setAttachment(next);
  }
  return [
    attachment.container,
    (container: string) => setSelection({ targetKey, container }),
  ] as const;
}
