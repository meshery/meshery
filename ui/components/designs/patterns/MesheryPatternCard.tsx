import React, { useState } from 'react';
import {
  Avatar,
  AccountTreeIcon,
  Divider,
  Grid2,
  IconButton,
  Typography,
  Link,
  useTheme,
  InfoOutlinedIcon,
  crimson,
  FullScreenIcon,
  FullScreenExitIcon,
  useHasPermission,
} from '@sistent/sistent';
import { CustomTooltip, VisibilityChipMenu } from '@sistent/sistent';
import {
  Delete as DeleteIcon,
  Save,
  GetApp as GetAppIcon,
  DoneAll as DoneAllIcon,
} from '@/assets/icons';
import Moment from 'react-moment';
import FlipCard from '../../general/FlipCard';
import { UnControlled as CodeMirror } from '../../general/CodeMirror';
import UndeployIcon from '../../../public/static/img/UndeployIcon';
import {
  BottomContainer,
  CatalogCardButtons,
  UpdateDeleteButtons,
  CardBackGrid,
  CardHeaderRight,
  GridBtnText,
  GridCloneBtnText,
  StyledCodeMirrorWrapper,
} from './Cards.styles';
import YAMLDialog from '../../general/YamlDialog';
import { Public as PublicIcon, Edit, Lock, Public } from '@/assets/icons';
import TooltipButton from '@/utils/TooltipButton';
import CloneIcon from '../../../public/static/img/CloneIcon';
import { useRouter } from 'next/router';
import { MESHERY_CLOUD_PROD } from '../../../constants/endpoints';
import { useResourceOwner } from '@/utils/hooks/useResourceOwner';
import { Keys } from '@meshery/schemas/permissions';
import { canEditDesign } from './design-permissions';
import ActionButton from './ActionButton';
import DryRunIcon from '@/assets/icons/DryRunIcon';
import CheckIcon from '@/assets/icons/CheckIcon';
import { VISIBILITY } from '@/utils/Enum';
import { asObject } from '@/utils/objects';
import PatternIcon from '@/assets/icons/Pattern';
import { iconLarge, iconMedium } from 'css/icons.styles';
import { VIEW_VISIBILITY } from '../../shared/Modal/Information/InfoModal';
import type { MesheryPatternCardProps, PatternDescription } from '../../../types/patterns';

