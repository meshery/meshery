import React from 'react';
import { render, renderHook, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

// Key-aware so a test can deny one capability at a time. A blanket boolean
// cannot tell a dropped gate from a cross-wired one.
const deniedPermissionIds = new Set<string>();
let capturedMultiSelectProps: any[] = [];
let capturedChipProps: any[] = [];
let capturedNameEditorProps: any[] = [];

vi.mock('@sistent/sistent', () => ({
  useHasPermission: (key: { id?: string }) => !deniedPermissionIds.has(key?.id ?? ''),
  Box: ({ children, id }: any) => <div id={id}>{children}</div>,
  IconButton: ({ children, 'aria-label': ariaLabel }: any) => (
    <button type="button" aria-label={ariaLabel}>
      {children}
    </button>
  ),
  TableCell: ({ children }: any) => <td>{children}</td>,
  InfoOutlinedIcon: () => <svg />,
  MoreVertIcon: () => <svg />,
  CustomTooltip: ({ children }: any) => <span>{children}</span>,
  getRelativeTime: () => 'a while ago',
  getFullFormattedTime: () => '2026-01-01',
  styled:
    () =>
    () =>
    ({ children }: any) => <div>{children}</div>,
}));

vi.mock('../../css/icons.styles', () => ({
  iconMedium: {},
  iconSmall: {},
}));

vi.mock('../general/multi-select-wrapper', () => ({
  // Surface props so permission-denied rendering and Environments UX
  // (placeholder / empty-state gating) are assertable.
  default: (props: any) => {
    capturedMultiSelectProps.push(props);
    return (
      <div data-testid="multi-select-wrapper" data-disabled={String(Boolean(props.disabled))} />
    );
  },
}));

vi.mock('./ConnectionStatusSelect', () => ({
  ConnectionStatusSelect: ({ disabled }: any) => (
    <div data-testid="connection-status-select" data-disabled={String(Boolean(disabled))} />
  ),
}));

vi.mock('./ConnectionChip', () => ({
  // Surface props so the per-kind ping wiring is assertable.
  TooltipWrappedConnectionChip: (props: any) => {
    capturedChipProps.push(props);
    return <div data-testid="connection-chip" />;
  },
}));

vi.mock('./ConnectionNameEditor', () => ({
  // Surface props so the rename wiring and its permission gate are assertable.
  ConnectionNameEditor: ({ children, ...props }: any) => {
    capturedNameEditorProps.push(props);
    return <div data-testid="connection-name-editor">{children}</div>;
  },
}));

vi.mock('../meshery-mesh-interface/PatternService/CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children }: any) => <div>{children}</div>,
}));

// Intentional: only the header icon matters here, so the real cells are not rendered in this file.
vi.mock('./common', () => ({
  SortableTableCell: ({ icon }: any) => <div>{icon}</div>,
  DefaultTableCell: ({ icon }: any) => <div>{icon}</div>,
}));

// `utils/utils` re-exports through `pages/_app`, which pulls the whole app in.
// Only the row-value reader is needed here.
vi.mock('../../utils/utils', () => ({
  getColumnValue: (rowData: unknown[], name: string, columns: Array<{ name: string }>) =>
    rowData[columns.findIndex((col) => col.name === name)],
}));

import { Keys } from '@meshery/schemas/permissions';
import { useConnectionColumns } from './ConnectionTable.columns';

const renderColumns = (overrides: Record<string, unknown> = {}) =>
  renderHook(() =>
    useConnectionColumns({
      url: 'https://docs.meshery.io',
      envUrl: 'https://docs.meshery.io/environments',
      environmentOptions: [{ label: 'dev', value: 'env-1' }],
      isEnvironmentsSuccess: true,
      updatingConnection: { current: false },
      handleDeleteConnection: vi.fn(),
      handleEnvironmentSelect: vi.fn(),
      handleStatusChange: vi.fn(),
      handleActionMenuOpen: vi.fn(),
      ping: vi.fn(),
      pingGrafana: vi.fn(),
      pingPrometheus: vi.fn(),
      pingMeshery: vi.fn(),
      transitionMapByKind: { kubernetes: ['connected'] },
      ...overrides,
    } as any),
  ).result.current;

/** Renders one column's body cell and reports its `disabled` state. */
const cellDisabledState = (
  columns: any[],
  columnName: string,
  value: unknown,
  testId: string,
): string | undefined => {
  const column = columns.find((col) => col.name === columnName);
  const { container, unmount } = render(
    <>{column.options.customBodyRender(value, { rowData: [] })}</>,
  );
  const state = container.querySelector<HTMLElement>(`[data-testid="${testId}"]`)?.dataset.disabled;
  unmount();
  return state;
};

