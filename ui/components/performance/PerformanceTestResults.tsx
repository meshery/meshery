import React, { useMemo, useState } from 'react';
import { Box, IconButton, Menu, MenuItem, Typography } from '@sistent/sistent';
import { ArrowBack, GetApp as GetAppIcon } from '@/assets/icons';
import MesheryChart from '../MesheryChart';
import { iconMedium } from '../../css/icons.styles';

interface PerformanceTestResultsProps {
  testResult: any;
  chartStyle: React.CSSProperties;
  onBack: () => void;
}

const firstNonEmptyString = (...values: unknown[]): string => {
  for (const value of values) {
    if (typeof value === 'string' && value.trim().length > 0) {
      return value.trim();
    }
  }
  return '';
};

const getRunnerResults = (result: any) => result?.runnerResults || result?.runner_results;

const getResultId = (result: any): string =>
  firstNonEmptyString(result?.mesheryId, result?.meshery_id);

const getResultLabel = (result: any, index: number): string => {
  const parts = [
    firstNonEmptyString(getRunnerResults(result)?.URL),
    firstNonEmptyString(result?.name),
    firstNonEmptyString(result?.testStartTime, result?.test_start_time),
  ].filter(Boolean);
  return parts.length > 0 ? `${parts.join(' - ')} (#${index + 1})` : `Result ${index + 1}`;
};

/**
 * PerformanceTestResults renders the post-run results view: header bar with
 * back and download controls and the MesheryChart for the first runner result.
 * `testResult` accepts a single result or an accumulated array; entries
 * without runner results are ignored. Downloadable results are deduplicated
 * by ID: a single one links directly, multiple open a menu with one download
 * link per unique ID, and the download control is disabled when no result
 * has an ID. Chart props are memoized on the first result, so results
 * appended during a multi-context run update only the download menu and do
 * not regenerate the chart for the primary result.
 *
 * Extracted from `performance/index.tsx` (was the inline `Results` component)
 * in Phase 5.a so the entry point stays under the 600-line size budget.
 */
const PerformanceTestResults: React.FC<PerformanceTestResultsProps> = ({
  testResult,
  chartStyle,
  onBack,
}) => {
  const [downloadAnchorEl, setDownloadAnchorEl] = useState<null | HTMLElement>(null);

  const normalizedResults = useMemo(() => {
    const rawList = Array.isArray(testResult) ? testResult : testResult ? [testResult] : [];
    return rawList.filter((item) => Boolean(getRunnerResults(item)));
  }, [testResult]);

  const downloadableResults = useMemo(() => {
    const seenIds = new Set<string>();
    const entries: { id: string; label: string }[] = [];
    for (const result of normalizedResults) {
      const id = getResultId(result);
      if (id.length === 0 || seenIds.has(id)) {
        continue;
      }
      seenIds.add(id);
      entries.push({
        id,
        label: getResultLabel(result, entries.length),
      });
    }
    return entries;
  }, [normalizedResults]);

  const primaryResult = normalizedResults[0];
  const primaryRunnerResults = getRunnerResults(primaryResult);
  const chartRawData = useMemo(() => (primaryResult ? [primaryResult] : []), [primaryResult]);
  const chartData = useMemo(
    () => (primaryRunnerResults ? [primaryRunnerResults] : []),
    [primaryRunnerResults],
  );

  if (normalizedResults.length === 0) {
    return null;
  }

  const hasMultipleDownloads = downloadableResults.length > 1;
  const singleDownloadId = downloadableResults.length === 1 ? downloadableResults[0].id : '';
  const isMenuOpen = Boolean(downloadAnchorEl);

  return (
    <div>
      <Box sx={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <IconButton aria-label="Back" onClick={onBack}>
          <ArrowBack />
        </IconButton>
        <Typography variant="h6" gutterBottom sx={{ textAlign: 'center' }} id="timerAnchor">
          Test Results
        </Typography>
        {downloadableResults.length === 0 ? (
          <IconButton key="download" aria-label="download" color="inherit" disabled>
            <GetAppIcon style={iconMedium} />
          </IconButton>
        ) : hasMultipleDownloads ? (
          <>
            <IconButton
              key="download"
              aria-label="download"
              aria-haspopup="true"
              aria-expanded={isMenuOpen ? 'true' : undefined}
              color="inherit"
              onClick={(event) => setDownloadAnchorEl(event.currentTarget)}
            >
              <GetAppIcon style={iconMedium} />
            </IconButton>
            <Menu
              anchorEl={downloadAnchorEl}
              open={isMenuOpen}
              onClose={() => setDownloadAnchorEl(null)}
            >
              {downloadableResults.map((entry) => (
                <MenuItem
                  key={entry.id}
                  component="a"
                  href={`/api/perf/profile/result/${encodeURIComponent(entry.id)}`}
                  download
                  onClick={() => setDownloadAnchorEl(null)}
                >
                  {entry.label}
                </MenuItem>
              ))}
            </Menu>
          </>
        ) : (
          <IconButton
            key="download"
            aria-label="download"
            color="inherit"
            href={`/api/perf/profile/result/${encodeURIComponent(singleDownloadId)}`}
          >
            <GetAppIcon style={iconMedium} />
          </IconButton>
        )}
      </Box>
      <div style={chartStyle}>
        <MesheryChart rawdata={chartRawData} data={chartData} />
      </div>
    </div>
  );
};

export default PerformanceTestResults;
