import { Keys } from '@meshery/schemas/permissions';
import {
  Autocomplete,
  Avatar,
  Box,
  Button,
  Checkbox,
  CircularProgress,
  CloseIcon,
  DeleteIcon,
  ExportIcon,
  FileUploadIcon,
  FormControl,
  FormControlLabel,
  FormGroup,
  Grid2,
  IconButton,
  InputLabel,
  ListItemText,
  MenuItem,
  OutlinedInput,
  PersonIcon,
  Select,
  SettingsIcon,
  ShareIcon,
  TextField,
  Typography,
  useTheme,
} from '@sistent/sistent';
import React, { useContext, useState } from 'react';
import { capitalize } from 'lodash/fp';
import { getAllUsers } from '@/rtk-query/user';
import { ImportDesignModal } from '@/components/designs/ImportDesignModal';
import { buildImportDesignRequestBody } from '@/components/designs/import-design-request';
import { useNotification } from '@/utils/hooks/useNotification';
import { formatApiError } from '@/utils/helpers/meshkitError';
import { EVENT_TYPES } from 'lib/event-types';
import { useImportDesignMutation } from '@/rtk-query/design';
import { updateProgress } from '@/store/slices/mesheryUi';
import { WorkspaceModalContext } from '@/utils/context/WorkspaceModalContextProvider';
import { useAssignDesignToWorkspaceMutation } from '@/rtk-query/workspace';
import { RESOURCE_TYPE } from '@/utils/Enum';
import { iconMedium } from 'css/icons.styles';
import MoveFileIcon from '@/assets/icons/MoveFileIcon';
import { StyledMuiDoubleCheckbox, StyledResponsiveButton } from './styles';

export const UserSearchAutoComplete = ({ handleAuthorChange }) => {
  const [open, setOpen] = React.useState(false);
  const [options, setOptions] = React.useState([]);
  const [inputValue, setInputValue] = React.useState('');
  const [loading, setLoading] = React.useState(false);
  const requestIdRef = React.useRef(0);
  const inputValueRef = React.useRef('');
  const activeSearchRef = React.useRef<string | null>(null);

  React.useEffect(() => {
    return () => {
      requestIdRef.current += 1;
      activeSearchRef.current = null;
    };
  }, []);

  const fetchUsers = async (search) => {
    const requestId = ++requestIdRef.current;
    activeSearchRef.current = search;
    setLoading(true);
    try {
      const result = await getAllUsers({ page: 0, pagesize: 10, search });
      if (requestId !== requestIdRef.current) {
        return;
      }
      if (result?.error || result?.isError) {
        console.error('Failed to fetch users', result.error);
        setOptions([]);
        return;
      }
      setOptions(Array.isArray(result?.data?.data) ? result.data.data : []);
    } catch (err) {
      if (requestId !== requestIdRef.current) {
        return;
      }
      console.error('Failed to fetch users', err);
      setOptions([]);
    } finally {
      if (requestId === requestIdRef.current) {
        setLoading(false);
      }
    }
  };

  const handleInputChange = (event, value) => {
    inputValueRef.current = value;
    setInputValue(value);
    fetchUsers(value);
  };

  const handleOpen = () => {
    setOpen(true);
    // MUI invokes onOpen synchronously after onInputChange when typing into a
    // closed input; skip fetching a second time (or with a stale inputValue).
    if (activeSearchRef.current !== inputValueRef.current) {
      fetchUsers(inputValueRef.current);
    }
  };
  const handleClose = () => {
    requestIdRef.current += 1;
    activeSearchRef.current = null;
    setLoading(false);
    setOpen(false);
    setOptions([]);
  };

  return (
    <Autocomplete
      open={open}
      onOpen={handleOpen}
      onClose={handleClose}
      onInputChange={handleInputChange}
      onChange={(_, value) => {
        handleAuthorChange(value?.id || null);
      }}
      inputValue={inputValue}
      options={options}
      loading={loading}
      isOptionEqualToValue={(option, value) => option.id === value.id}
      getOptionLabel={(option) => option.email || ''}
      renderOption={(props, option) => (
        <Box component="li" sx={{ '& > img': { mr: 2, flexShrink: 0 } }} {...props}>
          <Grid2 container size="grow" sx={{ alignItems: 'center' }}>
            <Grid2>
              <Box sx={{ color: 'text.secondary', mr: 2 }}>
                <Avatar alt={option.firstName} src={option.avatarUrl}>
                  {option.avatarUrl ? '' : <PersonIcon />}
                </Avatar>
              </Box>
            </Grid2>
            <Grid2 size={{ sx: 12 }}>
              {option.deletedAt?.Valid ? (
                <Typography variant="body2" color="text.secondary">
                  {option.email} (deleted)
                </Typography>
              ) : (
                <>
                  <Typography variant="body2">
                    {option.firstName} {option.lastName}
                  </Typography>
                  <Typography variant="body2" color="text.secondary">
                    {option.email}
                  </Typography>
                </>
              )}
            </Grid2>
          </Grid2>
        </Box>
      )}
      renderInput={(params) => (
        <TextField
          {...params}
          label="Author"
          InputLabelProps={{
            ...params.InputLabelProps,
            shrink: true,
          }}
          sx={{
            '& .MuiOutlinedInput-root.MuiAutocomplete-inputRoot': {
              minHeight: '56px',
              alignItems: 'center',
              paddingBlock: 0,
              paddingInline: 0,
            },
            '& .MuiOutlinedInput-root.MuiAutocomplete-inputRoot .MuiAutocomplete-input': {
              padding: '0.85rem 14px',
            },
          }}
          slotProps={{
            ...params.slotProps,
            input: {
              ...params.slotProps?.input,
              endAdornment: (
                <React.Fragment>
                  {loading ? <CircularProgress color="inherit" size={20} /> : null}
                  {params.slotProps?.input?.endAdornment}
                </React.Fragment>
              ),
            },
          }}
        />
      )}
    />
  );
};

