import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { BulkActions } from './BulkActions';

const dispatchMock = vi.fn();
const notifyMock = vi.fn();
const deleteEventsMutation = vi.fn();
const updateEventsMutation = vi.fn();

const sliceState = {
  events: [{ id: 'e1', description: 'Event 1', severity: 'informational', status: 'unread' }],
  areAllChecked: false,
  checkedEvents: [{ id: 'e1' }],
};

vi.mock('react-redux', () => ({
  useDispatch: () => dispatchMock,
  useSelector: (selector: any) => selector({}),
}));

vi.mock('../../../store/slices/events', () => ({
  selectAreAllEventsChecked: () => sliceState.areAllChecked,
  selectCheckedEvents: () => sliceState.checkedEvents,
  selectEvents: () => sliceState.events,
  updateCheckAllEvents: (payload: boolean) => ({
    type: 'events/updateCheckAllEvents',
    payload,
  }),
}));

vi.mock('../../../rtk-query/notificationCenter', () => ({
  useDeleteEventsMutation: () => [deleteEventsMutation, { isLoading: false }],
  useUpdateEventsMutation: () => [updateEventsMutation, { isLoading: false }],
}));

vi.mock('../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: notifyMock }),
}));

vi.mock('../../shared/Modal/ConfirmModal', () => ({
  default: () => null,
}));

const defaultDeleteAllRun = {
  deleteAll: vi.fn(),
  isPending: false,
  error: null,
};

describe('BulkActions', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    sliceState.events = [
      { id: 'e1', description: 'Event 1', severity: 'informational', status: 'unread' },
    ];
    sliceState.checkedEvents = [{ id: 'e1' }];
    sliceState.areAllChecked = false;
    deleteEventsMutation.mockResolvedValue({ data: {} });
    updateEventsMutation.mockResolvedValue({ data: {} });
  });

  it('exposes accessible names on all bulk action icon buttons', () => {
    render(<BulkActions deleteAllRun={defaultDeleteAllRun} />);

    expect(
      screen.getByRole('button', { name: 'Delete selected notifications' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Mark selected notifications as read' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Mark selected notifications as unread' }),
    ).toBeInTheDocument();
  });

  it('triggers bulk delete and status mutations via accessible button names', async () => {
    render(<BulkActions deleteAllRun={defaultDeleteAllRun} />);

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Delete selected notifications' }));
    });
    expect(deleteEventsMutation).toHaveBeenCalledWith({ ids: ['e1'] });

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Mark selected notifications as read' }));
    });
    expect(updateEventsMutation).toHaveBeenCalledWith({
      ids: ['e1'],
      updatedFields: { status: 'read' },
    });

    await act(async () => {
      fireEvent.click(
        screen.getByRole('button', { name: 'Mark selected notifications as unread' }),
      );
    });
    expect(updateEventsMutation).toHaveBeenCalledWith({
      ids: ['e1'],
      updatedFields: { status: 'unread' },
    });
  });
});
