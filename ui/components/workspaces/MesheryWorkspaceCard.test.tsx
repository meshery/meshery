import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { teamsQuery, designsQuery, environmentsQuery, viewsQuery } = vi.hoisted(() => ({
  teamsQuery: vi.fn(),
  designsQuery: vi.fn(),
  environmentsQuery: vi.fn(),
  viewsQuery: vi.fn(),
}));

const resourceCountQueries = [teamsQuery, designsQuery, environmentsQuery, viewsQuery];

vi.mock('@/rtk-query/workspace', () => {
  const query = () => ({ data: undefined, isLoading: false });
  const mutation = () => [vi.fn()];
  const resourceCountQuery =
    (spy: typeof teamsQuery) =>
    (...args: unknown[]) => {
      spy(...args);
      return { data: undefined };
    };
  return {
    useGetEventsOfWorkspaceQuery: query,
    useGetDesignsOfWorkspaceQuery: resourceCountQuery(designsQuery),
    useGetEnvironmentsOfWorkspaceQuery: resourceCountQuery(environmentsQuery),
    useGetViewsOfWorkspaceQuery: resourceCountQuery(viewsQuery),
    useGetTeamsOfWorkspaceQuery: resourceCountQuery(teamsQuery),
    useAssignDesignToWorkspaceMutation: mutation,
    useAssignEnvironmentToWorkspaceMutation: mutation,
    useAssignTeamToWorkspaceMutation: mutation,
    useAssignViewToWorkspaceMutation: mutation,
    useUnassignDesignFromWorkspaceMutation: mutation,
    useUnassignEnvironmentFromWorkspaceMutation: mutation,
    useUnassignTeamFromWorkspaceMutation: mutation,
    useUnassignViewFromWorkspaceMutation: mutation,
  };
});

vi.mock('@sistent/sistent', async (importOriginal) => {
  // Keep Sistent's real isSoftDeleted: it is the rule under test.
  const { isSoftDeleted } = await importOriginal<typeof import('@sistent/sistent')>();
  const assignment = () => ({ isActivityOccurred: () => false });
  return {
    isSoftDeleted,
    DesignIcon: () => null,
    EnvironmentIcon: () => null,
    TeamsIcon: () => null,
    ViewIcon: () => null,
    AssignmentModal: () => null,
    WorkspaceCard: ({ workspaceDetails }: { workspaceDetails: { name: string } }) => (
      <div data-testid="workspace-card">{workspaceDetails.name}</div>
    ),
    useHasPermission: () => true,
    useTheme: () => ({
      palette: { background: { constant: { white: '#fff' }, supplementary: '#eee' }, text: {} },
    }),
    useDesignAssignment: assignment,
    useEnvironmentAssignment: assignment,
    useTeamAssignment: assignment,
    useViewAssignment: assignment,
  };
});

vi.mock('.', () => ({ WORKSPACE_ACTION_TYPES: { EDIT: 'edit' } }));

import MesheryWorkspaceCard from './MesheryWorkspaceCard';

const renderCard = (deletedAt: unknown) =>
  render(
    <MesheryWorkspaceCard
      workspaceDetails={{ id: 'ws-1', name: 'staging', deletedAt }}
      handleWorkspaceModalOpen={vi.fn()}
      handleDeleteWorkspaceConfirm={vi.fn()}
      handleBulkSelect={vi.fn()}
      selectedWorkspaces={[]}
    />,
  );

// Whether the card's last teams query was skipped.
const lastTeamsSkip = () => teamsQuery.mock.calls.at(-1)?.[1]?.skip;

const lastResourceCountSkip = () =>
  resourceCountQueries.map((query) => query.mock.calls.at(-1)?.[1]?.skip);

const expectEveryResourceCountCallSkipped = () => {
  resourceCountQueries.forEach((query) => {
    expect(query).toHaveBeenCalled();
    query.mock.calls.forEach((call) => {
      expect(call[1]?.skip).toBe(true);
    });
  });
};

describe('MesheryWorkspaceCard deletedAt', () => {
  beforeEach(() => {
    resourceCountQueries.forEach((query) => query.mockReset());
  });

  // The Local Provider sends deletedAt: null for a live workspace.
  it('renders a live workspace whose deletedAt is null', () => {
    renderCard(null);

    expect(screen.getByTestId('workspace-card')).toHaveTextContent('staging');
    expect(lastTeamsSkip()).toBe(false);
  });

  it('treats a deletedAt timestamp as deleted', () => {
    renderCard('2026-12-01T10:00:00Z');

    expect(screen.getByTestId('workspace-card')).toBeInTheDocument();
    expect(lastTeamsSkip()).toBe(true);
  });

  it('reads the sql.NullTime object shape', () => {
    renderCard({ Time: '0001-01-01T00:00:00Z', Valid: false });
    expect(lastTeamsSkip()).toBe(false);

    teamsQuery.mockReset();
    renderCard({ Time: '2026-12-01T10:00:00Z', Valid: true });
    expect(lastTeamsSkip()).toBe(true);
  });

  it('renders and fetches resource counts when deletedAt is undefined', () => {
    renderCard(undefined);

    expect(screen.getByTestId('workspace-card')).toHaveTextContent('staging');
    expect(lastResourceCountSkip()).toEqual([false, false, false, false]);
  });

  it('renders and fetches resource counts when deletedAt is omitted', () => {
    render(
      <MesheryWorkspaceCard
        workspaceDetails={{ id: 'ws-1', name: 'staging' }}
        handleWorkspaceModalOpen={vi.fn()}
        handleDeleteWorkspaceConfirm={vi.fn()}
        handleBulkSelect={vi.fn()}
        selectedWorkspaces={[]}
      />,
    );

    expect(screen.getByTestId('workspace-card')).toHaveTextContent('staging');
    expect(lastResourceCountSkip()).toEqual([false, false, false, false]);
  });

  it('treats a zero-time string deletedAt as deleted', () => {
    renderCard('0001-01-01T00:00:00Z');

    expect(screen.getByTestId('workspace-card')).toBeInTheDocument();
    expectEveryResourceCountCallSkipped();
  });

  it.each([
    ['an ISO timestamp string', '2026-12-01T10:00:00Z'],
    ['a sql.NullTime object with Valid true', { Time: '2026-12-01T10:00:00Z', Valid: true }],
  ])('skips every resource count call when deletedAt is %s', (_name, deletedAt) => {
    renderCard(deletedAt);

    expectEveryResourceCountCallSkipped();
  });
});
