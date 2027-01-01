import React, { useMemo } from 'react';
import {
  Box,
  IconButton,
  TableCell,
  InfoOutlinedIcon,
  MoreVertIcon,
  CustomTooltip,
  getRelativeTime,
  getFullFormattedTime,
  useHasPermission,
} from '@sistent/sistent';
import { FormatId } from '../data-formatter';
import { iconMedium } from '../../css/icons.styles';
import { CoreConnectionKinds } from '../../utils/Enum';
import { TooltipWrappedConnectionChip } from './ConnectionChip';
import { ConnectionNameEditor } from './ConnectionNameEditor';
import { ConnectionStatusSelect } from './ConnectionStatusSelect';
import { DefaultTableCell, SortableTableCell } from './common';
import { getColumnValue } from '../../utils/utils';
import MultiSelectWrapper from '../general/multi-select-wrapper';

import { Keys } from '@meshery/schemas/permissions';
import { CustomTextTooltip } from '../meshery-mesh-interface/PatternService/CustomTextTooltip';
import { getConnectionIconSrc, type ConnectionMetadataMap } from '@/utils/fallback';
import type { ConnectionTransitionMap } from './ConnectionTable.constants';
import type { EnvironmentOption, RowData } from './ConnectionTable.types';

/** Shared header info button for column tooltips (environments, status, timestamps). */
const ColumnInfoIcon = ({ label }: { label: string }) => (
  <IconButton
    aria-label={`Learn more about ${label}`}
    disableRipple={true}
    disableFocusRipple={true}
    onClick={(event) => {
      event.stopPropagation();
    }}
  >
    <InfoOutlinedIcon
      style={{
        cursor: 'pointer',
        height: 20,
        width: 20,
      }}
    />
  </IconButton>
);

/**
 * Relative time cell for connection timestamps. Guards empty values, unparsable
 * dates, and Go's zero-time sentinel (`0001-01-01T00:00:00Z`; no omitempty on
 * schemas v1beta3 CreatedAt/UpdatedAt).
 *
 * Same content as Sistent FormattedTime (relative text + full datetime tooltip),
 * but the tooltip target is an inline shrink-wrap so MUI anchors over the text
 * instead of the full table-cell width. FormattedTime uses a block-level div,
 * which makes the popup sit far from left-aligned values like "an hour ago".
 */
const renderTimestampCell = (value: unknown) => {
  if (value == null || value === '') {
    return <span>-</span>;
  }
  const dateStr = String(value);
  const parsed = value instanceof Date ? value : new Date(dateStr);
  if (Number.isNaN(parsed.getTime()) || parsed.getUTCFullYear() <= 1) {
    return <span>-</span>;
  }
  return (
    <CustomTooltip title={getFullFormattedTime(dateStr)} disableInteractive>
      <span data-testid="formatted-time" style={{ display: 'inline-block' }}>
        {getRelativeTime(dateStr)}
      </span>
    </CustomTooltip>
  );
};

type UseConnectionColumnsArgs = {
  url: string;
  envUrl: string;
  environmentOptions: Array<{ label: string; value: string }>;
  isEnvironmentsSuccess: boolean;
  updatingConnection: React.MutableRefObject<boolean>;
  handleDeleteConnection: (connectionId: string) => void | Promise<void>;
  handleRenameConnection: (connectionId: string, newName: string) => Promise<boolean>;
  handleEnvironmentSelect: (
    connectionId: string,
    connName: string,
    assignedEnvironments: EnvironmentOption[],
    selectedEnvironments: EnvironmentOption[],
    unSelectedEnvironments: EnvironmentOption[],
  ) => void | Promise<void>;
  handleStatusChange: (
    status: string,
    connectionId: string,
    connectionKind: string,
    connectionStatus: string,
  ) => void | Promise<void>;
  handleActionMenuOpen: (event: any, tableMeta: RowData) => void;
  ping: (name: string, server: string, id: string) => void;
  pingGrafana: (connectionID: string, name?: string) => void;
  pingPrometheus: (connectionID: string, name?: string) => void;
  // meshery-kind connections have no by-id server ping endpoint (schemas only
  // defines pingKubernetes), so this probes the connection's own recorded
  // serverLocation from the browser — see useMesheryPingHook.
  pingMeshery: (serverLocation?: string, name?: string) => void;
  // Per-kind connection state machine, keyed by connection kind. Sourced from
  // the connection definitions' `transitionMap` (see `_app.tsx`).
  transitionMapByKind: Record<string, ConnectionTransitionMap | undefined> | null;
  connectionMetadataState?: ConnectionMetadataMap;
};

