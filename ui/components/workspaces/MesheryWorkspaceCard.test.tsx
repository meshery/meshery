import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const teamsQuery = vi.fn();

vi.mock('@/rtk-query/workspace', () => {
  const query = () => ({ data: undefined, isLoading: false });
  const mutation = () => [vi.fn()];
  return {
    useGetEventsOfWorkspaceQuery: query,
    useGetDesignsOfWorkspaceQuery: query,
    useGetEnvironmentsOfWorkspaceQuery: query,
    useGetViewsOfWorkspaceQuery: query,
    useGetTeamsOfWorkspaceQuery: (...args: unknown[]) => {
      teamsQuery(...args);
      return { data: undefined };
    },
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

describe('MesheryWorkspaceCard deletedAt', () => {
  beforeEach(() => teamsQuery.mockReset());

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
});
