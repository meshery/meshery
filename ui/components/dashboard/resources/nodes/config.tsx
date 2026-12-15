import React from 'react';
import { getResourceStr, resourceParsers, timeAgo, getStatus } from '../../../../utils/k8s-utils';
import { getK8sContextFromClusterId } from '../../../../utils/multi-ctx';
import { SINGLE_VIEW } from '../config';

import { Title } from '../../view';

import { TooltipWrappedConnectionChip } from '../../../connections/ConnectionChip';
import useKubernetesHook from '@/utils/hooks/useKubernetesHook';
import { DefaultTableCell, SortableTableCell } from '../sortable-table-cell';
import { CoreConnectionKinds } from '../../../../utils/Enum';
import { FormatId } from '@/components/data-formatter';
import { safeJsonParse } from '../../../../utils/json-utils';

function nodeAddresses(value: string, type: 'InternalIP' | 'ExternalIP') {
  const addresses = safeJsonParse(value)?.addresses;
  if (!Array.isArray(addresses)) return '';
  return addresses
    .filter((entry) => entry?.type === type)
    .map((entry) => entry.address)
    .filter(Boolean)
    .join(', ');
}

export const useNodeTableConfig = (
  switchView,
  meshSyncResources,
  k8sConfig,
  connectionMetadataState,
  workloadType,
) => {
  const ping = useKubernetesHook();
  return {
    name: 'Node',
    colViews: [
      ['id', 'na'],
      ['metadata.name', 'xs'],
      ['apiVersion', 'na'],
      ['status.attribute', 'm'],
      ['status.attribute', 'm'],
      ['cluster_id', 'xs'],
      ['status.attribute', 'm'],
      ['status.attribute', 'm'],
      ['metadata.creationTimestamp', 'l'],
      ['status.attribute', 'm'],
    ],
    columns: [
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
        name: 'status.attribute',
        label: 'CPU',
        options: {
          sort: false,
          customHeadRender: function CustomHead({ ...column }) {
            return <DefaultTableCell columnData={column} />;
          },
          customBodyRender: function CustomBody(val) {
            let attribute = safeJsonParse(val);
            let capacity = attribute?.capacity;
            return <>{capacity?.cpu}</>;
          },
        },
      },
      {
        name: 'status.attribute',
        label: 'Memory',
        options: {
          sort: false,
          customHeadRender: function CustomHead({ ...column }) {
            return <DefaultTableCell columnData={column} />;
          },
          customBodyRender: function CustomBody(val) {
            let attribute = safeJsonParse(val);
            let capacity = attribute?.capacity;
            if (!capacity?.memory) {
              return <></>;
            }
            let memory = getResourceStr(resourceParsers['memory'](capacity.memory), 'memory');
            return <>{memory}</>;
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
        name: 'status.attribute',
        label: 'Internal IP',
        options: {
          sort: false,
          customHeadRender: function CustomHead({ ...column }) {
            return <DefaultTableCell columnData={column} />;
          },
          customBodyRender: function CustomBody(val) {
            return <>{nodeAddresses(val, 'InternalIP')}</>;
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
          customBodyRender: function CustomBody(val) {
            return (
              <>
                {nodeAddresses(val, 'ExternalIP') || (
                  <span style={{ display: 'flex', justifyContent: 'center' }}>-</span>
                )}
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
        label: 'Conditions',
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
            const conditions = safeJsonParse(val)?.conditions;
            const ready = Array.isArray(conditions) && conditions.find((c) => c?.type === 'Ready');
            if (ready?.status === 'False') return <>NotReady</>;
            if (ready?.status === 'Unknown') return <>Unknown</>;
            return <>{getStatus(val) || '-'}</>;
          },
        },
      },
    ],
  };
};
