import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const getTeamsOfWorkspaceQuery = vi.fn();
const getEnvironmentsOfWorkspaceQuery = vi.fn();
const getDesignsOfWorkspaceQuery = vi.fn();
const getViewsOfWorkspaceQuery = vi.fn();
const getEventsOfWorkspaceQuery = vi.fn();
const noopMutation = [vi.fn()];

vi.mock('@/rtk-query/workspace', () => ({
  useGetTeamsOfWorkspaceQuery: (...args: unknown[]) => getTeamsOfWorkspaceQuery(...args),
  useGetEnvironmentsOfWorkspaceQuery: (...args: unknown[]) =>
    getEnvironmentsOfWorkspaceQuery(...args),
  useGetDesignsOfWorkspaceQuery: (...args: unknown[]) => getDesignsOfWorkspaceQuery(...args),
  useGetViewsOfWorkspaceQuery: (...args: unknown[]) => getViewsOfWorkspaceQuery(...args),
  useGetEventsOfWorkspaceQuery: (...args: unknown[]) => getEventsOfWorkspaceQuery(...args),
  useAssignTeamToWorkspaceMutation: () => noopMutation,
  useUnassignTeamFromWorkspaceMutation: () => noopMutation,
  useAssignEnvironmentToWorkspaceMutation: () => noopMutation,
  useUnassignEnvironmentFromWorkspaceMutation: () => noopMutation,
  useAssignDesignToWorkspaceMutation: () => noopMutation,
  useUnassignDesignFromWorkspaceMutation: () => noopMutation,
  useAssignViewToWorkspaceMutation: () => noopMutation,
  useUnassignViewFromWorkspaceMutation: () => noopMutation,
}));

vi.mock('.', () => ({
  WORKSPACE_ACTION_TYPES: { EDIT: 'EDIT', CREATE: 'CREATE' },
}));

vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));

vi.mock('@sistent/sistent', () => ({
  DesignIcon: () => null,
  EnvironmentIcon: () => null,
  TeamsIcon: () => null,
  ViewIcon: () => null,
  AssignmentModal: () => null,
  WorkspaceCard: ({ workspaceDetails }: any) => (
    <div data-testid="workspace-card">{workspaceDetails.name}</div>
  ),
  useHasPermission: () => true,
  useTeamAssignment: () => ({
    assignModal: false,
    handleAssignModal: vi.fn(),
    handleAssignModalClose: vi.fn(),
    data: [],
    workspaceData: [],
    assignedItems: [],
    handleAssignData: vi.fn(),
    handleAssignablePage: vi.fn(),
    handleAssignedPage: vi.fn(),
    handleAssign: vi.fn(),
    disableTransferButton: false,
  }),
  useEnvironmentAssignment: () => ({
    assignModal: false,
    handleAssignModal: vi.fn(),
    handleAssignModalClose: vi.fn(),
    data: [],
    workspaceData: [],
    assignedItems: [],
    handleAssignData: vi.fn(),
    handleAssignablePage: vi.fn(),
    handleAssignedPage: vi.fn(),
    handleAssign: vi.fn(),
    disableTransferButton: false,
  }),
  useDesignAssignment: () => ({
    assignModal: false,
    handleAssignModal: vi.fn(),
    handleAssignModalClose: vi.fn(),
    data: { totalCount: 0 },
    workspaceData: { totalCount: 0 },
    assignedItems: [],
    handleAssignData: vi.fn(),
    handleAssignablePage: vi.fn(),
    handleAssignedPage: vi.fn(),
    handleAssign: vi.fn(),
    disableTransferButton: false,
    isActivityOccurred: () => false,
  }),
  useViewAssignment: () => ({
    assignModal: false,
    handleAssignModal: vi.fn(),
    handleAssignModalClose: vi.fn(),
    data: { totalCount: 0 },
    workspaceData: { totalCount: 0 },
    assignedItems: [],
    handleAssignData: vi.fn(),
    handleAssignablePage: vi.fn(),
    handleAssignedPage: vi.fn(),
    handleAssign: vi.fn(),
    disableTransferButton: false,
    isActivityOccurred: () => false,
  }),
  useTheme: () => ({
    palette: {
      background: {
        constant: { white: '#fff' },
        supplementary: '#eee',
      },
      text: {
        secondary: '#666',
      },
    },
  }),
}));