export const useConnectionColumns = ({
  url,
  envUrl,
  environmentOptions,
  isEnvironmentsSuccess,
  updatingConnection,
  handleDeleteConnection,
  handleRenameConnection,
  handleEnvironmentSelect,
  handleStatusChange,
  handleActionMenuOpen,
  ping,
  pingGrafana,
  pingPrometheus,
  pingMeshery,
  transitionMapByKind,
  connectionMetadataState,
}: UseConnectionColumnsArgs) => {
  const canAssignConnectionsToEnv = useHasPermission(
    Keys.WorkspaceManagementAssignConnectionsToEnvironment,
  );
  const canCreateEnvironment = useHasPermission(Keys.WorkspaceManagementCreateEnvironment);
  const canCreateAndAssignEnvironment = canAssignConnectionsToEnv && canCreateEnvironment;
  const canChangeConnectionState = useHasPermission(Keys.LifecycleManagementChangeConnectionState);
  const canEditConnection = useHasPermission(Keys.LifecycleManagementEditConnection);

  return useMemo(() => {
    const nextColumns = [
      {
        name: 'id',
        label: 'ID',
        options: {
          display: false,
        },
      },
      {
        name: 'metadata.server_location',
        label: 'Server Location',
        options: {
          display: false,
        },
      },
      {
        // The wire metadata for meshery-kind connections uses camelCase
        // (`serverLocation`, see BuildMesheryConnectionPayload); the snake_case
        // sibling above is kept for older records.
        name: 'metadata.serverLocation',
        label: 'Server Location',
        options: {
          display: false,
        },
      },
      {
        name: 'metadata.server',
        label: 'Server',
        options: {
          display: false,
        },
      },
      {
        name: 'name',
        label: 'Name',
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
                icon={<ColumnInfoIcon label={column.label} />}
                tooltip={`The name of the connection, taken from the discovered infrastructure — for example the Kubernetes context name. Hover the name to see the server it points to. [Learn more](${url})`}
              />
            );
          },
          customBodyRender: (value, tableMeta) => {
            const server =
              getColumnValue(tableMeta.rowData, 'metadata.server', nextColumns) ||
              getColumnValue(tableMeta.rowData, 'metadata.serverLocation', nextColumns) ||
              getColumnValue(tableMeta.rowData, 'metadata.server_location', nextColumns);
            const name = getColumnValue(tableMeta.rowData, 'metadata.name', nextColumns);
            const kind = getColumnValue(tableMeta.rowData, 'kind', nextColumns);
            const connectionId = getColumnValue(tableMeta.rowData, 'id', nextColumns);
            const iconSrc = getConnectionIconSrc(
              kind,
              connectionMetadataState,
              getColumnValue(tableMeta.rowData, 'kindLogo', nextColumns),
            );

            // Only attach handlePing for kinds that support a chip ping. An
            // always-defined no-op handler still makes the chip swallow row
            // clicks (stopPropagation) even when it cannot ping.
            let handlePing: (() => void) | undefined;
            if (kind === CoreConnectionKinds.kubernetes) {
              handlePing = () =>
                ping(
                  getColumnValue(tableMeta.rowData, 'metadata.name', nextColumns),
                  getColumnValue(tableMeta.rowData, 'metadata.server', nextColumns),
                  connectionId,
                );
            } else if (kind === CoreConnectionKinds.grafana) {
              handlePing = () =>
                pingGrafana(connectionId, getColumnValue(tableMeta.rowData, 'name', nextColumns));
            } else if (kind === CoreConnectionKinds.prometheus) {
              handlePing = () =>
                pingPrometheus(
                  connectionId,
                  getColumnValue(tableMeta.rowData, 'name', nextColumns),
                );
            } else if (kind === CoreConnectionKinds.meshery) {
              // `server` resolves metadata.serverLocation (camelCase, current
              // records) or the legacy snake_case sibling for meshery rows.
              handlePing = () => pingMeshery(server, value || name || kind);
            }

            return (
              <>
                <ConnectionNameEditor
                  // Rows are keyed by position: a different connection in this row starts afresh.
                  key={connectionId}
                  connectionId={connectionId}
                  // The name the chip shows: a Kubernetes connection's lives on metadata.name.
                  name={(kind === CoreConnectionKinds.kubernetes ? name : value || name) || ''}
                  canRename={
                    canEditConnection &&
                    getColumnValue(tableMeta.rowData, 'status', nextColumns) !== 'deleted'
                  }
                  onRename={handleRenameConnection}
                >
                  <TooltipWrappedConnectionChip
                    tooltip={server ? `Server: ${server}` : ''}
                    title={kind === CoreConnectionKinds.kubernetes ? name : value || name || kind}
                    status={getColumnValue(tableMeta.rowData, 'status', nextColumns)}
                    onDelete={() => handleDeleteConnection(connectionId)}
                    handlePing={handlePing}
                    iconSrc={iconSrc}
                    width="12rem"
                  />
                </ConnectionNameEditor>
                {kind === 'kubernetes' && (
                  <CustomTextTooltip
                    placement="top"
                    title="Learn more about connection status and how to [troubleshoot Kubernetes connections](https://docs.meshery.io/guides/troubleshooting/meshery-operator-meshsync)"
                  >
                    <div style={{ display: 'inline-block' }}>
                      <IconButton
                        aria-label="Learn more about Kubernetes connection status"
                        color="default"
                        onClick={(event) => {
                          event.stopPropagation();
                          event.preventDefault();
                        }}
                      >
                        <InfoOutlinedIcon height={20} width={20} />
                      </IconButton>
                    </div>
                  </CustomTextTooltip>
                )}
              </>
            );
          },
        },
      },
      {
        name: 'environments',
        label: 'Environments',
        options: {
          sort: false,
          sortThirdClickReset: true,
          customHeadRender: function CustomHead({ ...column }) {
            return (
              <DefaultTableCell
                columnData={column}
                icon={<ColumnInfoIcon label={column.label} />}
                tooltip={`Meshery Environments allow you to logically group related Connections and their associated Credentials. [Learn more](${envUrl})`}
              />
            );
          },
          customBodyRender: (value, tableMeta) => {
            // Skip nameless envs — id-as-label painted UUID/black chips.
            const cleanedEnvs =
              value
                ?.filter((environment) => environment?.id && String(environment?.name ?? '').trim())
                .map((environment) => ({
                  label: String(environment.name).trim(),
                  value: environment.id,
                })) || [];
            const connectionId = getColumnValue(tableMeta.rowData, 'id', nextColumns);
            const environmentHintId = canCreateAndAssignEnvironment
              ? `connection-environments-hint-${connectionId ?? tableMeta.rowIndex ?? 'row'}`
              : undefined;

            return (
              isEnvironmentsSuccess && (
                <Box
                  onClick={(event) => event.stopPropagation()}
                  sx={{
                    width: '15rem',
                    minHeight: '5rem',
                    display: 'flex',
                    alignItems: 'center',
                    cursor: 'pointer',
                  }}
                >
                  <Box sx={{ width: '100%' }}>
                    {canCreateAndAssignEnvironment && (
                      <Box
                        id={environmentHintId}
                        component="span"
                        sx={{
                          display: 'block',
                          mb: 0.5,
                          typography: 'caption',
                          color: 'text.secondary',
                        }}
                      >
                        Type a name to create and assign an environment
                      </Box>
                    )}
                    <MultiSelectWrapper
                      updating={updatingConnection.current}
                      disabled={!canAssignConnectionsToEnv}
                      aria-describedby={environmentHintId}
                      onChange={(selected, unselected) => {
                        if (!canAssignConnectionsToEnv) return;
                        return handleEnvironmentSelect(
                          connectionId,
                          getColumnValue(tableMeta.rowData, 'name', nextColumns),
                          cleanedEnvs,
                          selected.filter(
                            (environment) =>
                              canCreateAndAssignEnvironment || !environment.__isNew__,
                          ),
                          unselected,
                        );
                      }}
                      options={environmentOptions}
                      value={cleanedEnvs}
                      placeholder={
                        canCreateAndAssignEnvironment ? 'Select or create...' : 'Select...'
                      }
                      isValidNewOption={canCreateAndAssignEnvironment ? undefined : () => false}
                      noOptionsMessage={({ inputValue }) =>
                        canCreateAndAssignEnvironment && inputValue?.trim()
                          ? 'No matching environments. Type to create a new one.'
                          : null
                      }
                      isSelectAll={true}
                      menuPlacement={'bottom'}
                    />
                  </Box>
                </Box>
              )
            );
          },
        },
      },
      {
        name: 'kind',
        label: 'Kind',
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
                icon={<ColumnInfoIcon label={column.label} />}
                tooltip={`The kind of infrastructure this connection points to — for example kubernetes, prometheus, grafana, or github. Kind determines which actions and lifecycle states are available. [Learn more](${url})`}
              />
            );
          },
        },
      },
      {
        name: 'type',
        label: 'Category',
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
                icon={<ColumnInfoIcon label={column.label} />}
                tooltip={`The broad classification of the connection: platform, telemetry, or collaboration. [Learn more](${url})`}
              />
            );
          },
        },
      },
      {
        // Connections arrive in the v1beta3 camelCase wire shape (see
        // server/models/connections type aliases): subType, createdAt,
        // updatedAt. Column names must match those row fields; the server's
        // snake_case sort columns are mapped in toServerSortOrder.
        name: 'subType',
        label: 'Sub Category',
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
                icon={<ColumnInfoIcon label={column.label} />}
                tooltip={`A finer classification within the category — for example cloud, identity, metrics, chat, git, or orchestration. [Learn more](${url})`}
              />
            );
          },
        },
      },
      {
        name: 'updatedAt',
        label: 'Updated At',
        options: {
          sort: true,
          sortThirdClickReset: true,
          display: false,
          customHeadRender: function CustomHead({ index, ...column }, sortColumn, columnMeta) {
            return (
              <SortableTableCell
                index={index}
                columnData={column}
                columnMeta={columnMeta}
                onSort={() => sortColumn(index)}
                icon={<ColumnInfoIcon label={column.label} />}
                tooltip="When this connection was last modified in Meshery, such as a status or metadata change. Values show relative time (for example, 2 hours ago). Hover the value for the full local date and time."
              />
            );
          },
          // Same timestamp treatment as Discovered At when enabled via View Columns.
          customBodyRender: renderTimestampCell,
        },
      },
      {
        name: 'createdAt',
        label: 'Discovered At',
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
                icon={<ColumnInfoIcon label={column.label} />}
                tooltip="When Meshery first recorded this connection through discovery or registration. This timestamp is set at creation and is not updated on later MeshSync events. Values show relative time (for example, 2 hours ago). Hover the value for the full local date and time."
              />
            );
          },
          // Relative time in-cell, full local datetime on hover (inline tooltip target).
          customBodyRender: renderTimestampCell,
        },
      },
      {
        name: 'ConnectionID',
        label: 'Connection ID',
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
                icon={<ColumnInfoIcon label={column.label} />}
                tooltip={`Meshery's unique identifier (UUID) for this connection. Use it to reference the connection from the API or mesheryctl; click the value to copy it. [Learn more](${url})`}
              />
            );
          },
          customBodyRender: (value, tableMeta) => {
            const connectionId = getColumnValue(tableMeta.rowData, 'id', nextColumns);
            return <FormatId id={connectionId} />;
          },
        },
      },
      {
        name: 'status',
        label: 'Status',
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
                icon={<ColumnInfoIcon label={column.label} />}
                tooltip={`Every connection can be in one of the states at any given point of time. Eg: Connected, Registered, Discovered, etc. It allow users more control over whether the discovered infrastructure is to be managed or not (registered for use or not). [Learn more](${url})`}
              />
            );
          },
          customBodyRender: function CustomBody(value, tableMeta) {
            const kind = getColumnValue(tableMeta.rowData, 'kind', nextColumns);
            const disabled = value === 'deleted' ? true : !canChangeConnectionState;

            return (
              <ConnectionStatusSelect
                status={value}
                transitionMap={transitionMapByKind?.[kind]}
                disabled={disabled}
                onChange={(nextStatus) =>
                  handleStatusChange(
                    nextStatus,
                    getColumnValue(tableMeta.rowData, 'id', nextColumns),
                    kind,
                    getColumnValue(tableMeta.rowData, 'status', nextColumns),
                  )
                }
              />
            );
          },
        },
      },
      {
        name: 'Actions',
        label: 'Actions',
        options: {
          filter: false,
          sort: false,
          searchable: false,
          customHeadRender: function CustomHead({ ...column }) {
            return (
              <TableCell>
                <b>{column.label}</b>
              </TableCell>
            );
          },
          customBodyRender: function CustomBody(_, tableMeta) {
            return (
              <Box sx={{ display: 'flex', justifyContent: 'flex-start' }}>
                {getColumnValue(tableMeta.rowData, 'kind', nextColumns) ===
                CoreConnectionKinds.kubernetes ? (
                  <IconButton
                    aria-label="more"
                    id="long-button"
                    aria-haspopup="true"
                    onClick={(event) => handleActionMenuOpen(event, tableMeta)}
                  >
                    <MoreVertIcon style={iconMedium} />
                  </IconButton>
                ) : (
                  '-'
                )}
              </Box>
            );
          },
        },
      },
      {
        name: 'nextStatus',
        label: 'nextStatus',
        options: {
          display: false,
        },
      },
      {
        name: 'kindLogo',
        label: 'kindLogo',
        options: {
          display: false,
        },
      },
      {
        name: 'metadata.name',
        label: 'Name',
        options: {
          display: false,
        },
      },
    ];

    return nextColumns;
  }, [
    canAssignConnectionsToEnv,
    canCreateAndAssignEnvironment,
    canChangeConnectionState,
    canEditConnection,
    envUrl,
    environmentOptions,
    handleActionMenuOpen,
    handleDeleteConnection,
    handleRenameConnection,
    handleEnvironmentSelect,
    handleStatusChange,
    isEnvironmentsSuccess,
    ping,
    pingGrafana,
    pingPrometheus,
    pingMeshery,
    transitionMapByKind,
    connectionMetadataState,
    updatingConnection,
    url,
  ]);
};
