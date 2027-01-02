import { act, fireEvent, render, screen } from '@testing-library/react';
import { Calendar, type CalendarProps, type View } from 'react-big-calendar';
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import PerformanceCalendar from './PerformanceCalendar';

const { calendar, query } = vi.hoisted(() => ({
  calendar: vi.fn((_props: CalendarProps): React.ReactNode => null),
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
  vi.clearAllMocks();
  calendar.mockReset();
  vi.unstubAllEnvs();
  vi.useRealTimers();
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
    '2024-03-10T02:15:58.295+05:30',
    '2024-03-10T03:15:58.295-04:00',
    '2024-03-10T03:16:28.398-04:00',
  ],
  [
    '2024-11-03T01:59:58.295332+05:30',
    '2024-11-03T01:59:58.295-04:00',
    '2024-11-03T01:00:28.398-05:00',
  ],
  [
    '2024-11-03T01:59:58.295-05:00',
    '2024-11-03T01:59:58.295-05:00',
    '2024-11-03T02:00:28.398-05:00',
  ],
])('resolves the endpoints of saved run %s in New York', (testStartTime, start, end) => {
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

function savedRun(name: string, testStartTime: string, durationMs: number) {
  return { name, testStartTime, runnerResults: { ActualDuration: durationMs * 1e6 } };
}

function renderTimeGrid(view: View, results: ReturnType<typeof savedRun>[]) {
  query.mockReturnValue({ data: { results } });
  render(<PerformanceCalendar style={{}} />);
  const props = calendar.mock.lastCall![0];
  const markup = renderToStaticMarkup(
    <Calendar {...props} view={view} date={new Date(results[0]!.testStartTime)} />,
  );
  const doc = new DOMParser().parseFromString(markup, 'text/html');
  return (name: string) =>
    doc.querySelector<HTMLElement>(`[title$=": ${name}"], [title="${name}"]`)!;
}

describe.each<View>(['day', 'week'])('%s view', (view) => {
  it.each([
    {
      zone: 'America/New_York',
      start: '2024-11-03T01:50:58.295-04:00',
      end: '2024-11-03T01:21:58.295-05:00',
      control: '2024-11-03T03:50:58.295-05:00',
      durationMs: 31 * 60_000,
      label: '1:50 AM – 1:21 AM',
    },
    {
      zone: 'America/New_York',
      start: '2024-11-03T01:59:58.295-04:00',
      end: '2024-11-03T01:00:28.398-05:00',
      control: '2024-11-03T03:59:58.295-05:00',
      durationMs: 30_103,
      label: '1:59 AM – 1:00 AM',
    },
    {
      zone: 'America/Santiago',
      start: '2024-04-06T23:50:00-03:00',
      end: '2024-04-06T23:21:00-04:00',
      control: '2024-04-06T21:50:00-03:00',
      durationMs: 31 * 60_000,
      label: '11:50 PM – 11:21 PM',
    },
    {
      zone: 'America/Havana',
      start: '2024-11-03T00:00:00-04:00',
      end: '2024-11-03T00:00:00-05:00',
      control: '2024-11-03T02:00:00-05:00',
      durationMs: 60 * 60_000,
      label: '12:00 AM – 12:00 AM',
    },
  ])(
    'keeps the elapsed height and end label for $start',
    ({ zone, start, end, control, durationMs, label }) => {
      vi.stubEnv('TZ', zone);
      const event = renderTimeGrid(view, [
        savedRun('Repeated hour', start, durationMs),
        savedRun('Ordinary hour', control, durationMs),
      ]);
      expect(calendar.mock.lastCall![0].events[0]).toMatchObject({
        start: new Date(start),
        end: new Date(end),
      });
      expect(event('Repeated hour').title).toContain(label);
      const height = parseFloat(event('Repeated hour').style.height);
      expect(height).toBeGreaterThan(0);
      expect(height).toBeCloseTo(parseFloat(event('Ordinary hour').style.height), 5);
    },
  );

  it.each([
    { start: '2024-11-02T23:00:00-04:00', hours: 2 },
    { start: '2024-11-02T00:00:00-04:00', hours: 25 },
  ])('includes the repeated hour after clipping the start at $start', ({ start, hours }) => {
    vi.stubEnv('TZ', 'America/Havana');
    // Open November 3, where midnight occurs twice.
    const event = renderTimeGrid(view, [
      savedRun('One hour', '2024-11-03T02:00:00-05:00', 60 * 60_000),
      savedRun('Overnight', start, hours * 60 * 60_000),
    ]);
    const controlHeight = parseFloat(event('One hour').style.height);
    expect(controlHeight).toBeGreaterThan(0);
    expect(parseFloat(event('Overnight').style.height)).toBeCloseTo(controlHeight, 5);
    expect(calendar.mock.lastCall![0].events[1]).toMatchObject({
      start: new Date(start),
      end: new Date('2024-11-03T00:00:00-05:00'),
    });
  });

  it('includes the repeated closing hour in a run clipped to its first day', () => {
    vi.stubEnv('TZ', 'America/Santiago');
    const durationMs = 62 * 60_000;
    const ordinary = renderTimeGrid(view, [
      savedRun('Ordinary overnight', '2024-04-05T22:59:00-03:00', durationMs),
    ]);
    const controlHeight = parseFloat(ordinary('Ordinary overnight').style.height);
    expect(controlHeight).toBeGreaterThan(0);

    const rollback = renderTimeGrid(view, [
      savedRun('Rollback overnight', '2024-04-06T23:59:00-03:00', durationMs),
    ]);
    const bar = rollback('Rollback overnight');
    const height = parseFloat(bar.style.height);
    expect(height).toBeCloseTo(controlHeight, 5);
    expect(calendar.mock.lastCall![0].events[0]).toMatchObject({
      start: new Date('2024-04-06T23:59:00-03:00'),
      end: new Date('2024-04-07T00:01:00-04:00'),
    });
  });

  it('distinguishes full and partial days starting at the two midnights', () => {
    vi.stubEnv('TZ', 'America/Havana');
    const event = renderTimeGrid(view, [
      savedRun('Full day', '2024-11-03T00:00:00-04:00', 25 * 60 * 60_000),
      savedRun('Partial day', '2024-11-03T00:00:00-05:00', 24 * 60 * 60_000),
    ]);
    expect(event('Full day').closest('.rbc-allday-cell')).toBeTruthy();
    const partialDay = event('Partial day');
    const grid = partialDay.ownerDocument;
    expect(grid.querySelectorAll('.rbc-day-slot .rbc-event')).toHaveLength(1);
    expect(partialDay.closest('.rbc-day-slot')).toBe(grid.querySelector('.rbc-day-slot'));
    expect(parseFloat(partialDay.style.height)).toBeGreaterThan(0);
  });

  it('keeps all three overlapping runs visible across a rollback', () => {
    vi.stubEnv('TZ', 'America/New_York');
    const event = renderTimeGrid(view, [
      savedRun('Long', '2024-11-03T00:00:00-04:00', 180 * 60_000),
      savedRun('Middle', '2024-11-03T01:10:00-04:00', 100 * 60_000),
      savedRun('Short', '2024-11-03T02:20:00-05:00', 5 * 60_000),
    ]);
    const left = (name: string) => parseFloat(event(name).style.left);
    expect(left('Long')).toBeLessThan(left('Middle'));
    expect(left('Middle')).toBeLessThan(left('Short'));
  });
});

describe('requested date range', () => {
  // Dates are built inside each case so they are read in the same time zone
  // the component formats them in.
  it.each([
    ['day', () => [new Date(2026, 10, 10)], { from: '2026-11-09', to: '2026-11-11' }],
    [
      'week',
      () => [new Date(2026, 10, 8), new Date(2026, 10, 9), new Date(2026, 10, 14)],
      { from: '2026-11-07', to: '2026-11-15' },
    ],
    [
      'month',
      () => ({ start: new Date(2026, 10, 1), end: new Date(2026, 11, 5, 23, 59, 59) }),
      { from: '2026-10-31', to: '2026-12-06' },
    ],
  ])('asks for the days the %s view shows and one on each side', (_, range, want) => {
    query.mockReturnValue({ data: { results: [] } });
    render(<PerformanceCalendar style={{}} />);

    act(() => calendar.mock.lastCall![0].onRangeChange!(range()));

    const { from, to } = query.mock.lastCall![0];
    expect({ from, to }).toEqual(want);
  });

  it('asks for today and one day on each side when first opened', () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date(2026, 10, 10, 12));
    query.mockReturnValue({ data: { results: [] } });
    render(<PerformanceCalendar style={{}} />);

    const { from, to } = query.mock.calls[0]![0];
    expect({ from, to }).toEqual({ from: '2026-11-09', to: '2026-11-11' });
  });

  it.each([
    ['Month', '10'],
    ['Week', '10 Tue'],
  ])('asks for the day opened from its header in the %s view', (viewButton, dayHeader) => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date(2026, 10, 12, 12));
    query.mockReturnValue({ data: { results: [] } });
    calendar.mockImplementation((props) => <Calendar {...props} />);
    render(<PerformanceCalendar style={{}} />);

    fireEvent.click(screen.getByText(viewButton));
    fireEvent.click(screen.getByText(dayHeader));

    expect(screen.getByText('Tuesday Nov 10')).toBeTruthy();
    const { view, date } = calendar.mock.lastCall![0];
    expect(view).toBe('day');
    expect(date).toEqual(new Date(2026, 10, 10));
    const { from, to } = query.mock.lastCall![0];
    expect({ from, to }).toEqual({ from: '2026-11-09', to: '2026-11-11' });
  });
});
