import React, { useState } from 'react';
import {
  Box,
  Button,
  Checkbox,
  CircularProgress,
  Collapse,
  CustomTooltip,
  DeleteIcon,
  IconButton,
  Typography,
} from '@sistent/sistent';
import { useDispatch, useSelector } from 'react-redux';
import DoneIcon from '../../../assets/icons/DoneIcon';
import ReadIcon from '../../../assets/icons/ReadIcon';
import UnreadIcon from '../../../assets/icons/UnreadIcon';
import { iconMedium } from '../../../css/icons.styles';
import { EVENT_TYPES } from '../../../lib/event-types';
import {
  useDeleteEventsMutation,
  useGetEventsSummaryQuery,
  useMarkAllEventsReadMutation,
  useUpdateEventsMutation,
} from '../../../rtk-query/notificationCenter';
import {
  selectAreAllEventsChecked,
  selectCheckedEvents,
  selectEvents,
  updateCheckAllEvents,
} from '../../../store/slices/events';
import { useNotification } from '../../../utils/hooks/useNotification';
import { formatApiError } from '../../../utils/helpers/meshkitError';
import ConfirmModal from '../../shared/Modal/ConfirmModal';
import { STATUS } from './constants';

export const RetryAlert = ({ message, onRetry, disabled = false }) => (
  <Box
    role="alert"
    sx={{
      display: 'flex',
      flexDirection: 'column',
      alignItems: 'center',
      gap: '0.5rem',
      padding: '1rem',
    }}
  >
    <Typography variant="body2">{message}</Typography>
    {onRetry && (
      <Button variant="outlined" size="small" disabled={disabled} onClick={onRetry}>
        Retry
      </Button>
    )}
  </Box>
);

const BulkActionButton = ({
  isLoading,
  isDisabled,
  isActionInProgress,
  tooltip,
  Icon,
  onClick,
}) => {
  const disabled = isDisabled || isActionInProgress;
  if (isLoading) {
    return (
      <Box sx={iconMedium}>
        <CircularProgress size={iconMedium.height} />
      </Box>
    );
  }
  return (
    <CustomTooltip title={tooltip} placement="top">
      <div>
        <IconButton
          onClick={onClick}
          disabled={disabled}
          sx={{ '& svg': { opacity: disabled ? 0.5 : 1 } }}
        >
          <Icon {...iconMedium} fill="currentColor" />
        </IconButton>
      </div>
    </CustomTooltip>
  );
};

