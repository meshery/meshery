import React from 'react';
import { render } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import ShareWorkspaceModal from './ShareWorkspaceModal';

const updatePatterns = vi.fn();
const updateView = vi.fn();
const getAccessActorsInfoOfResourceQuery = vi.fn();
let shareModalProps: any;

// The visibility helpers in ./SpacesSwitcher/hooks are deliberately not mocked: the
// test follows the modal's handler down to the argument the mutation receives.
vi.mock('@sistent/sistent', () => ({
  ShareModal: (props: any) => {
    shareModalProps = props;
    return null;
  },
  DesignIcon: () => null,
  ViewIcon: () => null,
  PROMPT_VARIANTS: { DANGER: 'danger' },
  useTheme: () => ({}),
}));

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [updatePatterns],
  useDeletePatternFileMutation: () => [vi.fn()],
}));

vi.mock('@/rtk-query/view', () => ({
  useUpdateViewVisibilityMutation: () => [updateView],
  useDeleteViewMutation: () => [vi.fn()],
}));

vi.mock('@/rtk-query/resource', () => ({
  useCreateAndRevokeResourceAccessRecordMutation: () => [vi.fn()],
  useGetAccessActorsInfoOfResourceQuery: (...args: unknown[]) =>
    getAccessActorsInfoOfResourceQuery(...args),
}));

vi.mock('@/rtk-query/user', () => ({
  useGetAllUsersQuery: vi.fn(),
  useGetLoggedInUserQuery: () => ({ data: { id: 'user-1' } }),
  useGetUserProfileSummaryByIdQuery: () => ({ data: { id: 'user-1' }, isSuccess: true }),
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('@/constants/endpoints', () => ({ MESHERY_CLOUD_PROD: 'https://cloud.example.com' }));

vi.mock('@/utils/Enum', () => ({
  APP_MODE: { DESIGN: 'design', OPERATOR: 'operator' },
  RESOURCE_TYPE: { DESIGN: 'design', VIEW: 'view', CATALOG: 'catalog' },
}));

vi.mock('@/utils/utils', () => ({
  isInOperatorMode: () => false,
  parseDesignFile: (value: string) => JSON.parse(value),
}));

vi.mock('lib/event-types', () => ({ EVENT_TYPES: {} }));

vi.mock('css/icons.styles', () => ({ iconMedium: {} }));

vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));

vi.mock('@/utils/fileDownloader', () => ({ default: vi.fn(), downloadFileFromContent: vi.fn() }));

const design = {
  id: 'p-1',
  name: 'my design',
  userId: 'user-1',
  catalogData: { type: 'deployment' },
  patternFile: JSON.stringify({ name: 'my design' }),
};

describe('ShareWorkspaceModal visibility updates', () => {
  beforeEach(() => {
    updatePatterns.mockReset().mockResolvedValue({});
    updateView.mockReset().mockResolvedValue({});
    getAccessActorsInfoOfResourceQuery
      .mockReset()
      .mockReturnValue({ data: { users: [] }, isSuccess: true });
    shareModalProps = undefined;
  });

  it('sends the design and its new visibility as updateBody, the key the mutation posts', async () => {
    render(<ShareWorkspaceModal resource={design} type="design" handleClose={vi.fn()} />);

    await shareModalProps.handleUpdateVisibility('public');

    expect(updatePatterns).toHaveBeenCalledWith({
      updateBody: {
        id: 'p-1',
        name: 'my design',
        catalogData: { type: 'deployment' },
        designFile: { name: 'my design' },
        visibility: 'public',
      },
    });
    expect(updateView).not.toHaveBeenCalled();
  });

  it('changes the visibility twice while it stays open', async () => {
    updatePatterns.mockResolvedValueOnce({ data: [{ id: 'p-1', updatedAt: 't2' }] });
    render(
      <ShareWorkspaceModal
        resource={{ ...design, updatedAt: 't1' }}
        type="design"
        handleClose={vi.fn()}
      />,
    );

    await shareModalProps.handleUpdateVisibility('public');
    await shareModalProps.handleUpdateVisibility('private');

    const sent = updatePatterns.mock.calls.map(([request]) => request.updateBody.expectedUpdatedAt);
    expect(sent).toEqual(['t1', 't2']);
  });

  // Sistent's ShareModal shows `error.error` after "Failed to update visibility.".
  it.each([
    { type: 'design', resource: { ...design, updatedAt: 't1' }, mutation: updatePatterns },
    { type: 'view', resource: { id: 'v-1' }, mutation: updateView },
  ])(
    'gives the modal the reason a $type visibility change was refused',
    async ({ type, resource, mutation }) => {
      const reason = 'Someone else changed it since you opened it.';
      mutation.mockResolvedValueOnce({ error: { status: 409, data: { error: reason } } });
      render(<ShareWorkspaceModal resource={resource} type={type} handleClose={vi.fn()} />);

      const refused = await shareModalProps.handleUpdateVisibility('public');
      expect(refused).toEqual({ error: { error: reason } });

      const saved = await shareModalProps.handleUpdateVisibility('public');
      expect(saved.error).toBeUndefined();
    },
  );

  it('sends a view visibility change through the view mutation', async () => {
    render(<ShareWorkspaceModal resource={{ id: 'v-1' }} type="view" handleClose={vi.fn()} />);

    await shareModalProps.handleUpdateVisibility('private');

    expect(updateView).toHaveBeenCalledWith({ id: 'v-1', body: { visibility: 'private' } });
    expect(updatePatterns).not.toHaveBeenCalled();
  });

  it('uses the first resource when given a list', async () => {
    render(<ShareWorkspaceModal resource={[design]} type="design" handleClose={vi.fn()} />);

    await shareModalProps.handleUpdateVisibility('private');

    expect(updatePatterns.mock.calls[0][0].updateBody).toMatchObject({
      id: 'p-1',
      visibility: 'private',
    });
  });

  it('returns an error and calls no mutation when the list is empty', async () => {
    render(<ShareWorkspaceModal resource={[]} type="design" handleClose={vi.fn()} />);

    await expect(shareModalProps.handleUpdateVisibility('public')).resolves.toEqual({
      error: { error: 'No resource selected' },
    });
    expect(updatePatterns).not.toHaveBeenCalled();
    expect(updateView).not.toHaveBeenCalled();
  });

  it('skips the access actors query when resource is undefined', () => {
    render(<ShareWorkspaceModal resource={undefined} type="design" handleClose={vi.fn()} />);

    expect(getAccessActorsInfoOfResourceQuery).toHaveBeenCalledWith(
      { resourceId: undefined, resourceType: 'pattern', actorType: 'users' },
      { skip: true },
    );
  });

  it('skips the access actors query when resource has no id', () => {
    render(
      <ShareWorkspaceModal resource={{ name: 'no-id' }} type="design" handleClose={vi.fn()} />,
    );

    expect(getAccessActorsInfoOfResourceQuery).toHaveBeenCalledWith(
      { resourceId: undefined, resourceType: 'pattern', actorType: 'users' },
      { skip: true },
    );
  });

  it('does not skip the access actors query when resource has a valid id', () => {
    render(<ShareWorkspaceModal resource={design} type="design" handleClose={vi.fn()} />);

    expect(getAccessActorsInfoOfResourceQuery).toHaveBeenCalledWith(
      { resourceId: 'p-1', resourceType: 'pattern', actorType: 'users' },
      { skip: false },
    );
  });
});
