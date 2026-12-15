import React from 'react';
import { safeJsonParse } from '../../../../utils/json-utils';
import { timeAgo } from '../../../../utils/k8s-utils';
import { getK8sContextFromClusterId } from '../../../../utils/multi-ctx';
import { SINGLE_VIEW } from '../config';
import { Title } from '../../view';
import { TooltipWrappedConnectionChip } from '../../../connections/ConnectionChip';
import { ResizableCell } from '../../../../utils/utils';
import { DefaultTableCell, SortableTableCell } from '../sortable-table-cell';
import { CoreConnectionKinds } from '../../../../utils/Enum';
import { getPodRestarts } from './pod-restarts';
import { FormatId } from '@/components/data-formatter';
import ConsoleActionsCell from '@/components/console/ConsoleActionsCell';

function podAddresses(addresses: { ip: string }[] | undefined, primary: string) {
  return Array.isArray(addresses) && addresses.length
    ? addresses
        .map((entry) => entry?.ip)
        .filter(Boolean)
        .join(', ')
    : primary;
}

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
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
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
          const status = safeJsonParse(val);
          return <>{podAddresses(status?.hostIPs, status?.hostIP)}</>;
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
          const status = safeJsonParse(val);
          return <>{podAddresses(status?.podIPs, status?.podIP)}</>;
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
          const spec = safeJsonParse(value);
          const sidecars = Array.isArray(spec?.initContainers)
            ? spec.initContainers.filter((container) => container?.restartPolicy === 'Always')
                .length
            : 0;
          return <>{(spec?.containers?.length ?? 0) + sidecars}</>;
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

  return {
    name: 'Pod',
    colViews: [
      ['id', 'na'],
      ['metadata.name', 'xs'],
      ['apiVersion', 'na'],
      ['status.attribute', 's'],
      ['status.attribute', 's'],
      ['status.attribute', 'm'],
      ['metadata.namespace', 'm'],
      ['spec.attribute', 'm'],
      ['cluster_id', 'xs'],
      ['metadata.creationTimestamp', 'l'],
      ['status.attribute', 'm'],
      ['spec.attribute', 'm'],
      ['console', 'xs'],
    ],
    columns,
  };
};
