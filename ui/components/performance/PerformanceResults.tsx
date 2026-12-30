import React, { useCallback, useEffect, useState, useRef } from 'react';
import MUIDataTable from '@sistent/mui-datatables';
import Moment from 'react-moment';
import CustomToolbarSelect from '../CustomToolbarSelect';
import MesheryChart from '../MesheryChart';
import GenericModal from '../shared/Modal/GenericModal';
import { Info as InfoIcon, Reply as ReplyIcon } from '@/assets/icons';
import NodeDetails from './NodeDetails';
import FacebookIcon from './assets/facebookIcon';
import LinkedinIcon from './assets/linkedinIcon';
import TwitterIcon from './assets/twitterIcon';
import { iconMedium, iconLarge } from '../../css/icons.styles';
import { TwitterShareButton, LinkedinShareButton, FacebookShareButton } from 'react-share';
import { useNotification } from '../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../lib/event-types';
import { myRound } from '../../lib/chartjs-formatter';
import {
  Tab,
  Tabs,
  IconButton,
  Paper,
  Popper,
  ClickAwayListener,
  useTheme,
  NoSsr,
  Fade,
  BarChartIcon,
} from '@sistent/sistent';

import { DefaultTableCell, SortableTableCell } from '../connections/common';
import { useDispatch, useSelector } from 'react-redux';
import { isLocalProvider } from '@/utils/provider';
import { updateProgressAction } from '@/store/slices/mesheryUi';
import { updateResultsSelection } from '@/store/slices/prefTest';
import {
  useGetPerformanceProfileResultsQuery,
  type GetPerformanceProfileResultsApiResponse,
} from '@meshery/schemas/mesheryApi';
import { formatApiError } from '@/utils/helpers/meshkitError';

type PerformanceResult = GetPerformanceProfileResultsApiResponse['results'][number];

type ActiveShare = {
  result: PerformanceResult;
  anchorEl: HTMLButtonElement;
};

function generateResultsForDisplay(results) {
  if (Array.isArray(results)) {
    return results.map((record) => {
      const runnerResults = record.runnerResults || {};
      const data = {
        name: record.name,
        mesh: record.mesh,
        testStartTime: runnerResults.StartTime || record.testStartTime,
        qps: runnerResults.ActualQPS?.toFixed(1) || 'unavailable',
        duration: runnerResults.ActualDuration
          ? (runnerResults.ActualDuration / 1000000000).toFixed(1)
          : 'unavailable',
        threads: runnerResults.NumThreads,
      };

      if (runnerResults?.DurationHistogram?.Percentiles) {
        runnerResults.DurationHistogram.Percentiles.forEach(({ Percentile, Value }) => {
          data[`p${Percentile}`.replace('.', '_')] = Value.toFixed(3);
        });
      } else {
        data.p50 = 0;
        data.p75 = 0;
        data.p90 = 0;
        data.p99 = 0;
        data.p99_9 = 0;
      }

      return data;
    });
  }

  return [];
}

