import InfoIcon from '@/assets/icons/InfoIcon';
import {
  useAssignEnvironmentToWorkspaceMutation,
  useGetEnvironmentsOfWorkspaceQuery,
  useGetWorkspacesQuery,
  useUnassignEnvironmentFromWorkspaceMutation,
} from '@/rtk-query/workspace';

import { useNotificationHandlers } from '@/utils/hooks/useNotification';
import { Keys } from '@meshery/schemas/permissions';
import { getColumnValue } from '@/utils/utils';
import {
  AuthorCell,
  Box,
  CustomTooltip,
  FormattedTime,
  Grid2,
  IconButton,
  ResponsiveDataTable,
  TableCell,
  Typography,
  updateVisibleColumns,
  useTheme,
  useWindowDimensions,
  WorkspaceEnvironmentSelection,
  WorkspaceIcon,
  Slide,
  ErrorBoundary,
  useHasPermission,
} from '@sistent/sistent';
import { useEffect, useMemo, useState } from 'react';
import { iconSmall } from 'css/icons.styles';
import WorkSpaceContentDataTable from './WorkSpaceContentDataTable';
import WorkspaceActionList from './WorkspaceActionList';
import { useGetSelectedOrganization } from '@/rtk-query/user';
import { useTableColumnsForRows } from '@/utils/hooks/useTableColumnsForRows';

type WorkspaceRow = Record<string, unknown> & {
  id?: string;
  createdAt?: string | null;
  updatedAt?: string | null;
};

const EMPTY_WORKSPACES: WorkspaceRow[] = [];

// ResponsiveDataTable installs its own date renderer for createdAt/updatedAt, so
// unparseable values are cleared in the row data rather than in customBodyRender.
const toValidDate = (value?: string | null) =>
  value && !Number.isNaN(Date.parse(value)) ? value : null;

const sanitizeDates = (workspace: WorkspaceRow): WorkspaceRow => ({
  ...workspace,
  createdAt: toValidDate(workspace.createdAt),
  updatedAt: toValidDate(workspace.updatedAt),
});

