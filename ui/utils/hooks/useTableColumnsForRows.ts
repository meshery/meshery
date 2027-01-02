import { useEffect, useRef, useState } from 'react';

type TableColumn = { name: string; options?: Record<string, unknown> };

/**
 * useTableColumnsForRows holds the `tableCols` snapshot ResponsiveDataTable
 * renders its cells from. The table refreshes that snapshot only when column
 * visibility changes, so a cell whose customBodyRender looks its row up in a
 * closed-over array keeps reading the rows the snapshot was taken with (after
 * an async load, page change, sort, search, or org switch, row actions can
 * act on the wrong row or render null). This re-pushes the latest columns
 * whenever `rows` changes by reference, preserving `display: 'excluded'` and
 * falling back to each column's own `options.display` when visibility is
 * nullish. Callers must pass a referentially stable `rows` value (e.g., a
 * module-level empty array) to avoid re-render loops.
 */
export function useTableColumnsForRows<C extends TableColumn>(
  columns: C[],
  columnVisibility: Record<string, boolean | undefined> | undefined,
  rows: unknown,
) {
  const [tableCols, updateCols] = useState<C[]>(columns);

  // Read the latest columns and visibility without depending on their
  // identity: columns are rebuilt on every render.
  const latest = useRef({ columns, columnVisibility });
  latest.current = { columns, columnVisibility };

  useEffect(() => {
    const { columns, columnVisibility } = latest.current;
    updateCols(
      columns.map((column) => ({
        ...column,
        options: {
          ...column.options,
          display:
            column.options?.display === 'excluded'
              ? 'excluded'
              : (columnVisibility?.[column.name] ?? column.options?.display),
        },
      })),
    );
  }, [rows]);

  return [tableCols, updateCols] as const;
}
