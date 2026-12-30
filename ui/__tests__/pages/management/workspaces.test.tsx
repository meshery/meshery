import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { Keys } from '@meshery/schemas/permissions';

const { useHasPermission, EMPTY_QUERY_RESULT, WORKSPACES_QUERY_RESULT, NOOP_MUTATION, UI_STATE } =
  vi.hoisted(() => ({
    useHasPermission: vi.fn(),
    EMPTY_QUERY_RESULT: { data: undefined, isLoading: false },
    WORKSPACES_QUERY_RESULT: { data: { workspaces: [], totalCount: 0 } },
    NOOP_MUTATION: [vi.fn(), { isLoading: false }],
    UI_STATE: { ui: { organization: { id: 'org-1' } } },
  }));

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  NoSsr: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  ErrorBoundary: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useHasPermission: (...args: unknown[]) => useHasPermission(...args),
}));

vi.mock('../../../components/general/MesheryPage', () => ({
  MesheryPage: ({ title, children }: { title: string; children: React.ReactNode }) => (
    <div data-testid="meshery-page" data-title={title}>
      {children}
    </div>
  ),
  PageContainer: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="page-container">{children}</div>
  ),
}));

vi.mock('../../../components/general/error-404/index', () => ({
  default: ({ permissionKey }: { permissionKey: { id: string } }) => (
    <div data-testid="default-error">{permissionKey?.id}</div>
  ),
}));

vi.mock('../../../rtk-query/workspace', () => ({
  useCreateWorkspaceMutation: () => NOOP_MUTATION,
  useUpdateWorkspaceMutation: () => NOOP_MUTATION,
  useDeleteWorkspaceMutation: () => NOOP_MUTATION,
  useGetWorkspacesQuery: () => WORKSPACES_QUERY_RESULT,
  useGetTeamsOfWorkspaceQuery: () => EMPTY_QUERY_RESULT,
  useGetEventsOfWorkspaceQuery: () => EMPTY_QUERY_RESULT,
  useAssignTeamToWorkspaceMutation: () => NOOP_MUTATION,
  useUnassignTeamFromWorkspaceMutation: () => NOOP_MUTATION,
}));

vi.mock('@/rtk-query/user', () => ({
  useGetUsersForOrgQuery: () => EMPTY_QUERY_RESULT,
  useRemoveUserFromTeamMutation: () => NOOP_MUTATION,
}));

vi.mock('react-redux', () => ({
  useSelector: (selector: (state: unknown) => unknown) => selector(UI_STATE),
}));

vi.mock('@/store/slices/mesheryUi', () => ({ default: (s = {}) => s, updateProgress: vi.fn() }));
vi.mock('@/utils/can', () => ({ default: () => true }));
vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
  useNotificationHandlers: () => ({
    handleSuccess: vi.fn(),
    handleError: vi.fn(),
    handleInfo: vi.fn(),
    notifyApiError: vi.fn(),
  }),
}));

vi.mock('@/utils/context/WorkspaceModalContextProvider', () => ({
  WorkspaceModalContext: React.createContext({
    createNewWorkspaceModalOpen: false,
    setCreateNewWorkspaceModalOpen: () => {},
  }),
}));

vi.mock('../../../components/workspaces/WorkspaceGridView', () => ({
  default: () => <div data-testid="workspace-grid-view" />,
}));

vi.mock('../../../components/workspaces/WorkspaceDataTable', () => ({
  default: () => <div data-testid="workspace-data-table" />,
}));

import { SistentThemeProvider } from '@sistent/sistent';
import WorkspacesPage from '../../../pages/management/workspaces';

describe('WorkspacesPage access gate', () => {
  beforeEach(() => {
    useHasPermission.mockReset();
  });

  it('renders DefaultError inside MesheryPage when View Workspace permission is denied', () => {
    useHasPermission.mockReturnValue(false);

    render(
      <SistentThemeProvider>
        <WorkspacesPage />
      </SistentThemeProvider>,
    );

    expect(useHasPermission).toHaveBeenCalledWith(Keys.WorkspaceManagementViewWorkspace);
    expect(screen.getByTestId('meshery-page')).toContainElement(
      screen.getByTestId('default-error'),
    );
    expect(screen.getByTestId('default-error')).toHaveTextContent(
      Keys.WorkspaceManagementViewWorkspace.id,
    );
    expect(screen.queryByTestId('workspace-data-table')).not.toBeInTheDocument();
  });

  it('renders workspace table when View Workspace permission is granted', () => {
    useHasPermission.mockReturnValue(true);

    render(
      <SistentThemeProvider>
        <WorkspacesPage />
      </SistentThemeProvider>,
    );

    expect(screen.getByText('No workspace available')).toBeInTheDocument();
    expect(screen.queryByTestId('default-error')).not.toBeInTheDocument();
  });
});
