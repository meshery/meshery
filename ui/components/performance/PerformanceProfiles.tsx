import React, { useEffect, useState, useRef } from 'react';
import {
  AddCircleIcon as AddIcon,
  Button,
  CustomColumnVisibilityControl,
  CustomTooltip,
  DataTableToolbar,
  DeleteIcon,
  EditIcon,
  FormattedTime,
  IconButton,
  Modal,
  Paper,
  PlayArrowIcon,
  PROMPT_VARIANTS,
  ResponsiveDataTable,
  SearchBar,
  TableCell,
  TableRow,
  Typography,
  useTheme,
  useHasPermission,
} from '@sistent/sistent';
import MesheryPerformanceComponent from './index';
import PerformanceProfileGrid from './PerformanceProfileGrid';
import PerformanceResults from './PerformanceResults';
import PerformanceTestResults from './PerformanceTestResults';
import _PromptComponent from '../general/PromptComponent';
import ViewSwitch from '../general/ViewSwitch';
import { EVENT_TYPES } from '../../lib/event-types';
import { iconMedium } from '../../css/icons.styles';
import {
  useDeletePerformanceProfileMutation,
  useGetPerformanceProfileByIdQuery,
  useGetPerformanceProfilesQuery,
} from '@/rtk-query/performance-profile';
import { useNotification } from '@/utils/hooks/useNotification';
import { formatApiError } from '@/utils/helpers/meshkitError';
import { updateVisibleColumns } from '@/utils/responsive-column';
import { useWindowDimensions } from '@/utils/dimension';
import { ConditionalTooltip } from '@/utils/utils';

import { Keys } from '@meshery/schemas/permissions';
import DefaultError from '../general/error-404';
import { isLocalProvider } from '@/utils/provider';
import { ButtonTextWrapper, ProfileContainer } from './style';
import { DefaultTableCell, SortableTableCell } from '../connections/common';
import { useDispatch, useSelector } from 'react-redux';
import { updateProgressAction } from '@/store/slices/mesheryUi';
import type { GetPerformanceProfilesApiResponse } from '@meshery/schemas/mesheryApi';
import { clampPageToTotal } from './performance-helpers';
import { useTableColumnsForRows } from '@/utils/hooks/useTableColumnsForRows';

/**
 * Type Definition for View Type
 * @typedef {"grid" | "table"} TypeView
 */

/**
 * ViewSwitch component renders a switch for toggling between
 * grid and table views
 * @param {{ view: TypeView, changeView: (view: TypeView) => void }} props
 */

type PerformanceProfileItem = GetPerformanceProfilesApiResponse['profiles'][number];
type SelectablePerformanceProfile = PerformanceProfileItem & { runTest?: boolean };

