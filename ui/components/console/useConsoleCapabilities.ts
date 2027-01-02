import { useMemo } from 'react';
import { nanoid } from '@reduxjs/toolkit';
import { skipToken } from '@reduxjs/toolkit/query';
import { useGetConsoleCapabilitiesQuery } from '@meshery/schemas/mesheryApi';
import type { ConsoleCapabilities, ConsoleTarget } from 'lib/console/protocol';

export function getLogContainers(capabilities: ConsoleCapabilities | undefined) {
  if (!capabilities) return undefined;
  if (!capabilities.logs) return [];
  const { containers, defaultContainer } = capabilities;
  return containers ?? (defaultContainer ? [defaultContainer] : []);
}

export function useConsoleCapabilities(
  connectionId: string,
  target: ConsoleTarget,
  active: boolean,
) {
  const { resource, name, namespace, container } = target ?? {};
  const lookup = useMemo(() => {
    if (!active || !connectionId || !resource || !name) return null;
    return { connectionId, resource, name, namespace, container, lookupId: nanoid() };
  }, [active, connectionId, resource, name, namespace, container]);
  return useGetConsoleCapabilitiesQuery(lookup ?? skipToken);
}
