import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const getTeamsOfWorkspaceQuery = vi.fn();
const getEnvironmentsOfWorkspaceQuery = vi.fn();
const getDesignsOfWorkspaceQuery = vi.fn();
const getViewsOfWorkspaceQuery = vi.fn();

const resourceCountQueries = [
  getTeamsOfWorkspaceQuery,
  getEnvironmentsOfWorkspaceQuery,
  getDesignsOfWorkspaceQuery,
  getViewsOfWorkspaceQuery,
];

vi.mock('@/rtk-query/workspace', () => ({
  useGetTeamsOfWorkspaceQuery: (...args: unknown[]) => getTeamsOfWorkspaceQuery(...args),
  useGetEnvironmentsOfWorkspaceQuery: (...args: unknown[]) =>
    getEnvironmentsOfWorkspaceQuery(...args),
  useGetDesignsOfWorkspaceQuery: (...args: unknown[]) => getDesignsOfWorkspaceQuery(...args),
  useGetViewsOfWorkspaceQuery: (...args: unknown[]) => getViewsOfWorkspaceQuery(...args),
  useGetEventsOfWorkspaceQuery: () => ({ data: undefined, isLoading: false }),
  useAssignDesignToWorkspaceMutation: vi.fn(),
  useAssignEnvironmentToWorkspaceMutation: vi.fn(),
  useAssignTeamToWorkspaceMutation: vi.fn(),
  useAssignViewToWorkspaceMutation: vi.fn(),
  useUnassignDesignFromWorkspaceMutation: vi.fn(),
  useUnassignEnvironmentFromWorkspaceMutation: vi.fn(),
  useUnassignTeamFromWorkspaceMutation: vi.fn(),
  useUnassignViewFromWorkspaceMutation: vi.fn(),
}));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const { isSoftDeleted } = await importOriginal<typeof import('@sistent/sistent')>();
  const useAssignment = () => ({ isActivityOccurred: () => false });

  return {
    isSoftDeleted,
    AssignmentModal: () => null,
    DesignIcon: () => null,
    EnvironmentIcon: () => null,
    TeamsIcon: () => null,
    ViewIcon: () => null,
    WorkspaceCard: ({ workspaceDetails }: any) => (
      <div data-testid="workspace-card">{workspaceDetails.name}</div>
    ),
    useDesignAssignment: useAssignment,
    useEnvironmentAssignment: useAssignment,
    useTeamAssignment: useAssignment,
    useViewAssignment: useAssignment,
    useHasPermission: () => true,
    useTheme: () => ({
      palette: {
        background: { constant: { white: 'white' }, supplementary: 'supplementary' },
        text: { secondary: 'secondary' },
      },
    }),
  };
});

vi.mock('.', () => ({
  WORKSPACE_ACTION_TYPES: { CREATE: 'create', EDIT: 'edit' },
}));

import MesheryWorkspaceCard from './MesheryWorkspaceCard';

const baseWorkspace = { id: 'ws-1', name: 'dev' };

describe('MesheryWorkspaceCard', () => {
  beforeEach(() => {
    resourceCountQueries.forEach((query) => {
      query.mockReset();
      query.mockReturnValue({ data: { totalCount: 1 } });
    });
  });

  const renderComponent = (workspaceDetails: any) =>
    render(
      <MesheryWorkspaceCard
        workspaceDetails={workspaceDetails}
        handleWorkspaceModalOpen={() => {}}
        handleDeleteWorkspaceConfirm={() => {}}
        handleBulkSelect={() => {}}
        selectedWorkspaces={[]}
      />,
    );

  // render flushes the effect that sets skip, so the last call holds the final value.
  const expectResourceCountSkip = (skip: boolean) => {
    resourceCountQueries.forEach((query) => {
      expect(query).toHaveBeenLastCalledWith({ workspaceId: 'ws-1', pagesize: 1 }, { skip });
    });
  };

  const expectResourceCountAlwaysSkipped = () => {
    resourceCountQueries.forEach((query) => {
      expect(query).toHaveBeenCalled();
      query.mock.calls.forEach((args) => {
        expect(args).toEqual([{ workspaceId: 'ws-1', pagesize: 1 }, { skip: true }]);
      });
    });
  };

  it('renders and fetches resource counts when deletedAt is null', () => {
    expect(() => renderComponent({ ...baseWorkspace, deletedAt: null })).not.toThrow();

    expect(screen.getByTestId('workspace-card')).toHaveTextContent('dev');
    expectResourceCountSkip(false);
  });

  it.each([
    ['undefined', { ...baseWorkspace, deletedAt: undefined }],
    ['omitted', baseWorkspace],
  ])('renders and fetches resource counts when deletedAt is %s', (_name, workspaceDetails) => {
    expect(() => renderComponent(workspaceDetails)).not.toThrow();

    expect(screen.getByTestId('workspace-card')).toHaveTextContent('dev');
    expectResourceCountSkip(false);
  });

  it('treats a legacy deletedAt object with Valid: false as active', () => {
    const deletedAt = { Valid: false, Time: '0001-01-01T00:00:00Z' };
    expect(() => renderComponent({ ...baseWorkspace, deletedAt })).not.toThrow();

    expect(screen.getByTestId('workspace-card')).toBeInTheDocument();
    expectResourceCountSkip(false);
  });

  it('treats a legacy deletedAt object with Valid: true as deleted', () => {
    const deletedAt = { Valid: true, Time: '2026-01-15T12:00:00Z' };
    expect(() => renderComponent({ ...baseWorkspace, deletedAt })).not.toThrow();

    expect(screen.getByTestId('workspace-card')).toBeInTheDocument();
    expectResourceCountAlwaysSkipped();
  });

  it('treats an ISO timestamp string deletedAt as deleted', () => {
    const deletedAt = '2026-01-15T12:00:00Z';
    expect(() => renderComponent({ ...baseWorkspace, deletedAt })).not.toThrow();

    expect(screen.getByTestId('workspace-card')).toBeInTheDocument();
    expectResourceCountAlwaysSkipped();
  });

  it('treats a zero-time string deletedAt as deleted', () => {
    const deletedAt = '0001-01-01T00:00:00Z';
    expect(() => renderComponent({ ...baseWorkspace, deletedAt })).not.toThrow();

    expect(screen.getByTestId('workspace-card')).toBeInTheDocument();
    expectResourceCountAlwaysSkipped();
  });
});
