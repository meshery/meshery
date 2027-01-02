import { useEffect, useRef, useState } from 'react';

type TableColumn = { name: string; options?: Record<string, unknown> };

/**
 * useTableColumnsForRows holds the `tableCols` snapshot ResponsiveDataTable
 * renders its cells from. The table refreshes that snapshot only when column
 * visibility changes, so a cell whose customBodyRender looks its row up by
 * `tableMeta.rowIndex` in a closed-over array keeps reading the rows the
 * snapshot was taken with. After a page change, sort or search, a row's
 * actions would then act on whichever row sat at that index before. This
 * re-pushes the latest columns, with the current visibility, whenever the
 * rows change.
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
