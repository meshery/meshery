import React, { useState } from 'react';
import {
  IndeterminateCheckBoxIcon as IndeterminateCheckBox,
  CompareArrowsIcon as CompareArrows,
  GetAppIcon as GetApp,
  IconButton,
  Tooltip,
  styled,
  NoSsr,
} from '@sistent/sistent';
import MesheryChartDialog from './general/MesheryChartDialog';
import MesheryChart from './MesheryChart';
import { useDispatch, useSelector } from 'react-redux';
import { clearResultsSelection } from '@/store/slices/prefTest';

const StyledIconButton = styled(IconButton)(({ theme }) => ({
  marginRight: theme.spacing(3),
  top: '50%',
  display: 'inline-block',
  position: 'relative',
}));

const StyledIcon = styled('span')(({ theme }) => ({
  color:
    theme.palette.mode === 'dark'
      ? theme.palette.background.brand.pressed
      : theme.palette.text.default,
}));

function CustomToolbarSelect({ setSelectedRows }) {
  const dispatch = useDispatch();
  const { results_selection } = useSelector((state) => state.prefTest);
  const selectedResults = Object.keys(results_selection).flatMap((key) =>
    Object.values(results_selection[key]).filter((result) => result !== undefined),
  );

  return (
    <PerformanceSelectionToolbar
      selectedResults={selectedResults}
      onDeselectAll={() => {
        setSelectedRows([]);
        dispatch(clearResultsSelection());
      }}
    />
  );
}

export function PerformanceSelectionToolbar({ selectedResults, onDeselectAll }) {
  const [dialogOpen, setDialogOpen] = useState(false);
  const [data, setData] = useState([]);
  const handleDialogClose = () => {
    setDialogOpen(false);
  };

  const handleCompareSelected = () => {
    setData(selectedResults.map((result) => result.runner_results));
    setDialogOpen(true);
  };

  return (
    <>
      <NoSsr>
        <div className="custom-toolbar-select">
          <Tooltip title="Deselect ALL">
            <StyledIconButton aria-label="deselect all" onClick={onDeselectAll}>
              <StyledIcon>
                <IndeterminateCheckBox />
              </StyledIcon>
            </StyledIconButton>
          </Tooltip>
          {selectedResults.length === 1 && (
            <Tooltip title="Download">
              <StyledIconButton
                key="download"
                aria-label="download"
                color="inherit"
                href={`/api/perf/profile/result/${encodeURIComponent(selectedResults[0].meshery_id)}`}
                download={`${selectedResults[0].name}_test_result.json`}
              >
                <StyledIcon>
                  <GetApp />
                </StyledIcon>
              </StyledIconButton>
            </Tooltip>
          )}
          <Tooltip title="Compare selected">
            <StyledIconButton aria-label="compare selected" onClick={handleCompareSelected}>
              <StyledIcon>
                <CompareArrows />
              </StyledIcon>
            </StyledIconButton>
          </Tooltip>
        </div>
        <MesheryChartDialog
          handleClose={handleDialogClose}
          open={dialogOpen}
          content={
            <div>
              <MesheryChart data={data} />
            </div>
          }
        />
      </NoSsr>
    </>
  );
}

export default CustomToolbarSelect;