function MesheryPatternCard_({
  id,
  name,
  updatedAt,
  createdAt,
  patternFile,
  draft = null,
  handleVerify,
  handleDryRun,
  handleUnpublishModal,
  handleDeploy,
  handleUnDeploy,
  handleDownload,
  updateHandler,
  deleteHandler,
  handleClone,
  setSelectedPatterns,
  setYaml,
  description = {},
  visibility,
  user,
  pattern,
  handleInfoModal,
  handleEvaluate,
  hideVisibility = false,
  isReadOnly = false,
}: MesheryPatternCardProps) {
  const router = useRouter();

  const genericClickHandler = (ev: React.MouseEvent, fn?: (ev: React.MouseEvent) => void) => {
    ev.stopPropagation();
    fn?.(ev);
  };
  const [fullScreen, setFullScreen] = useState(false);
  const [showCode, setShowCode] = useState(false);
  const fullscreenLabel = fullScreen ? 'Exit Fullscreen' : 'Enter Fullscreen';

  const toggleFullScreen = () => {
    setFullScreen(!fullScreen);
  };

  const { owner, hasCloudProfile } = useResourceOwner(pattern.userId, pattern.user);
  const safeDescription = asObject<PatternDescription>(description);
  const catalogContentKeys = Object.keys(safeDescription);
  const catalogContentValues = Object.values(safeDescription);
  const theme = useTheme();

  const editInConfigurator = () => {
    router.push('/configuration/designs/configurator?design_id=' + id);
  };
  const hasEditPermission = useHasPermission(Keys.CatalogManagementEditDesign);
  const userCanEdit = canEditDesign(user, pattern, hasEditPermission);

  const formatPatternFile = (file?: string): string => {
    if (!file) {
      return '';
    }
    try {
      const jsonData = JSON.parse(file);
      return JSON.stringify(jsonData, null, 1);
    } catch {
      return file;
    }
  };

  // A draft is shown as typed; reformatting it would move the cursor.
  const editorContent = draft ?? formatPatternFile(patternFile);
  return (
    <div data-testid="meshery-pattern-card-item" style={{ height: '100%' }}>
      {fullScreen && (
        <YAMLDialog
          fullScreen={fullScreen}
          name={name}
          toggleFullScreen={toggleFullScreen}
          onClose={toggleFullScreen}
          config_file={editorContent}
          setYaml={setYaml}
          updateHandler={updateHandler}
          deleteHandler={deleteHandler}
          type={'pattern'}
          isReadOnly={isReadOnly}
          updatePermissionKey={Keys.CatalogManagementEditDesign}
          deletePermissionKey={Keys.CatalogManagementDeleteADesign}
        />
      )}
      <FlipCard
        duration={600}
        onShow={() =>
          setTimeout(() => setShowCode((currentCodeVisibilty) => !currentCodeVisibilty), 500)
        }
        data-testid="pattern-flip-card"
      >
        {/* FRONT PART */}
        <div
          data-testid="pattern-card-front"
          style={{
            display: 'flex',
            flexDirection: 'column',
            height: '100%',
            justifyContent: 'space-between',
          }}
        >
          <div>
            <div
              style={{ height: 'max', display: 'flex', justifyContent: 'space-between' }}
              data-testid="pattern-card-header"
            >
              <Typography
                style={{
                  whiteSpace: 'nowrap',
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                  width: '100%',
                }}
                variant="h6"
                component="div"
                data-testid="pattern-card-name"
              >
                {name}
              </Typography>
              {hideVisibility ? (
                <PatternIcon {...iconLarge} color={true} data-testid="pattern-icon" />
              ) : (
                <div data-testid="visibility-chip-menu">
                  <VisibilityChipMenu
                    value={visibility}
                    onChange={() => {}}
                    enabled={false}
                    options={[
                      [VIEW_VISIBILITY.PUBLIC, Public],
                      [VIEW_VISIBILITY.PRIVATE, Lock],
                    ]}
                  />
                </div>
              )}
            </div>
            <div style={{ marginRight: '0.5rem' }}>
              <div>
                {updatedAt ? (
                  <Typography
                    variant="caption"
                    style={{
                      fontStyle: 'italic',
                      color: theme.palette.text.secondary,
                    }}
                    data-testid="pattern-card-modified-on"
                  >
                    Modified On: <Moment format="LLL">{updatedAt}</Moment>
                  </Typography>
                ) : null}
              </div>
            </div>
          </div>
          <BottomContainer data-testid="pattern-card-actions">
            <CatalogCardButtons>
              {visibility === VISIBILITY.PUBLISHED && (
                <TooltipButton
                  variant="outlined"
                  title="Unpublish"
                  style={{
                    padding: '6px 9px',
                    borderRadius: '8px',
                  }}
                  onClick={(ev: React.MouseEvent) => genericClickHandler(ev, handleUnpublishModal)}
                  permissionKey={Keys.CatalogManagementUnpublishDesign}
                  data-testid="pattern-btn-unpublish"
                >
                  <PublicIcon fill={crimson[40]} style={iconMedium} />
                  <GridBtnText> Unpublish </GridBtnText>
                </TooltipButton>
              )}
              <ActionButton
                defaultActionClick={(e: React.MouseEvent) => genericClickHandler(e, handleVerify)}
                permissionKey={Keys.CatalogManagementValidateDesign}
                options={[
                  {
                    label: 'Validate',
                    icon: <CheckIcon style={iconMedium} />,
                    onClick: (e: React.MouseEvent) => genericClickHandler(e, handleVerify),
                    permissionKey: Keys.CatalogManagementValidateDesign,
                    'data-testid': 'pattern-btn-validate',
                  },
                  {
                    label: 'Dry Run',
                    icon: <DryRunIcon style={iconMedium} />,
                    onClick: (e: React.MouseEvent) => genericClickHandler(e, handleDryRun),
                    permissionKey: Keys.CatalogManagementValidateDesign,
                    'data-testid': 'pattern-btn-dryrun',
                  },
                  {
                    label: 'Deploy',
                    icon: <DoneAllIcon fill="currentColor" style={iconMedium} />,
                    onClick: (e: React.MouseEvent) => genericClickHandler(e, handleDeploy),
                    permissionKey: Keys.CatalogManagementDeployDesign,
                    'data-testid': 'pattern-btn-deploy',
                  },
                  {
                    label: 'Undeploy',
                    icon: <UndeployIcon fill={crimson[40]} style={iconMedium} />,
                    onClick: (e: React.MouseEvent) => genericClickHandler(e, handleUnDeploy),
                    permissionKey: Keys.CatalogManagementUndeployDesign,
                    'data-testid': 'pattern-btn-undeploy',
                  },
                  {
                    label: 'Evaluate',
                    icon: <AccountTreeIcon fill={'currentColor'} style={iconMedium} />,
                    onClick: (e: React.MouseEvent) => genericClickHandler(e, handleEvaluate),
                    permissionKey: Keys.CatalogManagementEvaluateRelationships,
                    'data-testid': 'pattern-btn-evaluate',
                  },
                  ...(isReadOnly
                    ? []
                    : [
                        {
                          label: 'Delete',
                          icon: <DeleteIcon fill={crimson[40]} style={iconMedium} />,
                          onClick: (e: React.MouseEvent) => genericClickHandler(e, deleteHandler),
                          permissionKey: Keys.CatalogManagementDeleteADesign,
                          'data-testid': 'pattern-btn-action-delete',
                        },
                      ]),
                ]}
                data-testid="pattern-btn-action-dropdown"
              />
              <TooltipButton
                title="Download"
                variant="contained"
                color="primary"
                onClick={handleDownload}
                style={{
                  padding: '6px 9px',
                  borderRadius: '8px',
                }}
                data-testid="pattern-btn-download"
              >
                <GetAppIcon
                  fill={theme.palette.background?.constant?.white || ''}
                  data-cy="download-button"
                />
                <GridBtnText> Download </GridBtnText>
              </TooltipButton>
              {visibility === VISIBILITY.PRIVATE && userCanEdit ? (
                <TooltipButton
                  title="Design"
                  variant="contained"
                  color="primary"
                  onClick={(ev: React.MouseEvent) => genericClickHandler(ev, setSelectedPatterns)}
                  style={{
                    padding: '6px 9px',
                    borderRadius: '8px',
                  }}
                  permissionKey={Keys.CatalogManagementEditDesign}
                  data-testid="pattern-btn-design"
                >
                  <img
                    src="/static/img/designs/pattern_trans.svg"
                    style={{ borderRadius: '50%', ...iconMedium }}
                    // imgProps={{ height: '16px', width: '16px' }}
                  />
                  <GridBtnText> Design </GridBtnText>
                </TooltipButton>
              ) : (
                <TooltipButton
                  title="Clone"
                  variant="contained"
                  color="primary"
                  onClick={(ev: React.MouseEvent) => genericClickHandler(ev, handleClone)}
                  style={{
                    padding: '6px 9px',
                    borderRadius: '8px',
                  }}
                  permissionKey={Keys.CatalogManagementCloneDesign}
                  data-testid="pattern-btn-clone"
                >
                  <CloneIcon fill={theme.palette.background?.constant?.white} style={iconMedium} />
                  <GridCloneBtnText> Clone </GridCloneBtnText>
                </TooltipButton>
              )}

              {userCanEdit && (
                <TooltipButton
                  title="Edit In Configurator"
                  variant="contained"
                  color="primary"
                  onClick={(ev: React.MouseEvent) => genericClickHandler(ev, editInConfigurator)}
                  permissionKey={Keys.CatalogManagementEditDesign}
                  style={{ padding: '6px 9px', borderRadius: '8px' }}
                  data-testid="pattern-btn-edit"
                >
                  <Edit
                    style={{ fill: theme.palette.background?.constant?.white, ...iconMedium }}
                  />
                  <GridCloneBtnText> Edit </GridCloneBtnText>
                </TooltipButton>
              )}
              <TooltipButton
                title="Pattern Information"
                variant="contained"
                color="primary"
                onClick={(ev: React.MouseEvent) => genericClickHandler(ev, handleInfoModal)}
                style={{
                  padding: '6px 9px',
                  borderRadius: '8px',
                }}
                permissionKey={Keys.CatalogManagementDetailsOfDesign}
                data-testid="pattern-btn-info"
              >
                <InfoOutlinedIcon
                  style={{ fill: theme.palette.background?.constant?.white, ...iconMedium }}
                />
                <GridBtnText> Info </GridBtnText>
              </TooltipButton>
            </CatalogCardButtons>
          </BottomContainer>
        </div>

        {/* BACK PART */}
        <>
          <CardBackGrid
            container
            spacing={1}
            alignContent="space-between"
            alignItems="center"
            data-testid="pattern-card-back"
          >
            <Grid2
              size={{ xs: 12 }}
              sx={{
                display: 'grid',
                gridTemplateColumns: 'minmax(0, 1fr) auto',
                alignItems: 'center',
                gap: 1,
              }}
            >
              <Typography
                variant="h6"
                noWrap
                title={name}
                sx={{ minWidth: 0 }}
                data-testid="pattern-card-back-title"
              >
                {name}
              </Typography>
              <CardHeaderRight>
                {hasCloudProfile ? (
                  <Link
                    href={`${MESHERY_CLOUD_PROD}/user/${pattern?.userId}`}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    <Avatar alt="profile-avatar" src={owner?.avatarUrl} />
                  </Link>
                ) : (
                  <Avatar alt="profile-avatar" src={owner?.avatarUrl} />
                )}
                <CustomTooltip title={fullscreenLabel} arrow interactive placement="top">
                  <IconButton
                    aria-label={fullscreenLabel}
                    onClick={(ev: React.MouseEvent) => genericClickHandler(ev, toggleFullScreen)}
                  >
                    {fullScreen ? (
                      <FullScreenExitIcon fill="currentColor" />
                    ) : (
                      <FullScreenIcon fill="currentColor" />
                    )}
                  </IconButton>
                </CustomTooltip>
              </CardHeaderRight>
            </Grid2>
            <Grid2
              size={{ xs: 12 }}
              onClick={(ev: React.MouseEvent) => genericClickHandler(ev, () => {})}
            >
              <Divider variant="fullWidth" light />
              {catalogContentKeys.length === 0 ? (
                <StyledCodeMirrorWrapper style={{ contain: 'inline-size' }}>
                  <CodeMirror
                    height="300px"
                    value={showCode && editorContent}
                    options={{
                      theme: 'material',
                      lineNumbers: true,
                      lineWrapping: false,
                      gutters: ['CodeMirror-lint-markers'],
                      // @ts-ignore
                      lint: true,
                      mode: 'text/x-yaml',
                      readOnly: isReadOnly,
                    }}
                    onChange={(_: unknown, _data: unknown, val: string) => setYaml(val)}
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
                    <Typography
                      variant="caption"
                      style={{
                        fontStyle: 'italic',
                        color: theme.palette.text.secondary,
                      }}
                      data-testid="pattern-card-created-at"
                    >
                      Created at: <Moment format="LLL">{createdAt}</Moment>
                    </Typography>
                  ) : null}
                </div>
              </div>
            </Grid2>
            <Grid2 size={{ xs: 12 }}>
              {isReadOnly ? null : (
                <UpdateDeleteButtons data-testid="pattern-card-save-delete-buttons">
                  {/* Save button */}
                  <CustomTooltip title="Save" arrow interactive placement="bottom">
                    <IconButton
                      permissionKey={Keys.CatalogManagementEditDesign}
                      onClick={(ev: React.MouseEvent) => genericClickHandler(ev, updateHandler)}
                      data-testid="pattern-btn-save"
                    >
                      <Save fill={theme.palette.icon.default} />
                    </IconButton>
                  </CustomTooltip>

                  {/* Delete Button */}
                  <CustomTooltip title="Delete" arrow interactive placement="bottom">
                    <IconButton
                      permissionKey={Keys.CatalogManagementDeleteADesign}
                      onClick={(ev: React.MouseEvent) => genericClickHandler(ev, deleteHandler)}
                      data-testid="pattern-btn-delete"
                    >
                      <DeleteIcon fill={theme.palette.icon.default} />
                    </IconButton>
                  </CustomTooltip>
                </UpdateDeleteButtons>
              )}
            </Grid2>
          </CardBackGrid>
        </>
      </FlipCard>
    </div>
  );
}

export const MesheryPatternCard = (props: MesheryPatternCardProps) => {
  return <MesheryPatternCard_ {...props} />;
};

export default MesheryPatternCard;
