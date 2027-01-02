import { renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { useTableColumnsForRows } from '../useTableColumnsForRows';

type Row = { id: string };

// Mirrors the Designs and Filters Actions column: the cell looks its row up by
// index in the array the columns were built with.
const buildColumns = (rows: Row[]) => [
  { name: 'name', options: { sort: true } },
  {
    name: 'Actions',
    options: {
      customBodyRender: (_: unknown, tableMeta: { rowIndex: number }) =>
        rows[tableMeta.rowIndex]?.id,
    },
  },
];

const actionRowId = (cols: ReturnType<typeof buildColumns>, rowIndex: number) =>
  (cols[1].options as any).customBodyRender(undefined, { rowIndex });

describe('useTableColumnsForRows', () => {
  it('points row actions at the current rows after the rows change', () => {
    const pageOne = [{ id: 'design-1' }, { id: 'design-2' }];
    const pageTwo = [{ id: 'design-11' }, { id: 'design-12' }];
    const { result, rerender } = renderHook(
      ({ rows }) => useTableColumnsForRows(buildColumns(rows), { name: true, Actions: true }, rows),
      { initialProps: { rows: pageOne } },
    );
    expect(actionRowId(result.current[0], 0)).toBe('design-1');

    rerender({ rows: pageTwo });

    expect(actionRowId(result.current[0], 0)).toBe('design-11');
    expect(actionRowId(result.current[0], 1)).toBe('design-12');
  });

  it('keeps the current column visibility on the refreshed columns', () => {
    const { result, rerender } = renderHook(
      ({ rows }) =>
        useTableColumnsForRows(buildColumns(rows), { name: false, Actions: true }, rows),
      { initialProps: { rows: [{ id: 'a' }] } },
    );
    rerender({ rows: [{ id: 'b' }] });

    expect(result.current[0].map((column) => column.options?.display)).toEqual([false, true]);
    expect(result.current[0][0].options).toMatchObject({ sort: true });
  });

  it('does not refresh the columns while the rows stay the same', () => {
    const rows = [{ id: 'a' }];
    const { result, rerender } = renderHook(
      ({ visibility }) => useTableColumnsForRows(buildColumns(rows), visibility, rows),
      { initialProps: { visibility: { name: true, Actions: true } } },
    );
    const before = result.current[0];

    rerender({ visibility: { name: true, Actions: true } });

    expect(result.current[0]).toBe(before);
  });

  it('keeps an excluded column visible after the user enables it and rows change', () => {
    const columns = [{ name: 'ownerId', options: { display: 'excluded' } }];
    const { result, rerender } = renderHook(
      ({ rows, visibility }) => useTableColumnsForRows(columns, visibility, rows),
      {
        initialProps: {
          rows: [{ id: 'a' }],
          visibility: {} as Record<string, boolean>,
        },
      },
    );
    expect(result.current[0][0].options?.display).toBe('excluded');

    const visibility = { ownerId: true };
    rerender({ rows: [{ id: 'a' }], visibility });
    rerender({ rows: [{ id: 'b' }], visibility });

    expect(result.current[0][0].options?.display).toBe(true);
  });

  it('leaves visibility-only changes to ResponsiveDataTable', () => {
    const rows = [{ id: 'a' }];
    const { result, rerender } = renderHook(
      ({ visibility }) => useTableColumnsForRows(buildColumns(rows), visibility, rows),
      { initialProps: { visibility: { name: true, Actions: true } } },
    );
    const before = result.current[0];

    rerender({ visibility: { name: false, Actions: true } });

    expect(result.current[0]).toBe(before);
  });

  it('preserves excluded and fallback display options across row updates', () => {
    const makeColumns = (rows: Row[]) => [
      { name: 'internalId', options: { display: 'excluded' } },
      { name: 'hiddenByDefault', options: { display: false } },
      {
        name: 'Actions',
        options: {
          customBodyRender: (_: unknown, tableMeta: { rowIndex: number }) =>
            rows[tableMeta.rowIndex]?.id,
        },
      },
    ];
    const { result, rerender } = renderHook(
      ({ rows }) => useTableColumnsForRows(makeColumns(rows), { Actions: true }, rows),
      { initialProps: { rows: [{ id: 'a' }] } },
    );

    expect(result.current[0].map((column) => column.options?.display)).toEqual([
      'excluded',
      false,
      true,
    ]);

    rerender({ rows: [{ id: 'b' }] });

    expect(result.current[0].map((column) => column.options?.display)).toEqual([
      'excluded',
      false,
      true,
    ]);
    expect(
      (result.current[0][2]?.options as any).customBodyRender(undefined, { rowIndex: 0 }),
    ).toBe('b');
  });
});
