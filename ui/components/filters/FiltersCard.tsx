import React, { useState } from 'react';
import type { Theme } from '@sistent/sistent';
import {
  Divider,
  Grid2,
  IconButton,
  Typography,
  Tooltip,
  Link,
  Avatar,
  useTheme,
  InfoOutlinedIcon,
  FullScreenIcon,
  FullScreenExitIcon,
} from '@sistent/sistent';
import { Delete as DeleteIcon, Save } from '@/assets/icons';
import Moment from 'react-moment';
import FlipCard from '../general/FlipCard';
import { UnControlled as CodeMirror } from '../general/CodeMirror';
import {
  BottomContainer,
  CardBackGrid,
  CatalogCardButtons,
  UpdateDeleteButtons,
  YamlDialogTitleGrid,
  GridBtnText,
  GridCloneBtnText,
  CardHeaderRight,
  StyledCodeMirrorWrapper,
} from '../designs/patterns/Cards.styles';
import YAMLDialog from '../general/YamlDialog';
import CloneIcon from '../../public/static/img/CloneIcon';
import { Public as PublicIcon, GetApp as GetAppIcon, Public, Lock } from '@/assets/icons';
import TooltipButton from '../../utils/TooltipButton';
import { VISIBILITY } from '../../utils/Enum';
import { asObject } from '@/utils/objects';
import { useResourceOwner } from '@/utils/hooks/useResourceOwner';
import { MESHERY_CLOUD_PROD } from '../../constants/endpoints';
import { Keys } from '@meshery/schemas/permissions';

import { VisibilityChipMenu } from '@sistent/sistent';
import { VIEW_VISIBILITY } from '../shared/Modal/Information/InfoModal';
import { iconMedium } from 'css/icons.styles';
import { getFilterCatalogAction } from './filterConfig';

const INITIAL_GRID_SIZE = { xl: 4, md: 6, xs: 12 };

type FilterDescription = Record<string, string>;

type FiltersCardProps = {
  name: string;
  updatedAt?: string;
  createdAt?: string;
  filterResource: string;
  handleClone: (_ev: React.MouseEvent) => void;
  handleDownload: (_ev: React.MouseEvent) => void;
  deleteHandler: () => void;
  setYaml: (_value: string) => void;
  description?: FilterDescription;
  visibility: string;
  handlePublishModal: (_ev: React.MouseEvent) => void;
  handleUnpublishModal: (_ev: React.MouseEvent) => void;
  updateHandler: () => void;
  canPublishFilter?: boolean;
  handleInfoModal: (_ev: React.MouseEvent) => void;
  ownerId?: string;
};

