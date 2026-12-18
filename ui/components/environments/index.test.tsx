import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

/**
 * Regression coverage for the "Create Environment succeeded" lie.
 *
 * An Org Admin whose create was rejected by the remote provider (HTTP 403) saw
 * a green "Environment created" toast and no environment. Two independent
 * defects produced that:
 *
 *   1. `.then(handleSuccess('...'))` - note the immediate call - evaluated
 *      handleSuccess while the callback was merely being constructed, so the
 *      success notification fired synchronously, before the request settled
 *      and regardless of the outcome.
 *   2. `handleError` was curried, `handleError(msg) => (error) => ...`, but
 *      every call site invoked it as `handleError(msg)`, producing a function
 *      that was thrown away. No failure ever reached the user.
 *
 * These tests pin both halves: success only on resolve, failure always on
 * reject, and the MeshKit metadata the server sends carried into the toast.
 */

// vi.mock factories are hoisted above these declarations, so the fixtures they
// close over must be hoisted too (vi.hoisted) or they are still in the temporal
// dead zone when a factory runs. Query results MUST also be referentially
// stable across renders: the component appends query results into state inside
// effects keyed on the query object identity, so a freshly-built object per
// render is an infinite render loop that exhausts the heap, not a test failure.
const {
  notify,
  getEnvironmentsQuery,
  getEnvironmentConnectionsQuery,
  createEnvironment,
  updateEnvironment,
  deleteEnvironment,
  showPrompt,
  canSpy,
  permissionOverrides,
  ENVIRONMENTS_QUERY_RESULT,
  CONNECTIONS_QUERY_RESULT,
  NOOP_MUTATION,
  UI_STATE,
} = vi.hoisted(() => {
  const overrides = new Map<string, boolean>();
  return {
    notify: vi.fn(),
    getEnvironmentsQuery: vi.fn(),
    getEnvironmentConnectionsQuery: vi.fn(),
    createEnvironment: vi.fn(),
    updateEnvironment: vi.fn(),
    deleteEnvironment: vi.fn(),
    showPrompt: vi.fn(),
    permissionOverrides: overrides,
    canSpy: vi.fn((key?: { id?: string }) => overrides.get(key?.id ?? '') ?? true),
    ENVIRONMENTS_QUERY_RESULT: {
      data: { environments: [], totalCount: 0 },
      currentData: { environments: [], totalCount: 0 },
      isLoading: false,
      isFetching: false,
      isError: false,
      error: undefined,
    },
    CONNECTIONS_QUERY_RESULT: {
      data: { connections: [], totalCount: 0 },
      currentData: undefined as any,
      isError: false,
      error: undefined,
    },
    NOOP_MUTATION: [vi.fn()],
    UI_STATE: { ui: { organization: { id: 'org-1' } }, isLoadingOrganization: false },
  };
});

vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('../../rtk-query/environments', () => ({
  useCreateEnvironmentMutation: () => [createEnvironment, { isLoading: false }],
  useUpdateEnvironmentMutation: () => [updateEnvironment, { isLoading: false }],
  useDeleteEnvironmentMutation: () => [deleteEnvironment],
  useGetEnvironmentsQuery: (args: unknown, options: unknown) => {
    getEnvironmentsQuery(args, options);
    return ENVIRONMENTS_QUERY_RESULT;
  },
  useGetEnvironmentConnectionsQuery: (args: unknown, options: unknown) => {
    getEnvironmentConnectionsQuery(args, options);
    const isSkipped = Boolean((options as any)?.skip);
    const resolvedCurrentData =
      CONNECTIONS_QUERY_RESULT.currentData !== undefined
        ? CONNECTIONS_QUERY_RESULT.currentData
        : isSkipped
          ? undefined
          : CONNECTIONS_QUERY_RESULT.data;
    return {
      data: CONNECTIONS_QUERY_RESULT.data,
      currentData: resolvedCurrentData,
      isError: CONNECTIONS_QUERY_RESULT.isError,
      error: CONNECTIONS_QUERY_RESULT.error,
    };
  },
  useAddConnectionToEnvironmentMutation: () => NOOP_MUTATION,
  useRemoveConnectionFromEnvironmentMutation: () => NOOP_MUTATION,
}));

vi.mock('../../rtk-query/user', () => ({
  useGetSelectedOrganization: () => ({
    selectedOrganization: UI_STATE.ui.organization,
    isLoading: UI_STATE.isLoadingOrganization,
  }),
}));

vi.mock('next/router', () => ({
  withRouter: (Component: React.ComponentType) => Component,
}));

vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));

vi.mock('@/utils/can', () => ({ default: () => true }));

vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: (_, prop) => ({ id: String(prop), function: 'fn' }) }),
}));

// The RJSF form is not under test; expose a button that submits the payload the
// real form would produce.
vi.mock('../shared/Modal/Modal', () => ({
  RJSFModalWrapper: ({
    handleSubmit,
    initialData,
    isSubmitting,
    submitDisabled,
    customValidate,
  }: any) => (
    <>
      <button
        data-testid="submit-environment"
        disabled={isSubmitting || submitDisabled}
        onClick={() => handleSubmit({ ...initialData, name: 'prod', description: 'production' })}
      >
        Save
      </button>
      <button
        data-testid="submit-whitespace-environment"
        disabled={isSubmitting || submitDisabled}
        onClick={() => handleSubmit({ ...initialData, name: '   ', description: 'blank' })}
      >
        Save Whitespace
      </button>
      <button
        data-testid="submit-padded-environment"
        disabled={isSubmitting || submitDisabled}
        onClick={() =>
          handleSubmit({ ...initialData, name: '  prod  ', description: 'production' })
        }
      >
        Save Padded
      </button>
      {customValidate && (
        <button
          data-testid="validate-whitespace-environment"
          onClick={() => {
            const addError = vi.fn();
            customValidate({ name: '   ' }, { name: { addError } });
            (window as any).__lastInlineNameErrors = addError.mock.calls.map((c) => c[0]);
          }}
        >
          Validate Whitespace
        </button>
      )}
    </>
  ),
}));

