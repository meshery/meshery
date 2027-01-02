import { Keys } from '@meshery/schemas/permissions';
import {
  Box,
  FormControl,
  Grid2,
  InputLabel,
  MenuItem,
  PromptComponent,
  Select,
  useTheme,
  WorkspaceContentMoveModal,
  useHasPermission,
} from '@sistent/sistent';
import React, { useCallback, useContext, useEffect, useRef, useState } from 'react';
import { StyledSearchBar } from '@sistent/sistent';
import MainDesignsContent from './MainDesignsContent';
import MainViewsContent from './MainViewsContent';
import { RESOURCE_TYPE, VISIBILITY } from '@/utils/Enum';
import {
  ImportButton,
  MultiContentSelectToolbar,
  SortBySelect,
  TableListHeader,
  VisibilitySelect,
} from './components';
import {
  useGetDesignsOfWorkspaceQuery,
  useGetViewsOfWorkspaceQuery,
  useAssignDesignToWorkspaceMutation,
  useAssignViewToWorkspaceMutation,
  useGetWorkspacesForMoveModalQuery,
} from '@/rtk-query/workspace';
import {
  getDefaultFilterType,
  getVisibleFilterType,
  useContentDelete,
  useContentDownload,
} from './hooks';
import ExportDesignModal from '../../designs/export/ExportDesignModal';
import { WorkspaceModalContext } from '@/utils/context/WorkspaceModalContextProvider';
import { useRouter } from 'next/router';
import { useSelector } from 'react-redux';
import { useNotification } from '@/utils/hooks/useNotification';

