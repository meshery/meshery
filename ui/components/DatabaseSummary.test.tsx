import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {
  Environment,
  Network,
  Observable,
  RecordSource,
  Store,
  fetchQuery,
  type GraphQLResponse,
} from 'relay-runtime';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { useGetDatabaseSummaryQuery, tableProps, notify, resetDatabase } = vi.hoisted(() => ({
  useGetDatabaseSummaryQuery: vi.fn((_args: Record<string, unknown>) => ({
    data: { tables: [], totalTables: 40 },
    refetch: vi.fn(),
  })),
  tableProps: { current: null as any },
  notify: vi.fn(),
  resetDatabase: vi.fn(),
}));

vi.mock('@/rtk-query/system', () => ({ useGetDatabaseSummaryQuery }));
vi.mock('@/graphql/queries/ResetDatabaseQuery', () => ({ default: resetDatabase }));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/assets/styles/general/tool.styles', () => ({
  ToolWrapper: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));
// Run debounced handlers synchronously so the test doesn't depend on timers.
vi.mock('../utils/debounce', () => ({ default: (fn: any) => fn }));
vi.mock('../utils/custom-search', () => ({
  default: ({ onSearch }: any) => (
    <button data-testid="search-meshsync" onClick={() => onSearch('meshsync')}>
      search
    </button>
  ),
}));
vi.mock('@sistent/sistent', () => ({
  Button: ({ children, onClick }: any) => <button onClick={onClick}>{children}</button>,
  Typography: ({ children }: any) => <span>{children}</span>,
  useTheme: () => ({ palette: { error: { dark: '#000' } } }),
  PROMPT_VARIANTS: { DANGER: 'danger' },
  ResponsiveDataTable: (props: any) => {
    tableProps.current = props;
    return <div data-testid="table" />;
  },
}));

import DatabaseSummary from './DatabaseSummary';

const lastQueryArgs = () => useGetDatabaseSummaryQuery.mock.calls.at(-1)![0];

describe('DatabaseSummary', () => {
  beforeEach(() => {
    useGetDatabaseSummaryQuery.mockClear();
    tableProps.current = null;
  });

  it('goes back to the first page when searching from a later page', async () => {
    render(<DatabaseSummary promptRef={{ current: null }} />);

    act(() => tableProps.current.options.onChangePage(2));
    expect(lastQueryArgs()).toMatchObject({ page: 2, search: '' });

    await userEvent.click(screen.getByTestId('search-meshsync'));
    expect(lastQueryArgs()).toMatchObject({ page: 0, search: 'meshsync' });
  });

  it('only lets the name column be sorted, and sorts by the column that changed', () => {
    render(<DatabaseSummary promptRef={{ current: null }} />);

    const sortable = Object.fromEntries(
      tableProps.current.columns.map((c: any) => [c.name, c.options.sort]),
    );
    expect(sortable).toEqual({ name: true, count: false });

    act(() => tableProps.current.options.onColumnSortChange('name', 'desc'));
    expect(lastQueryArgs()).toMatchObject({ order: 'name desc' });
  });

  describe('failed reset', () => {
    const resetNode: any = {
      kind: 'Request',
      fragment: { kind: 'Fragment', name: 'Reset', type: 'Query', argumentDefinitions: [] },
      operation: { kind: 'Operation', name: 'Reset', argumentDefinitions: [] },
      params: {
        name: 'Reset',
        operationKind: 'query',
        text: 'query',
        metadata: {},
        id: null,
        cacheID: 'reset',
      },
    };
    resetNode.fragment.selections = resetNode.operation.selections = [
      { kind: 'ScalarField', alias: 'resetStatus', name: 'resyncCluster' },
    ];

    // Runs the response through the real Relay runtime, so the error has the shape the page gets.
    const reset = async (respond: () => Promise<GraphQLResponse>) => {
      resetDatabase.mockImplementation(() =>
        fetchQuery(
          new Environment({
            store: new Store(new RecordSource()),
            network: Network.create(() => Observable.from(respond())),
          }),
          resetNode,
          {},
        ),
      );
      const promptRef = { current: { show: vi.fn().mockResolvedValue('RESET') } };
      render(<DatabaseSummary promptRef={promptRef} />);
      await userEvent.click(screen.getByText('RESET DATABASE'));
      await waitFor(() => expect(notify).toHaveBeenCalledTimes(1));
      return notify.mock.calls[0][0];
    };
    const refuse = (...messages: string[]) =>
      reset(async () => ({ data: null, errors: messages.map((message) => ({ message })) }) as any);

    beforeEach(() => {
      notify.mockClear();
    });

    it('shows the reason when the server refuses', async () => {
      expect(await refuse('Database reset is restricted to administrators')).toEqual({
        message: 'Unable to reset database: Database reset is restricted to administrators',
        event_type: expect.objectContaining({ type: 'error' }),
      });
    });

    it('shows every reason the server gives', async () => {
      const { message } = await refuse('first reason', 'second reason');
      expect(message).toBe('Unable to reset database: first reason; second reason');
    });

    it('does not suggest a restart when the server refuses without a reason', async () => {
      const { message } = await refuse('');
      expect(message).toBe('Unable to reset database');
    });

    it('suggests a restart only when the server cannot be reached', async () => {
      const { message } = await reset(() => Promise.reject(new TypeError('Failed to fetch')));
      expect(message).toBe('Database is not reachable, try restarting server: Failed to fetch');
    });
  });
});