const rowControlStates = () => {
  const columns = renderColumns();
  return {
    environments: cellDisabledState(columns, 'environments', [], 'multi-select-wrapper'),
    status: cellDisabledState(columns, 'status', 'connected', 'connection-status-select'),
  };
};

describe('useConnectionColumns permission gating', () => {
  beforeEach(() => {
    deniedPermissionIds.clear();
    capturedMultiSelectProps = [];
  });

  // The environment select and the status select are the table's only mutating
  // row affordances. Each is asserted in both directions and against its own
  // key, so a gate that is dropped, inverted, or cross-wired fails here.
  it('enables both row controls when their permissions are granted', () => {
    expect(rowControlStates()).toEqual({ environments: 'false', status: 'false' });
  });

  it('disables only the environment select when its permission is denied', () => {
    deniedPermissionIds.add(Keys.WorkspaceManagementAssignConnectionsToEnvironment.id);
    expect(rowControlStates()).toEqual({ environments: 'true', status: 'false' });
  });

  it('disables only the status select when its permission is denied', () => {
    deniedPermissionIds.add(Keys.LifecycleManagementChangeConnectionState.id);
    expect(rowControlStates()).toEqual({ environments: 'false', status: 'true' });
  });

  // A deleted connection has no valid transition, so it stays locked even for a
  // user who holds the state-change permission.
  it('keeps a deleted connection locked regardless of permission', () => {
    const columns = renderColumns();
    expect(cellDisabledState(columns, 'status', 'deleted', 'connection-status-select')).toBe(
      'true',
    );
  });
});

describe('useConnectionColumns Environments multi-select UX', () => {
  beforeEach(() => {
    deniedPermissionIds.clear();
    capturedMultiSelectProps = [];
  });

  it('uses the shortened placeholder and gates empty-state on trim', () => {
    const columns = renderColumns();
    const column = columns.find((col) => col.name === 'environments');
    render(<>{column.options.customBodyRender([], { rowData: [] })}</>);
    const props = capturedMultiSelectProps.at(-1);

    expect(props.placeholder).toBe('Select or create...');
    expect(props.noOptionsMessage({ inputValue: '' })).toBeNull();
    expect(props.noOptionsMessage({ inputValue: '   ' })).toBeNull();
    expect(props.noOptionsMessage({ inputValue: 'zzz' })).toBe(
      'No matching environments. Type to create a new one.',
    );
  });

  it('keeps create-and-assign guidance visible with and without assigned environments', () => {
    const columns = renderColumns();
    const column = columns.find((col) => col.name === 'environments');
    const idIndex = columns.findIndex((col) => col.name === 'id');
    const rowData = (id: string) => {
      const row: unknown[] = [];
      row[idIndex] = id;
      return row;
    };
    const cell = (value: unknown, id = 'conn-1') =>
      column.options.customBodyRender(value, { rowData: rowData(id), rowIndex: 0 });
    const { rerender } = render(<>{cell([], 'conn-1')}</>);

    const initialHint = screen.getByText('Type a name to create and assign an environment');
    expect(initialHint).toBeVisible();
    expect(initialHint.id).toBe('connection-environments-hint-conn-1');
    expect(capturedMultiSelectProps.at(-1)['aria-describedby']).toBe(initialHint.id);

    rerender(<>{cell([{ id: 'env-1', name: 'dev' }], 'conn-2')}</>);
    const assignedHint = screen.getByText('Type a name to create and assign an environment');
    expect(assignedHint).toBeVisible();
    expect(assignedHint.id).toBe('connection-environments-hint-conn-2');
    expect(capturedMultiSelectProps.at(-1)['aria-describedby']).toBe(assignedHint.id);
  });

  it('does not invite creation when assigning environments is denied', () => {
    deniedPermissionIds.add(Keys.WorkspaceManagementAssignConnectionsToEnvironment.id);
    const handleEnvironmentSelect = vi.fn();
    const columns = renderColumns({ handleEnvironmentSelect });
    const column = columns.find((col) => col.name === 'environments');
    render(<>{column.options.customBodyRender([], { rowData: [] })}</>);

    expect(screen.queryByText('Type a name to create and assign an environment')).toBeNull();
    const props = capturedMultiSelectProps.at(-1);
    expect(props.disabled).toBe(true);
    expect(props['aria-describedby']).toBeUndefined();
    props.onChange([{ label: 'dev', value: 'env-1' }], []);
    expect(handleEnvironmentSelect).not.toHaveBeenCalled();
  });

  it('allows existing selection but blocks creation without create permission', () => {
    deniedPermissionIds.add(Keys.WorkspaceManagementCreateEnvironment.id);
    const handleEnvironmentSelect = vi.fn();
    const columns = renderColumns({ handleEnvironmentSelect });
    const column = columns.find((col) => col.name === 'environments');
    render(<>{column.options.customBodyRender([], { rowData: [] })}</>);
    const props = capturedMultiSelectProps.at(-1);

    expect(screen.queryByText('Type a name to create and assign an environment')).toBeNull();
    expect(props.disabled).toBe(false);
    expect(props['aria-describedby']).toBeUndefined();
    expect(props.placeholder).toBe('Select...');
    expect(props.noOptionsMessage({ inputValue: 'new' })).toBeNull();
    expect(props.isValidNewOption('new')).toBe(false);

    const existing = { label: 'dev', value: 'env-1' };
    props.onChange([existing, { label: 'new', value: 'new', __isNew__: true }], []);
    expect(handleEnvironmentSelect).toHaveBeenCalledWith(undefined, undefined, [], [existing], []);
  });

  it('passes new environments through with both permissions', () => {
    const handleEnvironmentSelect = vi.fn();
    const columns = renderColumns({ handleEnvironmentSelect });
    const column = columns.find((col) => col.name === 'environments');
    render(<>{column.options.customBodyRender([], { rowData: [] })}</>);
    const created = { label: 'new', value: 'new', __isNew__: true };

    capturedMultiSelectProps.at(-1).onChange([created], []);
    expect(handleEnvironmentSelect).toHaveBeenCalledWith(undefined, undefined, [], [created], []);
  });
});