function generateColumnsForDisplay(
  sortOrder,
  setSelectedProfileIdxForChart,
  setSelectedProfileIdxForNodeDetails,
  theme,
  results: PerformanceResult[],
  activeShare: ActiveShare | null,
  setActiveShare: React.Dispatch<React.SetStateAction<ActiveShare | null>>,
) {
  const columns = [
    {
      name: 'name',
      label: 'Name',
      options: {
        filter: false,
        sort: true,
        searchable: true,
        customHeadRender: function CustomHead({ index, ...column }, sortColumn, columnMeta) {
          return (
            <SortableTableCell
              index={index}
              columnData={column}
              columnMeta={columnMeta}
              onSort={() => sortColumn(index)}
            />
          );
        },
      },
    },
    {
      name: 'mesh',
      label: 'Mesh',
      options: {
        filter: false,
        sort: true,
        searchable: true,
        customHeadRender: function CustomHead({ index, ...column }, sortColumn, columnMeta) {
          return (
            <SortableTableCell
              index={index}
              columnData={column}
              columnMeta={columnMeta}
              onSort={() => sortColumn(index)}
            />
          );
        },
      },
    },
    {
      name: 'testStartTime',
      label: 'Start Time',
      options: {
        filter: false,
        sort: true,
        searchable: true,
        customHeadRender: function CustomHead({ index, ...column }, sortColumn, columnMeta) {
          return (
            <SortableTableCell
              index={index}
              columnData={column}
              columnMeta={columnMeta}
              onSort={() => sortColumn(index)}
            />
          );
        },
        customBodyRender: function CustomBody(value) {
          return <Moment format="LLLL">{value}</Moment>;
        },
      },
    },
    {
      name: 'qps',
      label: 'QPS',
      options: {
        filter: false,
        sort: false,
        searchable: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
      },
    },
    {
      name: 'duration',
      label: 'Duration',
      options: {
        filter: false,
        sort: false,
        searchable: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
      },
    },

    {
      name: 'p50',
      label: 'P50',
      options: {
        filter: false,
        sort: false,
        searchable: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
      },
    },

    {
      name: 'p99_9',
      label: 'P99.9',
      options: {
        filter: false,
        sort: false,
        searchable: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
      },
    },
    {
      name: 'Chart',
      options: {
        filter: false,
        sort: false,
        searchable: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(value, tableMeta) {
          return (
            <IconButton
              aria-label="View results chart"
              data-testid="open-performance-result-bar-chart"
              color="inherit"
              onClick={() => setSelectedProfileIdxForChart(tableMeta.rowIndex)}
            >
              <BarChartIcon style={iconMedium} fill={theme?.palette?.icon?.default} />{' '}
              {/* can change it to large */}
            </IconButton>
          );
        },
      },
    },
    {
      name: 'Node Details',
      options: {
        filter: false,
        sort: false,
        searchable: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRender: function CustomBody(value, tableMeta) {
          return (
            <IconButton
              aria-label="View node details"
              color="inherit"
              onClick={() => setSelectedProfileIdxForNodeDetails(tableMeta.rowIndex)}
            >
              <InfoIcon style={iconMedium} /> {/* can change it to large */}
            </IconButton>
          );
        },
      },
    },
    {
      name: 'Share Results',
      options: {
        filter: false,
        sort: false,
        searchable: false,
        customHeadRender: function CustomHead({ ...column }) {
          return <DefaultTableCell columnData={column} />;
        },
        customBodyRenderLite: function CustomBody(dataIndex: number) {
          return (
            <ResultShare
              result={results[dataIndex]}
              activeShare={activeShare}
              setActiveShare={setActiveShare}
            />
          );
        },
      },
    },
  ];

  return columns.map((column) => {
    if (column.name === sortOrder.split(' ')[0]) {
      column.options.sortDirection = sortOrder.split(' ')[1];
    }

    return column;
  });
}

function ResultShare({
  result,
  activeShare,
  setActiveShare,
}: {
  result: PerformanceResult;
  activeShare: ActiveShare | null;
  setActiveShare: React.Dispatch<React.SetStateAction<ActiveShare | null>>;
}) {
  const theme = useTheme();
  const setAnchorRef = useCallback(
    (anchorEl: HTMLButtonElement | null) => {
      if (anchorEl) {
        return () => setActiveShare((current) => (current?.anchorEl === anchorEl ? null : current));
      }
    },
    [setActiveShare],
  );
  const rowShare = activeShare?.result === result ? activeShare : null;

  return (
    <>
      <IconButton
        ref={setAnchorRef}
        aria-label="Share"
        onClick={(event) => {
          const anchorEl = event.currentTarget;
          setActiveShare((current) => (current?.result === result ? null : { result, anchorEl }));
        }}
      >
        <ReplyIcon
          style={{
            transform: 'scaleX(-1)',
            color: theme.palette.icon.default,
            ...iconLarge,
          }}
        />
      </IconButton>
      {rowShare && (
        <Popper open anchorEl={rowShare.anchorEl} transition>
          {({ TransitionProps }) => {
            const socialMessage = getSocialMessageForPerformanceTest(result.runnerResults);
            return (
              <ClickAwayListener
                onClickAway={() =>
                  setActiveShare((current) => (current === rowShare ? null : current))
                }
              >
                <Fade {...TransitionProps} timeout={350}>
                  <Paper sx={{ padding: theme.spacing(1) }}>
                    <TwitterShareButton
                      style={{ margin: theme.spacing(0.4) }}
                      url={'https://meshery.io'}
                      title={socialMessage}
                      hashtags={['opensource']}
                    >
                      {/* <img src={`/static/img/twitter.svg`} /> */}
                      <TwitterIcon />
                    </TwitterShareButton>
                    <LinkedinShareButton
                      style={{ margin: theme.spacing(0.4) }}
                      url={'https://meshery.io'}
                      summary={socialMessage}
                    >
                      {/* <img src={`/static/img/linkedin.svg`} /> */}
                      <LinkedinIcon />
                    </LinkedinShareButton>
                    <FacebookShareButton
                      style={{ margin: theme.spacing(0.4) }}
                      url={'https://meshery.io'}
                      hashtag={'#opensource'}
                    >
                      {/* <img src={`/static/img/facebook.svg`} /> */}
                      <FacebookIcon />
                    </FacebookShareButton>
                  </Paper>
                </Fade>
              </ClickAwayListener>
            );
          }}
        </Popper>
      )}
    </>
  );
}

