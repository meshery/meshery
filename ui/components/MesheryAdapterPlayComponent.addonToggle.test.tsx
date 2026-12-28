import React from 'react';
import { render, screen, act, fireEvent } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import MesheryAdapterPlayComponent from './MesheryAdapterPlayComponent';

const mocks = vi.hoisted(() => ({
  triggerAdapterOp: vi.fn(),
  addonObservers: [] as any[],
}));

const mockUi = {
  k8sConfig: [{ id: 'ctx-a', kubernetesServerId: 'cluster-a' }],
  selectedK8sContexts: ['ctx-a'],
};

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
  default: () => ({
    subscribe: (observer: any) => {
      mocks.addonObservers.push(observer);
      return { unsubscribe: vi.fn() };
    },
  }),
}));

vi.mock('@/graphql/queries/NamespaceQuery', () => ({
  default: () => ({ subscribe: () => ({ unsubscribe: vi.fn() }) }),
}));

vi.mock('../rtk-query/system', () => ({
  useAdapterOperationMutation: () => [mocks.triggerAdapterOp],
  useLazyPingAdapterQuery: () => [vi.fn()],
  useLazyGetSmiResultsQuery: () => [vi.fn()],
}));

vi.mock('../api/meshmodel', () => ({
  getModelByName: () => Promise.resolve({ models: [] }),
}));

vi.mock('../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));

vi.mock('./adapter-play-styled', () => {
  const Box = ({ children }: any) => <div>{children}</div>;
  return {
    AdapterChip: Box,
    AdapterSmWrapper: Box,
    ChipNamespaceContainer: Box,
    InputWrapper: Box,
    PaneSection: Box,
  };
});

vi.mock('./MesheryResultDialog', () => ({ default: () => null }));
vi.mock('./general/ReactSelectWrapper', () => ({ default: () => null }));
vi.mock('@/components/designs/lifecycle/DeployConfirmationModal', () => ({ default: () => null }));
vi.mock('./adapter-play-yaml-dialog', () => ({ default: () => null }));
vi.mock('./adapter-play-smi-results', () => ({ default: () => null }));
vi.mock('./adapter-play-category-card', () => ({ default: () => null }));

const adapter = {
  name: 'Istio',
  adapterLocation: 'meshery-istio:10000',
  ops: [{ key: 'prometheus-addon', value: 'Add-on:Prometheus', category: 2 }],
};

const renderWithAddon = (installed: boolean) => {
  render(<MesheryAdapterPlayComponent adapter={adapter} />);
  expect(mocks.addonObservers).toHaveLength(1);
  act(() =>
    mocks.addonObservers[0].next({
      addonsState: installed ? [{ name: 'prometheus', owner: 'Istio' }] : [],
    }),
  );
  return screen.getByLabelText('Prometheus') as HTMLInputElement;
};

const sentParams = () => {
  expect(mocks.triggerAdapterOp).toHaveBeenCalledTimes(1);
  return new URLSearchParams(mocks.triggerAdapterOp.mock.calls[0][0].body);
};

describe('MesheryAdapterPlayComponent addon switches', () => {
  beforeEach(() => {
    mocks.addonObservers.length = 0;
    mocks.triggerAdapterOp.mockReset();
    mocks.triggerAdapterOp.mockReturnValue({ unwrap: () => Promise.resolve({}) });
  });

  it.each([
    { action: 'installs', installed: false, deleteOp: '' },
    { action: 'uninstalls', installed: true, deleteOp: 'on' },
  ])(
    '$action the addon when the switch is toggled from installed=$installed',
    async ({ installed, deleteOp }) => {
      const toggle = renderWithAddon(installed);
      expect(toggle.checked).toBe(installed);

      await act(async () => {
        fireEvent.click(toggle);
      });

      const params = sentParams();
      expect(params.get('query')).toBe('prometheus-addon');
      expect(params.get('deleteOp')).toBe(deleteOp);
      expect(toggle.checked).toBe(!installed);
    },
  );

  it.each([{ installed: false }, { installed: true }])(
    'restores the switch when the request fails (installed=$installed)',
    async ({ installed }) => {
      mocks.triggerAdapterOp.mockReturnValue({
        unwrap: () => Promise.reject(new Error('boom')),
      });
      const toggle = renderWithAddon(installed);

      await act(async () => {
        fireEvent.click(toggle);
      });

      expect(toggle.checked).toBe(installed);
    },
  );
});