vi.mock('./environment-card', () => ({
  default: ({ onAssignConnection, onDelete, onEdit, onSelect, environmentDetails }: any) => {
    getEnvironmentConnectionsQuery(
      { environmentId: environmentDetails?.id },
      { skip: !environmentDetails?.id },
    );
    return (
      <div data-testid={`env-card-${environmentDetails?.id}`}>
        <button
          data-testid={`assign-btn-${environmentDetails?.id}`}
          onClick={(e) => onAssignConnection(e, environmentDetails)}
        >
          Assign
        </button>
        <button data-testid={`delete-btn-${environmentDetails?.id}`} onClick={onDelete}>
          Delete
        </button>
        <button data-testid={`edit-btn-${environmentDetails?.id}`} onClick={onEdit}>
          Edit
        </button>
        <input
          data-testid={`select-${environmentDetails?.id}`}
          type="checkbox"
          onChange={onSelect}
        />
      </div>
    );
  },
}));
vi.mock('./styles', () => ({
  CreateButtonWrapper: ({ children }: any) => <div>{children}</div>,
  BulkActionWrapper: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('@/assets/styles/general/tool.styles', () => ({
  ToolWrapper: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('../general/PromptComponent', () => ({
  default: React.forwardRef((_props, ref) => {
    React.useImperativeHandle(ref, () => ({ show: showPrompt }));
    return null;
  }),
}));
vi.mock('../lifecycle/general', () => ({ EmptyState: () => <div>empty</div> }));
vi.mock('../general/error-404/index', () => ({ default: () => <div>no access</div> }));
vi.mock('../../assets/icons/AddIconCircleBorder', () => ({ default: () => null }));
vi.mock('../../assets/icons/Environment', () => ({ default: () => null }));
vi.mock('../../assets/icons/Connection', () => ({ default: () => null }));

vi.mock('@sistent/sistent', () => ({
  // This suite exercises the create flow, not authorization: grant every
  // capability so the permission gates never mask the behaviour under test.
  useHasPermission: (key: any) => canSpy(key),
  Button: ({ children, onClick, ...rest }: any) => (
    <button onClick={onClick} {...rest}>
      {children}
    </button>
  ),
  ChevronLeftIcon: () => null,
  ChevronRightIcon: () => null,
  CircularProgress: (props: any) => (
    <span data-testid={props['data-testid'] || 'circular-progress'} />
  ),
  DeleteIcon: () => <span data-testid="bulk-delete-icon" />,
  ErrorBoundary: ({ children }: any) => <>{children}</>,
  Grid2: ({ children }: any) => <div>{children}</div>,
  Modal: ({ children, open }: any) => (open ? <div>{children}</div> : null),
  ModalBody: ({ children }: any) => <div>{children}</div>,
  ModalFooter: ({ children }: any) => <div>{children}</div>,
  NoSsr: ({ children }: any) => <>{children}</>,
  Pagination: ({ onChange }: any) => (
    <button data-testid="go-to-page-3" onClick={(e) => onChange(e, 3)}>
      page 3
    </button>
  ),
  PaginationItem: () => null,
  PrimaryActionButtons: ({ primaryButtonProps, secondaryButtonProps }: any) => (
    <>
      <button data-testid="save-connection-modal" {...primaryButtonProps}>
        Save
      </button>
      <button data-testid="cancel-connection-modal" onClick={secondaryButtonProps?.onClick}>
        Cancel
      </button>
    </>
  ),
  PROMPT_VARIANTS: { DANGER: 'danger' },
  SearchBar: ({ onSearch }: any) => (
    <button data-testid="search-prod" onClick={() => onSearch('prod')}>
      search
    </button>
  ),
  TransferList: ({
    assignableData,
    originalAssignedData,
    assignablePage,
    originalLeftCount,
    originalRightCount,
    assignedData,
  }: any) => (
    <div
      data-testid="mock-transfer-list"
      data-assignable-ids={(assignableData || []).map((c: any) => c.id).join(',')}
      data-assigned-ids={(originalAssignedData || []).map((c: any) => c.id).join(',')}
      data-original-left-count={originalLeftCount}
      data-original-right-count={originalRightCount}
      data-move-all-left-disabled={
        originalLeftCount !== undefined && (assignableData?.length ?? 0) < originalLeftCount
      }
      data-move-all-right-disabled={
        originalRightCount !== undefined && (originalAssignedData?.length ?? 0) < originalRightCount
      }
    >
      <button data-testid="paginate-assignable-btn" onClick={assignablePage}>
        Next Page
      </button>
      <button
        data-testid="assign-first-connection"
        onClick={() => assignedData([{ id: 'conn-1', name: 'Cluster A' }])}
      >
        Assign
      </button>
    </div>
  ),
  Typography: ({ children }: any) => <span>{children}</span>,
  createAndEditEnvironmentSchema: {},
  createAndEditEnvironmentUiSchema: {},
  useTheme: () => ({
    palette: {
      icon: { default: '#000', secondary: '#111' },
      background: { constant: { table: '#fff' } },
      text: { default: '#000' },
    },
  }),
}));

import Environments from './index';

const EVENT_ERROR = 'error';
const EVENT_SUCCESS = 'success';

// Shape the real chain produces for a provider-rejected create: `data` is the
// verbatim server envelope (camelCase, per server/models/httputil/httputil.go)
// and `meshkit` is what the @meshery/schemas baseQuery wrapper attaches -
// since v1.3.37 (meshery/schemas#1081) it carries the full envelope, reading
// the server's camelCase detail arrays with a snake_case fallback, so the
// probable cause and remediation list arrive populated.
// `utils/helpers/__tests__/meshkitErrorChain.test.ts` pins that transform
// against the real client; this fixture mirrors its output.
const REJECTED_CREATE = {
  status: 403,
  data: {
    error: 'Unable to create the environment',
    code: 'meshery-server-1448',
    severity: 'ALERT',
    probableCause: ['Your account does not have permission.'],
    suggestedRemediation: ['Ask an organization owner to grant the Environment role.'],
  },
  meshkit: {
    message: 'Unable to create the environment',
    code: 'meshery-server-1448',
    severity: 'ALERT',
    probableCause: ['Your account does not have permission.'],
    suggestedRemediation: ['Ask an organization owner to grant the Environment role.'],
  },
};

const openCreateModalAndSubmit = async () => {
  const user = userEvent.setup();
  render(<Environments />);
  await user.click(screen.getByText('Create'));
  await user.click(await screen.findByTestId('submit-environment'));
};

const notifiedEventTypes = () =>
  notify.mock.calls.map(([arg]) => arg?.event_type?.type ?? arg?.event_type);

beforeEach(() => {
  UI_STATE.ui.organization = { id: 'org-1' };
  UI_STATE.isLoadingOrganization = false;
  ENVIRONMENTS_QUERY_RESULT.data = { environments: [], totalCount: 0 };
  ENVIRONMENTS_QUERY_RESULT.currentData = ENVIRONMENTS_QUERY_RESULT.data;
  ENVIRONMENTS_QUERY_RESULT.isLoading = false;
  ENVIRONMENTS_QUERY_RESULT.isFetching = false;
  ENVIRONMENTS_QUERY_RESULT.isError = false;
  ENVIRONMENTS_QUERY_RESULT.error = undefined;
  NOOP_MUTATION[0].mockReset();
  NOOP_MUTATION[0].mockReturnValue({ unwrap: () => Promise.resolve() });
});

describe('Environments create flow notifications', () => {
  beforeEach(() => {
    permissionOverrides.clear();
    notify.mockReset();
    createEnvironment.mockReset();
    updateEnvironment.mockReset();
    deleteEnvironment.mockReset();
  });

  it('does not report success when the provider rejects the create', async () => {
    createEnvironment.mockReturnValue({ unwrap: () => Promise.reject(REJECTED_CREATE) });

    await openCreateModalAndSubmit();

    await waitFor(() => expect(notify).toHaveBeenCalled());

    const types = notifiedEventTypes();
    expect(types).toContain(EVENT_ERROR);
    expect(types).not.toContain(EVENT_SUCCESS);
  });

  it('carries the MeshKit code and remediation into the failure notification', async () => {
    createEnvironment.mockReturnValue({ unwrap: () => Promise.reject(REJECTED_CREATE) });

    await openCreateModalAndSubmit();

    await waitFor(() => expect(notify).toHaveBeenCalled());

    const [payload] = notify.mock.calls[0];
    expect(payload.message).toContain('Unable to create the environment');
    expect(payload.message).toContain('meshery-server-1448');
    expect(payload.message).toContain('Ask an organization owner to grant the Environment role.');
  });

  it('reports success only once the create actually resolves', async () => {
    createEnvironment.mockReturnValue({ unwrap: () => Promise.resolve({ id: 'env-1' }) });

    await openCreateModalAndSubmit();

    await waitFor(() => expect(notify).toHaveBeenCalled());

    const types = notifiedEventTypes();
    expect(types).toContain(EVENT_SUCCESS);
    expect(types).not.toContain(EVENT_ERROR);
    expect(notify.mock.calls[0][0].message).toBe('Environment "prod" created');
  });

  // Pins the #20854 root cause: the submit handler once read `organization`
  // off the form (always undefined) and sent an empty org, so the request
  // either failed or created nothing. The payload must carry a populated
  // `organizationId` in the canonical camelCase wire spelling.
  it('sends a populated organizationId in the create payload', async () => {
    createEnvironment.mockReturnValue({ unwrap: () => Promise.resolve({ id: 'env-1' }) });

    await openCreateModalAndSubmit();

    await waitFor(() => expect(createEnvironment).toHaveBeenCalled());

    expect(createEnvironment).toHaveBeenCalledWith({
      environmentPayload: expect.objectContaining({ organizationId: 'org-1' }),
    });
  });

  it('disables create submission while the selected organization is resolving', async () => {
    UI_STATE.isLoadingOrganization = true;
    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByText('Create'));

    expect(await screen.findByTestId('submit-environment')).toBeDisabled();
    expect(createEnvironment).not.toHaveBeenCalled();
  });
});

describe('Environments search paging', () => {
  const lastQueryArgs = () => getEnvironmentsQuery.mock.calls.at(-1)?.[0];

  it('goes back to the first page when the search changes', async () => {
    const originalData = ENVIRONMENTS_QUERY_RESULT.data;
    // Pagination only renders when the current page has environments.
    ENVIRONMENTS_QUERY_RESULT.data = {
      environments: [{ id: 'env-1', name: 'staging' }],
      totalCount: 40,
    } as any;
    ENVIRONMENTS_QUERY_RESULT.currentData = ENVIRONMENTS_QUERY_RESULT.data;
    try {
      const user = userEvent.setup();
      render(<Environments />);

      await user.click(screen.getByTestId('go-to-page-3'));
      // The pagination handler is debounced.
      await waitFor(() => expect(lastQueryArgs()).toMatchObject({ page: 2, search: '' }));

      await user.click(screen.getByTestId('search-prod'));
      await waitFor(() => expect(lastQueryArgs()).toMatchObject({ page: 0, search: 'prod' }));
    } finally {
      ENVIRONMENTS_QUERY_RESULT.data = originalData;
      ENVIRONMENTS_QUERY_RESULT.currentData = originalData;
    }
  });

  it('shows loading instead of an empty state while refetching query arguments', () => {
    ENVIRONMENTS_QUERY_RESULT.currentData = {
      environments: [{ id: 'env-1', name: 'staging' }],
      totalCount: 1,
    } as any;
    const { rerender } = render(<Environments />);

    expect(screen.getByTestId('env-card-env-1')).toBeInTheDocument();

    ENVIRONMENTS_QUERY_RESULT.currentData = undefined as any;
    ENVIRONMENTS_QUERY_RESULT.isFetching = true;
    rerender(<Environments />);

    expect(screen.getByTestId('environments-loading')).toBeInTheDocument();
    expect(screen.queryByText('empty')).not.toBeInTheDocument();
    expect(screen.queryByTestId('env-card-env-1')).not.toBeInTheDocument();
  });

  it('stops loading after an initial environments request fails', () => {
    ENVIRONMENTS_QUERY_RESULT.currentData = undefined as any;
    ENVIRONMENTS_QUERY_RESULT.isError = true;
    ENVIRONMENTS_QUERY_RESULT.error = { data: { message: 'request failed' } } as any;

    render(<Environments />);

    expect(screen.queryByTestId('environments-loading')).not.toBeInTheDocument();
    expect(screen.getByText('empty')).toBeInTheDocument();
  });

  it('does not remain loading when organization resolution settles without an organization', () => {
    UI_STATE.ui.organization = undefined as any;
    ENVIRONMENTS_QUERY_RESULT.currentData = undefined as any;

    render(<Environments />);

    expect(getEnvironmentsQuery).toHaveBeenCalledWith(
      expect.objectContaining({ orgId: undefined }),
      expect.objectContaining({ skip: true }),
    );
    expect(screen.queryByTestId('environments-loading')).not.toBeInTheDocument();
    expect(screen.getByText('empty')).toBeInTheDocument();
  });
});

describe('Environments permissions and wire query skipping', () => {
  beforeEach(() => {
    permissionOverrides.clear();
    canSpy.mockReset();
    canSpy.mockImplementation(
      (key?: { id?: string }) => permissionOverrides.get(key?.id ?? '') ?? true,
    );
    getEnvironmentsQuery.mockClear();
    getEnvironmentConnectionsQuery.mockClear();
  });

  it('skips useGetEnvironmentsQuery and renders 404 fallback when WorkspaceManagementViewEnvironment is denied', () => {
    permissionOverrides.set('WorkspaceManagementViewEnvironment', false);
    render(<Environments />);

    expect(screen.getByText('no access')).toBeInTheDocument();
    expect(getEnvironmentsQuery).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ skip: true }),
    );
    expect(getEnvironmentConnectionsQuery).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ skip: true }),
    );
  });

  it('runs useGetEnvironmentsQuery without skip when view permission and orgId are present', () => {
    render(<Environments />);

    expect(getEnvironmentsQuery).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ skip: false }),
    );
  });

  it('uses the selected organization on the first query render', () => {
    render(<Environments />);

    expect(getEnvironmentsQuery).toHaveBeenNthCalledWith(
      1,
      expect.objectContaining({ orgId: 'org-1' }),
      expect.objectContaining({ skip: false }),
    );
  });

  it('does not query until the server-selected organization is available', () => {
    UI_STATE.ui.organization = undefined as any;
    const { rerender } = render(<Environments />);

    expect(getEnvironmentsQuery).toHaveBeenCalledWith(
      expect.objectContaining({ orgId: undefined }),
      expect.objectContaining({ skip: true }),
    );
    getEnvironmentsQuery.mockClear();

    UI_STATE.ui.organization = { id: 'org-from-preference' };
    rerender(<Environments />);

    const queriedOrganizationIds = getEnvironmentsQuery.mock.calls.map(
      ([args]) => (args as any).orgId,
    );
    expect(queriedOrganizationIds.length).toBeGreaterThan(0);
    expect(queriedOrganizationIds.every((orgId) => orgId === 'org-from-preference')).toBe(true);
    expect(getEnvironmentsQuery.mock.calls.every(([, options]) => !(options as any).skip)).toBe(
      true,
    );
  });

  it('does not render or query stale environments while switching organizations', () => {
    ENVIRONMENTS_QUERY_RESULT.data = {
      environments: [{ id: 'env-org-1', name: 'Org 1 environment' }],
      totalCount: 1,
    } as any;
    ENVIRONMENTS_QUERY_RESULT.currentData = ENVIRONMENTS_QUERY_RESULT.data;
    const { rerender } = render(<Environments />);
    getEnvironmentsQuery.mockClear();
    getEnvironmentConnectionsQuery.mockClear();

    UI_STATE.ui.organization = { id: 'org-2' };
    ENVIRONMENTS_QUERY_RESULT.currentData = undefined as any;
    rerender(<Environments />);

    const queriedOrganizationIds = getEnvironmentsQuery.mock.calls.map(
      ([args]) => (args as any).orgId,
    );
    expect(queriedOrganizationIds.length).toBeGreaterThan(0);
    expect(queriedOrganizationIds.every((orgId) => orgId === 'org-2')).toBe(true);
    expect(screen.queryByTestId('env-card-env-org-1')).not.toBeInTheDocument();
    expect(getEnvironmentConnectionsQuery).not.toHaveBeenCalledWith(
      expect.objectContaining({ environmentId: 'env-org-1' }),
      expect.anything(),
    );
  });

  it('creates an environment in the organization selected while the dialog is open', async () => {
    createEnvironment.mockReturnValue({ unwrap: () => Promise.resolve({ id: 'env-1' }) });
    const user = userEvent.setup();
    const { rerender } = render(<Environments />);

    await user.click(screen.getByText('Create'));
    UI_STATE.ui.organization = { id: 'org-2' };
    rerender(<Environments />);
    await user.click(await screen.findByTestId('submit-environment'));

    await waitFor(() =>
      expect(createEnvironment).toHaveBeenCalledWith({
        environmentPayload: expect.objectContaining({ organizationId: 'org-2' }),
      }),
    );
  });
});

