import React, { useState, FC } from 'react';
import { Button, Typography, ResponsiveDataTable, useTheme } from '@sistent/sistent';
import resetDatabase from '@/graphql/queries/ResetDatabaseQuery';
import debounce from '../utils/debounce';
import { useNotification } from '../utils/hooks/useNotification';
import { EVENT_TYPES } from '../lib/event-types';
import SearchBar from '../utils/custom-search';
import { ToolWrapper } from '@/assets/styles/general/tool.styles';
import { useGetDatabaseSummaryQuery } from '@/rtk-query/system';

import { Keys } from '@meshery/schemas/permissions';
import { PROMPT_VARIANTS } from '@sistent/sistent';
import { updateProgress } from '@/store/slices/mesheryUi';
import { formatApiErrorWithContext } from '@/utils/helpers/meshkitError';

interface DatabaseSummaryProps {
  promptRef: React.RefObject<any>;
}

const DatabaseSummary: FC<DatabaseSummaryProps> = (props) => {
  const theme = useTheme();
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(10);
  const [searchText, setSearchText] = useState('');
  const { notify } = useNotification();
  const [sortOrder, setSortOrder] = useState('');
  const [isSearchExpanded, setIsSearchExpanded] = useState(false);

  const handleResetError = (error) => {
    updateProgress({ showProgress: false });
    // When the server answers with GraphQL errors, Relay keeps them in `source`.
    const serverErrors = error?.source?.errors;
    const serverReason = serverErrors
      ?.map((entry) => entry?.message)
      .filter(Boolean)
      .join('; ');
    notify({
      message: serverErrors
        ? formatApiErrorWithContext(serverReason, 'Unable to reset database')
        : formatApiErrorWithContext(error, 'Database is not reachable, try restarting server'),
      event_type: EVENT_TYPES.ERROR,
    });
  };

  const { data: databaseSummary, refetch } = useGetDatabaseSummaryQuery({
    page: page,
    pagesize: rowsPerPage,
    search: searchText,
    order: sortOrder,
  });

  const handleResetDatabase = () => {
    return async () => {
      let responseOfResetDatabase = await props.promptRef.current.show({
        title: 'Reset Meshery Database?',
        subtitle: 'Are you sure that you want to purge all data?',
        primaryOption: 'RESET',
        variant: PROMPT_VARIANTS.DANGER,
      });
      if (responseOfResetDatabase === 'RESET') {
        updateProgress({ showProgress: true });
        resetDatabase({
          selector: {
            clearDB: 'true',
            ReSync: 'true',
            hardReset: 'true',
          },
          k8scontextID: '',
        }).subscribe({
          next: (res) => {
            updateProgress({ showProgress: false });
            if (res.resetStatus === 'PROCESSING') {
              notify({ message: 'Database reset successful.', event_type: EVENT_TYPES.SUCCESS });
              refetch();
            }
          },
          error: handleResetError,
        });
      }
    };
  };

  const columns = [
    {
      name: 'name',
      label: 'Name',
      options: {
        sort: true,
      },
    },
    {
      name: 'count',
      label: 'Count',
      options: {
        // Counts are computed per table after the page is fetched, so the
        // server can only order tables by name.
        sort: false,
      },
    },
  ];

  const table_options = {
    filter: false,
    sort: true,
    selectableRows: 'none',
    responsive: 'standard',
    print: false,
    download: false,
    viewColumns: false,
    search: false,
    fixedHeader: true,
    serverSide: true,
    rowsPerPage: rowsPerPage,
    count: databaseSummary?.totalTables,
    page: page,
    onChangePage: debounce((p) => setPage(p), 200),
    onChangeRowsPerPage: debounce((p) => {
      setRowsPerPage(p);
      setPage(0);
    }, 200),
    onSearchChange: debounce((searchText) => {
      if (searchText) setPage(0);
      setSearchText(searchText != null ? searchText : '');
    }),
    onColumnSortChange: (changedColumn, direction) => {
      setSortOrder(`${changedColumn} ${direction}`);
    },
  };

  const [tableCols, updateCols] = useState(columns);

  const [columnVisibility] = useState(() => {
    // Initialize column visibility based on the original columns' visibility
    const initialVisibility = {};
    columns.forEach((col) => {
      initialVisibility[col.name] = col.options?.display !== false;
    });
    return initialVisibility;
  });

  const customInlineStyle = {
    marginBottom: '0.5rem',
    marginTop: '1rem',
  };

  return (
    <>
      <ToolWrapper style={customInlineStyle}>
        <div style={{ display: 'flex' }}>
          <Button
            type="submit"
            variant="contained"
            data-testid="database-reset-button"
            color="error"
            sx={{
              backgroundColor: theme.palette.error.dark,
            }}
            size="medium"
            permissionKey={Keys.MesherySystemResetDatabase}
            onClick={handleResetDatabase()}
            data-cy="btnResetDatabase"
          >
            <Typography variant="subtitle2" sx={{ textAlign: 'center' }}>
              {' '}
              RESET DATABASE{' '}
            </Typography>
          </Button>
        </div>
        <div>
          <SearchBar
            onSearch={(value) => {
              setPage(0);
              setSearchText(value);
            }}
            expanded={isSearchExpanded}
            setExpanded={setIsSearchExpanded}
            placeholder="Search"
          />
        </div>
      </ToolWrapper>
      <ResponsiveDataTable
        data={databaseSummary?.tables}
        options={table_options}
        columns={columns}
        tableCols={tableCols}
        updateCols={updateCols}
        columnVisibility={columnVisibility}
      />
    </>
  );
};

const DatabaseSummaryTable: FC<DatabaseSummaryProps> = (props) => {
  return <DatabaseSummary {...props} />;
};

export default DatabaseSummaryTable;
