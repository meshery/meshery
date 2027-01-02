import React from 'react';
import { act, render, waitFor } from '@testing-library/react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const {
  subscribeToControllersStatusMock,
  mockRouterPush,
  mockFetchOrgs,
  mockFetchUserKeys,
  mockFetchUserPref,
  mockFetchSystemSync,
  mockFetchKubernetesContexts,
  mockAbilityUpdate,
} = vi.hoisted(() => ({
  subscribeToControllersStatusMock: vi.fn(),
  mockRouterPush: vi.fn(),
  mockFetchOrgs: vi.fn(() => ({
    unwrap: () => Promise.resolve({ organizations: [{ id: 'org-1', name: 'Org 1' }] }),
  })),
  mockFetchUserKeys: vi.fn(() => ({ unwrap: () => Promise.resolve({ keys: [] }) })),
  mockFetchUserPref: vi.fn(() => ({ unwrap: () => Promise.resolve({}) })),
  mockFetchSystemSync: vi.fn(() => ({ unwrap: () => Promise.resolve(null) })),
  mockFetchKubernetesContexts: vi.fn(() => ({ unwrap: () => Promise.resolve({ contexts: [] }) })),
  mockAbilityUpdate: vi.fn(),
}));

vi.mock('lib/controllersStatusSubscription', () => ({
  subscribeToControllersStatus: subscribeToControllersStatusMock,
}));

vi.mock('next/router', () => ({
  default: { push: mockRouterPush },
}));

vi.mock('@sistent/sistent', () => ({
  CheckCircleIcon: () => null,
  ErrorIcon: () => null,
  InfoIcon: () => null,
  WarningIcon: () => null,
  PermissionProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  ErrorBoundary: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  EventBus: class MockEventBus {
    publish = vi.fn();
    subscribe = vi.fn();
  },
  MESHERY_EXTENSION_EVENT: { K8sContextsUpdated: 'K8sContextsUpdated' },
}));