export const BulkActions = ({
  deleteAllRun: { deleteAll, isPending: isDeletingAll, error },
  isFilterLoading = false,
  onMarkedAllRead = () => {},
}) => {
  const checkedEvents = useSelector(selectCheckedEvents);
  const noEventsPresent = useSelector((state) => selectEvents(state).length === 0);
  const [deleteEvents, { isLoading: isDeleting }] = useDeleteEventsMutation();
  const [updateEvents, { isLoading: isUpdatingStatus }] = useUpdateEventsMutation();
  const [markAllAsRead, { isLoading: isMarkingAllRead }] = useMarkAllEventsReadMutation();
  const currentFilters = useSelector((state) => state.events?.current_view?.filters);
  const { data: summary } = useGetEventsSummaryQuery({ status: STATUS.UNREAD });
  const unreadCount = (summary?.countBySeverityLevel || []).reduce(
    (total, item) => total + (item.count || 0),
    0,
  );

  // Stores which status update is in flight so only the matching action button shows a spinner.
  const [currentOngoingUpdate, setCurrentOngoingUpdate] = useState(null);
  const isActionInProgress = isDeleting || isUpdatingStatus || isDeletingAll || isMarkingAllRead;
  const [isConfirmOpen, setIsConfirmOpen] = useState(false);
  const requestDeleteAll = () => {
    if (!isActionInProgress) setIsConfirmOpen(true);
  };
  const confirmDeleteAll = () => {
    if (isActionInProgress) return;
    setIsConfirmOpen(false);
    deleteAll();
  };

  const { notify } = useNotification();
  const dispatch = useDispatch();
  const areAllEventsChecked = useSelector(selectAreAllEventsChecked);
  const handleCheckboxChange = (_e, v) => {
    dispatch(updateCheckAllEvents(v));
  };
  const resetSelection = () => {
    dispatch(updateCheckAllEvents(false));
  };

  const formatBulkFailureMessage = (failureMessage, err) => {
    if (!err) return failureMessage;
    const formatted = typeof err === 'string' ? err.trim() : formatApiError(err, '').message;
    const detail =
      formatted && formatted !== 'An unexpected error occurred'
        ? formatted
        : err?.status !== undefined && err?.status !== null
          ? `status ${err.status}`
          : '';
    return detail ? `${failureMessage}: ${detail}` : failureMessage;
  };

  const runBulkAction = async (action, failureMessage) => {
    try {
      const result = await action();
      if (result?.error) {
        notify({
          message: formatBulkFailureMessage(failureMessage, result.error),
          event_type: EVENT_TYPES.ERROR,
        });
        return;
      }
      resetSelection();
    } catch (err) {
      notify({
        message: formatBulkFailureMessage(failureMessage, err),
        event_type: EVENT_TYPES.ERROR,
      });
    }
  };

  const handleDelete = () => {
    return runBulkAction(
      () =>
        deleteEvents({
          ids: checkedEvents.map((e) => e.id),
        }),
      'Failed to delete selected notifications',
    );
  };

  const handleChangeStatus = (status) => {
    setCurrentOngoingUpdate(status);
    return runBulkAction(
      () =>
        updateEvents({
          ids: checkedEvents.map((e) => e.id),
          updatedFields: {
            status,
          },
        }),
      `Failed to mark selected notifications as ${status}`,
    ).finally(() => {
      setCurrentOngoingUpdate(null);
    });
  };

  const handleMarkAllAsRead = async () => {
    try {
      await markAllAsRead().unwrap();
    } catch {
      // Reported to the user by the global rtkErrorMiddleware
      return;
    }
    resetSelection();
    // The server decides which events were marked, so refresh from it
    onMarkedAllRead();
  };

  const isReadView = currentFilters?.status === STATUS.READ;
  const showMarkAll = !isReadView && !isFilterLoading && unreadCount > 0;

  return (
    <>
      <Box
        sx={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          padding: '0.15rem',
        }}
      >
        {!noEventsPresent && (
          <Box sx={{ display: 'flex', alignItems: 'center' }}>
            <Checkbox
              checked={areAllEventsChecked}
              color="primary"
              disabled={isDeletingAll}
              onChange={handleCheckboxChange}
            />
            <Typography variant="body2">
              {areAllEventsChecked
                ? `Selected ${checkedEvents.length} notifications`
                : 'Select All'}
            </Typography>
          </Box>
        )}
        <Collapse in={checkedEvents.length > 0} sx={{ marginLeft: 'auto', marginRight: '1rem' }}>
          <Box sx={{ display: 'flex', gap: '1rem', alignItems: 'center' }}>
            <BulkActionButton
              tooltip="Delete selected notifications"
              Icon={DeleteIcon}
              isLoading={isDeleting}
              isActionInProgress={isActionInProgress}
              onClick={handleDelete}
            />
            <BulkActionButton
              tooltip="Mark selected notifications as read"
              Icon={ReadIcon}
              isLoading={isUpdatingStatus && currentOngoingUpdate == STATUS.READ}
              isActionInProgress={isActionInProgress}
              onClick={() => handleChangeStatus(STATUS.READ)}
            />
            <BulkActionButton
              tooltip="Mark selected notifications as unread"
              Icon={UnreadIcon}
              isLoading={isUpdatingStatus && currentOngoingUpdate == STATUS.UNREAD}
              isActionInProgress={isActionInProgress}
              onClick={() => handleChangeStatus(STATUS.UNREAD)}
            />
          </Box>
        </Collapse>
        {showMarkAll && (
          <Box sx={{ marginRight: '1rem' }}>
            <BulkActionButton
              tooltip="Mark all notifications as read"
              Icon={DoneIcon}
              isLoading={isMarkingAllRead}
              isActionInProgress={isActionInProgress}
              onClick={handleMarkAllAsRead}
            />
          </Box>
        )}
        <Button
          variant="text"
          size="small"
          color="error"
          aria-busy={isDeletingAll}
          disabled={isActionInProgress}
          onClick={requestDeleteAll}
        >
          Clear all notifications
          {isDeletingAll && <CircularProgress size={14} sx={{ marginLeft: '0.5rem' }} />}
        </Button>
      </Box>
      {error && !isDeletingAll && (
        <RetryAlert
          message={error.message}
          disabled={isActionInProgress}
          onRetry={error.stage !== 'incomplete' && requestDeleteAll}
        />
      )}
      <ConfirmModal
        isOpen={isConfirmOpen}
        onClose={() => setIsConfirmOpen(false)}
        onConfirm={confirmDeleteAll}
        title="Clear all notifications"
        message="Are you sure you want to delete all notifications, including read, unread, hidden and unloaded notifications? This action cannot be undone."
        confirmText="Delete"
        variant="danger"
        isConfirmDisabled={isActionInProgress}
      />
    </>
  );
};