const WorkspaceContent = ({ workspace }) => {
  const isViewVisible = useHasPermission(Keys.KanvasViewViews);
  const isAssignDesignsAllowed = useHasPermission(
    Keys.WorkspaceManagementAssignDesignsToWorkspaces,
  );
  const isCreateWorkspaceAllowed = useHasPermission(Keys.WorkspaceManagementCreateWorkspace);
  const isMoveViewAllowed = useHasPermission(Keys.KanvasAssignViewsToWorkspace);

  const visibilityItems = [VISIBILITY.PUBLIC, VISIBILITY.PRIVATE];

  const [filters, setFilters] = useState({
    type: getDefaultFilterType(),
    searchQuery: '',
    sortBy: 'updated_at desc',
    visibility: visibilityItems,
    designsPage: 0,
    viewsPage: 0,
  });
  // Never VIEW without the KanvasViewViews permission, so views are neither
  // fetched nor rendered and the type <Select> keeps a value it offers.
  const filterType = getVisibleFilterType(filters.type, isViewVisible);

  // Selected items belong to the type they were selected under. Clear them when
  // the shown type changes, whether the user switched type or the permission
  // loaded or was revoked, so the toolbar never applies design actions to views
  // or view actions to designs.
  const { setMultiSelectedContent } = useContext(WorkspaceModalContext);
  const previousFilterType = useRef(filterType);
  useEffect(() => {
    if (previousFilterType.current === filterType) return;
    previousFilterType.current = filterType;
    setMultiSelectedContent([]);
  }, [filterType, setMultiSelectedContent]);

  const handleTypeChange = useCallback((event) => {
    setFilters((prev) => ({
      ...prev,
      type: event.target.value,
      designsPage: 0,
      viewsPage: 0,
    }));
  }, []);

  const handleSortByChange = useCallback((event) => {
    setFilters((prev) => ({
      ...prev,
      sortBy: event.target.value,
      designsPage: 0,
      viewsPage: 0,
    }));
  }, []);

  const handleVisibilityChange = useCallback((event) => {
    const value = event.target.value;
    setFilters((prev) => ({
      ...prev,
      visibility: typeof value === 'string' ? value.split(',') : value,
      designsPage: 0,
      viewsPage: 0,
    }));
  }, []);

  const onSearchChange = useCallback((e) => {
    setFilters((prev) => ({
      ...prev,
      searchQuery: e.target.value,
      designsPage: 0,
      viewsPage: 0,
    }));
  }, []);

  const setDesignsPage = useCallback((page) => {
    setFilters((prev) => ({
      ...prev,
      designsPage: page,
    }));
  }, []);

  const setViewsPage = useCallback((page) => {
    setFilters((prev) => ({
      ...prev,
      viewsPage: page,
    }));
  }, []);

  const {
    data: designsData,
    isLoading,
    isFetching,
    refetch: refetchDesigns,
  } = useGetDesignsOfWorkspaceQuery(
    {
      infiniteScroll: true,
      workspaceId: workspace?.id,
      search: filters.searchQuery,
      page: filters.designsPage,
      pagesize: 10,
      order: filters.sortBy,
      visibility: filters.visibility,
    },
    {
      skip: filterType !== RESOURCE_TYPE.DESIGN || !workspace?.id,
    },
  );

  const {
    data: viewsData,
    isLoading: isViewLoading,
    isFetching: isViewFetching,
    refetch: refetchViews,
  } = useGetViewsOfWorkspaceQuery(
    {
      infiniteScroll: true,
      workspaceId: workspace?.id,
      search: filters.searchQuery,
      page: filters.viewsPage,
      pagesize: 10,
      visibility: filters.visibility,
      order: filters.sortBy,
    },
    {
      skip: filterType !== RESOURCE_TYPE.VIEW || !workspace?.id,
    },
  );

  const theme = useTheme();

  const [workspaceContentMoveModal, setWorkspaceContentMoveModal] = useState(false);
  const modalRef = useRef(null);
  const { handleDelete } = useContentDelete(modalRef);
  const [downloadModal, setDownloadModal] = useState({
    open: false,
    content: null,
  });
  const handleDownloadModalOpen = (content) => {
    setDownloadModal({
      open: true,
      content: content,
    });
  };
  const handleDownloadModalClose = () => {
    setDownloadModal({
      open: false,
      content: null,
    });
  };
  const { handleDesignDownload, handleViewDownload } = useContentDownload();

  const refetch = useCallback(() => {
    if (filterType === RESOURCE_TYPE.DESIGN) {
      if (filters.designsPage > 0) setDesignsPage(0);
      else refetchDesigns();
    } else {
      if (filters.viewsPage > 0) setViewsPage(0);
      else refetchViews();
    }
  }, [filterType, filters.designsPage, filters.viewsPage, refetchDesigns, refetchViews]);
  const [assignDesignToWorkspace] = useAssignDesignToWorkspaceMutation();
  const [assignViewToWorkspace] = useAssignViewToWorkspaceMutation();
  const router = useRouter();
  const { organization: currentOrganization } = useSelector((state) => state.ui);
  const { notify } = useNotification();
  return (
    <>
      <Box style={{ display: 'flex', flexDirection: 'column', gap: '1rem' }}>
        <Grid2 container spacing={2} alignItems="center" size="grow">
          {/* Search Bar */}
          <Grid2 size={{ xs: 12, md: 4.5 }}>
            <StyledSearchBar
              sx={{ backgroundColor: 'transparent' }}
              width="auto"
              placeholder={filterType === RESOURCE_TYPE.DESIGN ? 'Search Designs' : 'Search Views'}
              value={filters.searchQuery}
              onChange={onSearchChange}
              endAdornment={
                filterType === RESOURCE_TYPE.DESIGN ? (
                  <p style={{ color: theme.palette.text.default, paddingLeft: '0.25rem' }}>
                    Total: {designsData?.totalCount ?? 0}
                  </p>
                ) : (
                  <p style={{ color: theme.palette.text.default, paddingLeft: '0.25rem' }}>
                    Total: {viewsData?.totalCount ?? 0}
                  </p>
                )
              }
            />
          </Grid2>

          {/* Type Select */}
          <Grid2 size={{ xs: 3, md: 2 }}>
            <FormControl fullWidth>
              <InputLabel>Type</InputLabel>
              <Select
                value={filterType}
                label="Type"
                onChange={handleTypeChange}
                sx={{
                  '& .MuiSelect-select': {
                    paddingBlock: '0.85rem',
                  },
                }}
              >
                <MenuItem value={RESOURCE_TYPE.DESIGN}>Design</MenuItem>
                {isViewVisible && <MenuItem value={RESOURCE_TYPE.VIEW}>View</MenuItem>}
              </Select>
            </FormControl>
          </Grid2>

          {/* Sort By */}
          <Grid2 size={{ xs: 3, md: 2 }}>
            <SortBySelect sortBy={filters.sortBy} handleSortByChange={handleSortByChange} />
          </Grid2>

          {/* Visibility Select */}
          <Grid2 size={{ xs: 3, md: 2 }}>
            <VisibilitySelect
              visibility={filters.visibility}
              handleVisibilityChange={handleVisibilityChange}
              visibilityItems={visibilityItems}
            />
          </Grid2>

          <Grid2 size={{ xs: 3, md: 1 }}>
            {filterType == RESOURCE_TYPE.DESIGN && (
              <ImportButton
                refetch={refetch}
                workspaceId={workspace?.id}
                permissionKey={Keys.WorkspaceManagementAssignDesignsToWorkspaces}
              />
            )}
          </Grid2>
        </Grid2>

        <>
          <MultiContentSelectToolbar
            type={filterType}
            handleDelete={handleDelete}
            handleDownload={handleDownloadModalOpen}
            handleViewDownload={handleViewDownload}
            handleContentMove={setWorkspaceContentMoveModal}
            refetch={refetch}
          />
          <WorkspaceContentMoveModal
            workspaceContentMoveModal={workspaceContentMoveModal}
            setWorkspaceContentMoveModal={setWorkspaceContentMoveModal}
            currentWorkspace={workspace}
            type={filterType}
            refetch={refetch}
            useGetWorkspacesQuery={useGetWorkspacesForMoveModalQuery}
            WorkspaceModalContext={WorkspaceModalContext}
            assignDesignToWorkspace={assignDesignToWorkspace}
            assignViewToWorkspace={assignViewToWorkspace}
            isCreateWorkspaceAllowed={isCreateWorkspaceAllowed}
            isMoveDesignAllowed={isAssignDesignsAllowed}
            isMoveViewAllowed={isMoveViewAllowed}
            currentOrgId={currentOrganization?.id}
            notify={notify}
            router={router}
          />

          <TableListHeader
            content={RESOURCE_TYPE.DESIGN === filterType ? designsData?.designs : viewsData?.views}
            isMultiSelectMode={true}
            showOrganizationName={false}
            showWorkspaceName={false}
          />

          {filterType == RESOURCE_TYPE.DESIGN && (
            <MainDesignsContent
              showWorkspaceName={false}
              showOrganizationName={false}
              page={filters.designsPage}
              setPage={setDesignsPage}
              isLoading={isLoading}
              isFetching={isFetching}
              designs={designsData?.designs}
              hasMore={designsData?.totalCount > designsData?.pageSize * (designsData?.page + 1)}
              totalCount={designsData?.totalCount}
              workspace={workspace}
              refetch={refetch}
              isMultiSelectMode={true}
            />
          )}
          {filterType == RESOURCE_TYPE.VIEW && (
            <MainViewsContent
              showWorkspaceName={false}
              showOrganizationName={false}
              page={filters.viewsPage}
              setPage={setViewsPage}
              isLoading={isViewLoading}
              isFetching={isViewFetching}
              views={viewsData?.views}
              hasMore={viewsData?.totalCount > viewsData?.pageSize * (viewsData?.page + 1)}
              totalCount={viewsData?.totalCount}
              workspace={workspace}
              refetch={refetch}
              isMultiSelectMode={true}
            />
          )}
        </>
      </Box>
      <PromptComponent ref={modalRef} />
      <ExportDesignModal
        downloadModal={downloadModal}
        handleDownloadDialogClose={handleDownloadModalClose}
        handleDesignDownload={handleDesignDownload}
      />
    </>
  );
};

export default WorkspaceContent;