function FiltersCard_({
  name,
  updatedAt,
  createdAt,
  filterResource,
  handleClone,
  handleDownload,
  deleteHandler,
  setYaml,
  description = {},
  visibility,
  handlePublishModal,
  handleUnpublishModal,
  updateHandler,
  canPublishFilter = false,
  handleInfoModal,
  ownerId,
}: FiltersCardProps) {
  const genericClickHandler = (ev: React.MouseEvent, fn: (_event: React.MouseEvent) => void) => {
    ev.stopPropagation();
    fn(ev);
  };
  const [gridProps, setGridProps] = useState(INITIAL_GRID_SIZE);
  const [fullScreen, setFullScreen] = useState(false);
  const [showCode, setShowCode] = useState(false);

  const { owner, hasCloudProfile } = useResourceOwner(ownerId);

  const toggleFullScreen = () => {
    setFullScreen(!fullScreen);
  };

  const safeDescription = asObject<FilterDescription>(description);
  const catalogContentKeys = Object.keys(safeDescription);
  const catalogContentValues = Object.values(safeDescription);
  const theme = useTheme<Theme>();
  const catalogAction = getFilterCatalogAction({ canPublishFilter, visibility });

  return (
    <>
      {fullScreen && (
        <YAMLDialog
          fullScreen={fullScreen}
          name={name}
          toggleFullScreen={toggleFullScreen}
          onClose={toggleFullScreen}
          config_file={filterResource}
          setYaml={setYaml}
          deleteHandler={deleteHandler}
          updateHandler={updateHandler}
          type={'filter'}
          updatePermissionKey={Keys.CatalogManagementEditWasmFilter}
          deletePermissionKey={Keys.CatalogManagementDeleteWasmFilter}
        />
      )}
      <FlipCard
        onClick={() => {
          console.log(gridProps);
          setGridProps(INITIAL_GRID_SIZE);
        }}
        duration={600}
        onShow={() =>
          setTimeout(() => setShowCode((currentCodeVisibilty) => !currentCodeVisibilty), 500)
        }
      >
        {/* FRONT PART */}
        <div
          data-testid="filter-card-front"
          style={{
            display: 'flex',
            flexDirection: 'column',
            height: '100%',
            justifyContent: 'space-between',
          }}
        >
          <div>
            <div style={{ display: 'flex', justifyContent: 'space-between' }}>
              <Typography variant="h6" component="div">
                {name}
              </Typography>
              <div>
                <VisibilityChipMenu
                  value={visibility}
                  onChange={() => {}}
                  enabled={false}
                  options={[
                    [VIEW_VISIBILITY.PUBLIC, Public],
                    [VIEW_VISIBILITY.PRIVATE, Lock],
                  ]}
                />
              </div>{' '}
            </div>
            <div style={{ marginRight: '0.5rem' }}>
              <div>
                {updatedAt ? (
                  <Typography variant="caption" style={{ fontStyle: 'italic' }}>
                    Modified On: <Moment format="LLL">{updatedAt}</Moment>
                  </Typography>
                ) : null}
              </div>
            </div>
          </div>
          <BottomContainer>
            <CatalogCardButtons>
              {catalogAction === 'publish' && (
                <TooltipButton
                  variant="outlined"
                  title="Publish"
                  style={{
                    padding: '6px 9px',
                    borderRadius: '8px',
                  }}
                  onClick={(ev) => genericClickHandler(ev, handlePublishModal)}
                  permissionKey={Keys.CatalogManagementPublishWasmFilter}
                >
                  <PublicIcon style={iconMedium} />
                  <> Publish </>
                </TooltipButton>
              )}
              {catalogAction === 'unpublish' && (
                <TooltipButton
                  variant="outlined"
                  title="Unpublish"
                  style={{
                    padding: '6px 9px',
                    borderRadius: '8px',
                  }}
                  onClick={(ev) => genericClickHandler(ev, handleUnpublishModal)}
                  permissionKey={Keys.CatalogManagementUnpublishWasmFilter}
                >
                  <PublicIcon style={iconMedium} />
                  <GridBtnText> Unpublish </GridBtnText>
                </TooltipButton>
              )}
              <TooltipButton
                title="Download"
                variant="contained"
                color="primary"
                onClick={handleDownload}
                style={{
                  padding: '6px 9px',
                  borderRadius: '8px',
                }}
                permissionKey={Keys.CatalogManagementDownloadAWasmFilter}
              >
                <GetAppIcon fill={theme.palette.background.constant.white} style={iconMedium} />
                <GridBtnText>Download</GridBtnText>
              </TooltipButton>

              {visibility === VISIBILITY.PUBLISHED ? (
                <TooltipButton
                  title="Clone"
                  variant="contained"
                  color="primary"
                  style={{
                    padding: '6px 9px',
                    borderRadius: '8px',
                  }}
                  onClick={(ev) => genericClickHandler(ev, handleClone)}
                  permissionKey={Keys.CatalogManagementCloneWasmFilter}
                >
                  <CloneIcon fill={theme.palette.background.constant.white} style={iconMedium} />
                  <GridCloneBtnText>Clone</GridCloneBtnText>
                </TooltipButton>
              ) : null}
              <TooltipButton
                title="Filter Information"
                variant="contained"
                color="primary"
                onClick={(ev) => genericClickHandler(ev, handleInfoModal)}
                style={{
                  padding: '6px 9px',
                  borderRadius: '8px',
                }}
                permissionKey={Keys.CatalogManagementDetailsOfWasmFilter}
              >
                <InfoOutlinedIcon
                  fill={theme.palette.background.constant.white}
                  style={iconMedium}
                />
                <GridBtnText> Info </GridBtnText>
              </TooltipButton>
            </CatalogCardButtons>
          </BottomContainer>
        </div>

        {/* BACK PART */}
        <>
          <CardBackGrid container spacing={1} alignContent="space-between" alignItems="center">
            <YamlDialogTitleGrid item xs={12}>
              <Typography variant="h6">{name}</Typography>
              <CardHeaderRight>
                {hasCloudProfile ? (
                  <Link
                    href={`${MESHERY_CLOUD_PROD}/user/${ownerId}`}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    <Avatar alt="profile-avatar" src={owner?.avatarUrl} />
                  </Link>
                ) : (
                  <Avatar alt="profile-avatar" src={owner?.avatarUrl} />
                )}
                <Tooltip
                  title={fullScreen ? 'Exit Fullscreen' : 'Enter Fullscreen'}
                  arrow
                  interactive
                  placement="top"
                >
                  <IconButton
                    aria-label={fullScreen ? 'Exit Fullscreen' : 'Enter Fullscreen'}
                    onClick={(ev) =>
                      genericClickHandler(ev, () => {
                        {
                          toggleFullScreen();
                        }
                      })
                    }
                  >
                    {fullScreen ? <FullScreenExitIcon /> : <FullScreenIcon />}
                  </IconButton>
                </Tooltip>
              </CardHeaderRight>
            </YamlDialogTitleGrid>
            <Grid2 size={{ xs: 12 }} onClick={(ev) => genericClickHandler(ev, () => {})}>
              <Divider variant="fullWidth" light />

              {catalogContentKeys.length === 0 ? (
                <StyledCodeMirrorWrapper fullScreen={fullScreen}>
                  <CodeMirror
                    value={showCode && filterResource}
                    options={{
                      theme: 'material',
                      lineNumbers: true,
                      lineWrapping: true,
                      gutters: ['CodeMirror-lint-markers'],
                      // @ts-ignore
                      lint: true,
                      mode: 'text/x-yaml',
                    }}
                    onChange={(_, data, val) => setYaml(val)}
                  />
                </StyledCodeMirrorWrapper>
              ) : (
                catalogContentKeys.map((title, index) => (
                  <>
                    <Typography variant="h6">{title}</Typography>
                    <Typography variant="body2">{catalogContentValues[index]}</Typography>
                  </>
                ))
              )}
            </Grid2>

            <Grid2 size={{ xs: 8 }}>
              <div style={{ marginRight: '0.5rem' }}>
                <div>
                  {createdAt ? (
                    <Typography variant="caption" style={{ fontStyle: 'italic' }}>
                      Created at: <Moment format="LLL">{createdAt}</Moment>
                    </Typography>
                  ) : null}
                </div>
              </div>
            </Grid2>

            <Grid2 size={{ xs: 12 }}>
              <UpdateDeleteButtons>
                {/* Save button */}
                <Tooltip title="Save" arrow interactive placement="bottom">
                  <IconButton
                    aria-label={name ? `Save ${name}` : 'Save'}
                    permissionKey={Keys.CatalogManagementEditWasmFilter}
                    onClick={(ev) => genericClickHandler(ev, updateHandler)}
                  >
                    <Save fill={theme.palette.icon.default} />
                  </IconButton>
                </Tooltip>

                {/* Delete Button */}
                <Tooltip title="Delete" arrow interactive placement="bottom">
                  <IconButton
                    aria-label={name ? `Delete ${name}` : 'Delete'}
                    permissionKey={Keys.CatalogManagementDeleteWasmFilter}
                    onClick={(ev) => genericClickHandler(ev, deleteHandler)}
                  >
                    <DeleteIcon fill={theme.palette.icon.default} />
                  </IconButton>
                </Tooltip>
              </UpdateDeleteButtons>
            </Grid2>
          </CardBackGrid>
        </>
      </FlipCard>
    </>
  );
}

export const FiltersCard = (props) => {
  return <FiltersCard_ {...props} />;
};

export default FiltersCard;