export const VisibilitySelect = ({ visibility, handleVisibilityChange, visibilityItems }) => {
  return (
    <FormControl fullWidth>
      <InputLabel>Visibility</InputLabel>
      <Select
        sx={{
          '& .MuiSelect-select': {
            paddingBlock: '0.85rem',
          },
        }}
        value={visibility}
        label="Visibility"
        multiple
        input={<OutlinedInput label="Tag" />}
        renderValue={(selected) => {
          return selected.map((value) => capitalize(value)).join(', ');
        }}
        onChange={handleVisibilityChange}
      >
        {visibilityItems.map((name) => (
          <MenuItem key={name} value={name}>
            <Checkbox checked={visibility.includes(name)} />
            <ListItemText primary={capitalize(name)} />
          </MenuItem>
        ))}
      </Select>
    </FormControl>
  );
};

export const SortBySelect = ({ sortBy, handleSortByChange, includeVisibility = false }) => {
  const sortOptions = [
    { value: 'name asc', label: 'A to Z' },
    { value: 'name desc', label: 'Z to A' },
    { value: 'updated_at desc', label: 'Latest Update' },
    { value: 'updated_at asc', label: 'Oldest Update' },
    { value: 'created_at desc', label: 'Newest' },
    { value: 'created_at asc', label: 'Oldest' },
    ...(includeVisibility
      ? [
          { value: 'visibility asc', label: 'Visibility A to Z' },
          { value: 'visibility desc', label: 'Visibility Z to A' },
        ]
      : []),
  ];

  return (
    <FormControl fullWidth>
      <InputLabel>Sort By</InputLabel>
      <Select
        sx={{
          '& .MuiSelect-select': {
            paddingBlock: '0.85rem',
          },
        }}
        value={sortBy}
        label="Sort By"
        onChange={handleSortByChange}
        input={<OutlinedInput label="Sort By" />}
      >
        {sortOptions.map((option) => (
          <MenuItem key={option.value} value={option.value}>
            {option.label}
          </MenuItem>
        ))}
      </Select>
    </FormControl>
  );
};

