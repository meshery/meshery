import { render } from '@testing-library/react';
import { Calendar } from 'react-big-calendar';
import { renderToStaticMarkup } from 'react-dom/server';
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
  ['2021-08-27T19:12:58.295332Z', '2021-08-27T19:12:58.295-04:00', '2021-08-27T19:13:28.398-04:00'],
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

it.each(['day', 'week'])('gives a repeated-hour run its elapsed height in the %s view', (view) => {
  vi.stubEnv('TZ', 'America/New_York');
  const results = [
    { name: 'Repeated hour', testStartTime: '2024-11-03T01:50:58.295-04:00' },
    { name: 'Ordinary hour', testStartTime: '2024-11-03T03:50:58.295-05:00' },
  ].map((run) => ({ ...run, runnerResults: { ActualDuration: 31 * 60 * 1e9 } }));
  query.mockReturnValue({ data: { results } });
  render(<PerformanceCalendar style={{}} />);
  const props = calendar.mock.lastCall![0];
  const markup = renderToStaticMarkup(
    <Calendar {...props} defaultView={view} defaultDate={new Date(2024, 10, 3)} />,
  );
  const doc = new DOMParser().parseFromString(markup, 'text/html');
  const event = doc.querySelector<HTMLElement>('[title$=": Repeated hour"]')!;
  const control = doc.querySelector<HTMLElement>('[title$=": Ordinary hour"]')!;
  expect(event.title).toContain('1:50 AM – 1:21 AM');
  const height = parseFloat(event.style.height);
  expect(height).toBeGreaterThan(0);
  expect(height).toBeCloseTo(parseFloat(control.style.height), 5);
  expect(props.events[0]).toMatchObject({ end: new Date('2024-11-03T01:21:58.295-05:00') });
});