function getSocialMessageForPerformanceTest(runnerResults: PerformanceResult['runnerResults']) {
  const rps = runnerResults?.ActualQPS;
  const seconds = runnerResults?.DurationHistogram?.Percentiles?.find(
    (entry) => entry?.Percentile === 99.9,
  )?.Value;
  const service = Number.isFinite(rps)
    ? `I achieved ${rps.toFixed(1)} RPS running my service`
    : 'I ran my service';
  const latency = Number.isFinite(seconds) ? ` at a P99.9 of ${myRound(seconds * 1000, 2)} ms` : '';
  return `${service}${latency} using @mesheryio with @smp_spec! Find out how fast your service is with`;
}

// Provider test IDs identify older results without a Meshery ID.
function resultKey(result: PerformanceResult) {
  if (result.mesheryId) return `meshery:${result.mesheryId}`;
  if (result.testId) return `test:${result.testId}`;
}

function ResultChart({ result, handleTabChange, tabValue }) {
  if (!result) return <div />;

  // const getMuiTheme = () => createTheme({
  //   overrides : {
  //     MuiTab : {
  //       textColorInherit : {
  //         textTransform : "none",
  //         backgroundColor : "#eaeff1"
  //       }
  //     }
  //   }
  // })
  const row = result.runnerResults;
  if (!row) return <div />;

  return (
    <Paper
      style={{
        width: '100%',
        maxWidth: '90vw',
        padding: '0.5rem',
      }}
    >
      <Tabs value={tabValue} onChange={handleTabChange}>
        <Tab label="Performance Chart" />
        <Tab label="Node Details" />
      </Tabs>

      {tabValue == 0 ? (
        <div>
          <div>
            <MesheryChart
              rawdata={[result && result.runnerResults ? result : {}]}
              data={[result && result.runnerResults ? result.runnerResults : {}]}
            />
          </div>
        </div>
      ) : tabValue == 1 ? (
        <div>
          <NodeDetails result={row} />
        </div>
      ) : (
        <div />
      )}
    </Paper>
  );
}

function ResultNodeDetails({ result, handleTabChange, tabValue }) {
  if (!result) return <div />;
  const chartData = result.runnerResults;

  const row = result.runnerResults;
  if (!row) return <div />;

  return (
    <Paper
      style={{
        width: '100%',
        maxWidth: '90vw',
        padding: '0.5rem',
      }}
    >
      <Tabs
        value={tabValue}
        onChange={handleTabChange}
        TabIndicatorProps={{
          style: {
            backgroundColor: '#00B39F',
          },
        }}
      >
        <Tab label="Performance Chart" />
        <Tab label="Node Details" />
      </Tabs>
      {tabValue == 1 ? (
        <div>
          <NodeDetails result={chartData} />
        </div>
      ) : tabValue == 0 ? (
        <div>
          <div>
            <MesheryChart
              rawdata={[result && result.runnerResults ? result : {}]}
              data={[result && result.runnerResults ? result.runnerResults : {}]}
            />
          </div>
        </div>
      ) : (
        <div />
      )}
    </Paper>
  );
}

/**
 *
 * @param {{
 *  updateProgress?: any,
 *  results_selection?: any,
 *  user?: any
 *  updateResultsSelection?: any,
 *  endpoint: string,
 *  CustomHeader?: JSX.Element
 *  elevation?: Number
 * }} props
 */