export const TableListHeader = ({
  content = [],
  isMultiSelectMode = false,
  showOrganizationName = true,
  showWorkspaceName = true,
}) => {
  const { setMultiSelectedContent, multiSelectedContent } = useContext(WorkspaceModalContext);
  const theme = useTheme();
  return (
    <Grid2
      container
      size="grow"
      spacing={2}
      sx={{
        width: '100%',
        paddingInline: '1rem',
        alignItems: 'center',
        flexWrap: 'wrap',
        [theme.breakpoints.up('md')]: {
          flexWrap: 'nowrap',
        },
      }}
    >
      {isMultiSelectMode && (
        <Grid2 size={{ xs: 1, md: 0.5, lg: 0.25 }}>
          <FormGroup>
            <FormControlLabel
              control={
                <StyledMuiDoubleCheckbox
                  checked={
                    multiSelectedContent.length != 0 &&
                    multiSelectedContent.length === content.length
                  }
                  onChange={(e) => {
                    if (e.target.checked) {
                      setMultiSelectedContent(content);
                    } else {
                      setMultiSelectedContent([]);
                    }
                  }}
                />
              }
            />
          </FormGroup>
        </Grid2>
      )}
      <Grid2
        size={{
          xs: !showWorkspaceName ? 5.5 : 5.5,
          md: !showWorkspaceName ? 5.5 : 3.5,
          lg: !showWorkspaceName ? 7 : 4,
          xl: !showWorkspaceName ? 6 : 3,
        }}
      >
        <Typography variant="body1" noWrap>
          <b>NAME</b>
        </Typography>
      </Grid2>
      <Grid2
        size={{
          xs: 4,
          md: 4,
          lg: isMultiSelectMode ? 2.75 : 3,
        }}
      >
        <Typography
          sx={{
            [theme.breakpoints.down('md')]: {
              display: 'flex',
              justifyContent: 'center',
            },
          }}
          variant="body1"
          noWrap
        >
          <b>AUTHOR</b>
        </Typography>
      </Grid2>
      {showOrganizationName && (
        <Grid2 size={{ md: 2, lg: 1.5 }} sx={{ display: { xs: 'none', md: 'block' } }}>
          <Typography>
            <b>ORGANIZATION</b>
          </Typography>
        </Grid2>
      )}
      {showWorkspaceName && (
        <Grid2 size={{ lg: 1.5 }} sx={{ display: { xs: 'none', lg: 'block' } }}>
          <Typography>
            <b>WORKSPACE</b>
          </Typography>
        </Grid2>
      )}

      <Grid2 size={{ md: 1.5, lg: 1 }} sx={{ display: { xs: 'none', md: 'block' } }}>
        <Typography variant="body1">
          <b>VISIBILITY</b>
        </Typography>
      </Grid2>
      {/* <Grid2
        size={{ xs: 3, md: 1, xl: 2 }}
        sx={{
          display: 'flex',
          justifyContent: 'center',
          alignItems: 'start',
        }}
      >
        <Typography variant="body1" noWrap>
          <b>Actions</b>
        </Typography>
      </Grid2> */}
    </Grid2>
  );
};

export const ImportButton = ({ workspaceId, disabled = false, refetch, permissionKey }) => {
  const [importModal, setImportModal] = useState(false);
  const handleImportModalOpen = () => {
    setImportModal(true);
  };
  const [assignDesignToWorkspace] = useAssignDesignToWorkspaceMutation();
  const handleImportModalClose = () => {
    setImportModal(false);
  };
  const [importDesign] = useImportDesignMutation();
  const { notify } = useNotification();
  const theme = useTheme();
  async function handleImportDesign(data) {
    updateProgress({ showProgress: true });
    const { name } = data;

    const importRequest = await buildImportDesignRequestBody(data);
    if ('errorMessage' in importRequest) {
      updateProgress({ showProgress: false });
      notify({
        message: importRequest.errorMessage,
        event_type: EVENT_TYPES.ERROR,
      });
      return;
    }

    return importDesign({
      body: importRequest.requestBody,
    })
      .unwrap()
      .then(async (data) => {
        updateProgress({ showProgress: false });
        notify({
          message: `"${name}" design uploaded`,
          event_type: EVENT_TYPES.SUCCESS,
        });
        if (workspaceId) {
          const designId = data?.[0]?.id;
          let assignErrorReason;
          if (!designId) {
            assignErrorReason = 'The server did not return the design ID';
          } else {
            try {
              await assignDesignToWorkspace({
                workspaceId: workspaceId,
                designId,
              }).unwrap();
            } catch (error) {
              assignErrorReason = formatApiError(
                error,
                `Request failed with status ${error?.status ?? 'unknown'}`,
              ).message;
            }
          }
          if (assignErrorReason) {
            notify({
              message: `"${name}" was imported but could not be added to the workspace\n\n${assignErrorReason}`,
              event_type: EVENT_TYPES.ERROR,
            });
          }
        }
        handleImportModalClose();
        if (refetch) {
          refetch();
        }
      })
      .catch(() => {
        updateProgress({ showProgress: false });
        notify({
          message: 'Error uploading design',
          event_type: EVENT_TYPES.ERROR,
        });
      });
  }
  return (
    <>
      {importModal && (
        <ImportDesignModal
          handleClose={handleImportModalClose}
          handleImportDesign={handleImportDesign}
        />
      )}
      <StyledResponsiveButton
        color="primary"
        variant="contained"
        onClick={handleImportModalOpen}
        disabled={disabled}
        permissionKey={permissionKey}
        sx={{
          minWidth: 'fit-content',
          padding: '0.85rem !important',
          width: '100%',
        }}
        startIcon={<FileUploadIcon fill={theme.palette.common.white} />}
      >
        <Box sx={{ display: { xs: 'none', sm: 'block' } }}>Import</Box>
      </StyledResponsiveButton>
    </>
  );
};

