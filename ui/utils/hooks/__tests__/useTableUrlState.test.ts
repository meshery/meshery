import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderHook } from '@testing-library/react';

// `router.query` here holds what Next.js hands the hook: values that are
// already decoded. The hook must read them as-is.
const replace = vi.fn();
const router = {
  pathname: '/management/connections',
  query: {} as Record<string, string | string[] | undefined>,
  replace,
};

vi.mock('next/router', () => ({
  useRouter: () => router,
}));

vi.mock('../useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

import { useTableUrlState } from '../useTableUrlState';

const options = {
  tableKey: 'con',
  defaults: {
    page: 0,
    pageSize: 10,
    sortOrder: 'createdAt desc',
    filters: { status: '', kind: '' },
  },
};

const renderTableState = () => renderHook(() => useTableUrlState(options));

// A literal `%`, or text that only looks like an escape sequence, is what
// broke the decode: each of these must come back exactly as typed.
const PERCENT_VALUES = ['100%', '%', '50% off', '%41', 'a%20b', '%E0%A4%A'];

describe('useTableUrlState', () => {
  beforeEach(() => {
    replace.mockClear();
    router.query = {};
  });

  it('falls back to defaults when the query has no table params', () => {
    const { result } = renderTableState();

    expect(result.current.tableState).toEqual({
      page: 0,
      pageSize: 10,
      sortOrder: 'createdAt desc',
      search: '',
      filters: { status: '', kind: '' },
    });
  });

  it.each(PERCENT_VALUES)('reads search %j verbatim without throwing', (value) => {
    router.query = { con_q: value };

    const { result } = renderTableState();

    expect(result.current.tableState.search).toBe(value);
  });

  it('reads sort and filter params verbatim', () => {
    router.query = { con_sort: 'name 100%', con_status: '%41' };

    const { result } = renderTableState();

    expect(result.current.tableState.sortOrder).toBe('name 100%');
    expect(result.current.tableState.filters.status).toBe('%41');
  });

  it('ignores repeated params and uses the default instead', () => {
    router.query = { con_q: ['a', 'b'], con_sort: ['name asc', 'name desc'] };

    const { result } = renderTableState();

    expect(result.current.tableState.search).toBe('');
    expect(result.current.tableState.sortOrder).toBe('createdAt desc');
  });

  it.each(PERCENT_VALUES)('round-trips search %j through the router unchanged', (value) => {
    const { result, rerender } = renderTableState();

    result.current.updateTableState({ search: value, page: 0 });

    // Raw value goes to the router, which owns the encoding.
    expect(replace).toHaveBeenCalledWith(
      { pathname: router.pathname, query: { con_q: value } },
      undefined,
      { shallow: true },
    );

    router.query = replace.mock.calls[0][0].query;
    rerender();

    expect(result.current.tableState.search).toBe(value);
  });
});
