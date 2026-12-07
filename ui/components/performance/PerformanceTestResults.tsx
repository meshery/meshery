import React from 'react';
import { Box, IconButton, Typography } from '@sistent/sistent';
import { ArrowBack, GetApp as GetAppIcon } from '@/assets/icons';
import MesheryChart from '../MesheryChart';
import { iconMedium } from '../../css/icons.styles';

interface PerformanceTestResultsProps {
  testResult: any;
  chartStyle: React.CSSProperties;
  onBack: () => void;
}

/**
 * PerformanceTestResults renders the post-run results view: header bar with
 * back / download buttons and the MesheryChart for the latest runner result.
 *
 * Extracted from `performance/index.tsx` (was the inline `Results` component)
 * in Phase 5.a so the entry point stays under the 600-line size budget.
 */
const PerformanceTestResults: React.FC<PerformanceTestResultsProps> = ({
  testResult,
  chartStyle,
  onBack,
}) => {
  const testResults = Array.isArray(testResult) ? testResult : [testResult];
  const results = testResults.filter(Boolean);
  const runnerResults = results
    .map((result) => result.runnerResults ?? result.runner_results)
    .filter(Boolean);
  const latestResult = results[results.length - 1];
  const mesheryId = latestResult?.mesheryId ?? latestResult?.meshery_id;

  if (runnerResults.length === 0) {
    return null;
  }

  return (
    <div>
      <Box sx={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <IconButton onClick={onBack}>
          <ArrowBack />
        </IconButton>
        <Typography variant="h6" gutterBottom sx={{ textAlign: 'center' }} id="timerAnchor">
          Test Results
        </Typography>
        <IconButton
          key="download"
          aria-label="download"
          color="inherit"
          href={`/api/perf/profile/result/${encodeURIComponent(mesheryId ?? '')}`}
        >
          <GetAppIcon style={iconMedium} />
        </IconButton>
      </Box>
      <div style={chartStyle}>
        <MesheryChart
          rawdata={results.length === 1 ? results : undefined}
          data={runnerResults}
        />
      </div>
    </div>
  );
};

export default PerformanceTestResults;
