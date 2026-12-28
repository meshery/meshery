import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const notify = vi.fn();
const dispatch = vi.fn();
const triggerGrafana = vi.fn();
const triggerPrometheus = vi.fn();

vi.mock('../useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('react-redux', () => ({
  useDispatch: () => dispatch,
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgressAction: (payload: unknown) => ({ type: 'ui/progress', payload }),
}));

vi.mock('@/rtk-query/telemetryGrafana', () => ({
  useLazyPingGrafanaConnectionQuery: () => [triggerGrafana],
}));

vi.mock('@/rtk-query/telemetryPrometheus', () => ({
  useLazyPingPrometheusConnectionQuery: () => [triggerPrometheus],
}));

import useGrafanaPingHook from '../useGrafanaPingHook';
import usePrometheusPingHook from '../usePrometheusPingHook';
import { EVENT_TYPES } from '../../../lib/event-types';

const notConnected = { data: { code: 'meshery-server-1548', error: 'connection is registered' } };

describe.each([
  ['Grafana', useGrafanaPingHook, triggerGrafana],
  ['Prometheus', usePrometheusPingHook, triggerPrometheus],
])('%s ping hook', (product, usePingHook, triggerPing) => {
  beforeEach(() => {
    notify.mockReset();
    dispatch.mockReset();
    triggerPing.mockReset();
  });

  it('shows Not connected with connect-first guidance for meshery-server-1548', async () => {
    triggerPing.mockReturnValue({ unwrap: () => Promise.reject(notConnected) });
    const { result } = renderHook(() => usePingHook());

    await act(async () => {
      await result.current('conn-1', 'staging');
    });

    expect(notify).toHaveBeenCalledWith({
      message: 'Not connected: staging',
      details: `Connect staging from Lifecycle → Connections, then retry.`,
      event_type: EVENT_TYPES.ERROR,
    });
    expect(notify.mock.calls[0][0].message).not.toContain('unable to reach');
  });
});
