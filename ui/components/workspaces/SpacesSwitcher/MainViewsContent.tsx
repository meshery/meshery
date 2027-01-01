import { getUserAccessToken, getUserProfile, useGetLoggedInUserQuery } from '@/rtk-query/user';
import {
  ListItem,
  ListItemText,
  Divider,
  ShareIcon,
  InfoIcon,
  DeleteIcon,
  PromptComponent,
  useTheme,
  useRoomActivity,
  ExportIcon,
  WorkspaceContentMoveModal,
  useHasPermission,
} from '@sistent/sistent';
import React, { useCallback, useContext, useRef, useState } from 'react';
import DesignViewListItem, { DesignViewListItemSkeleton } from './DesignViewListItem';
import ListLoadError from './ListLoadError';
import useInfiniteScroll, {
  handleUpdateViewVisibility,
  useContentDelete,
  useContentDownload,
} from './hooks';
import { MenuComponent } from './MenuComponent';
import { RESOURCE_TYPE } from '@/utils/Enum';
import { DesignList, LoadingContainer, GhostContainer, GhostImage, GhostText } from './styles';
import { useUpdateViewVisibilityMutation } from '@/rtk-query/view';
import ShareModal from '../ShareWorkspaceModal';
import { ViewInfoModal } from '../ViewInfoModal';
import { openViewInExtension, useIsOperatorEnabled } from '@/utils/utils';
import { useNotification } from '@/utils/hooks/useNotification';
import { EVENT_TYPES } from 'lib/event-types';
import { Router, useRouter } from 'next/router';
import { Keys } from '@meshery/schemas/permissions';
import MoveFileIcon from '@/assets/icons/MoveFileIcon';
import { useSelector } from 'react-redux';
import { WorkspaceModalContext } from '@/utils/context/WorkspaceModalContextProvider';
import {
  useAssignDesignToWorkspaceMutation,
  useAssignViewToWorkspaceMutation,
  useGetWorkspacesForMoveModalQuery,
} from '@/rtk-query/workspace';