describe('useConnectionColumns chip ping wiring', () => {
  beforeEach(() => {
    capturedChipProps = [];
  });

  /** Place row values at their column indexes (getColumnValue is index-based). */
  const buildRow = (columns: any[], values: Record<string, unknown>) => {
    const row: unknown[] = [];
    for (const [columnName, value] of Object.entries(values)) {
      row[columns.findIndex((col) => col.name === columnName)] = value;
    }
    return row;
  };

  const renderNameCell = (columns: any[], values: Record<string, unknown>, cellValue: unknown) => {
    capturedChipProps = [];
    const column = columns.find((col) => col.name === 'name');
    render(
      <>{column.options.customBodyRender(cellValue, { rowData: buildRow(columns, values) })}</>,
    );
    return capturedChipProps.at(-1);
  };

  // Regression test for #15341: clicking a Meshery Server chip used to be a
  // no-op because handlePing was only attached for kubernetes/grafana/
  // prometheus, while ChipWrapper always painted a pointer cursor.
  it('wires meshery-kind chips to pingMeshery with the recorded server location', () => {
    const ping = vi.fn();
    const pingMeshery = vi.fn();
    const columns = renderColumns({ ping, pingMeshery });

    const chip = renderNameCell(
      columns,
      {
        id: 'conn-1',
        kind: 'meshery',
        'metadata.serverLocation': 'https://meshery.example.com',
        'metadata.name': undefined,
      },
      'meshery-local',
    );

    expect(chip.handlePing).toBeTypeOf('function');
    chip.handlePing();
    expect(pingMeshery).toHaveBeenCalledWith('https://meshery.example.com', 'meshery-local');
    // The kubernetes ping must stay untouched for a meshery-kind row.
    expect(ping).not.toHaveBeenCalled();
  });

  it('falls back to the legacy snake_case server_location for older meshery rows', () => {
    const pingMeshery = vi.fn();
    const columns = renderColumns({ pingMeshery });

    const chip = renderNameCell(
      columns,
      {
        id: 'conn-2',
        kind: 'meshery',
        'metadata.server_location': 'http://localhost:9081',
      },
      'old-meshery',
    );

    chip.handlePing();
    expect(pingMeshery).toHaveBeenCalledWith('http://localhost:9081', 'old-meshery');
  });

  it('keeps kubernetes-kind chips on the kubernetes ping and off pingMeshery', () => {
    const ping = vi.fn();
    const pingMeshery = vi.fn();
    const columns = renderColumns({ ping, pingMeshery });

    const chip = renderNameCell(
      columns,
      {
        id: 'conn-3',
        kind: 'kubernetes',
        'metadata.server': 'https://cluster-a.local',
        'metadata.name': 'cluster-a',
      },
      'cluster-a',
    );

    chip.handlePing();
    expect(ping).toHaveBeenCalledWith('cluster-a', 'https://cluster-a.local', 'conn-3');
    expect(pingMeshery).not.toHaveBeenCalled();
  });

  // A kubernetes chip shows, and the editor edits, metadata.name.
  it.each([
    ['allowed', true, 'connected', 'prometheus', 'metrics', true],
    ['denied without the edit permission', false, 'connected', 'prometheus', 'metrics', false],
    ['denied for a deleted connection', true, 'deleted', 'prometheus', 'metrics', false],
    ['on metadata.name for kubernetes', true, 'connected', 'kubernetes', 'cluster-a', true],
  ])('wires the rename editor: %s', (_, canEdit, status, kind, name, canRename) => {
    deniedPermissionIds.clear();
    if (!canEdit) deniedPermissionIds.add(Keys.LifecycleManagementEditConnection.id);
    capturedNameEditorProps = [];
    const handleRenameConnection = vi.fn();

    renderNameCell(
      renderColumns({ handleRenameConnection }),
      { id: 'conn-9', kind, status, 'metadata.name': 'cluster-a' },
      'metrics',
    );

    expect(capturedNameEditorProps.at(-1)).toMatchObject({
      connectionId: 'conn-9',
      name,
      onRename: handleRenameConnection,
      canRename,
    });
    deniedPermissionIds.clear();
  });

  it('attaches no ping handler for kinds without one (github)', () => {
    const columns = renderColumns();
    const chip = renderNameCell(columns, { id: 'conn-4', kind: 'github' }, 'github-repo');
    expect(chip.handlePing).toBeUndefined();
  });

  it('uses kindLogo from the connection definition and falls back on placeholder values', () => {
    const columns = renderColumns();
    const customChip = renderNameCell(
      columns,
      { id: 'conn-5', kind: 'kubernetes', kindLogo: 'static/img/custom-k8s.svg' },
      'cluster-custom',
    );
    expect(customChip.iconSrc).toBe('/static/img/custom-k8s.svg');

    const fallbackChip = renderNameCell(
      columns,
      { id: 'conn-6', kind: 'kubernetes', kindLogo: 'null' },
      'cluster-fallback',
    );
    expect(fallbackChip.iconSrc).toBe('/static/img/integrations/kubernetes.svg');
  });

  it('uses connectionMetadataState icon when row kindLogo is a placeholder or blank', () => {
    const columns = renderColumns({
      connectionMetadataState: {
        github: { icon: 'static/img/meshmodels/github/color/github-color.svg' },
        kubernetes: { icon: 'static/img/meshmodels/kubernetes/color/kubernetes-color.svg' },
      },
    });

    const githubChip = renderNameCell(
      columns,
      { id: 'conn-7', kind: 'github', kindLogo: 'null' },
      'github-conn',
    );
    expect(githubChip.iconSrc).toBe('/static/img/meshmodels/github/color/github-color.svg');

    const k8sPlaceholderChip = renderNameCell(
      columns,
      { id: 'conn-8', kind: 'kubernetes', kindLogo: '   ' },
      'k8s-conn',
    );
    expect(k8sPlaceholderChip.iconSrc).toBe(
      '/static/img/meshmodels/kubernetes/color/kubernetes-color.svg',
    );

    const k8sRowLogoChip = renderNameCell(
      columns,
      { id: 'conn-9', kind: 'kubernetes', kindLogo: 'static/img/custom-k8s.svg' },
      'k8s-custom',
    );
    expect(k8sRowLogoChip.iconSrc).toBe('/static/img/custom-k8s.svg');
  });
});

describe('useConnectionColumns info button accessible names', () => {
  it.each([
    ['name', 'Name'],
    ['environments', 'Environments'],
    ['kind', 'Kind'],
    ['type', 'Category'],
    ['subType', 'Sub Category'],
    ['updatedAt', 'Updated At'],
    ['createdAt', 'Discovered At'],
    ['ConnectionID', 'Connection ID'],
    ['status', 'Status'],
  ])('names the %s header info button after its column', (columnName, label) => {
    const column = renderColumns().find((col: any) => col.name === columnName) as any;
    render(<>{column.options.customHeadRender({ index: 0, ...column }, vi.fn(), {})}</>);
    expect(screen.getByRole('button', { name: `Learn more about ${label}` })).toBeInTheDocument();
  });

  it('names the Kubernetes connection status info button', () => {
    const columns = renderColumns() as any[];
    const rowData = columns.map((col) => (col.name === 'kind' ? 'kubernetes' : undefined));
    const nameColumn = columns.find((col) => col.name === 'name');
    render(<>{nameColumn.options.customBodyRender('cluster', { rowData })}</>);
    expect(
      screen.getByRole('button', { name: 'Learn more about Kubernetes connection status' }),
    ).toBeInTheDocument();
  });
});