export const AssignDesignViewButton = ({ type, handleAssign, disabled }) => {
  return (
    <Button
      disabled={disabled}
      color="primary"
      variant="contained"
      onClick={handleAssign}
      sx={{
        minWidth: 'fit-content',
        padding: '0.85rem',
      }}
      startIcon={<SettingsIcon />}
      permissionKey={
        type === RESOURCE_TYPE.DESIGN
          ? Keys.WorkspaceManagementAssignDesignsToWorkspaces
          : Keys.KanvasAssignViewsToWorkspace
      }
    >
      {type === RESOURCE_TYPE.DESIGN ? 'Manage Designs' : 'Manage Views'}
    </Button>
  );
};

export const MultiContentSelectToolbar = ({
  type,
  handleContentMove,
  handleDownload,
  handleViewDownload,
  handleDelete,
  handleShare,
  refetch,
}) => {
  const theme = useTheme();
  const { multiSelectedContent, setMultiSelectedContent } = useContext(WorkspaceModalContext);
  return (
    <>
      {multiSelectedContent.length > 0 && (
        <Box
          sx={{
            width: '100%',
            backgroundColor: theme.palette.background.default,
            height: '4rem',
            borderRadius: '0.5rem',
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            paddingInline: '1rem',
          }}
        >
          <Box sx={{ display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
            <IconButton aria-label="Clear selection" onClick={() => setMultiSelectedContent([])}>
              <CloseIcon />
            </IconButton>
            <Typography>
              {multiSelectedContent.length} {type} selected
            </Typography>
          </Box>
          <Box style={{ display: 'flex', gap: '0.5rem' }}>
            {handleContentMove && (
              <StyledResponsiveButton
                variant="contained"
                startIcon={<MoveFileIcon style={iconMedium} fill={theme.palette.common.white} />}
                onClick={() => {
                  handleContentMove(true);
                }}
                disabled={!multiSelectedContent.length}
                permissionKey={
                  type === RESOURCE_TYPE.DESIGN
                    ? Keys.WorkspaceManagementAssignDesignsToWorkspaces
                    : undefined
                }
              >
                <Box sx={{ display: { xs: 'none', sm: 'block' } }}>Move</Box>
              </StyledResponsiveButton>
            )}
            <StyledResponsiveButton
              variant="contained"
              startIcon={<ExportIcon style={iconMedium} fill={theme.palette.common.white} />}
              onClick={() => {
                type === RESOURCE_TYPE.DESIGN
                  ? handleDownload(multiSelectedContent)
                  : handleViewDownload(multiSelectedContent);
                setMultiSelectedContent([]);
              }}
              disabled={!multiSelectedContent.length}
              permissionKey={
                type === RESOURCE_TYPE.DESIGN ? Keys.CatalogManagementDownloadADesign : undefined
              }
            >
              <Box sx={{ display: { xs: 'none', sm: 'block' } }}>Download</Box>
            </StyledResponsiveButton>{' '}
            {handleShare && (
              <StyledResponsiveButton
                variant="contained"
                startIcon={<ShareIcon style={iconMedium} fill={theme.palette.common.white} />}
                onClick={() => {
                  handleShare(multiSelectedContent);
                  setMultiSelectedContent([]);
                }}
                disabled={!multiSelectedContent.length}
                permissionKey={
                  type === RESOURCE_TYPE.DESIGN ? Keys.CatalogManagementShareDesign : undefined
                }
              >
                <Box sx={{ display: { xs: 'none', sm: 'block' } }}>Share</Box>
              </StyledResponsiveButton>
            )}
            <StyledResponsiveButton
              color="error"
              variant="contained"
              onClick={() => {
                handleDelete(
                  multiSelectedContent,
                  type === RESOURCE_TYPE.DESIGN ? RESOURCE_TYPE.DESIGN : RESOURCE_TYPE.VIEW,
                  refetch,
                );
                setMultiSelectedContent([]);
              }}
              permissionKey={
                type === RESOURCE_TYPE.DESIGN ? Keys.CatalogManagementDeleteADesign : undefined
              }
              sx={{
                backgroundColor: `${theme.palette.error.dark} !important`,
              }}
              startIcon={<DeleteIcon style={iconMedium} fill={theme.palette.common.white} />}
            >
              <Box sx={{ display: { xs: 'none', sm: 'block' } }}>Delete</Box>
            </StyledResponsiveButton>
          </Box>
        </Box>
      )}
    </>
  );
};
