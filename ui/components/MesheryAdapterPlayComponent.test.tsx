import React from 'react';
import { render, screen, act, fireEvent } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import MesheryAdapterPlayComponent from './MesheryAdapterPlayComponent';
import { EVENT_TYPES } from '../lib/event-types';

interface AddonRequest {
  variables: any;
  next: (res: any) => void;
  error: (err: unknown) => void;
  unsubscribe: ReturnType<typeof vi.fn>;
}

const addonRequests: AddonRequest[] = [];
const namespaceRequests: AddonRequest[] = [];
const notify = vi.hoisted(() => vi.fn());
const triggerPingAdapter = vi.hoisted(() => vi.fn());

let mockUi: any = {};

const baseK8sConfig = [
  { id: 'ctx-a', kubernetesServerId: 'cluster-a' },
  { id: 'ctx-b', kubernetesServerId: 'cluster-b' },
];

vi.mock('react-redux', () => ({
  useSelector: (selector: any) => selector({ ui: mockUi }),
}));

vi.mock('next/router', () => ({
  useRouter: () => ({ push: vi.fn(), query: {}, events: { on: vi.fn(), off: vi.fn() } }),
}));

vi.mock('@sistent/sistent', async () => {
  const actual: any = await vi.importActual('@sistent/sistent');
  return {
    ...actual,
    NoSsr: ({ children }: any) => <>{children}</>,
  };
});

vi.mock('@/graphql/queries/AddonsStatusQuery', () => ({
  default: (variables: any) => ({
    subscribe: (observer: any) => {
      const unsubscribe = vi.fn();
      addonRequests.push({ variables, next: observer.next, error: observer.error, unsubscribe });
      return { unsubscribe };
    },
  }),
}));

vi.mock('@/graphql/queries/NamespaceQuery', () => ({
  default: (variables: any) => ({
    subscribe: (observer: any) => {
      const unsubscribe = vi.fn();
      namespaceRequests.push({
        variables,
        next: observer.next,
        error: observer.error,
        unsubscribe,
      });
      return { unsubscribe };
    },
  }),
}));

vi.mock('../rtk-query/system', () => ({
  useAdapterOperationMutation: () => [vi.fn()],
  useLazyPingAdapterQuery: () => [triggerPingAdapter],
  useLazyGetSmiResultsQuery: () => [vi.fn()],
}));

vi.mock('../api/meshmodel', () => ({
  getModelByName: () => Promise.resolve({ models: [] }),
}));