const MainViewsContent = ({
  page,
  setPage,
  isLoading,
  isFetching,
  isError,
  views,
  hasMore,
  totalCount,
  workspace,
  refetch,
  onRetry,
  isMultiSelectMode,
  showWorkspaceName = true,
  showOrganizationName = true,
}) => {
  const { data: currentUser } = useGetLoggedInUserQuery({});
  const [shareModal, setShareModal] = useState(false);
  const [infoModal, setinfoModal] = useState(null);
  const [moveModal, setMoveModal] = useState(false);

  const [selectedView, setSelectedView] = useState(null);
  const [updateView] = useUpdateViewVisibilityMutation();
  const handleOpenShareModal = (view) => {
    setSelectedView(view);
    setShareModal(true);
  };

  const handleCloseShareModal = () => {
    setSelectedView(null);
    setShareModal(false);
  };

  const handleOpenInfoModal = (view) => {
    setSelectedView(view);
    setinfoModal(true);
  };

  const handleCloseInfoModal = () => {
    setSelectedView(null);
    setinfoModal(false);
  };
  const handleMoveModal = (view) => {
    setSelectedView(view);
    setMoveModal(true);
  };

  const modalRef = useRef(true);
  const { handleDelete } = useContentDelete(modalRef);

  const loadNextPage = useCallback(() => {
    if (isLoading || isFetching) return;
    setPage(page + 1);
  }, [isLoading, isFetching]);

  const { loadingRef } = useInfiniteScroll({
    isLoading: isLoading || isFetching,
    // A failed page must be retried, not skipped by loading the next one.
    hasMore: hasMore && !isError,
    onLoadMore: loadNextPage,
  });

  const ghostRef = useRef(null);
  const ghostTextNodeRef = useRef(null);

  const isAssignViewsAllowed = useHasPermission(Keys.KanvasAssignViewsToWorkspace);
  const isDeleteViewAllowed = useHasPermission(Keys.KanvasDeleteView);
  const isCreateWorkspaceAllowed = useHasPermission(Keys.WorkspaceManagementCreateWorkspace);
  const isAssignDesignsAllowed = useHasPermission(
    Keys.WorkspaceManagementAssignDesignsToWorkspaces,
  );

  const theme = useTheme();

  const { handleViewDownload } = useContentDownload();
  const VIEW_ACTIONS = {
    EXPORT_VIEW: {
      id: 'EXPORT_VIEW',
      title: 'Export View',
      icon: <ExportIcon fill={theme.palette.icon.default} />,
      handler: ({ view }) => {
        handleViewDownload(view);
      },
      enabled: () => true,
    },

    MOVE_VIEW: {
      id: 'MOVE_VIEW',
      title: 'Move View',
      icon: <MoveFileIcon fill={theme.palette.icon.default} />,
      enabled: () => isAssignViewsAllowed,
    },

    VIEW_INFO: {
      id: 'VIEW_INFO',
      title: 'View Info',
      icon: <InfoIcon fill={theme.palette.icon.default} />,
      enabled: () => true,
    },
    SHARE_VIEW: {
      id: 'SHARE_VIEW',
      title: 'Share View',
      icon: <ShareIcon fill={theme.palette.icon.default} />,
      enabled: () => true,
    },
    DELETE_VIEW: {
      id: 'DELETE_VIEW',
      title: 'Delete View',
      icon: <DeleteIcon fill={theme.palette.icon.default} />,
      enabled: ({ view, userId }) => isDeleteViewAllowed && view.userId === userId,
    },
  };
  const getMenuOptions = ({
    view,
    user,
    handleMoveModal,
    handleOpenInfoModal,
    handleOpenShareModal,
    handleDelete,
    refetch,
  }) => {
    const options = [
      {
        ...VIEW_ACTIONS.EXPORT_VIEW,
        handler: () => VIEW_ACTIONS.EXPORT_VIEW.handler({ view }),
      },

      {
        ...VIEW_ACTIONS.SHARE_VIEW,
        handler: () => handleOpenShareModal(view, RESOURCE_TYPE.VIEW),
      },
      {
        ...VIEW_ACTIONS.VIEW_INFO,
        handler: () => handleOpenInfoModal(view, user),
      },
      {
        ...VIEW_ACTIONS.DELETE_VIEW,
        handler: () => handleDelete([view], RESOURCE_TYPE.VIEW, refetch),
      },
    ];
    if (workspace) {
      options.unshift({
        ...VIEW_ACTIONS.MOVE_VIEW,
        handler: () => handleMoveModal(view),
      });
    }
    return options.filter((option) => option.enabled({ view, userId: user?.id }));
  };
  const isDesignerAvailable = useIsOperatorEnabled();
  const workspaceSwitcherContext = useContext(WorkspaceModalContext);
  const { notify } = useNotification();
  const handleOpenViewInOperator = (viewId, viewName) => {
    if (!isDesignerAvailable) {
      notify({
        message: 'Designer is not available',
        event_type: EVENT_TYPES.ERROR,
      });
      return;
    }
    if (workspaceSwitcherContext?.closeModal) {
      workspaceSwitcherContext.closeModal();
    }

    openViewInExtension(viewId, viewName, Router);
  };
  const isInitialFetch = isFetching && page === 0;
  const isEmpty = totalCount === 0;
  const shouldRenderDesigns = !isEmpty && !isInitialFetch;
  const hasLoadError = isError && !isLoading && !isFetching;
  const { providerCapabilities } = useSelector((state) => state.ui);
  const { organization: currentOrganization } = useSelector((state) => state.ui);
  const providerUrl = providerCapabilities?.providerUrl;
  const [activeUsers] = useRoomActivity({
    providerUrl,
    getUserAccessToken: getUserAccessToken,
    getUserProfile: getUserProfile,
  });
  const [assignDesignToWorkspace] = useAssignDesignToWorkspaceMutation();
  const [assignViewToWorkspace] = useAssignViewToWorkspaceMutation();
  const router = useRouter();
  return (
    <>
      <DesignList data-testid="designs-list-item">
        {shouldRenderDesigns &&
          views?.map((view) => {
            const isPublished = view?.visibility === 'published';
            const isOwner = currentUser?.id === view?.userId;
            const canChangeVisibility = !isPublished && isOwner;

            return (
              <React.Fragment key={view?.id}>
                <DesignViewListItem
                  showOrganizationName={showOrganizationName}
                  showWorkspaceName={showWorkspaceName}
                  type="view"
                  selectedItem={view}
                  handleItemClick={() => {
                    handleOpenViewInOperator(view?.id, view?.name);
                  }}
                  canChangeVisibility={canChangeVisibility}
                  onVisibilityChange={async (value, selectedItem) => {
                    await handleUpdateViewVisibility({
                      value: value,
                      selectedResource: selectedItem,
                      updateView: updateView,
                    });
                    refetch();
                  }}
                  MenuComponent={
                    <MenuComponent
                      options={getMenuOptions({
                        view,
                        user: currentUser,
                        handleMoveModal,
                        handleOpenInfoModal,
                        handleOpenShareModal,
                        handleDelete,
                        refetch,
                      })}
                    />
                  }
                  activeUsers={activeUsers?.[view?.id]}
                  isMultiSelectMode={isMultiSelectMode}
                />
                <Divider light />
              </React.Fragment>
            );
          })}
        <LoadingContainer ref={loadingRef}>
          {isLoading || isInitialFetch ? (
            Array(10)
              .fill()
              .map((_, index) => (
                <DesignViewListItemSkeleton key={index} isMultiSelectMode={isMultiSelectMode} />
              ))
          ) : isFetching ? (
            <DesignViewListItemSkeleton isMultiSelectMode={isMultiSelectMode} />
          ) : (
            <></>
          )}
          {!hasMore && !isError && !isLoading && !isFetching && views?.length > 0 && !isEmpty && (
            <ListItemText secondary={`No more views to load`} style={{ padding: '1rem' }} />
          )}
        </LoadingContainer>

        {hasLoadError && <ListLoadError message="Unable to load views." onRetry={onRetry} />}

        {!isLoading && !isFetching && !isError && isEmpty && (
          <ListItem>
            <ListItemText primary={`No Views found`} style={{ textAlign: 'center' }} />
          </ListItem>
        )}
      </DesignList>
      <GhostContainer ref={ghostRef}>
        <GhostImage src="/static/img/designs/service-mesh-pattern.png" height={30} width={30} />
        <GhostText ref={ghostTextNodeRef}></GhostText>
      </GhostContainer>
      {shareModal && (
        <ShareModal
          resource={selectedView}
          handleClose={handleCloseShareModal}
          type={RESOURCE_TYPE.VIEW}
        />
      )}
      {infoModal && (
        <ViewInfoModal
          open={infoModal}
          closeModal={handleCloseInfoModal}
          viewId={selectedView?.id}
          viewName={selectedView?.name}
          metadata={selectedView?.metadata}
          refetch={refetch}
        />
      )}
      {moveModal && (
        <WorkspaceContentMoveModal
          currentWorkspace={workspace}
          selectedContent={selectedView}
          setWorkspaceContentMoveModal={setMoveModal}
          type={RESOURCE_TYPE.VIEW}
          workspaceContentMoveModal={moveModal}
          refetch={refetch}
          useGetWorkspacesQuery={useGetWorkspacesForMoveModalQuery}
          WorkspaceModalContext={WorkspaceModalContext}
          assignDesignToWorkspace={assignDesignToWorkspace}
          assignViewToWorkspace={assignViewToWorkspace}
          isCreateWorkspaceAllowed={isCreateWorkspaceAllowed}
          isMoveDesignAllowed={isAssignDesignsAllowed}
          isMoveViewAllowed={isAssignViewsAllowed}
          currentOrgId={currentOrganization?.id}
          notify={notify}
          router={router}
        />
      )}
      <PromptComponent ref={modalRef} />
    </>
  );
};

export default MainViewsContent;
