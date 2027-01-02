import React from 'react';
import { timeAgo } from '../../../../utils/k8s-utils';
import { getK8sContextFromClusterId } from '../../../../utils/multi-ctx';
import { SINGLE_VIEW } from '../config';
import { Title } from '../../view';
import { TooltipWrappedConnectionChip } from '../../../connections/ConnectionChip';
import { ResizableCell } from '../../../../utils/utils';
import { DefaultTableCell, SortableTableCell } from '../sortable-table-cell';
import { CoreConnectionKinds } from '../../../../utils/Enum';
import { getPodRestarts } from './pod-restarts';
import { getPodSummary } from './pod-status';
import { FormatId } from '@/components/data-formatter';
import ConsoleActionsCell from '@/components/console/ConsoleActionsCell';

// Counts app containers and native sidecars only. Ephemeral debug containers are
// temporary troubleshooting aids, so they are deliberately excluded.
const getContainerCount = (specAttribute?: string): number => {
  try {
    const spec = JSON.parse(specAttribute ?? 'null');
    const apps = Array.isArray(spec?.containers) ? spec.containers.length : 0;
    const sidecars = Array.isArray(spec?.initContainers)
      ? spec.initContainers.filter((c: { restartPolicy?: string }) => c?.restartPolicy === 'Always')
          .length
      : 0;
    return apps + sidecars;
  } catch {
    return 0;
  }
};

export const buildPodColumns = ({
  switchView,
  meshSyncResources,
  k8sConfig,
  connectionMetadataState,
  workloadType,
  ping,
}) => {
  const columns = [
    {
      name: 'id',
      label: 'ID',
      options: {
        display: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: (value) => <FormatId id={value} />,
      },
    },
    {
      name: 'metadata.name',
      label: 'Name',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(value, tableMeta) {
          return (
            <Title
              onClick={() => switchView(SINGLE_VIEW, meshSyncResources[tableMeta.rowIndex])}
              value={value}
              kind={workloadType}
            />
          );
        },
      },
    },
    {
      name: 'apiVersion',
      label: 'API version',
      options: {
        sort: true,
        sortThirdClickReset: true,
        setCellProps: () => ({ style: { paddingRight: '0px', width: '0%' } }),
        setCellHeaderProps: () => ({ style: { paddingRight: '0px' } }),
        customHeadRender: function CustomHead({ index, ...column }, sortColumn, columnMeta) {
          return (
            <SortableTableCell
              index={index}
              columnData={column}
              columnMeta={columnMeta}
              onSort={() => sortColumn(index)}
            />
          );
        },
      },
    },
    {
      name: 'status.attribute',
      label: 'Ready',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(value, tableMeta) {
          return <>{getPodSummary(tableMeta.rowData[specColumnIndex], value).ready}</>;
        },
      },
    },
    {
      // The table can keep these columns while its rows change, so the timestamp has to
      // come from the row, not from meshSyncResources.
      name: 'metadata.deletionTimestamp',
      label: 'Status',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(deletionTimestamp, { rowData }) {
          const { status } = getPodSummary(
            rowData[specColumnIndex],
            rowData[statusColumnIndex],
            deletionTimestamp,
          );
          return <>{status}</>;
        },
      },
    },
    {
      name: 'status.attribute',
      label: 'Host IP',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(val) {
          let attribute = JSON.parse(val);
          let hostIP = attribute?.hostIP;
          return <>{hostIP}</>;
        },
      },
    },
    {
      name: 'status.attribute',
      label: 'Pod IP',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(val) {
          let attribute = JSON.parse(val);
          let podIP = attribute?.podIP;
          return <>{podIP}</>;
        },
      },
    },
    {
      name: 'metadata.namespace',
      label: 'Namespace',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
      },
    },
    {
      name: 'status.attribute',
      label: 'Restarts',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(value, tableMeta): number {
          return getPodRestarts(value, tableMeta.rowData[specColumnIndex]);
        },
      },
    },
    {
      name: 'spec.attribute',
      label: 'Containers',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(value) {
          return <>{getContainerCount(value)}</>;
        },
      },
    },
    {
      name: 'spec.attribute',
      label: 'Node',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(val) {
          let attribute = JSON.parse(val);
          let nodeName = attribute?.nodeName;
          return (
            <>
              <ResizableCell value={nodeName} />
            </>
          );
        },
      },
    },
    {
      name: 'cluster_id',
      label: 'Cluster',
      options: {
        sort: true,
        sortThirdClickReset: true,
        customHeadRender: function CustomHead({ index, ...column }, sortColumn, columnMeta) {
          return (
            <SortableTableCell
              index={index}
              columnData={column}
              columnMeta={columnMeta}
              onSort={() => sortColumn(index)}
            />
          );
        },
        customBodyRender: function CustomBody(val) {
          let context = getK8sContextFromClusterId(val, k8sConfig);
          return (
            <>
              <TooltipWrappedConnectionChip
                title={context.name}
                iconSrc={
                  connectionMetadataState
                    ? connectionMetadataState[CoreConnectionKinds.kubernetes]?.icon
                    : ''
                }
                width="10.5rem"
                handlePing={() => ping(context.name, context.server, context.connectionId)}
              />
            </>
          );
        },
      },
    },
    {
      name: 'metadata.creationTimestamp',
      label: 'Age',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(value) {
          let time = timeAgo(value);
          return <>{time}</>;
        },
      },
    },
    {
      name: 'console',
      label: 'Actions',
      options: {
        sort: false,
        filter: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(_value, tableMeta) {
          return (
            <ConsoleActionsCell
              resource={meshSyncResources[tableMeta.rowIndex]}
              k8sConfig={k8sConfig}
            />
          );
        },
      },
    },
  ];
  const specColumnIndex = columns.findIndex((column) => column.name === 'spec.attribute');
  const statusColumnIndex = columns.findIndex((column) => column.name === 'status.attribute');

  return {
    name: 'Pod',
    colViews: [
      ['id', 'na'],
      ['metadata.name', 'xs'],
      ['apiVersion', 'na'],
      ['status.attribute', 's'],
      ['metadata.deletionTimestamp', 's'],
      ['status.attribute', 's'],
      ['status.attribute', 's'],
      ['metadata.namespace', 'm'],
      ['status.attribute', 'm'],
      ['spec.attribute', 'm'],
      ['spec.attribute', 'm'],
      ['cluster_id', 'xs'],
      ['metadata.creationTimestamp', 'l'],
      ['console', 'xs'],
    ],
    columns,
  };
};