vi.mock('../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));

vi.mock('./adapter-play-styled', () => {
  const Box = ({ children }: any) => <div>{children}</div>;
  return {
    AdapterChip: ({ children, label, onClick, 'data-cy': dataCy }: any) => (
      <button type="button" onClick={onClick} data-cy={dataCy}>
        {label}
        {children}
      </button>
    ),
    AdapterSmWrapper: Box,
    ChipNamespaceContainer: Box,
    InputWrapper: Box,
    PaneSection: Box,
  };
});

vi.mock('./MesheryResultDialog', () => ({ default: () => null }));
vi.mock('./general/ReactSelectWrapper', () => ({
  default: ({ label, options, value, onChange }: any) => (
    <div>
      <div data-testid={`select-${label}`}>{options.map((o: any) => o.value).join(',')}</div>
      <div data-testid={`select-${label}-value`}>{value?.value ?? ''}</div>
      {options.map((option: any) => (
        <button key={option.value} type="button" onClick={() => onChange(option)}>
          {`${label}-${option.value}`}
        </button>
      ))}
    </div>
  ),
}));
vi.mock('@/components/designs/lifecycle/DeployConfirmationModal', () => ({
  default: ({ open, handleClose }: any) =>
    open ? (
      <div data-testid="deploy-confirmation">
        <button type="button" onClick={handleClose}>
          Close confirmation
        </button>
      </div>
    ) : null,
}));
vi.mock('./adapter-play-yaml-dialog', () => ({ default: () => null }));
vi.mock('./adapter-play-smi-results', () => ({ default: () => null }));
vi.mock('./adapter-play-category-card', () => ({
  default: ({ cat, onMenuItemClick }: any) => (
    <button type="button" onClick={onMenuItemClick(cat, 'deploy', false)}>
      Open confirmation
    </button>
  ),
}));
vi.mock('./adapter-play-addon-switches', () => ({
  default: ({ addonSwitchGroup }: any) => (
    <div data-testid="addon-switches">{JSON.stringify(addonSwitchGroup)}</div>
  ),
}));

const adapter = { name: 'Istio', adapterLocation: 'meshery-istio:10000', ops: [] };

const addonsFor = (...names: string[]) => ({
  addonsState: names.map((name) => ({ name, owner: 'Istio' })),
});

describe('MesheryAdapterPlayComponent addon availability', () => {
  beforeEach(() => {
    addonRequests.length = 0;
    namespaceRequests.length = 0;
    notify.mockClear();
    mockUi = { k8sConfig: baseK8sConfig, selectedK8sContexts: ['ctx-a'] };
  });

  it('fetches addons for the selected cluster on mount', () => {
    render(<MesheryAdapterPlayComponent adapter={adapter} />);

    expect(addonRequests).toHaveLength(1);
    expect(addonRequests[0].variables).toEqual({
      type: 'ISTIO',
      k8sClusterIDs: ['cluster-a'],
    });
  });

  it('fetches addons again when the selected context changes', () => {
    const { rerender } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    mockUi = { ...mockUi, selectedK8sContexts: ['ctx-b'] };
    rerender(<MesheryAdapterPlayComponent adapter={adapter} />);

    expect(addonRequests).toHaveLength(2);
    expect(addonRequests[1].variables.k8sClusterIDs).toEqual(['cluster-b']);
  });

  it('cancels the earlier request so a late response cannot overwrite the new selection', () => {
    const { rerender } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    mockUi = { ...mockUi, selectedK8sContexts: ['ctx-b'] };
    rerender(<MesheryAdapterPlayComponent adapter={adapter} />);

    expect(addonRequests[0].unsubscribe).toHaveBeenCalledTimes(1);
    expect(addonRequests[1].unsubscribe).not.toHaveBeenCalled();
  });

  it('shows the addon state of the newly selected cluster', () => {
    const { rerender } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    act(() => addonRequests[0].next(addonsFor('prometheus')));
    expect(screen.getByTestId('addon-switches').textContent).toBe('{"prometheus-addon":true}');

    mockUi = { ...mockUi, selectedK8sContexts: ['ctx-b'] };
    rerender(<MesheryAdapterPlayComponent adapter={adapter} />);
    act(() => addonRequests[1].next(addonsFor('grafana')));

    expect(screen.getByTestId('addon-switches').textContent).toBe('{"grafana-addon":true}');
  });

  it('clears the previous switches while the new request is in flight', () => {
    const { rerender } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    act(() => addonRequests[0].next(addonsFor('prometheus')));
    expect(screen.getByTestId('addon-switches').textContent).toBe('{"prometheus-addon":true}');

    mockUi = { ...mockUi, selectedK8sContexts: ['ctx-b'] };
    rerender(<MesheryAdapterPlayComponent adapter={adapter} />);

    expect(screen.getByTestId('addon-switches').textContent).toBe('{}');
  });

  it('leaves the switches cleared when the new request fails', () => {
    const logSpy = vi.spyOn(console, 'log').mockImplementation(() => {});
    const { rerender } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    act(() => addonRequests[0].next(addonsFor('prometheus')));

    mockUi = { ...mockUi, selectedK8sContexts: ['ctx-b'] };
    rerender(<MesheryAdapterPlayComponent adapter={adapter} />);
    act(() => addonRequests[1].error(new Error('boom')));

    expect(screen.getByTestId('addon-switches').textContent).toBe('{}');
    expect(notify).toHaveBeenCalledWith({
      message: 'Could not fetch add-ons: boom',
      event_type: EVENT_TYPES.ERROR,
    });
    expect(logSpy).not.toHaveBeenCalled();
    logSpy.mockRestore();
  });

  it('does not fetch again when k8sConfig is replaced with the same clusters', () => {
    const { rerender } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    mockUi = { ...mockUi, k8sConfig: baseK8sConfig.map((cfg) => ({ ...cfg })) };
    rerender(<MesheryAdapterPlayComponent adapter={adapter} />);

    expect(addonRequests).toHaveLength(1);
  });

  it('fetches addons again when the adapter changes', () => {
    const { rerender } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    rerender(<MesheryAdapterPlayComponent adapter={{ ...adapter, name: 'Linkerd' }} />);

    expect(addonRequests).toHaveLength(2);
    expect(addonRequests[1].variables.type).toBe('ALL_MESH');
  });
});

describe('MesheryAdapterPlayComponent namespace subscription lifecycle', () => {
  beforeEach(() => {
    addonRequests.length = 0;
    namespaceRequests.length = 0;
    notify.mockClear();
    mockUi = { k8sConfig: baseK8sConfig, selectedK8sContexts: ['ctx-a'] };
  });

  it('subscribes once on mount and unsubscribes on unmount', () => {
    const { unmount } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    expect(namespaceRequests).toHaveLength(1);
    expect(namespaceRequests[0].variables).toEqual({ k8sClusterIDs: ['cluster-a'] });

    unmount();
    expect(namespaceRequests[0].unsubscribe).toHaveBeenCalledTimes(1);
  });

  it('unsubscribes the previous namespace request when the adapter changes', () => {
    const { rerender, unmount } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    rerender(<MesheryAdapterPlayComponent adapter={{ ...adapter, name: 'Linkerd' }} />);

    expect(namespaceRequests).toHaveLength(2);
    expect(namespaceRequests[0].unsubscribe).toHaveBeenCalledTimes(1);
    expect(namespaceRequests[1].unsubscribe).not.toHaveBeenCalled();

    unmount();
    expect(namespaceRequests[1].unsubscribe).toHaveBeenCalledTimes(1);
  });

  it('unsubscribes intermediate requests during rapid context switching', () => {
    const { rerender, unmount } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    mockUi = { ...mockUi, selectedK8sContexts: ['ctx-b'] };
    rerender(<MesheryAdapterPlayComponent adapter={adapter} />);

    mockUi = { ...mockUi, selectedK8sContexts: ['ctx-a', 'ctx-b'] };
    rerender(<MesheryAdapterPlayComponent adapter={adapter} />);

    expect(namespaceRequests).toHaveLength(3);
    expect(namespaceRequests[0].unsubscribe).toHaveBeenCalledTimes(1);
    expect(namespaceRequests[1].unsubscribe).toHaveBeenCalledTimes(1);
    expect(namespaceRequests[2].unsubscribe).not.toHaveBeenCalled();

    unmount();
    expect(namespaceRequests[2].unsubscribe).toHaveBeenCalledTimes(1);
  });

  it('does not resubscribe when k8sConfig is replaced with the same clusters', () => {
    const { rerender } = render(<MesheryAdapterPlayComponent adapter={adapter} />);

    mockUi = { ...mockUi, k8sConfig: baseK8sConfig.map((cfg) => ({ ...cfg })) };
    rerender(<MesheryAdapterPlayComponent adapter={adapter} />);

    expect(namespaceRequests).toHaveLength(1);
  });

  it.each([
    ['no context is selected', { k8sConfig: baseK8sConfig, selectedK8sContexts: [] }],
    ['the cluster list has not loaded', { k8sConfig: [], selectedK8sContexts: ['all'] }],
  ])('offers the default namespace without a request or error when %s', (_state, ui) => {
    mockUi = ui;
    render(<MesheryAdapterPlayComponent adapter={adapter} />);

    expect(namespaceRequests).toHaveLength(0);
    expect(notify).not.toHaveBeenCalled();
    expect(screen.getByTestId('select-Namespace').textContent).toBe('default');
  });

  it('drops the previous cluster namespaces when every context is deselected', () => {
    const { rerender } = render(<MesheryAdapterPlayComponent adapter={adapter} />);
    act(() => namespaceRequests[0].next({ namespaces: [{ namespace: 'team-a' }] }));
    expect(screen.getByTestId('select-Namespace').textContent).toBe('team-a');

    fireEvent.click(screen.getByRole('button', { name: 'Namespace-team-a' }));
    expect(screen.getByTestId('select-Namespace-value').textContent).toBe('team-a');

    mockUi = { ...mockUi, selectedK8sContexts: [] };
    rerender(<MesheryAdapterPlayComponent adapter={adapter} />);

    expect(namespaceRequests).toHaveLength(1);
    expect(namespaceRequests[0].unsubscribe).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('select-Namespace').textContent).toBe('default');
    expect(screen.getByTestId('select-Namespace-value').textContent).toBe('default');
    expect(notify).not.toHaveBeenCalled();
  });

  describe('with a pending confirmation', () => {
    const deployAdapter = {
      ...adapter,
      ops: [{ key: 'deploy', value: 'Deploy', category: 0 }],
    };

    const openConfirmationThenDeselectAll = () => {
      const view = render(<MesheryAdapterPlayComponent adapter={deployAdapter} />);
      act(() => namespaceRequests[0].next({ namespaces: [{ namespace: 'team-a' }] }));
      fireEvent.click(screen.getByRole('button', { name: 'Namespace-team-a' }));
      fireEvent.click(screen.getByRole('button', { name: 'Open confirmation' }));

      mockUi = { ...mockUi, selectedK8sContexts: [] };
      view.rerender(<MesheryAdapterPlayComponent adapter={deployAdapter} />);
      return view;
    };

    it('keeps the dialog and chosen namespace while the cluster selection is changed', () => {
      const { rerender } = openConfirmationThenDeselectAll();

      expect(screen.getByTestId('deploy-confirmation')).toBeTruthy();
      expect(screen.getByTestId('select-Namespace-value').textContent).toBe('team-a');

      mockUi = { ...mockUi, selectedK8sContexts: ['ctx-b'] };
      rerender(<MesheryAdapterPlayComponent adapter={deployAdapter} />);

      expect(screen.getByTestId('deploy-confirmation')).toBeTruthy();
      expect(screen.getByTestId('select-Namespace-value').textContent).toBe('team-a');
    });

    it('resets the namespace once the dialog is closed with no cluster selected', () => {
      openConfirmationThenDeselectAll();

      fireEvent.click(screen.getByRole('button', { name: 'Close confirmation' }));

      expect(screen.queryByTestId('deploy-confirmation')).toBeNull();
      expect(screen.getByTestId('select-Namespace-value').textContent).toBe('default');
    });
  });

  it('notifies when the namespace fetch fails', () => {
    const logSpy = vi.spyOn(console, 'log').mockImplementation(() => {});
    render(<MesheryAdapterPlayComponent adapter={adapter} />);

    act(() => namespaceRequests[0].error('namespace boom'));

    expect(notify).toHaveBeenCalledWith({
      message: 'Could not fetch namespaces: namespace boom',
      event_type: EVENT_TYPES.ERROR,
    });
    expect(logSpy).not.toHaveBeenCalled();
    logSpy.mockRestore();
  });
});

describe('MesheryAdapterPlayComponent adapter ping errors', () => {
  beforeEach(() => {
    addonRequests.length = 0;
    namespaceRequests.length = 0;
    notify.mockClear();
    triggerPingAdapter.mockReset();
    mockUi = { k8sConfig: baseK8sConfig, selectedK8sContexts: ['ctx-a'] };
  });

  it('surfaces formatted error message when adapter ping fails', async () => {
    triggerPingAdapter.mockReturnValue({
      unwrap: () => Promise.reject({ status: 500, data: 'unreachable' }),
    });

    render(<MesheryAdapterPlayComponent adapter={adapter} />);

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: adapter.adapterLocation }));
    });

    expect(triggerPingAdapter).toHaveBeenCalledWith(adapter.adapterLocation);
    expect(notify).toHaveBeenCalledWith({
      message: 'unreachable',
      event_type: EVENT_TYPES.ERROR,
    });
    const [{ message }] = notify.mock.calls[0];
    expect(message).not.toContain('Operation submission failed:');
    expect(message).not.toContain('[object Object]');
  });
});
