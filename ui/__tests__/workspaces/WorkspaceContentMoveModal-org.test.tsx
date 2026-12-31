import React from 'react';
import { render, waitFor } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { SistentThemeProvider, WorkspaceContentMoveModal } from '@sistent/sistent';

vi.mock('@/store', () => ({ store: { dispatch: vi.fn() } }));
vi.mock('../../store', () => ({ store: { dispatch: vi.fn() } }));
// The real module's import graph reaches JSX-in-.js icons, which the test
// transform cannot parse; the workspaces query only needs urlEncodeParams.
vi.mock('@/utils/utils', () => ({
  urlEncodeParams: (params: Record<string, unknown>) =>
    new URLSearchParams(
      Object.entries(params)
        .filter(([, v]) => v !== undefined && v !== null)
        .map(([k, v]) => [k, String(v)]),
    ).toString(),
}));

beforeAll(() => {
  process.env.RTK_MESHERY_ENDPOINT_PREFIX = 'http://localhost';
});

const okResponse = (body: unknown) => ({
  ok: true,
  status: 200,
  redirected: false,
  headers: new Headers({ 'content-type': 'application/json' }),
  url: '',
  text: () => Promise.resolve(JSON.stringify(body)),
  json: () => Promise.resolve(body),
  clone() {
    return this;
  },
});

// Renders Sistent's real WorkspaceContentMoveModal with the adapter Meshery
// passes it, so a change in the arguments the modal sends is caught here
// rather than by an empty workspace list in the UI.
describe('WorkspaceContentMoveModal with useGetWorkspacesForMoveModalQuery', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('lists the workspaces of the current organization', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({ workspaces: [], totalCount: 0 }));
    global.fetch = fetchMock as unknown as typeof fetch;

    const { api } = await import('@/rtk-query/index');
    const { useGetWorkspacesForMoveModalQuery } = await import('@/rtk-query/workspace');
    const store = configureStore({
      reducer: { [api.reducerPath]: api.reducer },
      middleware: (g) => g().concat(api.middleware),
    });
    const ModalContext = React.createContext<any>({
      setMultiSelectedContent: vi.fn(),
      multiSelectedContent: [],
      closeModal: vi.fn(),
    });

    render(
      <Provider store={store}>
        <SistentThemeProvider>
          <WorkspaceContentMoveModal
            workspaceContentMoveModal
            setWorkspaceContentMoveModal={vi.fn()}
            currentWorkspace={{ id: 'ws-1', name: 'current' }}
            type="design"
            selectedContent={{ id: 'd1', name: 'design one' }}
            refetch={vi.fn()}
            useGetWorkspacesQuery={useGetWorkspacesForMoveModalQuery}
            isCreateWorkspaceAllowed
            isMoveDesignAllowed
            isMoveViewAllowed
            assignDesignToWorkspace={vi.fn()}
            assignViewToWorkspace={vi.fn()}
            WorkspaceModalContext={ModalContext}
            notify={vi.fn()}
            router={{ push: vi.fn() }}
            currentOrgId="org-1"
          />
        </SistentThemeProvider>
      </Provider>,
    );

    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    const url = new URL((fetchMock.mock.calls[0][0] as Request).url);
    expect(url.pathname).toBe('/api/workspaces');
    expect(url.searchParams.get('orgId')).toBe('org-1');
  });
});
