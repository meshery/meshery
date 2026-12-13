import { render } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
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

it.each(['Z', '+05:30'])('places a saved run at its recorded wall time (%s)', (offset) => {
  query.mockReturnValue({
    data: {
      results: [
        {
          name: 'istio_1630091576784',
          testStartTime: `2021-08-27T19:12:58.295332${offset}`,
          runnerResults: { ActualDuration: 30103028366 },
        },
      ],
    },
  });
  render(<PerformanceCalendar />);

  expect(calendar.mock.lastCall?.[0]).toMatchObject({
    events: [
      {
        start: new Date(2021, 7, 27, 19, 12, 58, 295),
        end: new Date(2021, 7, 27, 19, 13, 28, 398),
      },
    ],
  });
});
