import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { trigger, notify } = vi.hoisted(() => ({ trigger: vi.fn(), notify: vi.fn() }));

// The real table is not needed here: render the Details cell of every row.
vi.mock('@sistent/mui-datatables', () => ({
  default: ({ data, columns }: any) => {
    const details = columns.find((column: any) => column.name === 'Details');
    return (
      <div>
        {data.map((_: any, rowIndex: number) => (
          <div key={rowIndex}>{details.options.customBodyRender(undefined, { rowIndex })}</div>
        ))}
      </div>
    );
  },
}));

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  IconButton: ({ children, onClick, 'aria-label': ariaLabel }: any) => (
    <button onClick={onClick} aria-label={ariaLabel}>
      {children}
    </button>
  ),
  NoSsr: ({ children }: any) => <>{children}</>,
  TableRow: ({ children }: any) => <div>{children}</div>,
  TableCell: ({ children }: any) => <div>{children}</div>,
  TableSortLabel: ({ children }: any) => <span>{children}</span>,
}));

vi.mock('react-moment', () => ({ default: ({ children }: any) => <span>{children}</span> }));
vi.mock('@/assets/icons', () => ({ MoreHoriz: () => <svg /> }));
vi.mock('../CustomToolbarSelect', () => ({ default: () => null }));
vi.mock('../MesheryChart', () => ({ default: () => null }));
vi.mock('../MesheryResultDialog', () => ({
  default: ({ rowData }: any) => <div data-testid="result-dialog">{rowData.meshery_id}</div>,
}));
vi.mock('../../utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('../../lib/event-types', () => ({ EVENT_TYPES: { ERROR: 'error' } }));
vi.mock('@/rtk-query/meshResult', () => ({
  useLazyGetResultsQuery: () => [trigger, { isFetching: false, error: undefined }],
}));
vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (selector: any) =>
    selector({ ui: { providerCapabilities: {} }, prefTest: { results_selection: {} } }),
}));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/store/slices/prefTest', () => ({ updateResultsSelection: vi.fn() }));
vi.mock('@/utils/provider', () => ({ isLocalProvider: () => false }));

import MesheryResults from './MesheryResults';

const result = (id: string, name: string) => ({
  meshery_id: id,
  name,
  mesh: 'None',
  runner_results: {
    StartTime: '2026-01-01T00:00:00Z',
    ActualQPS: 10,
    ActualDuration: 1000000000,
    NumThreads: 1,
  },
});

describe('MesheryResults details button', () => {
  beforeEach(() => {
    trigger.mockReturnValue({
      unwrap: () =>
        Promise.resolve({
          results: [
            result('1', 'istio soak'),
            result('2', 'linkerd spike'),
            result('3', ''),
            result('4', '   '),
          ],
          page: 0,
          page_size: 10,
          total_count: 4,
        }),
    });
  });

  it('is named after the result of its row', async () => {
    render(<MesheryResults />);
    expect(
      await screen.findByRole('button', { name: 'View details for istio soak' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'View details for linkerd spike' }),
    ).toBeInTheDocument();
  });

  it('has a fallback name when the result name is empty or blank', async () => {
    render(<MesheryResults />);
    expect(await screen.findAllByRole('button', { name: 'View test result details' })).toHaveLength(
      2,
    );
  });

  it('opens the result of its row', async () => {
    render(<MesheryResults />);
    fireEvent.click(await screen.findByRole('button', { name: 'View details for linkerd spike' }));
    expect(screen.getByTestId('result-dialog')).toHaveTextContent('2');
  });
});
