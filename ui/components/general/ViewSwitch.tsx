import { CustomTooltip, GridOnIcon, IconButton, TableChartIcon, useTheme } from '@sistent/sistent';

type ViewMode = 'grid' | 'table';

type ViewSwitchProps = {
  view: ViewMode;
  changeView: (next: ViewMode) => void;
};

function ViewSwitch({ view, changeView }: ViewSwitchProps) {
  const theme = useTheme();
  return (
    <IconButton
      size="small"
      value={view}
      onClick={() => {
        changeView(view === 'grid' ? 'table' : 'grid');
      }}
      aria-label={`Switch to ${view === 'grid' ? 'table' : 'grid'} view`}
    >
      {view === 'grid' ? (
        <CustomTooltip title="Grid View">
          <div>
            <TableChartIcon style={{ color: theme.palette.icon.default }} />
          </div>
        </CustomTooltip>
      ) : (
        <CustomTooltip title="Table View">
          <div>
            <GridOnIcon style={{ color: theme.palette.icon.default }} />
          </div>
        </CustomTooltip>
      )}
    </IconButton>
  );
}

export default ViewSwitch;
