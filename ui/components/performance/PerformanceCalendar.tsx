import React, { useEffect, useState } from 'react';
import { momentLocalizer, type View } from 'react-big-calendar';
import overlap from 'react-big-calendar/lib/utils/layout-algorithms/overlap';
import moment from 'moment';
import 'react-big-calendar/lib/css/react-big-calendar.css';
import GenericModal from '../shared/Modal/GenericModal';
import MesheryChart from '../MesheryChart';
import { Typography, Paper } from '@sistent/sistent';
import { useNotification } from '../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../lib/event-types';
import { formatApiError } from '@/utils/helpers/meshkitError';
import { CalendarComponent } from './style';
import { updateProgressAction } from '@/store/slices/mesheryUi';
import { useGetPerformanceResultsQuery } from '@meshery/schemas/mesheryApi';
import { useDispatch } from 'react-redux';

const localizer = momentLocalizer(moment);
const { startAndEndAreDateOnly } = localizer;
localizer.startAndEndAreDateOnly = (start, end) =>
  startAndEndAreDateOnly(start, end) &&
  start.getTime() === localizer.startOf(start, 'day').getTime() &&
  end.getTime() === localizer.startOf(end, 'day').getTime();

const stepMinutes = 60;

// The time grid has only one row for each wall-clock hour. Project a run
// across a clock rollback for layout only; labels and selection use its real end.
function layoutPerformanceRuns({ slotMetrics, events, accessors, ...options }) {
  const { groups } = slotMetrics;
  const columnDay = groups[0][0];
  const gridMinutes = groups.length * groups[0].length * stepMinutes;
  return overlap({
    ...options,
    accessors,
    events: events.filter(
      (event) =>
        accessors.end(event).getTime() !== columnDay.getTime() ||
        accessors.start(event) >= columnDay,
    ),
    slotMetrics: {
      ...slotMetrics,
      getRange(start, end) {
        const startsInColumn = localizer.isSameDate(start, columnDay);
        const endsInColumn = localizer.isSameDate(end, columnDay);
        const range = slotMetrics.getRange(start, end, startsInColumn, endsInColumn);
        const visibleEnd = endsInColumn ? end : moment(columnDay).endOf('day').toDate();
        const rollbackMinutes = Math.max(
          0,
          visibleEnd.getTimezoneOffset() - range.startDate.getTimezoneOffset(),
        );
        const projectedEnd = range.end + rollbackMinutes;
        if (rollbackMinutes && projectedEnd >= gridMinutes) {
          // Anchor the bar at the last row, keeping its span and the overlap
          // algorithm's ordering coordinates inside the same column.
          const heightMinutes = Math.min(projectedEnd - range.start, gridMinutes);
          const startMinute = gridMinutes - heightMinutes;
          const midnight = moment(columnDay).utc(true).startOf('day');
          return {
            start: startMinute,
            end: gridMinutes,
            startDate: midnight.clone().add(startMinute, 'minutes').toDate(),
            endDate: midnight.add(gridMinutes, 'minutes').toDate(),
            top: 'auto',
            height: (100 * heightMinutes) / gridMinutes,
          };
        }
        return {
          ...range,
          startDate: moment(range.startDate).utc(true).toDate(),
          endDate: moment(range.endDate).utc(true).add(rollbackMinutes, 'minutes').toDate(),
          end: projectedEnd,
          height: range.height + (100 * rollbackMinutes) / gridMinutes,
        };
      },
    },
  });
}

/**
 * generateCalendarEventsFromResults takes in performance results data
 * and generate calendar events from them
 *
 * @param {{
 *  mesheryId: string,
 *  name: string,
 *  testStartTime: string,
 *  runnerResults: {
 *    ActualDuration: number
 *  }
 * }[]} results performance results
 *
 * @returns {{
 *  title?: string,
 *  start?: Date,
 *  end?: Date,
 *  resource?: any
 * }[]}
 */
function generateCalendarEventsFromResults(results) {
  // Map-then-filter (rather than filter-then-map) so `resource: index` keeps
  // pointing into the original results array for the click-to-detail lookup.
  return results
    .map(({ testStartTime, name, runnerResults }, index) => {
      const recorded = moment(testStartTime);
      if (!testStartTime || !recorded.isValid() || !runnerResults?.ActualDuration) return null;

      // The calendar displays the recorded wall time in the browser's local zone.
      const source = recorded.clone().parseZone();
      const start =
        source.utcOffset() === recorded.utcOffset()
          ? recorded.toDate()
          : moment(source.toArray()).toDate();
      const end = new Date(start.getTime() + Math.trunc(runnerResults.ActualDuration / 1e6));

      return {
        title: name,
        start,
        end,
        resource: index,
      };
    })
    .filter(Boolean);
}