const WorkspaceDataTable = ({
  handleWorkspaceModalOpen,
  handleTeamsModalOpen,
  handleActivityModalOpen,
  handleDeleteWorkspaceConfirm,
  columnVisibility,
  selectedWorkspace,
  handleRowClick,
  setColumnVisibility,
  search,
  viewType,
}) => {
  const isAssignEnvAllowed = useHasPermission(Keys.WorkspaceManagementAssignEnvironmentToWorkspace);
  let colViews = [
    ['id', 'na'],
    ['name', 'xs'],
    ['ownerEmail', 'na'],
    ['description', 'na'],
    ['designCount', 'xs'],
    ['viewCount', 'xs'],
    ['teamCount', 'xs'],
    ['environmentCount', 'na'],
    ['owner', 'xs'],
    ['actions', 'xs'],
    ['environments', 'm'],
    ['updatedAt', 'l'],
    ['createdAt', 'na'],
  ];

  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(10);
  // Go back to the first page when the search changes, before the query runs,
  // so a narrower search isn't requested at a page that no longer exists.
  const [prevSearch, setPrevSearch] = useState(search);
  if (search !== prevSearch) {
    setPrevSearch(search);
    setPage(0);
  }
  const [sortOrder, setSortOrder] = useState('updated_at desc');
  const { selectedOrganization: organization } = useGetSelectedOrganization();
  const orgId = organization?.id;

  const theme = useTheme();

  const { data: workspaces } = useGetWorkspacesQuery(
    {
      page: page,
      pagesize: pageSize,
      search: search,
      order: sortOrder,
      orgId: orgId,
      expandInfo: true,
    },
    {
      skip: !orgId,
    },
  );

  // Memoized: useTableColumnsForRows needs a referentially stable rows value.
  const workspacesData = useMemo(
    () => workspaces?.workspaces?.map(sanitizeDates) ?? EMPTY_WORKSPACES,
    [workspaces?.workspaces],
  );

  const columns = [
    {
      name: 'id',
      label: 'ID',
      filter: false,
    },
    {
      name: 'ownerEmail',
      label: 'Owner Email',
      filter: false,
    },
    {
      name: 'ownerId',
      label: 'Owner Id',
      filter: false,
      options: {
        display: 'excluded',
      },
    },
    {
      name: 'orgName',
      label: 'Org Name',
      filter: false,
      options: {
        display: 'excluded',
      },
    },
    {
      name: 'name',
      label: 'Name',
      options: {
        filter: false,
        sort: true,
        customBodyRender: (value) => {
          return (
            <Box sx={{ display: 'flex', gap: '0.5rem' }}>
              <WorkspaceIcon {...iconSmall} fill={theme.palette.icon.default} />
              {value}
            </Box>
          );
        },
      },
    },

    {
      name: 'description',
      label: 'Description',
    },
    {
      name: 'ownerAvatar',
      label: 'Owner Avatar',
      options: {
        display: 'excluded',
      },
    },
    {
      name: 'owner',
      label: 'Owner',
      options: {
        filter: false,
        sort: true,
        searchable: true,
        customBodyRender: (value, tableMeta) => {
          if (!value) {
            return <span>{getColumnValue(tableMeta.rowData, 'orgName', columns)}</span>;
          }
          return (
            <AuthorCell
              userId={getColumnValue(tableMeta.rowData, 'ownerId', columns)}
              firstName={value}
              avatarUrl={getColumnValue(tableMeta.rowData, 'ownerAvatar', columns)}
            />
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
            <>
              <TableCell>
                <Grid2 style={{ display: 'flex' }}>
                  <Grid2 style={{ display: 'flex', alignItems: 'center' }}>
                    <Typography>
                      <b>{column.label}</b>
                    </Typography>
                    <CustomTooltip
                      title={`Meshery Environments allow you to logically group related Connections and their associated Credentials. [Learn more](https://docs.meshery.io/concepts/logical/environments)`}
                    >
                      <Typography style={{ display: 'flex', marginLeft: '5px' }} variant="span">
                        <IconButton
                          aria-label="About environments"
                          disableRipple={true}
                          disableFocusRipple={true}
                        >
                          <InfoIcon
                            style={{
                              cursor: 'pointer',
                              height: 20,
                              width: 20,
                            }}
                            onClick={(e) => {
                              e.stopPropagation();
                            }}
                          />
                        </IconButton>
                      </Typography>
                    </CustomTooltip>
                  </Grid2>
                </Grid2>
              </TableCell>
            </>
          );
        },
        customBodyRender: (value, tableMeta) => {
          const workspaceId = getColumnValue(tableMeta.rowData, 'id', columns);
          return (
            <WorkspaceEnvironmentSelection
              workspaceId={workspaceId}
              useAssignEnvironmentToWorkspaceMutation={useAssignEnvironmentToWorkspaceMutation}
              useGetEnvironmentsOfWorkspaceQuery={useGetEnvironmentsOfWorkspaceQuery}
              useUnassignEnvironmentFromWorkspaceMutation={
                useUnassignEnvironmentFromWorkspaceMutation
              }
              useNotificationHandlers={useNotificationHandlers}
              isAssignedEnvironmentAllowed={isAssignEnvAllowed}
            />
          );
        },
      },
    },
    {
      name: 'designCount',
      label: 'Designs',
      options: {
        sort: false,
      },
    },
    {
      name: 'viewCount',
      label: 'Views',
      options: {
        sort: false,
      },
    },
    {
      name: 'teamCount',
      label: 'Teams',
      options: {
        sort: false,
      },
    },
    {
      name: 'environmentCount',
      label: 'Environments',
      options: {
        sort: false,
      },
    },
    {
      name: 'createdAt',
      label: 'Created At',
      options: {
        filter: false,
        sort: true,
        searchable: true,
        customBodyRender: (value) => (value ? <FormattedTime date={value} /> : null),
      },
    },
    {
      name: 'updatedAt',
      label: 'Updated At',
      options: {
        filter: false,
        sort: true,
        searchable: true,
        customBodyRender: (value) => (value ? <FormattedTime date={value} /> : null),
      },
    },
    {
      name: 'actions',
      label: 'Actions',
      options: {
        sort: false,
        customBodyRender: (value, tableMeta) => {
          const workspaceId = getColumnValue(tableMeta.rowData, 'id', columns);
          const workspaceName = getColumnValue(tableMeta.rowData, 'name', columns);
          const workspaceById = workspacesData.find((w) => w.id === workspaceId);

          if (!workspaceById) return null;

          return (
            <WorkspaceActionList
              handleActivityModalOpen={handleActivityModalOpen}
              handleTeamsModalOpen={handleTeamsModalOpen}
              handleWorkspaceModalOpen={handleWorkspaceModalOpen}
              handleDeleteWorkspaceConfirm={handleDeleteWorkspaceConfirm}
              workspaceId={workspaceId}
              workspaceName={workspaceName}
              selectedWorkspace={workspaceById}
            />
          );
        },
      },
    },
  ];

  // Window dimensions for responsive column visibility
  const { width } = useWindowDimensions();

  useEffect(() => {
    let showCols = updateVisibleColumns(colViews, width);
    const initialVisibility = {};
    columns.forEach((col) => {
      initialVisibility[col.name] = showCols[col.name];
    });
    setColumnVisibility(initialVisibility);
  }, [width]);

  const options = {
    filter: false,
    viewColumns: false,
    filterType: 'dropdown',
    selectableRows: 'none',
    responsive: 'standard',
    onRowClick: handleRowClick,
    count: workspaces?.totalCount,
    rowsPerPage: pageSize,
    page,
    print: false,
    download: false,
    elevation: 0,
    serverSide: true,
    search: false,
    textLabels: {
      selectedRows: {
        text: 'user(s) selected',
      },
    },
    sortOrder: {
      name: sortOrder.split(' ')[0],
      direction: sortOrder.split(' ')[1],
    },
    onTableChange: (action, tableState) => {
      const sortInfo = tableState.announceText ? tableState.announceText.split(' : ') : [];
      let order = '';
      if (tableState.activeColumn) {
        order = `${columns[tableState.activeColumn].name} desc`;
      }

      switch (action) {
        case 'changePage':
          if (tableState.selectedRows.data.length) {
            tableState.selectedRows = {
              data: [],
              lookup: {},
            };
          }

          setPage(tableState.page);
          break;
        case 'changeRowsPerPage':
          setPageSize(tableState.rowsPerPage);
          break;

        case 'sort':
          if (sortInfo.length == 2) {
            if (sortInfo[1] === 'ascending') {
              order = `${columns[tableState.activeColumn].name} asc`;
            } else {
              order = `${columns[tableState.activeColumn].name} desc`;
            }
          }
          if (order !== sortOrder) {
            setSortOrder(order);
          }
          break;
        default:
          break;
      }
    },
    setTableProps: () => ({
      style: {
        cursor: 'pointer',
      },
    }),
  };

  const [tableCols, updateCols] = useTableColumnsForRows(columns, columnVisibility, workspacesData);

  return (
    <ErrorBoundary>
      <div key={`list-view-${viewType}`}>
        <Slide direction="left" in={selectedWorkspace.id ? true : false}>
          <div>
            {selectedWorkspace?.id && (
              <WorkSpaceContentDataTable
                workspaceId={selectedWorkspace?.id}
                workspaceName={selectedWorkspace?.name}
                workspace={selectedWorkspace}
              />
            )}
          </div>
        </Slide>
        <Slide direction="right" in={!selectedWorkspace.id ? true : false}>
          <div>
            {!selectedWorkspace?.id && (
              <ResponsiveDataTable
                columns={columns}
                data={workspacesData}
                options={options}
                columnVisibility={columnVisibility}
                tableCols={tableCols}
                updateCols={updateCols}
              />
            )}
          </div>
        </Slide>
      </div>
    </ErrorBoundary>
  );
};

export default WorkspaceDataTable;
