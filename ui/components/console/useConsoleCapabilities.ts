import { useMemo } from 'react';
import { nanoid } from '@reduxjs/toolkit';
import { skipToken } from '@reduxjs/toolkit/query';
import { useGetConsoleCapabilitiesQuery } from '@meshery/schemas/mesheryApi';
import type { ConsoleTarget } from 'lib/console/protocol';

export function useConsoleCapabilities(
  connectionId: string,
  target: ConsoleTarget,
  active: boolean,
) {
  const { resource, name, namespace, container } = target ?? {};
  const lookup = useMemo(() => {
    if (!active || !connectionId || !resource || !name) return null;
    const address = { connectionId, resource, name, namespace, container };
    return container ? address : { ...address, defaultLookupId: nanoid() };
  }, [active, connectionId, resource, name, namespace, container]);
  return useGetConsoleCapabilitiesQuery(lookup ?? skipToken);
}
