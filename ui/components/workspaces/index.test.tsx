import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

/**
 * Regression coverage for silent workspace failures.
 *
 * `handleError` was curried - `handleError(action) => (error) => ...` - but
 * every call site invoked it as `handleError('some message')`, which merely
 * built a function and discarded it. No failed workspace create, update or
 * delete ever reached the user. The same defect in the environments component
 * additionally produced a false success toast (see ../environments/index.test.tsx).
 *
 * The contract pinned here: a rejected create emits an ERROR notification
 * carrying the server's MeshKit metadata, and never a SUCCESS one.
 */

// vi.mock factories are hoisted above these declarations, so the fixtures they
// close over must be hoisted too (vi.hoisted) or they are still in the temporal
// dead zone when a factory runs. Mocked hook results must also be referentially
// stable: the component keys effects and memos on these objects, so a fresh
// object per render is a render loop.
const {
  notify,
  createWorkspace,
  updateWorkspace,
  deleteWorkspace,
  workspaceForm,
  WORKSPACES_QUERY_RESULT,
  EMPTY_QUERY_RESULT,
  NOOP_MUTATION,
  UI_STATE,
  ColumnVisibilityControl,
} = vi.hoisted(() => ({
  notify: vi.fn(),
  createWorkspace: vi.fn(),
  updateWorkspace: vi.fn(),
  deleteWorkspace: vi.fn(),
  workspaceForm: { name: 'team-space' },
  WORKSPACES_QUERY_RESULT: { data: { workspaces: [], totalCount: 0 } },
  EMPTY_QUERY_RESULT: { data: undefined, isLoading: false },
  NOOP_MUTATION: [vi.fn()],
  UI_STATE: { ui: { organization: { id: 'org-1' } } },
  ColumnVisibilityControl: vi.fn<(props: any) => null>(() => null),
}));

vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
  useNotificationHandlers: () => ({
    handleSuccess: vi.fn(),
    handleError: vi.fn(),
    handleInfo: vi.fn(),
    notifyApiError: vi.fn(),
  }),
}));

