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

  // [page, page size] as they appear in the URL, and the state they restore
  // with the defaults 0 and 10.
  it.each([
    ['-1', '0', 0, 10],
    ['2', '-5', 2, 10],
    ['3abc', '25rows', 0, 10],
    ['2.9', '12.5', 0, 10],
    [['2', '4'], ['25', '10'], 0, 10],
    ['9007199254740993', '9007199254740993', 0, 10],
    ['+1', ' 25', 0, 10],
    ['1', '25', 1, 25],
    [undefined, undefined, 0, 10],
  ] as const)(
    'restores page %j and page size %j as %i and %i',
    (page, ps, expectedPage, expectedSize) => {
      router.query = {
        con_page: page as string | string[] | undefined,
        con_ps: ps as string | string[] | undefined,
      };

      const { result } = renderTableState();

      expect(result.current.tableState.page).toBe(expectedPage);
      expect(result.current.tableState.pageSize).toBe(expectedSize);
    },
  );

  it.each(['des', 'fil'])('validates pagination for the %s table too', (tableKey) => {
    router.query = { [`${tableKey}_page`]: '-1', [`${tableKey}_ps`]: '0' };

    const { result } = renderHook(() => useTableUrlState({ ...options, tableKey }));

    expect(result.current.tableState.page).toBe(0);
    expect(result.current.tableState.pageSize).toBe(10);
  });

  it('falls back to custom defaults for invalid values and keeps the rest of the link', () => {
    router.query = {
      con_page: '-3',
      con_ps: '50',
      con_q: 'mesh',
      con_sort: 'name asc',
      con_status: 'connected',
    };

    const { result } = renderHook(() =>
      useTableUrlState({ ...options, defaults: { ...options.defaults, page: 2, pageSize: 25 } }),
    );

    expect(result.current.tableState).toEqual({
      page: 2,
      pageSize: 50,
      sortOrder: 'name asc',
      search: 'mesh',
      filters: { status: 'connected', kind: '' },
    });
  });

  it('falls back to a custom page size default for an invalid page size', () => {
    router.query = { con_page: '4', con_ps: '0' };

    const { result } = renderHook(() =>
      useTableUrlState({ ...options, defaults: { ...options.defaults, page: 2, pageSize: 25 } }),
    );

    expect(result.current.tableState.page).toBe(4);
    expect(result.current.tableState.pageSize).toBe(25);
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
