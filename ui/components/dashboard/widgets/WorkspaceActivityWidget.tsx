import React, { useCallback, useMemo, useState } from 'react';
import { Keys } from '@meshery/schemas/permissions';
import { useHasPermission, WorkspaceActivityCard } from '@sistent/sistent';
import { useGetEventsOfWorkspaceQuery, useGetWorkspacesQuery } from '@/rtk-query/workspace';
import { useSelector } from 'react-redux';
import type { RootState } from '../../../store';
import WidgetErrorFallback from './WidgetErrorFallback';

type WorkspaceChangeHandler = NonNullable<
  React.ComponentProps<typeof WorkspaceActivityCard>['handleWorkspaceChange']
>;

// Deep links for each activity row (layer5io/meshery-cloud#3875). The designer
// URL matches models.DesignLink and MyDesignsWidget. The workspaces page has no
// per-id route, so every workspace opens the list. There is no in-app profile
// for a user id, so getUserPath is omitted and the user stays plain text.
const workspaceActivityLinkBuilders = {
  getDesignPath: (designId: string) =>
    designId ? `/extension/meshmap?mode=design&design=${encodeURIComponent(designId)}` : undefined,
  getWorkspacePath: (workspaceId: string) => (workspaceId ? '/management/workspaces' : undefined),
};

const WorkspaceActivityWidget = () => {
  const { organization: currentOrg } = useSelector((state: RootState) => state.ui);
  const canViewWorkspaces = useHasPermission(Keys.WorkspaceManagementViewWorkspace);
  const {
    data: workspaces,
    isError: isWorkspacesError,
    isLoading: isWorkspacesLoading,
  } = useGetWorkspacesQuery(
    { orgId: currentOrg?.id, pagesize: 'all' },
    { skip: !currentOrg?.id || !canViewWorkspaces },
  );

  const workspaceOptions = useMemo(
    () => (canViewWorkspaces ? (workspaces?.workspaces ?? []) : []),
    [canViewWorkspaces, workspaces?.workspaces],
  );
  const [selectedWorkspace, setSelectedWorkspace] = useState('');
  const activeWorkspaceId = useMemo(() => {
    if (
      selectedWorkspace &&
      workspaceOptions.some((workspace) => workspace.id === selectedWorkspace)
    ) {
      return selectedWorkspace;
    }

    return workspaceOptions[0]?.id ?? '';
  }, [selectedWorkspace, workspaceOptions]);

  const {
    data: events,
    isLoading: isEventsLoading,
    isError: isEventsError,
  } = useGetEventsOfWorkspaceQuery(
    {
      workspaceId: activeWorkspaceId,
      pagesize: 5,
    },
    {
      skip: !canViewWorkspaces || !activeWorkspaceId,
    },
  );

  const handleWorkspaceChange = useCallback<WorkspaceChangeHandler>((event) => {
    setSelectedWorkspace(String(event.target.value));
  }, []);

  if (canViewWorkspaces && isWorkspacesError) {
    return (
      <WidgetErrorFallback
        widgetTitle="Workspace Activity"
        message="Unable to load your workspaces. Please try again later."
      />
    );
  }

  return (
    <WorkspaceActivityCard
      selectedWorkspace={activeWorkspaceId}
      handleWorkspaceChange={handleWorkspaceChange}
      activities={canViewWorkspaces && !isEventsError ? (events?.data ?? []) : []}
      workspaces={workspaceOptions}
      isEventsLoading={canViewWorkspaces && (isEventsLoading || isWorkspacesLoading)}
      workspacePagePath="/management/workspaces"
      linkBuilders={workspaceActivityLinkBuilders}
    />
  );
};

export default WorkspaceActivityWidget;
