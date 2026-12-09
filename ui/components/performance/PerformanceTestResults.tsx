import React, { useMemo, useState } from 'react';
import { Box, IconButton, Menu, MenuItem, Typography } from '@sistent/sistent';
import { ArrowBack, GetApp as GetAppIcon } from '@/assets/icons';
import MesheryChart from '../MesheryChart';
import { iconMedium } from '../../css/icons.styles';

interface PerformanceTestResultsProps {
  testResult: any;
  results?: any[];
  chartStyle: React.CSSProperties;
  onBack: () => void;
}

const getResultId = (result: any): string => {
  const rawId = result?.mesheryId ?? result?.meshery_id;
  if (typeof rawId !== 'string') {
    return '';
  }
  return rawId.trim();
};

const getResultLabel = (result: any, index: number): string => {
  const runnerResults = result?.runnerResults ?? result?.runner_results;
  const endpoint = runnerResults?.URL ?? runnerResults?.url ?? result?.url;
  const context = result?.context ?? result?.contextName ?? result?.kubernetesContext;
  const name = result?.name;
  const parts = [context, endpoint, name].filter(
    (part) => typeof part === 'string' && part.trim().length > 0,
  );
  return parts.length > 0 ? parts.join(' — ') : `Result ${index + 1}`;
};

/**
 * PerformanceTestResults renders the post-run results view: header bar with
 * back / download buttons and the MesheryChart for the runner results.
 *
 * Extracted from `performance/index.tsx` (was the inline `Results` component)
 * in Phase 5.a so the entry point stays under the 600-line size budget.
 */
const PerformanceTestResults: React.FC<PerformanceTestResultsProps> = ({
  testResult,
  results,
  chartStyle,
  onBack,
}) => {
  const [downloadAnchorEl, setDownloadAnchorEl] = useState<null | HTMLElement>(null);

  const normalizedResults = useMemo(() => {
    const rawList = Array.isArray(results)
      ? results
      : Array.isArray(testResult)
        ? testResult
        : testResult
          ? [testResult]
          : [];
    return rawList.filter((item) => (item?.runnerResults ?? item?.runner_results) !== undefined);
  }, [results, testResult]);

  const downloadableResults = useMemo(
    () =>
      normalizedResults
        .map((result, idx) => ({
          id: getResultId(result),
          label: getResultLabel(result, idx),
        }))
        .filter((entry) => entry.id.length > 0),
    [normalizedResults],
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
        <MesheryChart
          rawdata={normalizedResults}
          data={normalizedResults.map((item) => item?.runnerResults ?? item?.runner_results)}
        />
      </div>
    </div>
  );
};

export default PerformanceTestResults;
