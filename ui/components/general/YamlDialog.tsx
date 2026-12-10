import {
  DeleteIcon,
  Dialog,
  DialogActions,
  DialogContent,
  Divider,
  FullScreenIcon,
  FullScreenExitIcon,
  IconButton,
  SaveIcon,
  Tooltip,
} from '@sistent/sistent';
import { Keys } from '@meshery/schemas/permissions';
import { UnControlled as CodeMirror } from './CodeMirror';
import { YamlDialogTitleText, StyledDialog } from './YamlDialog.styles';
import { StyledCodeMirrorWrapper } from '../designs/patterns/Cards.styles';

interface YAMLDialogProps {
  fullScreen: boolean;
  name: string;
  toggleFullScreen: () => void;
  config_file: string;
  setYaml: (val: string) => void;
  deleteHandler: () => void;
  updateHandler: () => void;
  isReadOnly?: boolean;
  type?: 'pattern' | 'filter';
  updatePermissionKey?: string;
  deletePermissionKey?: string;
  onClose?: () => void;
}

const YAMLDialog = ({
  fullScreen,
  name,
  toggleFullScreen,
  config_file,
  setYaml,
  deleteHandler,
  updateHandler,
  isReadOnly = false,
  type,
  updatePermissionKey,
  deletePermissionKey,
  onClose,
}: YAMLDialogProps) => {
  const isFilter = type === 'filter';
  const resourceLabel = isFilter ? 'Filter' : 'Design';
  const dialogTitleId = `${isFilter ? 'filter' : 'pattern'}-dialog-title`;
  const fullscreenLabel = fullScreen ? 'Exit Fullscreen' : 'Enter Fullscreen';

  const defaultUpdateKey =
    type === 'pattern'
      ? Keys.CatalogManagementEditDesign
      : type === 'filter'
        ? Keys.CatalogManagementEditWasmFilter
        : undefined;
  const defaultDeleteKey =
    type === 'pattern'
      ? Keys.CatalogManagementDeleteADesign
      : type === 'filter'
        ? Keys.CatalogManagementDeleteWasmFilter
        : undefined;

  const resolvedUpdateKey = updatePermissionKey || defaultUpdateKey;
  const resolvedDeleteKey = deletePermissionKey || defaultDeleteKey;

  if (process.env.NODE_ENV !== 'production' && (!resolvedUpdateKey || !resolvedDeleteKey)) {
    console.warn(
      `YAMLDialog: could not resolve a permission key (type="${type}"). Pass a valid type ('pattern' | 'filter') or explicit updatePermissionKey/deletePermissionKey props.`,
    );
  }

  // When onClose is omitted, fall back to toggleFullScreen only if the dialog is in
  // fullscreen mode. Current callers (MesheryPatternCard, FiltersCard) mount YAMLDialog
  // only when fullScreen is true, so toggling unmounts it. In windowed mode without an
  // explicit onClose, do not call toggleFullScreen to prevent Escape/backdrop clicks
  // from inadvertently entering fullscreen.
  const handleClose = onClose || (fullScreen ? toggleFullScreen : undefined);

  return (
    <Dialog
      aria-labelledby={dialogTitleId}
      open
      onClose={handleClose}
      maxWidth="md"
      fullScreen={fullScreen}
      fullWidth={!fullScreen}
    >
      <StyledDialog disableTypography id={dialogTitleId}>
        <YamlDialogTitleText variant="h6">{name}</YamlDialogTitleText>
        <Tooltip title={fullscreenLabel} arrow placement="bottom">
          <IconButton onClick={toggleFullScreen} size="large" aria-label={fullscreenLabel}>
            {fullScreen ? (
              <FullScreenExitIcon fill="currentColor" />
            ) : (
              <FullScreenIcon fill="currentColor" />
            )}
          </IconButton>
        </Tooltip>
      </StyledDialog>
      <Divider />
      <DialogContent>
        <StyledCodeMirrorWrapper fullScreen={fullScreen}>
          <CodeMirror
            value={config_file}
            options={{
              theme: 'material',
              lineNumbers: true,
              lineWrapping: true,
              gutters: ['CodeMirror-lint-markers'],
              lint: true,
              mode: 'text/x-yaml',
              readOnly: isReadOnly,
            }}
            onChange={(_, data, val) => setYaml(val)}
          />
        </StyledCodeMirrorWrapper>
      </DialogContent>
      <Divider />
      {!isReadOnly && (
        <DialogActions>
          <Tooltip title={`Update ${resourceLabel}`}>
            <IconButton
              aria-label={`Update ${resourceLabel}`}
              color="primary"
              onClick={updateHandler}
              size="large"
              permissionKey={resolvedUpdateKey}
            >
              <SaveIcon />
            </IconButton>
          </Tooltip>
          <Tooltip title={`Delete ${resourceLabel}`}>
            <IconButton
              aria-label={`Delete ${resourceLabel}`}
              color="primary"
              onClick={deleteHandler}
              size="large"
              permissionKey={resolvedDeleteKey}
            >
              <DeleteIcon />
            </IconButton>
          </Tooltip>
        </DialogActions>
      )}
    </Dialog>
  );
};

export default YAMLDialog;