function MesheryResults({ endpoint, CustomHeader = <div />, elevation = 4 }) {
  const [page, setPage] = useState(0);
  const [search, setSearch] = useState('');
  const [sortOrder, setSortOrder] = useState('');
  const [count, setCount] = useState(0);
  const [pageSize, setPageSize] = useState(10);
  const [results, setResults] = useState<PerformanceResult[]>([]);
  const [selectedRowChart, setSelectedRowChart] = useState<PerformanceResult>();
  const [selectedRowNodeDetails, setSelectedRowNodeDetails] = useState<PerformanceResult>();
  const [tabValue, setTabValue] = useState(0);
  const [activeShare, setActiveShare] = useState<ActiveShare | null>(null);
  const theme = useTheme();
  const { providerCapabilities } = useSelector((state) => state.ui);
  const dispatch = useDispatch();
  const { results_selection } = useSelector((state) => state.prefTest);
  const searchTimeout = useRef();
  const { notify } = useNotification();
  const endpointParts = endpoint.split('/');
  const profileID = endpointParts[endpointParts.length - 2];
  const {
    data: performanceResultsData,
    isFetching,
    isError,
    error,
  } = useGetPerformanceProfileResultsQuery(
    {
      performanceProfileId: profileID,
      page: `${page}`,
      pagesize: `${pageSize}`,
      search: search || '',
      order: sortOrder || '',
    },
    {
      skip: !profileID,
    },
  );

  useEffect(() => {
    dispatch(updateProgressAction({ showProgress: isFetching }));
  }, [dispatch, isFetching]);

  useEffect(() => {
    if (!performanceResultsData) return;

    setCount(performanceResultsData.totalCount);
    setPageSize(performanceResultsData.pageSize);
    const nextResults = performanceResultsData.results || [];
    setResults(nextResults);
    setActiveShare((current) => (current && nextResults.includes(current.result) ? current : null));
  }, [performanceResultsData]);

  useEffect(() => {
    if (isError) handleError(error);
  }, [isError, error]);

  // RTK Query errors are objects ({ status, data }), so interpolating them
  // directly would show "[object Object]".
  function handleError(error) {
    dispatch(updateProgressAction({ showProgress: false }));
    const { message } = formatApiError(error, 'There was an error fetching results');
    notify({
      message,
      event_type: EVENT_TYPES.ERROR,
    });
  }

  const columns = generateColumnsForDisplay(
    sortOrder,
    (idx) => {
      setSelectedRowChart(results[idx]);
      setTabValue(0);
    },
    (idx) => {
      setSelectedRowNodeDetails(results[idx]);
      setTabValue(1);
    },
    theme,
    results,
    activeShare,
    setActiveShare,
  );

  // Keep selections across pages and profile navigation until Deselect All.
  const selectionKey = 'profile-results';
  const selected: Record<string, PerformanceResult> = results_selection[selectionKey] || {};
  const pageKeys = results.map(resultKey);
  const visibleKeys = new Set(pageKeys);
  const rowsSelected = pageKeys.flatMap((key, index) => (key && selected[key] ? [index] : []));
  // The table counts off-page selections in its toolbar. Give each one an
  // index outside the current data so it cannot check a different run.
  const offPage = Object.keys(selected).filter((key) => !visibleKeys.has(key));
  offPage.forEach((_, index) => rowsSelected.push(results.length + index));

  const options = {
    elevation: elevation,
    filter: false,
    sort: !isLocalProvider(providerCapabilities),
    search: !isLocalProvider(providerCapabilities),
    filterType: 'textField',
    responsive: 'standard',
    resizableColumns: true,
    selectableRows: 'multiple',
    serverSide: true,
    count,
    rowsPerPage: pageSize,
    rowsPerPageOptions: [10, 20, 25],
    fixedHeader: true,
    page,
    rowsSelected,
    isRowSelectable: (index) => !!pageKeys[index],
    print: false,
    download: false,
    onRowSelectionChange: (_, allRowsSelected) => {
      const next = Object.fromEntries(offPage.map((key) => [key, selected[key]]));
      for (const { dataIndex } of allRowsSelected) {
        const key = pageKeys[dataIndex];
        if (key) next[key] = results[dataIndex];
      }
      dispatch(updateResultsSelection({ page: selectionKey, results: next }));
    },

    onTableChange: (action, tableState) => {
      const sortInfo = tableState.announceText ? tableState.announceText.split(' : ') : [];
      let order = '';
      if (tableState.activeColumn) {
        order = `${columns[tableState.activeColumn].name} desc`;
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
          // @ts-ignore
          searchTimeout.current = setTimeout(() => {
            if (search !== tableState.searchText) {
              setSearch(tableState.searchText || '');
              // the new filter may have fewer pages than the current one
              setPage(0);
            }
          }, 500);
          break;
        case 'sort':
          if (sortInfo.length === 2) {
            if (sortInfo[1] === 'ascending') order = `${columns[tableState.activeColumn].name} asc`;
            else order = `${columns[tableState.activeColumn].name} desc`;
          }

          if (order !== sortOrder) setSortOrder(order);
          break;
      }
    },
    customToolbarSelect: (_selectedRows, _displayData, setSelectedRows) => (
      <CustomToolbarSelect setSelectedRows={setSelectedRows} />
    ),
  };

  function handleTabChange(event, newValue) {
    setTabValue(newValue);
  }

  return (
    <NoSsr>
      <MUIDataTable
        title={CustomHeader}
        data={generateResultsForDisplay(results)}
        columns={columns}
        // @ts-ignore
        options={options}
      />

      <GenericModal
        open={!!selectedRowChart}
        // @ts-ignore
        Content={
          <ResultChart
            result={selectedRowChart}
            handleTabChange={handleTabChange}
            tabValue={tabValue}
          />
        }
        handleClose={() => setSelectedRowChart(undefined)}
      />

      <GenericModal
        open={!!selectedRowNodeDetails}
        // @ts-ignore
        Content={
          <ResultNodeDetails
            result={selectedRowNodeDetails}
            handleTabChange={handleTabChange}
            tabValue={tabValue}
          />
        }
        handleClose={() => setSelectedRowNodeDetails(undefined)}
      />
    </NoSsr>
  );
}
export default MesheryResults;
