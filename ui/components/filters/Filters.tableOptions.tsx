import type React from 'react';

type BuildFiltersTableOptionsArgs = {
  isLocalProvider: boolean;
  count: number;
  page: number;
  pageSize: number;
  search: string;
  sortOrder: string;
  filters: any[];
  columns: any[];
  searchTimeout: React.MutableRefObject<ReturnType<typeof setTimeout> | null>;
  setPage: (_page: number) => void;
  setPageSize: (_size: number) => void;
  setSearch: (_search: string) => void;
  setSortOrder: (_sortOrder: string) => void;
  setSelectedRowData: (_row: any) => void;
  showmodal: (_count: number) => Promise<string | undefined>;
  deleteFilter: (_id: string) => void;
};

export function buildFiltersTableOptions({
  isLocalProvider,
  count,
  page,
  pageSize,
  search,
  sortOrder,
  filters,
  columns,
  searchTimeout,
  setPage,
  setPageSize,
  setSearch,
  setSortOrder,
  setSelectedRowData,
  showmodal,
  deleteFilter,
}: BuildFiltersTableOptionsArgs) {
  // The server sorts by updated_at desc when no order is requested.
  const activeSortOrder = sortOrder || 'updated_at desc';

  return {
    filter: false,
    viewColumns: false,
    sort: !isLocalProvider,
    search: false,
    filterType: 'textField',
    responsive: 'standard',
    resizableColumns: true,
    serverSide: true,
    count,
    rowsPerPage: pageSize,
    fixedHeader: true,
    page,
    print: false,
    download: false,
      direction: activeSortOrder.split(' ')[1] || 'desc',
      name: activeSortOrder.split(' ')[0],
      direction: activeSortOrder.split(' ')[1],
    },
    textLabels: {
      selectedRows: {
        text: 'filter(s) selected',
      },
    },

    onCellClick: (_, meta) =>
      meta.colIndex !== 3 && meta.colIndex !== 4 && setSelectedRowData(filters[meta.rowIndex]),

    onRowsDelete: async function handleDelete(row) {
      let response = await showmodal(Object.keys(row.lookup).length);

      if (response === 'Delete') {
        const fid = Object.keys(row.lookup).map((idx) => filters[idx]?.id);
        fid.forEach((fid) => deleteFilter(fid));
      }
      // if (response === "No")
      // fetchFilters(page, pageSize, search, sortOrder);
    },

    onTableChange: (action, tableState) => {
      const sortInfo = tableState.announceText ? tableState.announceText.split(' : ') : [];
      const column = tableState.activeColumn != null ? columns[tableState.activeColumn] : undefined;
      let order = '';
      if (column) {
        order = `${column.name} desc`;
      }

      switch (action) {
        case 'changePage':
          setPage(tableState.page);
          break;
        case 'changeRowsPerPage':
          setPageSize(tableState.rowsPerPage);
          break;
        case 'search':
          if (searchTimeout.current) {
            clearTimeout(searchTimeout.current);
          }
          searchTimeout.current = setTimeout(() => {
            if (search !== tableState.searchText) {
              setSearch(tableState.searchText);
            }
          }, 500);
          break;
        case 'sort':
          if (sortInfo.length === 2 && column) {
            if (sortInfo[1] === 'ascending') {
              order = `${column.name} asc`;
            } else {
              order = `${column.name} desc`;
            }
          }
          if (order && order !== sortOrder) {
            setSortOrder(order);
          }
          break;
      }
    },
    setRowProps: (row, dataIndex, rowIndex) => {
      return {
        'data-cy': `config-row-${rowIndex}`,
      };
    },
    setTableProps: () => {
      return {
        'data-cy': 'filters-grid',
      };
    },
  };
}
