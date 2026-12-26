import React from 'react';
import { getStatus, timeAgo } from '../../../../utils/k8s-utils';
import { getK8sContextFromClusterId } from '../../../../utils/multi-ctx';
import { SINGLE_VIEW } from '../config';
import { Title } from '../../view';
import { TooltipWrappedConnectionChip } from '../../../connections/ConnectionChip';
import { DefaultTableCell, SortableTableCell } from '../sortable-table-cell';
import { CoreConnectionKinds } from '../../../../utils/Enum';
import { FormatId } from '@/components/data-formatter';

function parseServiceAttribute(value?: string | null) {
  try {
    return JSON.parse(value?.trim() || 'null');
  } catch {
    return null;
  }
}

export const buildServiceColumns = ({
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
      name: 'spec.attribute',
      label: 'Type',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(val) {
          const attribute = parseServiceAttribute(val);
          let type = attribute?.type;
          return <>{type}</>;
        },
      },
    },
    {
      name: 'spec.attribute',
      label: 'Cluster IP',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(val) {
          const attribute = parseServiceAttribute(val);
          let clusterIP = attribute?.clusterIP;
          return <>{clusterIP}</>;
        },
      },
    },
    {
      name: 'status.attribute',
      label: 'External IP',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(value, tableMeta) {
          const spec = parseServiceAttribute(tableMeta.rowData[specColumnIndex]);
          if (spec?.type === 'ExternalName') return spec.externalName ?? '';

          const externalIPs = spec?.externalIPs ?? [];
          if (spec?.type === 'ClusterIP' || spec?.type === 'NodePort') return externalIPs.join(',');

          const status = parseServiceAttribute(value);
          const ingress = status?.loadBalancer?.ingress ?? [];
          return [
            ...ingress.map(({ ip, hostname }) => ip || hostname).filter(Boolean),
            ...externalIPs,
          ].join(',');
        },
      },
    },
    {
      name: 'spec.attribute',
      label: 'Ports',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(val, tableMeta) {
          const attribute = parseServiceAttribute(val);
          let ports = attribute?.ports;

          const showViewAll = ports?.length > 1;
          return (
            <>
              <div style={{ display: 'flex' }}>
                {ports?.slice(0, 1).map((p, i) => (
                  <div key={i}>
                    {`${p.port}/${p.targetPort}:${p.protocol}${p.nodePort != null ? ` (NodePort: ${p.nodePort})` : ''}`}
                    {ports.length > 1 && i === 0 && ','}
                  </div>
                ))}
                {showViewAll && (
                  // A native button keeps the action in the tab order and makes
                  // Enter and Space activate it; the reset styles preserve the
                  // previous link-like look.
                  <button
                    type="button"
                    aria-label={`View all ports for ${
                      meshSyncResources[tableMeta.rowIndex]?.metadata?.name ?? 'this service'
                    }`}
                    style={{
                      background: 'none',
                      border: 0,
                      padding: 0,
                      font: 'inherit',
                      color: 'inherit',
                      textDecorationLine: 'underline',
                      cursor: 'pointer',
                      marginLeft: '0.5rem',
                      width: 'max-content',
                    }}
                    onClick={() => switchView(SINGLE_VIEW, meshSyncResources[tableMeta.rowIndex])}
                  >
                    View all
                  </button>
                )}
              </div>
            </>
          );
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
      name: 'status.attribute',
      label: 'Status',
      options: {
        sort: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(value) {
          const conditions = parseServiceAttribute(value)?.conditions;
          const portError =
            Array.isArray(conditions) &&
            conditions.find(
              (condition) =>
                condition?.type === 'LoadBalancerPortsError' && condition.status === 'True',
            );
          if (portError) return <>{portError.reason || portError.type}</>;
          const status = getStatus(value);
          return <>{status}</>;
        },
      },
    },
  ];
  const specColumnIndex = columns.findIndex(({ name }) => name === 'spec.attribute');

  return {
    name: 'Service',
    colViews: [
      ['id', 'na'],
      ['metadata.name', 'xs'],
      ['apiVersion', 'na'],
      ['spec.attribute', 's'],
      ['spec.attribute', 's'],
      ['status.attribute', 'na'],
      ['spec.attribute', 'm'],
      ['metadata.namespace', 'm'],
      ['cluster_id', 'xs'],
      ['metadata.creationTimestamp', 'l'],
      ['status.attribute', 's'],
    ],
    columns,
  };
};
