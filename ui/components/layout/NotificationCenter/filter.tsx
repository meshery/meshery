import { useGetEventFiltersQuery } from '../../../rtk-query/notificationCenter';
import TypingFilter from '@/components/shared/FormFields/typing-filter';
import { SEVERITY, STATUS } from './constants';

const useFilterSchema = () => {
  const { data } = useGetEventFiltersQuery();

  return {
    SEVERITY: {
      value: 'severity',
      description: 'Filter by severity',
      values: Object.values(SEVERITY),
    },

    // Only keys GET /api/system/events reads (see getEventFilter in
    // server/handlers/events_streamer.go). A key it does not read is dropped
    // there, so the list would come back unfiltered.
    STATUS: {
      value: 'status',
      description: 'Filter by status',
      values: Object.values(STATUS),
      multiple: false,
    },

    ACTION: {
      value: 'action',
      values: data?.action || [],
      description: 'Filter by type',
    },

    CATEGORY: {
      value: 'category',
      description: 'Filter by category',
      values: data?.category || [],
    },
  };
};

const Filter = ({ handleFilter }: { handleFilter: (filters: unknown) => void }) => {
  const filterSchema = useFilterSchema();
  return (
    <TypingFilter
      handleFilter={handleFilter}
      filterSchema={filterSchema}
      defaultFilters={[
        {
          type: 'STATUS',
          value: 'unread',
          label: 'status: unread',
        },
      ]}
      placeholder="Filter Notifications"
    />
  );
};

export default Filter;
