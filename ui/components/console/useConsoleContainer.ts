import { useState } from 'react';
import type { ConsoleTarget } from 'lib/console/protocol';

export function useConsoleContainer(
  connectionId: string,
  target: ConsoleTarget,
  containers: string[],
) {
  const { resource, namespace, name } = target;
  const container = target.container ?? '';
  const targetKey = JSON.stringify([connectionId, resource, namespace ?? '', name, container]);
  const [selection, setSelection] = useState<{ targetKey: string; container: string } | null>(null);
  const selected = selection?.targetKey === targetKey && containers.includes(selection.container);
  if (selection && !selected) setSelection(null);
  return [
    selected ? selection.container : container,
    (container: string) => setSelection({ targetKey, container }),
  ] as const;
}
