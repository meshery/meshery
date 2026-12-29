import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';

// Sorting depends on the sort order the page hands back to the table, so these
// tests keep the real ResponsiveDataTable and header cells and stub the rest.
const { getProfilesQuery, resultsByOrder } = vi.hoisted(() => ({
  getProfilesQuery: vi.fn(),
  // The page copies the response into state in an effect keyed on the data
  // object, so each order needs one stable response.
  resultsByOrder: {} as Record<string, unknown>,
}));

vi.mock('@/rtk-query/performance-profile', () => ({
  useDeletePerformanceProfileMutation: () => [vi.fn()],
  useGetPerformanceProfilesQuery: (args: { order: string }) => {
    getProfilesQuery(args);
    return (resultsByOrder[args.order] ??= {
      data: {
        profiles: [
          { id: 'p1', name: 'alpha', updatedAt: '2026-01-02T00:00:00Z' },
          { id: 'p2', name: 'beta', updatedAt: '2026-01-01T00:00:00Z' },
        ],
        totalCount: 2,
        pageSize: 10,
      },
      isFetching: false,
      isError: false,
      error: undefined,
      refetch: () => {},
    });
  },
}));
vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (selector: (state: unknown) => unknown) =>
    selector({ ui: { providerCapabilities: {} } }),
}));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgressAction: vi.fn() }));
vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify: vi.fn() }) }));
vi.mock('@/utils/dimension', () => ({ useWindowDimensions: () => ({ width: 1024 }) }));
vi.mock('@/utils/provider', () => ({ isLocalProvider: () => false }));
vi.mock('@/utils/utils', () => ({ ConditionalTooltip: ({ value }: any) => <>{value}</> }));
vi.mock('./index', () => ({ default: () => null }));
vi.mock('./PerformanceTestResults', () => ({ default: () => null }));
vi.mock('./PerformanceResults', () => ({ default: () => null }));
vi.mock('./PerformanceProfileGrid', () => ({ default: () => null }));
vi.mock('../general/PromptComponent', () => ({ default: React.forwardRef(() => null) }));
vi.mock('../general/error-404', () => ({ default: () => null }));
vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => true,
}));

import PerformanceProfiles from './PerformanceProfiles';

const requestedOrder = () => getProfilesQuery.mock.calls.at(-1)?.[0].order;
// The header cells that show an active sort arrow, with the arrow's direction.
const sortArrows = () =>
  Array.from(document.querySelectorAll('th .Mui-active'), (arrow) => {
    const direction = arrow.classList.contains('MuiTableSortLabel-directionDesc') ? 'desc' : 'asc';
    return `${arrow.closest('th')?.textContent} ${direction}`;
  });

// fireEvent and text queries keep these full-table renders fast.
const renderTable = () => {
  render(
    <SistentThemeProvider initialMode="light">
      <PerformanceProfiles />
    </SistentThemeProvider>,
  );
  fireEvent.click(screen.getByLabelText('Switch View'));
};
const clickHeader = (label: string) => fireEvent.click(screen.getByText(label));

describe('PerformanceProfiles table sorting', () => {
  beforeEach(() => {
    getProfilesQuery.mockClear();
    for (const order of Object.keys(resultsByOrder)) delete resultsByOrder[order];
  });

  it('starts sorted by most recently updated', () => {
    renderTable();

    expect(requestedOrder()).toBe('updatedAt desc');
    expect(sortArrows()).toEqual(['Updated At desc']);
  });

  it('moves the arrow to a clicked column and reverses it on every further click', () => {
    renderTable();

    for (const direction of ['asc', 'desc', 'asc', 'desc']) {
      clickHeader('Last Run');

      expect(requestedOrder()).toBe(`lastRun ${direction}`);
      expect(sortArrows()).toEqual([`Last Run ${direction}`]);
    }
  });

  it('starts ascending again when another column is clicked', () => {
    renderTable();

    clickHeader('Last Run');
    clickHeader('Last Run');
    clickHeader('Profile');

    expect(requestedOrder()).toBe('name asc');
    expect(sortArrows()).toEqual(['Profile asc']);
  });
});