vi.mock('@emotion/react', () => ({
  CacheProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('@emotion/cache', () => ({
  default: () => ({}),
}));

vi.mock('notistack', () => ({
  SnackbarProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('react-relay', () => ({
  RelayEnvironmentProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('next/head', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('../../components/layout/AppShell/AppComponents', () => ({
  Footer: () => null,
  KubernetesSubscription: () => null,
  NavigationBar: () => null,
}));

vi.mock('@/components/shared/DatePicker', () => ({
  AdapterMoment: function AdapterMoment() {},
  LocalizationProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('../../lib/sessionTimer', () => ({
  startSessionTimer: vi.fn(),
}));

vi.mock('../../components/layout/Header/Header', () => ({
  default: () => null,
}));

vi.mock('../../components/general/MesheryProgressBar', () => ({
  default: () => null,
}));

vi.mock('../../components/PageContext', () => ({
  default: () => ({}),
}));

vi.mock('../../rtk-query/system', () => ({
  useLazyGetSystemSyncQuery: () => [mockFetchSystemSync],
  useLazyGetKubernetesContextsQuery: () => [mockFetchKubernetesContexts],
}));

vi.mock('@/utils/hooks/useSyncCatalogContentPreference', () => ({
  useSyncCatalogContentPreference: vi.fn(),
}));

vi.mock('../../rtk-query', () => ({
  api: {
    endpoints: {
      getOrgs: { useLazyQuery: () => [mockFetchOrgs] },
      getUserKeys: { useLazyQuery: () => [mockFetchUserKeys] },
    },
  },
}));

vi.mock('@/components/console/ConsoleProvider', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('../../components/layout/AccessMesheryModal', () => ({
  default: () => null,
}));

vi.mock('../../lib/relayEnvironment', () => ({
  createRelayEnvironment: () => ({}),
}));

vi.mock('../../ui.config', () => ({
  default: { components: { navigator: true } },
}));

vi.mock('../../components/layout/NotificationCenter', () => ({
  NotificationCenterProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('../../api/meshmodel', () => ({
  getConnectionDefinitions: vi.fn(() => Promise.resolve({ connectionDefinitions: [] })),
  getMeshModelComponentByName: vi.fn(() => Promise.resolve({ components: [] })),
}));

vi.mock('../../utils/can', () => ({
  ability: { can: () => true, update: mockAbilityUpdate },
}));

vi.mock('@/utils/context/dynamicContext', () => ({
  DynamicComponentProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('@/theme/hooks', () => ({
  useThemePreference: () => ({ data: { mode: 'dark' } }),
}));

vi.mock('@/theme', () => ({
  CssBaseline: () => null,
  NoSsr: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SistentThemeProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('@/rtk-query/ability', () => ({
  LoadSessionGuard: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('@/rtk-query/user', async () => ({
  resolveSelectedOrganization: (
    await vi.importActual<typeof import('@/rtk-query/organizationSelection')>(
      '@/rtk-query/organizationSelection',
    )
  ).resolveSelectedOrganization,
  useGetLoggedInUserQuery: () => ({ data: null }),
  useGetSelectedOrganization: () => ({ selectedOrganization: null }),
  useLazyGetUserPrefQuery: () => [mockFetchUserPref],
}));

vi.mock('@/components/shared/ErrorBoundary/ErrorBoundary', () => ({
  default: () => null,
}));

vi.mock('../../components/layout/AppShell/App.styles', () => ({
  StyledAppContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  StyledMainContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  StyledContentWrapper: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  StyledRoot: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

vi.mock('@/theme/snackbar', () => ({
  ThemeResponsiveSnackbar: () => null,
}));

vi.mock('@/store/slices/adapter', () => ({
  updateAdaptersInfo: (payload: unknown) => ({ type: 'adapter/updateAdaptersInfo', payload }),
}));

vi.mock('@/store/slices/prefTest', () => ({
  updateLoadTestPref: (payload: unknown) => ({ type: 'prefTest/updateLoadTestPref', payload }),
}));

vi.mock('@/store/ProviderStoreWrapper', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('@/utils/context/WorkspaceModalContextProvider', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('@/utils/context/RegistryModalContextProvider', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('@/utils/context/ConnectionWizardContextProvider', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  ConnectionWizardHost: () => null,
}));

vi.mock('@/utils/context/CommandPaletteContextProvider', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  CommandPaletteHost: () => null,
}));

vi.mock('@/components/shared/LoadingState/DynamicFullscreenLoader', () => ({
  DynamicFullScreenLoader: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('../../store', () => ({
  store: { dispatch: vi.fn() },
}));

import mesheryUiReducer, {
  updateK8SConfig,
  updateProviderCapabilities,
} from '@/store/slices/mesheryUi';
import { resolveSelectedOrganization } from '@/rtk-query/user';
import { MesheryApp } from '../../pages/_app';

const CONNECTED_OPERATOR_CLUSTER = {
  id: 'ctx-1',
  connectionId: 'conn-1',
  meshsyncDeploymentMode: 'operator',
  connectionStatus: 'connected',
};

const DISCONNECTED_OPERATOR_CLUSTER = {
  ...CONNECTED_OPERATOR_CLUSTER,
  connectionStatus: 'disconnected',
};

function createTestStore() {
  return configureStore({
    reducer: {
      ui: mesheryUiReducer,
    },
  });
}

describe('MesheryApp controller-status SSE lifecycle', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    sessionStorage.clear();
  });

  it('logs user key and system sync fetch failures through console.error', async () => {
    const keyError = new Error('keys unavailable');
    const syncError = new Error('sync unavailable');
    mockFetchUserKeys.mockImplementationOnce(() => ({
      unwrap: () => Promise.reject(keyError),
    }));
    mockFetchSystemSync.mockImplementationOnce(() => ({
      unwrap: () => Promise.reject(syncError),
    }));
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {});

    const store = createTestStore();
    render(
      <Provider store={store}>
        <MesheryApp
          Component={() => <div data-testid="page" />}
          pageProps={{}}
          relayEnvironment={{}}
          emotionCache={{}}
        />
      </Provider>,
    );

    await waitFor(() => {
      expect(consoleError).toHaveBeenCalledWith('There was an error fetching user keys:', keyError);
      expect(consoleError).toHaveBeenCalledWith(
        `there was an error fetching user config data: ${syncError}`,
      );
    });

    consoleError.mockRestore();
  });

  it('logs organization fetch failures through console.error', async () => {
    const orgError = new Error('organizations unavailable');
    mockFetchOrgs.mockImplementationOnce(() => ({
      unwrap: () => Promise.reject(orgError),
    }));
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {});

    const store = createTestStore();
    render(
      <Provider store={store}>
        <MesheryApp
          Component={() => <div data-testid="page" />}
          pageProps={{}}
          relayEnvironment={{}}
          emotionCache={{}}
        />
      </Provider>,
    );

    await waitFor(() => {
      expect(consoleError).toHaveBeenCalledWith(
        'There was an error fetching available orgs:',
        orgError,
      );
    });

    consoleError.mockRestore();
  });

  it('disposes the active stream, resets controllerState, and ignores late frames when k8sConfig becomes empty', async () => {
    const dispose = vi.fn();
    let emitFrame: ((items: unknown[]) => void) | undefined;

    subscribeToControllersStatusMock.mockImplementation((_ids, onNext) => {
      emitFrame = onNext;
      return { dispose };
    });

    const store = createTestStore();
    render(
      <Provider store={store}>
        <MesheryApp
          Component={() => <div data-testid="page" />}
          pageProps={{}}
          relayEnvironment={{}}
          emotionCache={{}}
        />
      </Provider>,
    );

    expect(subscribeToControllersStatusMock).not.toHaveBeenCalled();

    act(() => {
      store.dispatch(updateK8SConfig({ k8sConfig: [CONNECTED_OPERATOR_CLUSTER] }));
    });

    await waitFor(() => {
      expect(subscribeToControllersStatusMock).toHaveBeenCalledTimes(1);
      expect(subscribeToControllersStatusMock).toHaveBeenCalledWith(
        ['conn-1'],
        expect.any(Function),
      );
    });

    const statusPayload = [
      { connectionId: 'conn-1', controller: 'OPERATOR', status: 'DEPLOYED', version: 'v1.0.0' },
    ];
    act(() => {
      emitFrame?.(statusPayload);
    });
    expect(store.getState().ui.controllerState).toEqual(statusPayload);

    act(() => {
      store.dispatch(updateK8SConfig({ k8sConfig: [] }));
    });

    await waitFor(() => {
      expect(dispose).toHaveBeenCalledTimes(1);
      expect(store.getState().ui.controllerState).toBeNull();
    });

    // A frame delivered after disposal must not repopulate controllerState.
    act(() => {
      emitFrame?.([
        { connectionId: 'conn-1', controller: 'OPERATOR', status: 'DEPLOYING', version: 'v1.0.1' },
      ]);
    });
    expect(store.getState().ui.controllerState).toBeNull();
  });

  it('disposes the active stream and resets controllerState when no eligible operator-mode connections remain', async () => {
    const dispose = vi.fn();
    let emitFrame: ((items: unknown[]) => void) | undefined;

    subscribeToControllersStatusMock.mockImplementation((_ids, onNext) => {
      emitFrame = onNext;
      return { dispose };
    });

    const store = createTestStore();
    render(
      <Provider store={store}>
        <MesheryApp
          Component={() => <div data-testid="page" />}
          pageProps={{}}
          relayEnvironment={{}}
          emotionCache={{}}
        />
      </Provider>,
    );

    act(() => {
      store.dispatch(updateK8SConfig({ k8sConfig: [CONNECTED_OPERATOR_CLUSTER] }));
    });

    await waitFor(() => {
      expect(subscribeToControllersStatusMock).toHaveBeenCalledTimes(1);
    });

    act(() => {
      emitFrame?.([
        { connectionId: 'conn-1', controller: 'OPERATOR', status: 'DEPLOYED', version: 'v1.0.0' },
      ]);
    });
    expect(store.getState().ui.controllerState).toHaveLength(1);

    act(() => {
      store.dispatch(updateK8SConfig({ k8sConfig: [DISCONNECTED_OPERATOR_CLUSTER] }));
    });

    await waitFor(() => {
      expect(dispose).toHaveBeenCalledTimes(1);
      expect(store.getState().ui.controllerState).toBeNull();
    });
  });

  it('does not reopen the SSE stream when providerCapabilities updates', async () => {
    const dispose = vi.fn();
    subscribeToControllersStatusMock.mockReturnValue({ dispose });

    const store = createTestStore();
    render(
      <Provider store={store}>
        <MesheryApp
          Component={() => <div data-testid="page" />}
          pageProps={{}}
          relayEnvironment={{}}
          emotionCache={{}}
        />
      </Provider>,
    );

    act(() => {
      store.dispatch(updateK8SConfig({ k8sConfig: [CONNECTED_OPERATOR_CLUSTER] }));
    });

    await waitFor(() => {
      expect(subscribeToControllersStatusMock).toHaveBeenCalledTimes(1);
    });

    act(() => {
      store.dispatch(
        updateProviderCapabilities({
          providerCapabilities: { providerName: 'Meshery', restrictedAccess: {} },
        }),
      );
    });

    await waitFor(() => {
      expect(store.getState().ui.providerCapabilities).toEqual({
        providerName: 'Meshery',
        restrictedAccess: {},
      });
    });

    expect(subscribeToControllersStatusMock).toHaveBeenCalledTimes(1);
    expect(dispose).not.toHaveBeenCalled();
  });

  it('does not dispose a stream opened while loadOrg is still resolving', async () => {
    let resolveOrgs: ((value: unknown) => void) | undefined;
    mockFetchOrgs.mockImplementationOnce(() => ({
      unwrap: () =>
        new Promise((resolve) => {
          resolveOrgs = resolve;
        }),
    }));

    const dispose = vi.fn();
    subscribeToControllersStatusMock.mockReturnValue({ dispose });

    const store = createTestStore();
    store.dispatch(updateK8SConfig({ k8sConfig: [CONNECTED_OPERATOR_CLUSTER] }));

    render(
      <Provider store={store}>
        <MesheryApp
          Component={() => <div data-testid="page" />}
          pageProps={{}}
          relayEnvironment={{}}
          emotionCache={{}}
        />
      </Provider>,
    );

    await waitFor(() => {
      expect(subscribeToControllersStatusMock).toHaveBeenCalledTimes(1);
    });

    await act(async () => {
      resolveOrgs?.({ organizations: [{ id: 'org-1', name: 'Org 1' }] });
    });

    expect(dispose).not.toHaveBeenCalled();
    expect(subscribeToControllersStatusMock).toHaveBeenCalledTimes(1);
  });

  it('hydrates the server-selected organization and keys when sessionStorage throws SecurityError', async () => {
    mockAbilityUpdate.mockClear();
    const originalDescriptor = Object.getOwnPropertyDescriptor(window, 'sessionStorage');
    const orgA = { id: 'org-a', name: 'Org A' };
    const orgB = { id: 'org-b', name: 'Org B' };
    const orgBKeys = [{ id: 'key-b', function: 'View' }];

    mockFetchOrgs.mockReturnValue({
      unwrap: () => Promise.resolve({ organizations: [orgA, orgB] }),
    });
    mockFetchUserPref.mockReturnValue({
      unwrap: () => Promise.resolve({ selectedOrganizationId: 'org-b' }),
    });
    mockFetchUserKeys.mockReturnValue({
      unwrap: () => Promise.resolve({ keys: orgBKeys }),
    });

    Object.defineProperty(window, 'sessionStorage', {
      configurable: true,
      get() {
        const err = new Error('Access denied');
        err.name = 'SecurityError';
        throw err;
      },
    });

    try {
      const store = createTestStore();
      render(
        <Provider store={store}>
          <MesheryApp
            Component={() => <div data-testid="page" />}
            pageProps={{}}
            relayEnvironment={{}}
            emotionCache={{}}
          />
        </Provider>,
      );

      await waitFor(() => {
        expect(store.getState().ui.organization).toEqual(orgB);
      });
      expect(mockFetchUserPref).toHaveBeenCalled();
      expect(mockFetchUserKeys).toHaveBeenCalledWith({ orgId: 'org-b' });
      expect(store.getState().ui.keys).toEqual(orgBKeys);
      expect(mockAbilityUpdate).toHaveBeenCalledWith([{ action: 'key-b', subject: 'view' }]);
    } finally {
      if (originalDescriptor) {
        Object.defineProperty(window, 'sessionStorage', originalDescriptor);
      }
    }
  });

  it('resolves legacy server organization preferences through the production resolver', () => {
    const orgA = { id: 'org-a', name: 'Org A' };
    const orgB = { id: 'org-b', name: 'Org B' };

    expect(
      resolveSelectedOrganization([orgA, orgB], { selectedOrganizationID: 'org-b' })
        .selectedOrganization,
    ).toEqual(orgB);
  });
});
