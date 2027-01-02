import React, { useEffect, useState } from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { expect, it, vi } from 'vitest';

const { resources } = vi.hoisted(() => ({
  resources: [
    {
      id: '1',
      apiVersion: 'v1',
      cluster_id: 'cluster-1',
      metadata: { name: 'web', namespace: 'default', creationTimestamp: '2026-01-01T00:00:00Z' },
      spec: {
        attribute: JSON.stringify({
          type: 'ClusterIP',
          clusterIP: '10.0.0.1',
          ports: [],
          containers: [{}],
          nodeName: 'node-a',
        }),
      },
      status: {
        attribute: JSON.stringify({ hostIP: '1.1.1.1', podIP: '2.2.2.2', containerStatuses: [] }),
      },
    },
  ],
}));

vi.mock('@/rtk-query/meshsync', () => {
  const currentData = { resources, totalCount: 1, pageSize: 10 };
  const fetchResources = () => ({
    unsubscribe: () => {},
    unwrap: () => Promise.resolve(currentData),
  });
  return {
    // The rows arrive after the first render, like a real request.
    useLazyGetMeshSyncResourcesQuery: () => {
      const [loaded, setLoaded] = useState(false);
      useEffect(() => setLoaded(true), []);
      return [fetchResources, { currentData: loaded ? currentData : undefined }];
    },
    useGetMeshSyncResourceKindsQuery: () => ({ data: { namespaces: [] } }),
  };
});
vi.mock('react-redux', () => ({ useSelector: () => ({}) }));
vi.mock('next/router', () => ({ useRouter: () => ({ isReady: true, query: {}, push: vi.fn() }) }));
vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify: vi.fn() }) }));
vi.mock('@/utils/multi-ctx', () => ({
  getK8sClusterIdsFromCtxId: () => ['cluster-1'],
  getK8sContextFromClusterId: () => ({ name: 'kind' }),
}));
vi.mock('@/utils/dimension', () => ({ useWindowDimensions: () => ({ width: 1600 }) }));
vi.mock('@/utils/utils', () => ({
  camelcaseToSnakecase: (value) => value,
  JsonParse: JSON.parse,
  ResizableCell: ({ value }) => <>{value}</>,
}));
vi.mock('@/assets/styles/general/tool.styles', () => ({ ToolWrapper: 'div' }));
vi.mock('@/components/connections/ConnectionChip', () => ({
  TooltipWrappedConnectionChip: () => null,
}));
vi.mock('@/components/console/ConsoleActionsCell', () => ({
  default: ({ resource }) => <>{`console for ${resource?.metadata.name}`}</>,
}));
vi.mock('../view', () => ({ default: () => null, Title: ({ value }) => <>{value}</> }));
vi.mock('./config', () => ({ ALL_VIEW: 'all', SINGLE_VIEW: 'single' }));

import ResourcesTable from './resources-table';
import { buildServiceColumns } from './network/service-columns';
import { buildPodColumns } from './workloads/pod-columns';
import { buildSecretColumns } from './configuration/secret-columns';

const tableFor = (workloadType, buildColumns) => (
  <SistentThemeProvider>
    <ResourcesTable
      k8sConfig={[]}
      workloadType={workloadType}
      selectedK8sContexts={[]}
      useResourceConfig={(
        switchView,
        meshSyncResources,
        k8sConfig,
        connectionMetadataState,
        workloadType,
      ) =>
        buildColumns({
          switchView,
          meshSyncResources,
          k8sConfig,
          connectionMetadataState,
          workloadType,
          ping: vi.fn(),
        })
      }
    />
  </SistentThemeProvider>
);
const renderTable = (workloadType, buildColumns) => render(tableFor(workloadType, buildColumns));

const headersIn = (container: HTMLElement) =>
  Array.from(container.querySelectorAll('thead th'), (header) => header.textContent);

// The menu button has no accessible name to query by, so find it through the control's id.
const openColumnMenu = (container: HTMLElement) =>
  fireEvent.click(container.querySelector('#ref button')!);

it.each([
  // Host IP, Pod IP and Restarts all read `status.attribute`.
  ['Pod', buildPodColumns, 'Host IP'],
  // Type, Cluster IP and Ports all read `spec.attribute`.
  ['Service', buildServiceColumns, 'Cluster IP'],
])('%s: the menu hides and shows only the chosen column', async (kind, buildColumns, label) => {
  const { container } = renderTable(kind, buildColumns);
  const headers = () => headersIn(container);
  const before = headers();
  expect(before).toContain(label);

  openColumnMenu(container);
  const checkbox = await screen.findByLabelText(label);
  fireEvent.click(checkbox);
  expect(headers()).toEqual(before.filter((header) => header !== label));
  expect(checkbox).not.toBeChecked();

  fireEvent.click(checkbox);
  expect(headers()).toEqual(before);
  expect(checkbox).toBeChecked();
});

it('shows a column that has no colViews entry on load', async () => {
  const { container } = renderTable('Secret', buildSecretColumns);
  expect(headersIn(container)).toContain('Type');

  openColumnMenu(container);
  expect(await screen.findByLabelText('Type')).toBeChecked();
});

const configOf = (columns, colViews) => () => ({ name: 'Custom', columns, colViews });
const nameColumn = { name: 'metadata.name', label: 'Name' };

it('gives columns added after the first render their default visibility', async () => {
  const colViews = [
    ['metadata.name', 'xs'],
    ['apiVersion', 'na'],
  ];
  const { container, rerender } = render(tableFor('Custom', configOf([nameColumn], colViews)));

  const columns = [
    nameColumn,
    { name: 'kind', label: 'Kind' },
    { name: 'apiVersion', label: 'API version' },
  ];
  rerender(tableFor('Custom', configOf(columns, colViews)));
  expect(headersIn(container)).toEqual(['Name', 'Kind']);

  openColumnMenu(container);
  const kind = await screen.findByLabelText('Kind');
  expect(kind).toBeChecked();
  expect(screen.getByLabelText('API version')).not.toBeChecked();

  fireEvent.click(kind);
  expect(headersIn(container)).toEqual(['Name']);
  expect(kind).not.toBeChecked();
});

it('keeps columns with the same label separate', async () => {
  const columns = [
    nameColumn,
    { name: 'kind', label: 'Status' },
    { name: 'apiVersion', label: 'Status' },
  ];
  const { container } = render(tableFor('Custom', configOf(columns, [])));

  openColumnMenu(container);
  const [first, second] = await screen.findAllByLabelText('Status');
  fireEvent.click(first);
  expect(headersIn(container)).toEqual(['Name', 'Status']);
  expect(first).not.toBeChecked();
  expect(second).toBeChecked();
});

it('gives the Pod actions their row when the rows load after the first render', async () => {
  renderTable('Pod', buildPodColumns);
  expect(await screen.findByText('console for web')).toBeInTheDocument();
});
