import { useGetLoggedInUserQuery } from '@/rtk-query/user';
import { Box, Grid2, PromptComponent, useTheme } from '@sistent/sistent';
import _ from 'lodash';
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useFetchViewsQuery } from '@/rtk-query/view';
import { RESOURCE_TYPE, VISIBILITY } from '@/utils/Enum';
import MainViewsContent from './MainViewsContent';
import { StyledSearchBar } from '@sistent/sistent';
import {
  MultiContentSelectToolbar,
  SortBySelect,
  TableListHeader,
  VisibilitySelect,
} from './components';
import { useContentDelete, useContentDownload } from './hooks';
import ShareModal from '../ShareWorkspaceModal';

const MyViewsContent = () => {
  const { data: currentUser } = useGetLoggedInUserQuery({});
  const visibilityItems = [VISIBILITY.PUBLIC, VISIBILITY.PRIVATE];
  const [shareModal, setShareModal] = useState({ open: false, content: null });

  const [filters, setFilters] = useState({
    visibility: visibilityItems,
    searchQuery: '',
    sortBy: 'updated_at desc',
    page: 0,
  });

  const handleSortByChange = useCallback((event) => {
    setFilters((prev) => ({
      ...prev,
      sortBy: event.target.value,
      page: 0,
    }));
  }, []);

  const handleVisibilityChange = useCallback((event) => {
    const value = event.target.value;
    setFilters((prev) => ({
      ...prev,
      visibility: typeof value === 'string' ? value.split(',') : value,
      page: 0,
    }));
  }, []);

  const onSearchChange = useCallback((e) => {
    setFilters((prev) => ({
      ...prev,
      searchQuery: e.target.value,
      page: 0,
    }));
  }, []);

  const setPage = useCallback((newPage) => {
    setFilters((prev) => ({
      ...prev,
      page: newPage,
    }));
  }, []);

  const queryArgs = useMemo(
    () => ({
      page: filters.page,
      pagesize: 10,
      order: filters.sortBy,
      visibility: filters.visibility,
      search: filters.searchQuery,
      userId: currentUser?.id,
    }),
    [filters, currentUser?.id],
  );

  const {
    data: viewsData,
    isLoading,
    isFetching,
    originalArgs: requestedArgs,
    refetch: refetchViews,
  } = useFetchViewsQuery(queryArgs, {
    skip: !currentUser?.id,
  });

  const views = viewsData?.views || [];
  const hasMore = viewsData?.totalCount > viewsData?.pageSize * (viewsData?.page + 1);
  const totalCount = viewsData?.totalCount || 0;
  const theme = useTheme();
  const modalRef = useRef(null);
  const { handleDelete } = useContentDelete(modalRef);
  const { handleViewDownload } = useContentDownload();

  const [reloadDue, setReloadDue] = useState(false);
  const refetch = useCallback(() => setReloadDue(true), []);

  // All fetchViews requests share one cache entry, and RTK Query drops a request made while that
  // entry is loading. So wait until nothing is loading, then reload from the first page if a reload
  // is due, or send the current request again if it was dropped. If a page or filter change has just
  // started that request itself, `refetchViews` is the one that is dropped, so nothing loads twice.
  useEffect(() => {
    if (isFetching || !requestedArgs) return;
    if (reloadDue && filters.page > 0) {
      setPage(0);
    } else if (reloadDue) {
      setReloadDue(false);
      refetchViews();
    } else if (!_.isEqual(requestedArgs, queryArgs)) {
      // Leaves `reloadDue` alone: a change may have set it since this render.
      refetchViews();
    }
  }, [reloadDue, isFetching, requestedArgs, queryArgs, filters.page, refetchViews, setPage]);

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: '1rem' }}>
      <Grid2 container spacing={2} size="grow" sx={{ alignItems: 'center', marginBottom: '1rem' }}>
        {/* Search Bar */}
        <Grid2 size={{ xs: 12, md: 6 }}>
          <StyledSearchBar
            sx={{ backgroundColor: 'transparent' }}
            placeholder="Search Views"
            value={filters.searchQuery}
            onChange={onSearchChange}
            endAdornment={
              <p style={{ color: theme.palette.text.default }}>Total Views: {totalCount}</p>
            }
          />
        </Grid2>

        {/* Sort By Select */}
        <Grid2 size={{ xs: 12, md: 3 }}>
          <SortBySelect sortBy={filters.sortBy} handleSortByChange={handleSortByChange} />
        </Grid2>

        {/* Visibility Select */}
        <Grid2 size={{ xs: 12, md: 3 }}>
          <VisibilitySelect
            visibility={filters.visibility}
            handleVisibilityChange={handleVisibilityChange}
            visibilityItems={visibilityItems}
          />
        </Grid2>
      </Grid2>
      <MultiContentSelectToolbar
        type={RESOURCE_TYPE.VIEW}
        handleDelete={handleDelete}
        handleViewDownload={handleViewDownload}
        refetch={refetch}
        handleShare={(multiSelectedContent) => {
          setShareModal({
            open: true,
            content: multiSelectedContent,
          });
        }}
      />
      <TableListHeader isMultiSelectMode content={views} />
      <MainViewsContent
        key={'my-views'}
        page={filters.page}
        hasMore={hasMore}
        // Also while a reload is due, so that scrolling does not ask for another page first.
        isFetching={isFetching || reloadDue}
        isLoading={isLoading}
        setPage={setPage}
        views={views}
        totalCount={totalCount}
        refetch={refetch}
        isMultiSelectMode={true}
      />
      <PromptComponent ref={modalRef} />
      {shareModal.open && (
        <ShareModal
          resource={shareModal.content}
          handleClose={() => setShareModal(false)}
          type={RESOURCE_TYPE.VIEW}
        />
      )}
    </Box>
  );
};

export default MyViewsContent;
