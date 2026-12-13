import { render } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import PerformanceCalendar from './PerformanceCalendar';

const { calendar, query } = vi.hoisted(() => ({
  calendar: vi.fn((_props: { events: unknown[] }) => null),
  query: vi.fn(),
}));
vi.mock('./style', () => ({ CalendarComponent: calendar }));
vi.mock('@meshery/schemas/mesheryApi', () => ({ useGetPerformanceResultsQuery: query }));
vi.mock('react-redux', () => ({ useDispatch: () => vi.fn() }));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgressAction: vi.fn() }));
vi.mock('../../utils/hooks/useNotification', () => ({ useNotification: () => ({}) }));
vi.mock('../shared/Modal/GenericModal', () => ({ default: () => null }));
vi.mock('../MesheryChart', () => ({ default: () => null }));
vi.mock('@sistent/sistent', () => ({ Paper: 'div', Typography: 'span' }));

afterEach(() => {
  vi.unstubAllEnvs();
});

it.each([
  [
    '2021-08-27T19:12:58.295332Z',
    '2021-08-27T19:12:58.295-04:00',
    '2021-08-27T19:13:28.398-04:00',
  ],
  [
    '2021-08-27T19:12:58.295332+05:30',
    '2021-08-27T19:12:58.295-04:00',
    '2021-08-27T19:13:28.398-04:00',
  ],
  [
    '2024-03-10T04:12:58.295332+05:30',
    '2024-03-10T04:12:58.295-04:00',
    '2024-03-10T04:13:28.398-04:00',
  ],
  [
    '2024-11-03T01:59:58.295332+05:30',
    '2024-11-03T01:59:58.295-04:00',
    '2024-11-03T01:00:28.398-05:00',
  ],
])('places saved run %s at its recorded wall time in New York', (testStartTime, start, end) => {
  vi.stubEnv('TZ', 'America/New_York');
  query.mockReturnValue({
    data: {
      results: [
        {
          name: 'istio_1630091576784',
          testStartTime,
          runnerResults: { ActualDuration: 30103028366 },
        },
      ],
    },
  });
  render(<PerformanceCalendar style={{}} />);

  expect(calendar.mock.lastCall?.[0]).toMatchObject({
    events: [{ start: new Date(start), end: new Date(end) }],
  });
});