describe('Environment edit sessions', () => {
  const originalEnvData = ENVIRONMENTS_QUERY_RESULT.data;

  beforeEach(() => {
    ENVIRONMENTS_QUERY_RESULT.data = {
      environments: [{ id: 'env-1', name: 'production' }],
      totalCount: 1,
    } as any;
    ENVIRONMENTS_QUERY_RESULT.currentData = ENVIRONMENTS_QUERY_RESULT.data;
    updateEnvironment.mockReset();
  });

  afterEach(() => {
    ENVIRONMENTS_QUERY_RESULT.data = originalEnvData;
    ENVIRONMENTS_QUERY_RESULT.currentData = originalEnvData;
  });

  it('does not let an old update close a newer organization edit session', async () => {
    let resolveUpdate: () => void = () => {};
    updateEnvironment.mockReturnValue({
      unwrap: () =>
        new Promise<void>((resolve) => {
          resolveUpdate = resolve;
        }),
    });
    const user = userEvent.setup();
    const { rerender } = render(<Environments />);

    await user.click(screen.getByTestId('edit-btn-env-1'));
    await user.click(await screen.findByTestId('submit-environment'));
    expect(updateEnvironment).toHaveBeenCalledOnce();

    UI_STATE.ui.organization = { id: 'org-2' };
    ENVIRONMENTS_QUERY_RESULT.currentData = {
      environments: [{ id: 'env-2', name: 'staging' }],
      totalCount: 1,
    } as any;
    rerender(<Environments />);
    await user.click(screen.getByTestId('edit-btn-env-2'));
    expect(screen.getByTestId('submit-environment')).toBeInTheDocument();

    await act(async () => resolveUpdate());

    expect(screen.getByTestId('submit-environment')).toBeInTheDocument();
  });
});

