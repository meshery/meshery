import React from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';

// PerformanceProfiles.test.tsx stubs the table out; these tests render the real
// ResponsiveDataTable to cover what its cells show and act on after paging.

// Query results must be referentially stable across renders: the component
// copies them into state inside an effect keyed on the data object.
const { pages } = vi.hoisted(() => {
  const profiles = Array.from({ length: 12 }, (_, i) => {
    const n = String(i + 1).padStart(2, '0');
    return {
      id: `id-${n}`,
      name: `profile-${n}`,
      endpoints: [`http://host-${n}`],
      // The second profile of each page has never been run.
      lastRun: i % 10 === 1 ? null : '2025-11-13T12:00:00Z',
      updatedAt: '2026-11-10T12:00:00Z',
    };
  });
  const pages = [profiles.slice(0, 10), profiles.slice(10)].map((rows) => ({
    data: { profiles: rows, totalCount: profiles.length, pageSize: 10 },
    isFetching: false,
    isError: false,
    error: undefined,
    refetch: () => {},
  }));
  return { pages };
});

vi.mock('@/rtk-query/performance-profile', () => ({
  useDeletePerformanceProfileMutation: () => [vi.fn()],
  useGetPerformanceProfilesQuery: ({ page }: { page: number }) => pages[page],
}));
vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (selector: (state: unknown) => unknown) =>
    selector({ ui: { providerCapabilities: {} } }),
}));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgressAction: vi.fn() }));
vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify: vi.fn() }) }));
vi.mock('@/utils/dimension', () => ({ useWindowDimensions: () => ({ width: 1280 }) }));
vi.mock('@/utils/provider', () => ({ isLocalProvider: () => false }));
vi.mock('@/utils/utils', () => ({ ConditionalTooltip: ({ value }: any) => <>{value}</> }));
vi.mock('./index', () => ({
  default: ({ profileName, url, runTestOnMount }: any) => (
    <div data-testid="wizard" data-run={String(runTestOnMount)}>
      {profileName} {url}
    </div>
  ),
}));
vi.mock('./PerformanceTestResults', () => ({ default: () => null }));
vi.mock('./PerformanceResults', () => ({ default: () => null }));
vi.mock('./PerformanceProfileGrid', () => ({ default: () => null }));
vi.mock('../general/PromptComponent', () => ({ default: React.forwardRef(() => null) }));
vi.mock('../general/error-404', () => ({ default: () => null }));
vi.mock('../connections/common', () => ({
  DefaultTableCell: ({ columnData }: any) => <th>{columnData.label}</th>,
  SortableTableCell: ({ columnData }: any) => <th>{columnData.label}</th>,
}));
vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => true,
}));

import PerformanceProfiles from './PerformanceProfiles';

const rowOf = async (name: string) => (await screen.findByText(name)).closest('tr') as HTMLElement;

const renderTable = async () => {
  render(
    <SistentThemeProvider initialMode="light">
      <PerformanceProfiles />
    </SistentThemeProvider>,
  );
  fireEvent.click(screen.getByLabelText('Switch View'));
  await rowOf('profile-01');
};

const goToNextPage = () => fireEvent.click(screen.getByRole('button', { name: /next page/i }));

describe('PerformanceProfiles table', () => {
  beforeEach(() => {
    // Freeze only Date, so relative dates are fixed while timers stay real.
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-13T12:00:00Z'));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('shows dates in the same format on every page', async () => {
    await renderTable();
    const firstPageRow = within(await rowOf('profile-01'));
    expect(firstPageRow.getByText('a year ago')).toBeInTheDocument();
    expect(firstPageRow.getByText('3 days ago')).toBeInTheDocument();

    goToNextPage();

    const nextPageRow = within(await rowOf('profile-11'));
    expect(nextPageRow.getByText('a year ago')).toBeInTheDocument();
    expect(nextPageRow.getByText('3 days ago')).toBeInTheDocument();
  });

  it('leaves Last Run empty for a profile that has never run', async () => {
    await renderTable();
    goToNextPage();

    const row = await rowOf('profile-12');
    // Updated At is the row's only date.
    expect(
      within(row)
        .getAllByText(/ago|invalid|\d{4}/i)
        .map((el) => el.textContent),
    ).toEqual(['3 days ago']);
  });

  it.each([
    ['edit', 'false'],
    ['run', 'true'],
  ])('opens the profile on the current page for %s after paging forward', async (action, runs) => {
    await renderTable();
    goToNextPage();

    fireEvent.click(within(await rowOf('profile-11')).getByRole('button', { name: action }));

    const wizard = await screen.findByTestId('wizard');
    expect(wizard).toHaveTextContent('profile-11 http://host-11');
    expect(wizard).toHaveAttribute('data-run', runs);
  });
});