vi.mock('../../rtk-query/workspace', () => ({
  useCreateWorkspaceMutation: () => [createWorkspace, { isLoading: false }],
  useUpdateWorkspaceMutation: () => [updateWorkspace, { isLoading: false }],
  useDeleteWorkspaceMutation: () => [deleteWorkspace],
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

vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/utils/can', () => ({ default: () => true }));
vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));

// The factory is hoisted above module scope, so it must not close over any
// top-level const - build the default value inline.
vi.mock('@/utils/context/WorkspaceModalContextProvider', () => ({
  WorkspaceModalContext: React.createContext({
    createNewWorkspaceModalOpen: false,
    setCreateNewWorkspaceModalOpen: () => {},
  }),
}));

vi.mock('../meshery-mesh-interface/PatternService/RJSFCustomComponents/CustomTextWidget', () => ({
  default: ({ value, onChange }: any) => (
    <input
      aria-label="Workspace name"
      value={value}
      onChange={(event) => onChange(event.target.value)}
    />
  ),
}));

vi.mock('../shared/Modal/Modal', () => ({
  RJSFModalWrapper: ({ handleSubmit, isSubmitting, customValidate, initialData, widgets }: any) => {
    const [name, setName] = React.useState(initialData?.name ?? workspaceForm.name);
    const [nameErrors, setNameErrors] = React.useState<string[]>([]);
    const NameWidget = widgets.WorkspaceNameWidget;

    return (
      <>
        <NameWidget
          id="workspace-name"
          label="Name"
          schema={{ type: 'string' }}
          value={name}
          onChange={setName}
          rawErrors={nameErrors}
        />
        <button
          data-testid="submit-workspace"
          disabled={isSubmitting}
          onClick={() => {
            const validationMessages: string[] = [];
            customValidate?.(
              { name },
              {
                name: {
                  addError: (message: string) => validationMessages.push(message),
                },
              },
            );
            if (name.length === 0) {
              validationMessages.push('Name is required.');
            }
            setNameErrors(validationMessages);
            if (validationMessages.length > 0) return;
            handleSubmit({ organizationId: 'org-1', name, description: 'shared' });
          }}
        >
          Save
        </button>
      </>
    );
  },
}));

vi.mock('../general/PromptComponent', () => ({ default: React.forwardRef(() => null) }));
vi.mock('@/components/lifecycle/general', () => ({ EmptyState: () => <div>empty</div> }));
vi.mock('@/components/general/ViewSwitch', () => ({
  default: ({ changeView }: any) => (
    <button data-testid="grid-view" onClick={() => changeView('grid')}>
      grid
    </button>
  ),
}));
vi.mock('./WorkspaceGridView', () => ({
  default: ({ page, setPage }: any) => (
    <div>
      <span data-testid="grid-page">{page}</span>
      <button data-testid="go-to-page-3" onClick={() => setPage(2)}>
        page 3
      </button>
    </div>
  ),
}));
vi.mock('./WorkspaceDataTable', () => ({
  default: ({ handleWorkspaceModalOpen }: any) => (
    <button
      data-testid="edit-workspace"
      onClick={() =>
        handleWorkspaceModalOpen({ stopPropagation: vi.fn() }, 'edit', {
          id: 'ws-1',
          name: 'original',
          description: 'shared',
          organizationId: 'org-1',
        })
      }
    >
      Edit workspace
    </button>
  ),
}));
vi.mock('./styles', () => ({ CreateButtonWrapper: ({ children }: any) => <div>{children}</div> }));
vi.mock('@/assets/styles/general/tool.styles', () => ({
  ToolWrapper: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('@/assets/icons/AddIconCircleBorder', () => ({ default: () => null }));
vi.mock('@/assets/icons/RightArrowIcon', () => ({ default: () => null }));
vi.mock('css/icons.styles', () => ({ iconMedium: {} }));

vi.mock('@sistent/sistent', () => ({
  // This suite exercises the create flow, not authorization: grant every
  // capability so the permission gates never mask the behaviour under test.
  useHasPermission: () => true,
  Box: ({ children }: any) => <div>{children}</div>,
  Breadcrumbs: ({ children }: any) => <nav>{children}</nav>,
  Button: ({ children, onClick, ...rest }: any) => (
    <button onClick={onClick} {...rest}>
      {children}
    </button>
  ),
  CustomColumnVisibilityControl: ColumnVisibilityControl,
  ErrorBoundary: ({ children }: any) => <>{children}</>,
  Modal: ({ children, open }: any) => (open ? <div>{children}</div> : null),
  ModalFooter: ({ children }: any) => <div>{children}</div>,
  NoSsr: ({ children }: any) => <>{children}</>,
  PROMPT_VARIANTS: { DANGER: 'danger' },
  Select: ({ children, ...rest }: any) => <select {...rest}>{children}</select>,
  SearchBar: ({ onSearch }: any) => (
    <button data-testid="search-prod" onClick={() => onSearch('prod')}>
      search
    </button>
  ),
  TeamsIcon: () => null,
  Typography: ({ children }: any) => <span>{children}</span>,
  WorkspaceIcon: () => null,
  WorkspaceRecentActivityModal: () => null,
  WorkspaceTeamsTable: () => null,
  createAndEditWorkspaceSchema: {},
  createAndEditWorkspaceUiSchema: {},
  editWorkspaceSchema: {},
  useTheme: () => ({
    palette: {
      icon: { default: '#000', secondary: '#111' },
      text: { default: '#000' },
      common: { white: '#fff' },
      background: { brand: { default: '#000' }, constant: { table: '#fff' } },
    },
  }),
  // `DefaultError` (rendered by the new permission guard) imports `styled`
  // from error-404/styles.tsx to build its `ErrorMain` wrapper. Emulate the
  // real styled-components-style API closely enough that a tag-name call
  // (`styled('main')`) or component call (`styled(SomeComponent)`) both
  // return a renderable element, ignoring the style function/object passed
  // to the second call.
  styled: (Component: any) => () => {
    if (typeof Component === 'string') {
      return ({ children, ...rest }: any) => <Component {...rest}>{children}</Component>;
    }
    return Component;
  },
}));

vi.mock('../general/error-404/index', () => ({
  default: ({ permissionKey }: any) => <div data-testid="default-error">{permissionKey}</div>,
}));

import Workspaces from './index';

const notifiedEventTypes = () =>
  notify.mock.calls.map(([arg]) => arg?.event_type?.type ?? arg?.event_type);

const openCreateModalAndSubmit = async () => {
  const user = userEvent.setup();
  render(<Workspaces onSelectWorkspace={undefined} />);
  await user.click(screen.getByText('Create'));
  await user.click(await screen.findByTestId('submit-workspace'));
};

describe('Workspaces create flow notifications', () => {
  beforeEach(() => {
    notify.mockReset();
    createWorkspace.mockReset();
    updateWorkspace.mockReset();
    deleteWorkspace.mockReset();
    workspaceForm.name = 'team-space';
    WORKSPACES_QUERY_RESULT.data = { workspaces: [], totalCount: 0 };
  });

  it('surfaces the failure when the provider rejects the create', async () => {
    // `data` is the verbatim server envelope (camelCase, per
    // server/models/httputil/httputil.go); `meshkit` is what the
    // @meshery/schemas baseQuery wrapper attaches - since v1.3.37
    // (meshery/schemas#1081) it carries the full envelope, reading the
    // server's camelCase detail arrays with a snake_case fallback, so the
    // probable cause and remediation list arrive populated. The real
    // transform is pinned in
    // `utils/helpers/__tests__/meshkitErrorChain.test.ts`.
    createWorkspace.mockReturnValue({
      unwrap: () =>
        Promise.reject({
          status: 403,
          data: {
            error: 'Unable to create the workspace',
            code: 'meshery-server-1454',
            severity: 'ALERT',
            probableCause: ['Your account does not have permission to create workspaces.'],
            suggestedRemediation: ['Ask an organization owner to grant the Workspace role.'],
          },
          meshkit: {
            message: 'Unable to create the workspace',
            code: 'meshery-server-1454',
            severity: 'ALERT',
            probableCause: ['Your account does not have permission to create workspaces.'],
            suggestedRemediation: ['Ask an organization owner to grant the Workspace role.'],
          },
        }),
    });

    await openCreateModalAndSubmit();

    await waitFor(() => expect(notify).toHaveBeenCalled());

    const types = notifiedEventTypes();
    expect(types).toContain('error');
    expect(types).not.toContain('success');

    const [payload] = notify.mock.calls[0];
    expect(payload.message).toContain('Unable to create the workspace');
    expect(payload.message).toContain('meshery-server-1454');
    expect(payload.message).toContain('Ask an organization owner to grant the Workspace role.');
  });

  it('reports success only once the create actually resolves', async () => {
    createWorkspace.mockReturnValue({ unwrap: () => Promise.resolve({ id: 'ws-1' }) });

    await openCreateModalAndSubmit();

    await waitFor(() => expect(notify).toHaveBeenCalled());

    const types = notifiedEventTypes();
    expect(types).toContain('success');
    expect(types).not.toContain('error');
    expect(notify.mock.calls[0][0].message).toBe('Workspace "team-space" created');
    expect(createWorkspace).toHaveBeenCalledWith({
      workspacePayload: {
        name: 'team-space',
        description: 'shared',
        organization_id: 'org-1',
      },
    });
  });

  it('submits a valid create name unchanged', async () => {
    workspaceForm.name = '  team-space  ';
    createWorkspace.mockReturnValue({ unwrap: () => Promise.resolve({ id: 'ws-1' }) });

    await openCreateModalAndSubmit();

    await waitFor(() => expect(createWorkspace).toHaveBeenCalled());
    expect(createWorkspace).toHaveBeenCalledWith({
      workspacePayload: {
        name: '  team-space  ',
        description: 'shared',
        organization_id: 'org-1',
      },
    });
  });

  it.each([
    ['', 'Name is required.'],
    ['   ', 'Workspace name must contain at least one non-whitespace character.'],
    ['\t\t', 'Workspace name must contain at least one non-whitespace character.'],
    [' \t\n ', 'Workspace name must contain at least one non-whitespace character.'],
  ])('shows the create-name error and prevents submission for %j', async (name, errorText) => {
    const user = userEvent.setup();
    render(<Workspaces onSelectWorkspace={undefined} />);
    await user.click(screen.getByText('Create'));
    fireEvent.change(screen.getByLabelText('Workspace name'), { target: { value: name } });
    await user.click(await screen.findByTestId('submit-workspace'));

    expect(createWorkspace).not.toHaveBeenCalled();
    expect(screen.getByText(errorText)).toBeInTheDocument();
  });

  it.each(['   ', '\t\t', ' \t\n '])(
    'shows the edit-name error and prevents submission for whitespace-only name %j',
    async (name) => {
      const user = userEvent.setup();
      WORKSPACES_QUERY_RESULT.data = {
        workspaces: [{ id: 'ws-1', name: 'original' }],
        totalCount: 1,
      } as any;
      render(<Workspaces onSelectWorkspace={undefined} />);
      await user.click(screen.getByTestId('edit-workspace'));
      fireEvent.change(screen.getByLabelText('Workspace name'), { target: { value: name } });
      await user.click(await screen.findByTestId('submit-workspace'));

      expect(updateWorkspace).not.toHaveBeenCalled();
      expect(
        screen.getByText('Workspace name must contain at least one non-whitespace character.'),
      ).toBeInTheDocument();
    },
  );

  it('submits a valid edit name unchanged', async () => {
    updateWorkspace.mockReturnValue({ unwrap: () => Promise.resolve({ id: 'ws-1' }) });
    const user = userEvent.setup();
    WORKSPACES_QUERY_RESULT.data = {
      workspaces: [{ id: 'ws-1', name: 'original' }],
      totalCount: 1,
    } as any;
    render(<Workspaces onSelectWorkspace={undefined} />);
    await user.click(screen.getByTestId('edit-workspace'));
    fireEvent.change(screen.getByLabelText('Workspace name'), {
      target: { value: '  updated  ' },
    });
    await user.click(await screen.findByTestId('submit-workspace'));

    await waitFor(() => expect(updateWorkspace).toHaveBeenCalled());
    expect(updateWorkspace).toHaveBeenCalledWith({
      workspaceId: 'ws-1',
      workspacePayload: {
        name: '  updated  ',
        description: 'shared',
        organization_id: 'org-1',
      },
    });
  });

  // The create modal (its Save button) must survive a failed create so the
  // user keeps their typed input, and disappear only once the create resolves.
  // A deferred promise lets us observe the modal between submit and settlement.
  it('keeps the create modal open on failure and closes it only on success', async () => {
    let rejectCreate: (reason?: unknown) => void;
    createWorkspace.mockReturnValue({
      unwrap: () =>
        new Promise((_resolve, reject) => {
          rejectCreate = reject;
        }),
    });

    await openCreateModalAndSubmit();
    // Still pending: modal open.
    expect(screen.getByTestId('submit-workspace')).toBeInTheDocument();

    rejectCreate({ status: 403, data: { error: 'nope' }, meshkit: { message: 'nope' } });
    await waitFor(() => expect(notify).toHaveBeenCalled());
    // Rejected: modal must remain open.
    expect(screen.getByTestId('submit-workspace')).toBeInTheDocument();
    expect(notifiedEventTypes()).not.toContain('success');

    // A subsequent create that resolves must close the modal.
    createWorkspace.mockReturnValue({ unwrap: () => Promise.resolve({ id: 'ws-1' }) });
    await userEvent.setup().click(screen.getByTestId('submit-workspace'));
    await waitFor(() => expect(screen.queryByTestId('submit-workspace')).not.toBeInTheDocument());
  });
});

describe('Workspaces search paging', () => {
  it('goes back to the first page of the grid when the search changes', async () => {
    const originalData = WORKSPACES_QUERY_RESULT.data;
    // The grid only renders when the current page has workspaces.
    WORKSPACES_QUERY_RESULT.data = {
      workspaces: [{ id: 'ws-1', name: 'team' }],
      totalCount: 40,
    } as any;
    try {
      const user = userEvent.setup();
      render(<Workspaces onSelectWorkspace={undefined} />);

      await user.click(screen.getByTestId('grid-view'));
      await user.click(await screen.findByTestId('go-to-page-3'));
      expect(screen.getByTestId('grid-page')).toHaveTextContent('2');

      await user.click(screen.getByTestId('search-prod'));
      expect(screen.getByTestId('grid-page')).toHaveTextContent('0');
    } finally {
      WORKSPACES_QUERY_RESULT.data = originalData;
    }
  });
});

describe('Workspaces column visibility menu', () => {
  it("toggles the table's camelCase column names", () => {
    render(<Workspaces onSelectWorkspace={undefined} />);
    const { columns } = ColumnVisibilityControl.mock.calls.at(-1)[0];
    // The keys the menu writes into columnVisibility must be the column names
    // WorkspaceDataTable declares (pinned in WorkspaceDataTable.test.tsx),
    // or toggling them changes nothing.
    expect(columns.map((c: any) => c.name)).toEqual([
      'id',
      'ownerEmail',
      'ownerId',
      'orgName',
      'name',
      'description',
      'owner',
      'teamCount',
      'designCount',
      'viewCount',
      'environmentCount',
      'environments',
      'createdAt',
      'updatedAt',
      'actions',
    ]);
  });
});