describe('Environments destructive confirmation scope', () => {
  const environmentData = {
    environments: [{ id: 'env-org-1', name: 'Org 1 environment' }],
    totalCount: 1,
  } as any;

  beforeEach(() => {
    ENVIRONMENTS_QUERY_RESULT.data = environmentData;
    ENVIRONMENTS_QUERY_RESULT.currentData = environmentData;
    deleteEnvironment.mockReset();
    showPrompt.mockReset();
  });

  const switchOrganizationAwayAndBack = (rerender: (ui: React.ReactNode) => void) => {
    UI_STATE.ui.organization = { id: 'org-2' };
    ENVIRONMENTS_QUERY_RESULT.currentData = undefined as any;
    rerender(<Environments />);

    UI_STATE.ui.organization = { id: 'org-1' };
    ENVIRONMENTS_QUERY_RESULT.currentData = environmentData;
    rerender(<Environments />);
  };

  const deferConfirmation = () => {
    let resolveConfirmation: (value: string) => void = () => {};
    showPrompt.mockReturnValue(
      new Promise<string>((resolve) => {
        resolveConfirmation = resolve;
      }),
    );
    return (value: string) => act(async () => resolveConfirmation(value));
  };

  it('names the environment in the delete prompt without stray backticks', async () => {
    showPrompt.mockResolvedValue('CANCEL');
    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByTestId('delete-btn-env-org-1'));

    const { subtitle } = showPrompt.mock.calls[0][0];
    const { container } = render(<>{subtitle}</>);
    expect(container.textContent).toContain('Environment Name: Org 1 environment');
    expect(container.textContent).not.toContain('`');
  });

  it('does not run an individual delete after an organization round trip', async () => {
    const confirm = deferConfirmation();
    const user = userEvent.setup();
    const { rerender } = render(<Environments />);

    await user.click(screen.getByTestId('delete-btn-env-org-1'));
    expect(showPrompt).toHaveBeenCalledOnce();

    switchOrganizationAwayAndBack(rerender);
    await confirm('DELETE');

    expect(deleteEnvironment).not.toHaveBeenCalled();
  });

  it('invalidates a pending delete before passive organization cleanup runs', async () => {
    let resolveConfirmation: (value: string) => void = () => {};
    showPrompt.mockReturnValue(
      new Promise<string>((resolve) => {
        resolveConfirmation = resolve;
      }),
    );
    const user = userEvent.setup();
    const Harness = () => {
      const organizationId = UI_STATE.ui.organization.id;

      React.useLayoutEffect(() => {
        if (organizationId === 'org-2') resolveConfirmation('DELETE');
      }, [organizationId]);

      return <Environments />;
    };
    const { rerender } = render(<Harness />);

    await user.click(screen.getByTestId('delete-btn-env-org-1'));
    expect(showPrompt).toHaveBeenCalledOnce();

    UI_STATE.ui.organization = { id: 'org-2' };
    ENVIRONMENTS_QUERY_RESULT.currentData = undefined as any;
    rerender(<Harness />);

    await act(async () => Promise.resolve());
    expect(deleteEnvironment).not.toHaveBeenCalled();
  });

  it('does not run a bulk delete after an organization round trip', async () => {
    const confirm = deferConfirmation();
    const user = userEvent.setup();
    const { rerender } = render(<Environments />);

    await user.click(screen.getByTestId('select-env-org-1'));
    const bulkDeleteButton = screen.getByTestId('bulk-delete-icon').closest('button');
    expect(bulkDeleteButton).not.toBeNull();
    await user.click(bulkDeleteButton!);
    expect(showPrompt).toHaveBeenCalledOnce();

    switchOrganizationAwayAndBack(rerender);
    await confirm('DELETE');

    expect(deleteEnvironment).not.toHaveBeenCalled();
  });
});

