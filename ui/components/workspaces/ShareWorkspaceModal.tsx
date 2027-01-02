/**
 * Workspace share modal wrapper.
 *
 * Thin adapter that wires Meshery's RTK Query hooks (resource access actors,
 * owner data, visibility mutations) into Sistent's `ShareModal` (aliased here
 * as `CatalogShare`). The dialog itself is rendered by Sistent, so this
 * wrapper does not compose a project-side modal primitive — doing so would
 * double-wrap the dialog and break the sharing behaviour.
 */
import { FC } from 'react';
import { ShareModal as CatalogShare } from '@sistent/sistent';
import { useUpdatePatternFileMutation } from '@/rtk-query/design';
import {
  useCreateAndRevokeResourceAccessRecordMutation,
  useGetAccessActorsInfoOfResourceQuery,
} from '@/rtk-query/resource';
import {
  useGetAllUsersQuery,
  useGetLoggedInUserQuery,
  useGetUserProfileSummaryByIdQuery,
} from '@/rtk-query/user';
import { useUpdateViewVisibilityMutation } from '@/rtk-query/view';
import { useNotification } from '@/utils/hooks/useNotification';
import { useGuardedDesignSave } from '@/utils/hooks/useGuardedDesignSave';
import {
  getShareableResourceRoute,
  handleUpdatePatternVisibility,
  handleUpdateViewVisibility,
} from './SpacesSwitcher/hooks';
import { MESHERY_CLOUD_PROD } from '@/constants/endpoints';
import { RESOURCE_TYPE } from '@/utils/Enum';

type Resource = {
  id?: string;
  name?: string;
  userId?: string;
  catalogData?: unknown;
  patternFile?: string;
};

/**
 * Sistent's `ShareModal` declares the error as a string, but reads the message
 * it shows from `error.error`.
 */
const toShareModalResult = (message?: string) =>
  ({ error: message ? { error: message } : undefined }) as unknown as { error: string };

type ShareWorkspaceModalInternalProps = {
  selectedResource: Resource | Resource[];
  dataName: string;
  handleShareModalClose: () => void;
};

export const ShareWorkspaceModal_: FC<ShareWorkspaceModalInternalProps> = ({
  selectedResource,
  dataName,
  handleShareModalClose,
}) => {
  const firstSelectedResource = Array.isArray(selectedResource)
    ? selectedResource[0]
    : selectedResource;
  const resourceType = dataName === 'design' ? 'pattern' : dataName;

  const { data: ownerData, isSuccess: isOwnerDataFetched } = useGetUserProfileSummaryByIdQuery(
    { id: firstSelectedResource?.userId },
    { skip: !firstSelectedResource?.userId },
  );

  const { data: accessActorsInfoOfResource, isSuccess: accessActorsFetched } =
    useGetAccessActorsInfoOfResourceQuery(
      {
        resourceId: firstSelectedResource?.id,
        resourceType: resourceType,
        actorType: 'users',
      },
      { skip: !firstSelectedResource?.id },
    );

  const { notify } = useNotification();
  const { data: currentUser } = useGetLoggedInUserQuery();
  const [updatePatterns] = useUpdatePatternFileMutation();
  const [handleResourceShare] = useCreateAndRevokeResourceAccessRecordMutation();
  const [updateView] = useUpdateViewVisibilityMutation();
  const { guardedSave } = useGuardedDesignSave(firstSelectedResource);

  const fetchAccessActors = () => {
    if (accessActorsFetched && isOwnerDataFetched) {
      return [ownerData, ...accessActorsInfoOfResource.users];
    }
    return [];
  };

  const shareableLink = getShareableResourceRoute(
    dataName,
    firstSelectedResource?.id,
    firstSelectedResource?.name,
  );

  const handleUpdateVisibility = async (value: string) => {
    if (!firstSelectedResource) {
      return toShareModalResult('No resource selected');
    }
    if (dataName === RESOURCE_TYPE.DESIGN) {
      const { error } = await guardedSave((expectedUpdatedAt) =>
        handleUpdatePatternVisibility({
          value,
          updatePatterns,
          selectedResource: { ...firstSelectedResource, updatedAt: expectedUpdatedAt },
        }),
      );
      return toShareModalResult(error);
    }
    if (dataName === RESOURCE_TYPE.VIEW) {
      const { error } = await handleUpdateViewVisibility({
        value,
        updateView,
        selectedResource: firstSelectedResource,
      });
      return toShareModalResult(error);
    }
    return toShareModalResult();
  };

  return (
    <CatalogShare
      selectedResource={selectedResource}
      dataName={dataName}
      resourceAccessMutator={handleResourceShare}
      notify={notify}
      handleShareModalClose={handleShareModalClose}
      currentUser={currentUser}
      shareableLink={shareableLink}
      useGetAllUsersQuery={useGetAllUsersQuery}
      ownerData={{ ...ownerData, userId: ownerData?.id }}
      fetchAccessActors={fetchAccessActors}
      hostURL={MESHERY_CLOUD_PROD}
      handleUpdateVisibility={handleUpdateVisibility}
    />
  );
};

export interface ShareWorkspaceModalProps {
  resource: Resource | Resource[];
  type: string;
  handleClose: () => void;
}

const ShareWorkspaceModal: FC<ShareWorkspaceModalProps> = ({ resource, type, handleClose }) => {
  return (
    <ShareWorkspaceModal_
      handleShareModalClose={handleClose}
      selectedResource={resource}
      dataName={type}
    />
  );
};

export default ShareWorkspaceModal;