import MesheryWorkspaceCard from './MesheryWorkspaceCard';

const baseProps = {
  handleWorkspaceModalOpen: vi.fn(),
  handleDeleteWorkspaceConfirm: vi.fn(),
  handleBulkSelect: vi.fn(),
  selectedWorkspaces: [],
};

describe('MesheryWorkspaceCard', () => {
  beforeEach(() => {
    getTeamsOfWorkspaceQuery.mockReturnValue({ data: { totalCount: 0 } });
    getEnvironmentsOfWorkspaceQuery.mockReturnValue({ data: { totalCount: 0 } });
    getDesignsOfWorkspaceQuery.mockReturnValue({ data: { totalCount: 0 } });
    getViewsOfWorkspaceQuery.mockReturnValue({ data: { totalCount: 0 } });
    getEventsOfWorkspaceQuery.mockReturnValue({ data: { data: [] }, isLoading: false });
  });

  it.each([
    ['null', null],
    ['undefined', undefined],
    ['nullable time object with Valid: false', { Time: '0001-01-01T00:00:00Z', Valid: false }],
  ])('renders and loads counts when deletedAt is %s', (_label, deletedAt) => {
    render(
      <MesheryWorkspaceCard
        {...baseProps}
        workspaceDetails={{ id: 'ws-1', name: 'Active Workspace', deletedAt }}
      />,
    );

    expect(screen.getByTestId('workspace-card')).toHaveTextContent('Active Workspace');
    expect(getTeamsOfWorkspaceQuery).toHaveBeenLastCalledWith(
      { workspaceId: 'ws-1', pagesize: 1 },
      { skip: false },
    );
    expect(getEnvironmentsOfWorkspaceQuery).toHaveBeenLastCalledWith(
      { workspaceId: 'ws-1', pagesize: 1 },
      { skip: false },
    );
    expect(getDesignsOfWorkspaceQuery).toHaveBeenLastCalledWith(
      { workspaceId: 'ws-1', pagesize: 1 },
      { skip: false },
    );
    expect(getViewsOfWorkspaceQuery).toHaveBeenLastCalledWith(
      { workspaceId: 'ws-1', pagesize: 1 },
      { skip: false },
    );
  });

  it.each([
    ['nullable time object with Valid: true', { Time: '2026-01-15T12:00:00Z', Valid: true }],
    ['ISO timestamp string', '2026-01-15T12:00:00Z'],
  ])('skips workspace count queries when deletedAt is %s', (_label, deletedAt) => {
    render(
      <MesheryWorkspaceCard
        {...baseProps}
        workspaceDetails={{ id: 'ws-2', name: 'Deleted Workspace', deletedAt }}
      />,
    );

    expect(screen.getByTestId('workspace-card')).toHaveTextContent('Deleted Workspace');
    expect(getTeamsOfWorkspaceQuery).toHaveBeenLastCalledWith(
      { workspaceId: 'ws-2', pagesize: 1 },
      { skip: true },
    );
    expect(getEnvironmentsOfWorkspaceQuery).toHaveBeenLastCalledWith(
      { workspaceId: 'ws-2', pagesize: 1 },
      { skip: true },
    );
    expect(getDesignsOfWorkspaceQuery).toHaveBeenLastCalledWith(
      { workspaceId: 'ws-2', pagesize: 1 },
      { skip: true },
    );
    expect(getViewsOfWorkspaceQuery).toHaveBeenLastCalledWith(
      { workspaceId: 'ws-2', pagesize: 1 },
      { skip: true },
    );
  });
});