describe('Environments connection assignment modal', () => {
  const originalEnvData = ENVIRONMENTS_QUERY_RESULT.data;
  const originalConnData = CONNECTIONS_QUERY_RESULT.data;

  beforeEach(() => {
    ENVIRONMENTS_QUERY_RESULT.data = {
      environments: [{ id: 'env-1', name: 'production' }],
      totalCount: 1,
    } as any;
    ENVIRONMENTS_QUERY_RESULT.currentData = ENVIRONMENTS_QUERY_RESULT.data;
    CONNECTIONS_QUERY_RESULT.data = {
      connections: [
        { id: 'conn-1', name: 'Cluster A' },
        { id: 'conn-2', name: 'Cluster B' },
      ],
      totalCount: 2,
    } as any;
  });

  afterEach(() => {
    ENVIRONMENTS_QUERY_RESULT.data = originalEnvData;
    ENVIRONMENTS_QUERY_RESULT.currentData = originalEnvData;
    CONNECTIONS_QUERY_RESULT.data = originalConnData;
    CONNECTIONS_QUERY_RESULT.currentData = undefined;
  });

  it('cleans up connection state on close and does not duplicate connections when reopening', async () => {
    const user = userEvent.setup();
    render(<Environments />);

    // Open connection modal
    await user.click(screen.getByTestId('assign-btn-env-1'));

    await waitFor(() => {
      expect(screen.getByTestId('mock-transfer-list')).toBeInTheDocument();
    });

    const transferList = screen.getByTestId('mock-transfer-list');
    expect(transferList.getAttribute('data-assignable-ids')).toBe('conn-1,conn-2');

    // Close connection modal
    await user.click(screen.getByTestId('cancel-connection-modal'));
    await waitFor(() => {
      expect(screen.queryByTestId('mock-transfer-list')).not.toBeInTheDocument();
    });

    // Reopen connection modal for the same environment
    await user.click(screen.getByTestId('assign-btn-env-1'));
    await waitFor(() => {
      expect(screen.getByTestId('mock-transfer-list')).toBeInTheDocument();
    });

    // Should still have exactly conn-1,conn-2 without duplicates
    const reopenedTransferList = screen.getByTestId('mock-transfer-list');
    expect(reopenedTransferList.getAttribute('data-assignable-ids')).toBe('conn-1,conn-2');
  });

  it('does not let an old save close a newer organization assignment session', async () => {
    let resolveAssignment: () => void = () => {};
    NOOP_MUTATION[0].mockReturnValue({
      unwrap: () =>
        new Promise<void>((resolve) => {
          resolveAssignment = resolve;
        }),
    });
    const user = userEvent.setup();
    const { rerender } = render(<Environments />);

    await user.click(screen.getByTestId('assign-btn-env-1'));
    await user.click(await screen.findByTestId('assign-first-connection'));
    await user.click(screen.getByTestId('save-connection-modal'));
    expect(NOOP_MUTATION[0]).toHaveBeenCalledOnce();

    UI_STATE.ui.organization = { id: 'org-2' };
    ENVIRONMENTS_QUERY_RESULT.currentData = {
      environments: [{ id: 'env-2', name: 'staging' }],
      totalCount: 1,
    } as any;
    CONNECTIONS_QUERY_RESULT.data = {
      connections: [{ id: 'conn-3', name: 'Cluster C' }],
      totalCount: 1,
    } as any;
    CONNECTIONS_QUERY_RESULT.currentData = undefined;
    rerender(<Environments />);
    await user.click(screen.getByTestId('assign-btn-env-2'));
    await waitFor(() => {
      expect(screen.getByTestId('mock-transfer-list')).toHaveAttribute(
        'data-assignable-ids',
        'conn-3',
      );
      expect(screen.getByTestId('mock-transfer-list')).toHaveAttribute(
        'data-assigned-ids',
        'conn-3',
      );
    });

    await act(async () => resolveAssignment());

    const currentTransferList = screen.getByTestId('mock-transfer-list');
    expect(currentTransferList).toHaveAttribute('data-assignable-ids', 'conn-3');
    expect(currentTransferList).toHaveAttribute('data-assigned-ids', 'conn-3');
  });

  it('deduplicates incoming connections with identical ids', async () => {
    CONNECTIONS_QUERY_RESULT.data = {
      connections: [
        { id: 'conn-1', name: 'Cluster A' },
        { id: 'conn-1', name: 'Cluster A Duplicate' },
        { id: 'conn-2', name: 'Cluster B' },
      ],
      totalCount: 3,
    } as any;

    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByTestId('assign-btn-env-1'));
    await waitFor(() => {
      expect(screen.getByTestId('mock-transfer-list')).toBeInTheDocument();
    });

    const transferList = screen.getByTestId('mock-transfer-list');
    expect(transferList.getAttribute('data-assignable-ids')).toBe('conn-1,conn-2');
  });

  it('resets pagination offsets back to 0 when modal is closed and reopened', async () => {
    // 50 total connections: 2 pages of 25 items each
    CONNECTIONS_QUERY_RESULT.data = {
      connections: [{ id: 'conn-1', name: 'Cluster A' }],
      totalCount: 50,
    } as any;

    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByTestId('assign-btn-env-1'));
    await waitFor(() => {
      expect(screen.getByTestId('mock-transfer-list')).toBeInTheDocument();
    });

    // Advance to next page (page 1)
    await user.click(screen.getByTestId('paginate-assignable-btn'));
    await waitFor(() => {
      expect(getEnvironmentConnectionsQuery).toHaveBeenCalledWith(
        expect.objectContaining({ page: 1 }),
        expect.anything(),
      );
    });

    // Close modal
    await user.click(screen.getByTestId('cancel-connection-modal'));
    await waitFor(() => {
      expect(screen.queryByTestId('mock-transfer-list')).not.toBeInTheDocument();
    });

    // Reopen modal: should query starting from page 0 again
    await user.click(screen.getByTestId('assign-btn-env-1'));
    await waitFor(() => {
      expect(screen.getByTestId('mock-transfer-list')).toBeInTheDocument();
    });

    const assignableCalls = getEnvironmentConnectionsQuery.mock.calls.filter(
      ([args, options]: [any, any]) => args?.filter === '{"assigned":false}' && !options?.skip,
    );
    expect(assignableCalls.length).toBeGreaterThan(0);
    const lastAssignableCall = assignableCalls.at(-1);
    expect(lastAssignableCall?.[0]).toMatchObject({ page: 0 });
  });

  it('enables move-all when deduplicated list is complete even if server totalCount includes duplicates', async () => {
    // 1 page of connections on server, but totalCount is 3 due to duplicate IDs:
    CONNECTIONS_QUERY_RESULT.data = {
      connections: [
        { id: 'conn-1', name: 'Cluster A' },
        { id: 'conn-1', name: 'Cluster A Duplicate' },
        { id: 'conn-2', name: 'Cluster B' },
      ],
      totalCount: 3,
    } as any;

    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByTestId('assign-btn-env-1'));
    await waitFor(() => {
      expect(screen.getByTestId('mock-transfer-list')).toBeInTheDocument();
    });

    const transferList = screen.getByTestId('mock-transfer-list');
    // Deduplicated list has 2 items:
    expect(transferList.getAttribute('data-assignable-ids')).toBe('conn-1,conn-2');
    // Once all pages are loaded (page 0 of 1), the count given to TransferList uses the deduplicated length:
    expect(transferList.getAttribute('data-original-left-count')).toBe('2');
    // Move-all is enabled because assignableData.length (2) is not less than originalLeftCount (2):
    expect(transferList.getAttribute('data-move-all-left-disabled')).toBe('false');
  });

  it('keeps move-all disabled while final-page request is pending or if it fails', async () => {
    CONNECTIONS_QUERY_RESULT.data = {
      connections: Array.from({ length: 25 }, (_, i) => ({
        id: `conn-${i}`,
        name: `Cluster ${i}`,
      })),
      totalCount: 50,
    } as any;

    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByTestId('assign-btn-env-1'));
    await waitFor(() => {
      expect(screen.getByTestId('mock-transfer-list')).toBeInTheDocument();
    });

    const transferList = screen.getByTestId('mock-transfer-list');
    expect(transferList.getAttribute('data-original-left-count')).toBe('50');
    expect(transferList.getAttribute('data-move-all-left-disabled')).toBe('true');

    // Simulate advance to page 1 while the response is pending (currentData is null/pending)
    CONNECTIONS_QUERY_RESULT.currentData = null;

    await user.click(screen.getByTestId('paginate-assignable-btn'));

    // Move-all must remain disabled because page 1 has not successfully accumulated
    expect(transferList.getAttribute('data-original-left-count')).toBe('50');
    expect(transferList.getAttribute('data-move-all-left-disabled')).toBe('true');
  });

  it('does not advance to subsequent page until current page response has accumulated', async () => {
    // 75 total connections: 3 pages of 25 items each
    CONNECTIONS_QUERY_RESULT.data = {
      connections: [{ id: 'conn-0', name: 'Cluster 0' }],
      totalCount: 75,
    } as any;

    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByTestId('assign-btn-env-1'));
    await waitFor(() => {
      expect(screen.getByTestId('mock-transfer-list')).toBeInTheDocument();
    });

    // Advance to page 1
    await user.click(screen.getByTestId('paginate-assignable-btn'));
    await waitFor(() => {
      expect(getEnvironmentConnectionsQuery).toHaveBeenCalledWith(
        expect.objectContaining({ page: 1 }),
        expect.anything(),
      );
    });

    // While page 1 has not accumulated yet, click paginate again
    await user.click(screen.getByTestId('paginate-assignable-btn'));

    // Should NOT have requested page 2 because page 1 has not accumulated
    expect(getEnvironmentConnectionsQuery).not.toHaveBeenCalledWith(
      expect.objectContaining({ page: 2 }),
      expect.anything(),
    );
  });

  it('marks empty page response as loaded so pagination and completion do not stall', async () => {
    CONNECTIONS_QUERY_RESULT.data = {
      connections: [{ id: 'conn-0', name: 'Cluster 0' }],
      totalCount: 50,
    } as any;

    const user = userEvent.setup();
    const { rerender } = render(<Environments />);

    await user.click(screen.getByTestId('assign-btn-env-1'));
    await waitFor(() => {
      expect(screen.getByTestId('mock-transfer-list')).toBeInTheDocument();
    });

    // Advance to page 1
    await user.click(screen.getByTestId('paginate-assignable-btn'));

    // Simulate page 1 returning an empty list
    CONNECTIONS_QUERY_RESULT.data = {
      connections: [],
      totalCount: 50,
    } as any;
    rerender(<Environments />);

    await waitFor(() => {
      const transferList = screen.getByTestId('mock-transfer-list');
      // Because page 1 was accumulated (even though empty), list is marked fully loaded
      expect(transferList.getAttribute('data-original-left-count')).toBe('1');
    });
  });
});

