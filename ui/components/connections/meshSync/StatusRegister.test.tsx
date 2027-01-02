import React from 'react';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import MeshSyncTable from './index';

const onRowClick = vi.fn();

// The status dropdown is exercised with MUI's real Select: which clicks reach the
// Select, and when it reports a change, is exactly what these tests are about.
vi.mock('@sistent/sistent', async () => {
  const { FormControl, MenuItem } = await import('@mui/material');
  const Passthrough = ({ children }) => <div>{children}</div>;
  const Empty = () => null;
  return {
    FormControl,
    MenuItem,
    Tooltip: Passthrough,
    Grid2: Passthrough,
    Box: Passthrough,
    Typography: Passthrough,
    Table: Passthrough,
    TableCell: Passthrough,
    TableRow: Passthrough,
    IconButton: Passthrough,
    FormattedTime: Empty,
    CustomColumnVisibilityControl: Empty,
    SearchBar: Empty,
    UniversalFilter: Empty,
    CachedIcon: Empty,
    CircularProgress: Empty,
    DataTableToolbar: Empty,
    styled: (Component) => () => Component,
    accentGrey: 'gray',
    ResponsiveDataTable: ({ columns, data }) => {
      const statusColumn = columns.find((column) => column.name === 'status');
      return data.map((resource, rowIndex) => (
        <div key={resource.id} data-testid={resource.id} onClick={onRowClick}>
          {statusColumn.options.customBodyRender(resource.status, {
            rowData: columns.map((column) => resource[column.name]),
            rowIndex,
          })}
        </div>
      ));
    },
  };
});

vi.mock('../styles', async () => {
  const { Select } = await import('@mui/material');
  const Passthrough = ({ children }) => <div>{children}</div>;
  return {
    ConnectionStyledSelect: Select,
    ContentContainer: Passthrough,
    InnerTableContainer: Passthrough,
  };
});

vi.mock('../ConnectionChip', () => ({
  ConnectionStateChip: ({ status }) => <span>{status}</span>,
}));

vi.mock('../RegisterConnectionModal', () => ({
  default: ({ openRegistrationModal, handleRegistrationModalClose, connectionData }) =>
    openRegistrationModal ? (
      <div role="dialog" aria-label="Register Connection">
        <span data-testid="registering">{connectionData.resourceID}</span>
        <button type="button" onClick={handleRegistrationModalClose}>
          Close
        </button>
      </div>
    ) : null,
}));

vi.mock('../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('../../../utils/multi-ctx', () => ({
  getK8sClusterIdsFromCtxId: () => ['cluster-a'],
}));

vi.mock('@/rtk-query/meshsync', () => {
  const connectable = (id) => ({
    id,
    status: 'discovered',
    metadata: { name: id },
    component_metadata: {
      connectionCapabilities: { connection: true, urls: [] },
      metadata: '{}',
    },
  });
  const resources = {
    data: { resources: [connectable('resource-1'), connectable('resource-2')], totalCount: 2 },
    isError: false,
    refetch: vi.fn(),
  };
  const summary = { data: { kinds: [], namespaces: [] }, refetch: vi.fn() };
  return {
    useGetMeshSyncResourcesQuery: () => resources,
    useGetMeshSyncResourceKindsQuery: () => summary,
  };
});

vi.mock('../../../utils/dimension', () => ({
  useWindowDimensions: () => ({ width: 1200 }),
}));

vi.mock('react-redux', () => ({
  useSelector: (selector) => selector({ ui: { k8sConfig: [], selectedK8sContexts: ['all'] } }),
}));

vi.mock('../metadata', () => ({ MeshSyncDataFormatter: () => null }));

vi.mock('../common', () => ({
  DefaultTableCell: () => null,
  SortableTableCell: () => null,
}));

vi.mock('../../../utils/utils', () => ({
  JsonParse: (item) => (typeof item === 'string' ? JSON.parse(item || '{}') : item),
  camelcaseToSnakecase: (value) => value,
  getColumnValue: (rowData, name, columns) =>
    rowData[columns.findIndex((column) => column.name === name)],
  getVisibilityColums: (columns) => columns,
}));

vi.mock('../../../utils/responsive-column', () => ({
  getResponsiveColumnVisibility: () => ({}),
}));

vi.mock('./MeshSyncEmptyState', () => ({ default: () => null }));

const dropdown = (resourceId) => within(screen.getByTestId(resourceId)).getByRole('combobox');
const chip = (resourceId) => within(dropdown(resourceId)).getByText(/discovered|register/);
const popup = () => screen.queryByRole('dialog', { name: 'Register Connection' });
const menuClosed = () =>
  waitFor(() => expect(screen.queryByRole('listbox')).not.toBeInTheDocument());

const chooseRegister = async (user, trigger) => {
  await user.click(trigger);
  await user.click(
    within(await screen.findByRole('option', { name: 'register' })).getByText('register'),
  );
  await menuClosed();
};

describe('MeshSync status dropdown', () => {
  beforeEach(() => {
    onRowClick.mockReset();
    render(<MeshSyncTable />);
  });

  it.each([
    ['the status chip', chip],
    ['the area beside the chip', dropdown],
  ])('opens the popup for the chosen resource when opened from %s', async (_area, trigger) => {
    await chooseRegister(userEvent.setup(), trigger('resource-2'));

    expect(popup()).toBeInTheDocument();
    expect(screen.getByTestId('registering')).toHaveTextContent('resource-2');
  });

  it.each([
    ['Enter', '{Enter}'],
    ['Space', ' '],
  ])('opens the popup when Register is chosen with %s', async (_name, key) => {
    const user = userEvent.setup();
    dropdown('resource-1').focus();
    await user.keyboard('{ArrowDown}');
    const option = await screen.findByRole('option', { name: 'register' });
    await user.keyboard('{ArrowDown}');
    expect(option).toHaveFocus();
    await user.keyboard(key);
    await menuClosed();

    expect(popup()).toBeInTheDocument();
  });

  it('does not open the popup when the dropdown is opened and dismissed', async () => {
    const user = userEvent.setup();

    await user.click(chip('resource-1'));
    await screen.findByRole('listbox');
    expect(popup()).not.toBeInTheDocument();

    await user.keyboard('{Escape}');
    await menuClosed();
    expect(popup()).not.toBeInTheDocument();

    await user.click(dropdown('resource-1'));
    await screen.findByRole('listbox');
    await user.click(document.querySelector('.MuiBackdrop-root'));
    await menuClosed();
    expect(popup()).not.toBeInTheDocument();
  });

  it('keeps showing the discovered status after Register is chosen', async () => {
    await chooseRegister(userEvent.setup(), chip('resource-1'));

    expect(dropdown('resource-1')).toHaveTextContent('discovered');
  });

  it('opens the popup again after it was closed', async () => {
    const user = userEvent.setup();
    await chooseRegister(user, chip('resource-1'));
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(popup()).not.toBeInTheDocument();

    await chooseRegister(user, chip('resource-1'));
    expect(popup()).toBeInTheDocument();
  });

  it('does not expand the table row while the dropdown is used', async () => {
    await chooseRegister(userEvent.setup(), chip('resource-1'));

    expect(onRowClick).not.toHaveBeenCalled();
  });
});