function PerformanceProfile() {
  const [viewType, setViewType] = useState(
    /**  @type {TypeView} */
    'grid',
  );
  const modalRef = useRef(null);
  const [page, setPage] = useState(0);
  const [search, setSearch] = useState('');
  const [sortOrder, setSortOrder] = useState('updatedAt desc');
  const [count, setCount] = useState(0);
  const [pageSize, setPageSize] = useState(10);
  const [testProfiles, setTestProfiles] = useState<PerformanceProfileItem[]>([]);
  const [profileForModal, setProfileForModal] = useState<Partial<SelectablePerformanceProfile>>();
  // Held here because the wizard unmounts on submit, before its run completes.
  // Runs can overlap, so each one waits until the run on display is dismissed.
  const [completedRuns, setCompletedRuns] = useState<any[][]>([]);
  const showNextCompletedRun = () => setCompletedRuns((runs) => runs.slice(1));
  const { notify } = useNotification();
  const { width } = useWindowDimensions();
  const [isSearchExpanded, setIsSearchExpanded] = useState(false);
  const { providerCapabilities } = useSelector((state) => state.ui);
  const canViewPerformanceProfiles = useHasPermission(
    Keys.PerformanceManagementViewPerformanceProfiles,
  );
  const dispatch = useDispatch();

  const [deletePerformanceProfile] = useDeletePerformanceProfileMutation();
  const {
    data: performanceProfilesData,
    isFetching: isFetchingProfiles,
    isError: isProfileFetchError,
    error: profileFetchError,
    refetch: refetchProfiles,
  } = useGetPerformanceProfilesQuery(
    {
      page,
      pagesize: pageSize,
      search,
      order: sortOrder,
    },
    {
      skip: !canViewPerformanceProfiles,
    },
  );

  const activeProfileId = canViewPerformanceProfiles ? profileForModal?.id : undefined;

  const {
    currentData: selectedProfileDetails,
    isFetching: isProfileDetailsFetching,
    isError: isProfileDetailsError,
    requestId: profileDetailsRequestId,
    refetch: refetchProfileDetails,
  } = useGetPerformanceProfileByIdQuery(
    { id: activeProfileId },
    {
      skip: !activeProfileId,
      refetchOnMountOrArgChange: true,
    },
  );

  const modalSessionRef = useRef<{
    modal: Partial<SelectablePerformanceProfile> | undefined;
    activeProfileId: typeof activeProfileId;
    staleRequestId: string | undefined;
    loadedDetails: NonNullable<typeof selectedProfileDetails> | null;
  }>({
    modal: undefined,
    activeProfileId: undefined,
    staleRequestId: undefined,
    loadedDetails: null,
  });

  if (
    modalSessionRef.current.modal !== profileForModal ||
    modalSessionRef.current.activeProfileId !== activeProfileId
  ) {
    modalSessionRef.current = {
      modal: profileForModal,
      activeProfileId,
      staleRequestId:
        activeProfileId && !isProfileDetailsFetching ? profileDetailsRequestId : undefined,
      loadedDetails: null,
    };
  }

  const isStaleProfileDetails =
    profileDetailsRequestId !== undefined &&
    profileDetailsRequestId === modalSessionRef.current.staleRequestId;

  if (
    activeProfileId &&
    !modalSessionRef.current.loadedDetails &&
    !isProfileDetailsFetching &&
    !isProfileDetailsError &&
    !isStaleProfileDetails &&
    selectedProfileDetails?.id === activeProfileId
  ) {
    modalSessionRef.current.loadedDetails = selectedProfileDetails;
  }

  const profileDetails = activeProfileId ? modalSessionRef.current.loadedDetails : null;
  const showProfileDetailsError =
    Boolean(activeProfileId) &&
    !profileDetails &&
    !isProfileDetailsFetching &&
    !isStaleProfileDetails &&
    isProfileDetailsError;

  useEffect(() => {
    dispatch(updateProgressAction({ showProgress: isFetchingProfiles }));
  }, [dispatch, isFetchingProfiles]);

  useEffect(() => {
    if (!performanceProfilesData) return;

    const total = performanceProfilesData.totalCount || 0;
    const size = performanceProfilesData.pageSize || pageSize;
    setCount(total);
    setPageSize(size);
    setTestProfiles(performanceProfilesData.profiles || []);
    // Deleting the last profile on the last page makes that page vanish;
    // step back to the last valid page instead of showing an empty state.
    const clamped = clampPageToTotal(page, total, size);
    if (clamped !== page) setPage(clamped);
  }, [performanceProfilesData]);

  useEffect(() => {
    if (isProfileFetchError) {
      handleError('Failed to Fetch Profiles')(profileFetchError);
    }
  }, [isProfileFetchError, profileFetchError]);

  async function showModal(count) {
    let response = await modalRef.current.show({
      title: `Delete ${count ? count : ''} Performance Profile${count > 1 ? 's' : ''}?`,
      subtitle: `Are you sure you want to delete ${count > 1 ? 'these' : 'this'} ${
        count ? count : ''
      } performance profile${count > 1 ? 's' : ''}?`,
      variant: PROMPT_VARIANTS.DANGER,
      primaryOption: 'DELETE',
    });
    return response;
  }

  async function deleteProfile(id) {
    const response = await showModal(1);
    if (response !== 'DELETE') {
      return;
    }
    deletePerformanceProfile({ id: id })
      .unwrap()
      .then(() => {
        dispatch(updateProgressAction({ showProgress: false }));
        notify({ message: 'Performance Profile Deleted!', event_type: EVENT_TYPES.SUCCESS });
        refetchProfiles();
      })
      .catch(handleError('Failed To Delete Profile'));
  }

  // Curried: call sites pass the failing operation and hand the raw error to
  // the returned callback, e.g. `.catch(handleError('Failed To Delete Profile'))`.
  function handleError(msg) {
    return function (error) {
      dispatch(updateProgressAction({ showProgress: false }));
      const { message } = formatApiError(error, msg);
      notify({
        message,
        event_type: EVENT_TYPES.ERROR,
      });
    };
  }

  const [selectedProfile, setSelectedProfile] = useState<SelectablePerformanceProfile>();
  useEffect(() => {
    setProfileForModal(selectedProfile);
  }, [selectedProfile]);

  const searchTimeout = useRef(null);
  const theme = useTheme();

  let colViews = [
    ['name', 'xs'],
    ['endpoints', 'l'],
    ['lastRun', 'l'],
    ['nextRun', 'na'],
    ['updatedAt', 'l'],
    ['Actions', 'xs'],
  ];

  // Matches the renderer ResponsiveDataTable adds to date columns, which it does
  // only when column visibility changes and not when the rows do.
  const renderDate = (value?: string | null) => (value ? <FormattedTime date={value} /> : null);

  const columns = [
    {
      name: 'name',
      label: 'Profile',
      options: {
        filter: false,
        sort: true,
        searchable: true,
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
      name: 'endpoints',
      label: 'Endpoints',
      options: {
        filter: false,
        sort: true,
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
        customBodyRender: (value) => <ConditionalTooltip value={value} maxLength={20} />,
      },
    },
    {
      name: 'lastRun',
      label: 'Last Run',
      options: {
        filter: false,
        sort: true,
        searchable: true,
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
        customBodyRender: renderDate,
      },
    },
    {
      name: 'nextRun',
      label: 'Next Run',
      options: {
        filter: false,
        sort: true,
        searchable: true,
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
        customBodyRender: renderDate,
      },
    },
    {
      name: 'updatedAt',
      label: 'Updated At',
      options: {
        filter: false,
        sort: true,
        searchable: true,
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
        customBodyRender: renderDate,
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
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(_, tableMeta) {
          return (
            <div style={{ display: 'flex', gap: '1rem' }}>
              <CustomTooltip title="Edit">
                <div>
                  <IconButton
                    onClick={(ev) => {
                      ev.stopPropagation();
                      setProfileForModal({ ...testProfiles[tableMeta.rowIndex] });
                    }}
                    aria-label="edit"
                    permissionKey={Keys.PerformanceManagementEditPerformanceTest}
                  >
                    <EditIcon
                      style={{
                        fill: theme.palette.icon.secondary,
                        ...iconMedium,
                      }}
                    />
                  </IconButton>
                </div>
              </CustomTooltip>

              <CustomTooltip title="Run test">
                <div>
                  <IconButton
                    onClick={(ev) => {
                      ev.stopPropagation();
                      setSelectedProfile({ ...testProfiles[tableMeta.rowIndex], runTest: true });
                    }}
                    aria-label="run"
                    permissionKey={Keys.PerformanceManagementRunTest}
                  >
                    <PlayArrowIcon
                      style={{
                        fill: theme.palette.icon.secondary,
                        ...iconMedium,
                      }}
                    />
                  </IconButton>
                </div>
              </CustomTooltip>
            </div>
          );
        },
      },
    },
  ];

  columns.forEach((column, idx) => {
    if (column.name === sortOrder.split(' ')[0]) {
      columns[idx].options.sortDirection = sortOrder.split(' ')[1];
    }
  });

  const [columnVisibility, setColumnVisibility] = useState(() => {
    let showCols = updateVisibleColumns(colViews, width);
    const initialVisibility = {};
    columns.forEach((col) => {
      initialVisibility[col.name] = showCols[col.name];
    });
    return initialVisibility;
  });

  const [tableCols, updateCols] = useTableColumnsForRows(columns, columnVisibility, testProfiles);

  const options = {
    filter: false,
    search: false,
    viewColumns: false,
    sort: !isLocalProvider(providerCapabilities),
    filterType: 'textField',
    responsive: 'standard',
    resizableColumns: true,
    serverSide: true,
    selectableRows: 'multiple',
    count,
    rowsPerPage: pageSize,
    fixedHeader: true,
    page,
    print: false,
    download: false,
    sortOrder: {
      name: 'updatedAt',
      direction: 'desc',
    },
    textLabels: {
      selectedRows: {
        text: 'profile(s) selected',
      },
    },

    customToolbarSelect: (selectedRows, displayData, setSelectedRows) => {
      const handleBulkDelete = async () => {
        const pids = selectedRows.data.map(({ index }) => testProfiles[index]?.id).filter(Boolean);

        if (pids.length === 0) return;

        let response = await showModal(pids.length);
        if (response === 'DELETE') {
          dispatch(updateProgressAction({ showProgress: true }));
          Promise.allSettled(pids.map((pid) => deletePerformanceProfile({ id: pid }).unwrap()))
            .then((results) => {
              let successCount = 0;
              let failureCount = 0;
              let firstFailureReason;

              results.forEach((result) => {
                if (result.status === 'fulfilled') {
                  successCount++;
                } else {
                  if (failureCount === 0) firstFailureReason = result.reason;
                  failureCount++;
                }
              });

              if (successCount > 0) {
                notify({
                  message: `${successCount} Performance Profile${successCount > 1 ? 's' : ''} Deleted!`,
                  event_type: EVENT_TYPES.SUCCESS,
                });
              }
              if (failureCount > 0) {
                const summary = `Failed to delete ${failureCount} Profile${failureCount > 1 ? 's' : ''}`;
                // Include the server's reason (from the first failure) when there is one.
                const { message: reason } = formatApiError(firstFailureReason, summary);
                notify({
                  message: reason === summary ? summary : `${summary}: ${reason}`,
                  event_type: EVENT_TYPES.ERROR,
                });
              }
            })
            .finally(() => {
              dispatch(updateProgressAction({ showProgress: false }));
              setSelectedRows([]);
              refetchProfiles();
            });
        }
      };

      return (
        <div style={{ marginRight: '24px' }}>
          <CustomTooltip title={'Delete'}>
            <div>
              <IconButton
                onClick={handleBulkDelete}
                permissionKey={Keys.PerformanceManagementDeletePerformanceTest}
              >
                <DeleteIcon />
              </IconButton>
            </div>
          </CustomTooltip>
        </div>
      );
    },

    onTableChange: (action, tableState) => {
      const sortInfo = tableState.announceText ? tableState.announceText.split(' : ') : [];
      let order = '';
      if (tableState.activeColumn) {
        order = `${columns[tableState.activeColumn].name} desc`;
      }

      switch (action) {
        case 'changePage':
          setPage(tableState.page);
          break;
        case 'changeRowsPerPage':
          setPageSize(tableState.rowsPerPage);
          break;
        case 'search':
          if (searchTimeout.current) clearTimeout(searchTimeout.current);
          searchTimeout.current = setTimeout(() => {
            if (search !== tableState.searchText) setSearch(tableState.searchText);
          }, 500);
          break;
        case 'sort':
          if (sortInfo.length === 2) {
            if (sortInfo[1] === 'ascending') {
              order = `${columns[tableState.activeColumn].name} asc`;
            } else {
              order = `${columns[tableState.activeColumn].name} desc`;
            }
          }
          if (order !== sortOrder) setSortOrder(order);
          break;
      }
    },
    expandableRows: true,
    renderExpandableRow: function ExpandableRow(rowData, rowMeta) {
      const colSpan = rowData.length;
      return (
        <TableRow>
          <TableCell />
          <TableCell colSpan={colSpan}>
            <PerformanceResults
              // @ts-ignore
              CustomHeader={<Typography variant="h6">Test Results</Typography>}
              // @ts-ignore
              endpoint={`/api/user/performance/profiles/${testProfiles[rowMeta.rowIndex].id}/results`}
              // @ts-ignore
              elevation={0}
            />
          </TableCell>
        </TableRow>
      );
    },
  };

  if (!canViewPerformanceProfiles) {
    return <DefaultError permissionKey={Keys.PerformanceManagementViewPerformanceProfiles} />;
  }

  return (
    <>
      <div style={{ padding: '0.5rem' }}>
        <DataTableToolbar
          primaryActions={
            !(width < 550 && isSearchExpanded) &&
            (testProfiles.length > 0 || viewType === 'table') ? (
              <Button
                aria-label="Add Performance Profile"
                variant="contained"
                color="primary"
                size="large"
                onClick={() => setProfileForModal({})}
                permissionKey={Keys.PerformanceManagementAddPerformaceProfile}
              >
                <AddIcon style={{ paddingRight: '0.5', ...iconMedium }} />
                <ButtonTextWrapper> Add Performance Profile </ButtonTextWrapper>
              </Button>
            ) : null
          }
          search={
            <SearchBar
              onSearch={(value) => {
                setSearch(value);
                setPage(0);
              }}
              expanded={isSearchExpanded}
              setExpanded={setIsSearchExpanded}
              placeholder="Search Profiles..."
            />
          }
          columnVisibility={
            viewType === 'table' ? (
              <CustomColumnVisibilityControl
                id="ref"
                columns={columns}
                customToolsProps={{ columnVisibility, setColumnVisibility }}
              />
            ) : null
          }
          viewSwitch={<ViewSwitch view={viewType} changeView={setViewType} />}
          compactTrailing={false}
        />

        {viewType === 'grid' ? (
          <PerformanceProfileGrid
            profiles={testProfiles}
            deleteHandler={deleteProfile}
            setProfileForModal={setProfileForModal}
            pages={Math.ceil(count / pageSize)}
            page={page}
            setPage={setPage}
            testHandler={setSelectedProfile}
          />
        ) : (
          <ResponsiveDataTable
            data={testProfiles}
            columns={columns}
            options={options}
            tableCols={tableCols}
            updateCols={updateCols}
            columnVisibility={columnVisibility}
          />
        )}
        {testProfiles.length === 0 && viewType === 'grid' && (
          <Paper sx={{ padding: '0.5rem' }}>
            <ProfileContainer>
              <Typography sx={{ fontSize: '1.5rem', marginBottom: '2rem' }} align="center">
                No Performance Profiles Found
              </Typography>
              <Button
                aria-label="Add Performance Profile"
                variant="contained"
                color="primary"
                size="large"
                onClick={() => setProfileForModal({})}
                permissionKey={Keys.PerformanceManagementAddPerformaceProfile}
              >
                <Typography className="addIcon">Add Performance Profile</Typography>
              </Button>
            </ProfileContainer>
          </Paper>
        )}
        <Modal
          open={!!profileForModal}
          title="Performance Profile Wizard"
          closeModal={() => setProfileForModal(undefined)}
          maxWidth="md"
        >
          {profileForModal && !profileForModal.id && (
            <MesheryPerformanceComponent
              loadAsPerformanceProfile
              closeModal={() => setProfileForModal(undefined)}
              onRunComplete={(results) => setCompletedRuns((runs) => [...runs, results])}
            />
          )}

          {activeProfileId && !profileDetails && !showProfileDetailsError && (
            <Typography>Loading performance profile...</Typography>
          )}

          {showProfileDetailsError && (
            <div>
              <Typography color="error">Failed to load performance profile details.</Typography>
              <Button
                onClick={() => {
                  if (activeProfileId) {
                    refetchProfileDetails();
                  }
                }}
              >
                Retry
              </Button>
            </div>
          )}

          {profileDetails && (
            <MesheryPerformanceComponent
              key={profileDetails.id}
              loadAsPerformanceProfile
              performanceProfileID={profileDetails.id}
              profileName={profileDetails.name}
              meshName={profileDetails.serviceMesh}
              url={profileDetails.endpoints?.[0]}
              endpoints={profileDetails.endpoints}
              schedule={profileDetails.schedule}
              qps={profileDetails.qps}
              loadGenerator={profileDetails.loadGenerators?.[0]}
              t={profileDetails.duration}
              c={profileDetails.concurrentRequest}
              reqBody={profileDetails.requestBody}
              headers={profileDetails.requestHeaders}
              cookies={profileDetails.requestCookies}
              contentType={profileDetails.contentType}
              runTestOnMount={!!profileForModal?.runTest}
              metadata={profileDetails.metadata}
              closeModal={() => setProfileForModal(undefined)}
              onRunComplete={(results) => setCompletedRuns((runs) => [...runs, results])}
            />
          )}
        </Modal>
        <Modal
          open={completedRuns.length > 0}
          title="Performance Test Results"
          closeModal={showNextCompletedRun}
          maxWidth="md"
        >
          <PerformanceTestResults
            testResult={completedRuns[0]}
            chartStyle={{}}
            onBack={showNextCompletedRun}
          />
        </Modal>
      </div>

      <_PromptComponent ref={modalRef} />
    </>
  );
}

export default PerformanceProfile;