describe('Environment name whitespace validation', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    UI_STATE.ui = { organization: { id: 'org-1' } };
    UI_STATE.isLoadingOrganization = false;
    ENVIRONMENTS_QUERY_RESULT.data = { environments: [], totalCount: 0 };
    ENVIRONMENTS_QUERY_RESULT.currentData = { environments: [], totalCount: 0 };
  });

  it('rejects whitespace-only environment names on create without calling the API', async () => {
    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByRole('button', { name: /create/i }));
    await user.click(screen.getByTestId('submit-whitespace-environment'));

    expect(createEnvironment).not.toHaveBeenCalled();
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Environment name cannot be empty or contain only spaces',
      }),
    );
  });

  it('rejects whitespace-only environment names on edit without calling the API', async () => {
    ENVIRONMENTS_QUERY_RESULT.data = {
      environments: [{ id: 'env-1', name: 'Staging', description: '', organization_id: 'org-1' }],
      totalCount: 1,
    } as any;
    ENVIRONMENTS_QUERY_RESULT.currentData = ENVIRONMENTS_QUERY_RESULT.data;

    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByTestId('edit-btn-env-1'));
    await user.click(screen.getByTestId('submit-whitespace-environment'));

    expect(updateEnvironment).not.toHaveBeenCalled();
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Environment name cannot be empty or contain only spaces',
      }),
    );
  });

  it('attaches an inline validation error to the name field for whitespace-only input', async () => {
    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByRole('button', { name: /create/i }));
    await user.click(screen.getByTestId('validate-whitespace-environment'));

    expect((window as any).__lastInlineNameErrors).toEqual([
      'Environment name cannot be empty or contain only spaces',
    ]);
  });

  it('trims leading and trailing whitespace from valid environment names on create', async () => {
    createEnvironment.mockReturnValue({
      unwrap: () => Promise.resolve({ id: 'env-new' }),
    });

    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByRole('button', { name: /create/i }));
    await user.click(screen.getByTestId('submit-padded-environment'));

    expect(createEnvironment).toHaveBeenCalledWith({
      environmentPayload: expect.objectContaining({
        name: 'prod',
      }),
    });
  });

  it('trims leading and trailing whitespace from valid environment names on edit', async () => {
    ENVIRONMENTS_QUERY_RESULT.data = {
      environments: [{ id: 'env-1', name: 'Staging', description: '', organization_id: 'org-1' }],
      totalCount: 1,
    } as any;
    ENVIRONMENTS_QUERY_RESULT.currentData = ENVIRONMENTS_QUERY_RESULT.data;
    updateEnvironment.mockReturnValue({
      unwrap: () => Promise.resolve({ id: 'env-1' }),
    });

    const user = userEvent.setup();
    render(<Environments />);

    await user.click(screen.getByTestId('edit-btn-env-1'));
    await user.click(screen.getByTestId('submit-padded-environment'));

    expect(updateEnvironment).toHaveBeenCalledWith({
      environmentId: 'env-1',
      environmentPayload: expect.objectContaining({
        name: 'prod',
      }),
    });
  });
});