/**
 * visibleRange returns the first and last day on screen from the payload
 * react-big-calendar passes to onRangeChange: an array of days in day and week
 * view, and { start, end } in month view.
 */
function visibleRange(range: Date[] | { start: Date; end: Date }): [Date, Date] {
  // react-big-calendar never passes an empty array.
  if (Array.isArray(range)) return [range[0], range[range.length - 1]] as [Date, Date];
  return [range.start, range.end];
}

/**
 * generateDateRange returns the dates to request, in yyyy-mm-dd, for the given
 * visible days, padded by a day on each side. The extra day at the start keeps
 * runs that began the evening before; the extra day at the end covers the last
 * visible day whether a provider reads `to` as inclusive or exclusive.
 * react-big-calendar hides events outside the view.
 * @param {Date} from first visible day
 * @param {Date} to last visible day
 * @returns {{
 *  start: string,
 *  end: string
 * }}
 */
function generateDateRange(from: Date, to: Date) {
  return {
    start: moment(from).subtract(1, 'day').format('YYYY-MM-DD'),
    end: moment(to).add(1, 'day').format('YYYY-MM-DD'),
  };
}

/**
 * PerformanceCalendar renders a calendar with details like tests run
 * @param {{
 *  style?: React.CSSProperties,
 *  updateProgress: any,
 * }} props
 * @returns
 */
function PerformanceCalendar({ style }) {
  const [view, setView] = useState<View>('day');
  const [date, setDate] = useState(() => new Date());
  const [time, setTime] = useState(() => generateDateRange(new Date(), new Date()));
  const [results, setResults] = useState([]);
  const [selectedEvent, setSelectedEvent] = useState();
  const dispatch = useDispatch();
  const {
    data: performanceResultsData,
    isFetching,
    isError,
    error,
  } = useGetPerformanceResultsQuery({
    page: '0',
    pagesize: '10',
    search: '',
    order: '',
    from: time.start,
    to: time.end,
  });

  //hooks
  const { notify } = useNotification();

  useEffect(() => {
    dispatch(updateProgressAction({ showProgress: isFetching }));
  }, [dispatch, isFetching]);

  useEffect(() => {
    setResults(performanceResultsData?.results || []);
  }, [performanceResultsData]);

  useEffect(() => {
    if (isError) handleError('Failed to Fetch Results')(error);
  }, [isError, error]);

  function handleError(msg) {
    return function (error) {
      dispatch(updateProgressAction({ showProgress: false }));
      // RTK Query errors are objects ({ status, data }), so interpolating
      // them directly would show "[object Object]".
      const { message } = formatApiError(error, msg);
      notify({
        message,
        event_type: EVENT_TYPES.ERROR,
      });
    };
  }

  function handleEventClick(result) {
    setSelectedEvent(results[result.resource]);
  }

  function handleDrillDown(day: Date) {
    setView('day');
    setDate(day);
    setTime(generateDateRange(day, day));
  }

  function ResultChart({ result }) {
    if (!result) return <div />;

    const row = result.runnerResults;
    if (!row) return <div />;

    return (
      <Paper
        style={{
          width: '100%',
          maxWidth: '90vw',
          padding: '0.5rem',
        }}
      >
        <div>
          <Typography variant="h6" gutterBottom align="center">
            Performance Graph
          </Typography>
          <MesheryChart
            rawdata={[result && result.runnerResults ? result : {}]}
            data={[result && result.runnerResults ? result.runnerResults : {}]}
          />
        </div>
      </Paper>
    );
  }
  return (
    <div style={style}>
      <CalendarComponent
        events={generateCalendarEventsFromResults(results)}
        views={['month', 'week', 'day']}
        view={view}
        onView={setView}
        dayLayoutAlgorithm={layoutPerformanceRuns}
        step={stepMinutes}
        showMultiDayTimes
        date={date}
        onNavigate={(next) => setDate(next)}
        onDrillDown={handleDrillDown}
        localizer={localizer}
        style={{ height: '100%' }}
        onRangeChange={(range) => setTime(generateDateRange(...visibleRange(range)))}
        onSelectEvent={(results) => handleEventClick(results)}
      />

      <GenericModal
        open={!!selectedEvent}
        // @ts-ignore
        Content={<ResultChart result={selectedEvent} />}
        handleClose={() => setSelectedEvent(undefined)}
      />
    </div>
  );
}

export default PerformanceCalendar;
