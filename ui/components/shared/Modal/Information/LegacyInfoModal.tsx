import ServiceMesheryIcon from '@/assets/icons/ServiceMesheryIcon';
import { usePublishPatternMutation, useUpdatePatternFileMutation } from '@/rtk-query/design';
import TooltipButton from '@/utils/TooltipButton';
import { formatApiError } from '@/utils/helpers/meshkitError';
import { filterEmptyFields } from '@/utils/objects';
import { Keys } from '@meshery/schemas/permissions';
import type Form from '@rjsf/core';
import {
  Avatar,
  Box,
  Button,
  CircularProgress,
  CustomTooltip,
  getFormatDate,
  Grid,
  IconButton,
  Link,
  Modal,
  ModalBody,
  ModalButtonPrimary,
  ModalButtonSecondary,
  ModalFooter,
  publishCatalogItemSchema,
  publishCatalogItemUiSchema,
  Skeleton,
  Typography,
  VisibilityChipMenu,
  useHasPermission,
  useTheme,
} from '@sistent/sistent';
import { Close, Lock, Public, InfoOutlinedIcon } from '@/assets/icons';
import * as yaml from 'js-yaml';
import _ from 'lodash';
import { useSnackbar } from 'notistack';
import React, { useEffect, useLayoutEffect, useMemo, useRef, useState, FC } from 'react';
import PatternIcon from '../../../../assets/icons/Pattern';
import { MESHERY_CLOUD_PROD } from '../../../../constants/endpoints';
import { iconMedium, iconSmall } from '../../../../css/icons.styles';
import { EVENT_TYPES } from '../../../../lib/event-types';
import { useResourceOwner } from '@/utils/hooks/useResourceOwner';
import { useNotification } from '../../../../utils/hooks/useNotification';
import { copyTextToClipboard } from '../../../../utils/clipboard';
import {
  getDesignVersion,
  getSharableCommonHostAndprotocolLink,
  modifyRJSFSchema,
} from '../../../../utils/utils';
import { ActionContainer, CopyLinkButton, CreatAtContainer, ResourceName } from './styles';
import ProviderStoreWrapper from '@/store/ProviderStoreWrapper';
import { updateProgress } from '@/store/slices/mesheryUi';
import { getMeshModels } from '@/api/meshmodel';
import { useSelector } from 'react-redux';
import RJSFWrapper from '@/components/meshery-mesh-interface/PatternService/RJSF_wrapper';
import CustomSelectWidget from '@/components/meshery-mesh-interface/PatternService/RJSFCustomComponents/CustomSelectWidget';

export const VIEW_VISIBILITY = {
  PUBLIC: 'public',
  PRIVATE: 'private',
};

interface InfoModalProps {
  infoModalOpen: boolean;
  handleInfoModalClose: () => void;
  resourceOwnerID: string;
  selectedResource: any;
  patternFetcher: any;
  isReadOnly?: boolean;
}

const InfoModal_: FC<InfoModalProps> = React.memo((props) => {
  const theme = useTheme();
  const {
    infoModalOpen,
    handleInfoModalClose,
    resourceOwnerID,
    selectedResource,
    patternFetcher,
    isReadOnly = false,
  } = props;

  const { user: currentUser } = useSelector((state) => state.ui);
  const formRef = useRef<Form>(null);
  const technologyEdited = useRef(false);
  const previousCompatibility = useRef<string[]>([]);
  const [isCatalogDataEqual, setIsCatalogDataEqual] = useState(true);
  const [dataIsUpdated, setDataIsUpdated] = useState(false);
  const [visibility, setVisibility] = useState(selectedResource?.visibility);
  const [saveFormLoading, setSaveFormLoading] = useState(false);
  const { notify } = useNotification();
  const canPublishDesign = useHasPermission(Keys.CatalogManagementPublishDesign);

  const [updatePattern] = useUpdatePatternFileMutation();
  const currentUserID = currentUser?.id;
  const isAdmin = Array.isArray(currentUser?.roleNames) && currentUser.roleNames.includes('admin');
  const { owner: resourceUserProfile, hasCloudProfile } = useResourceOwner(
    resourceOwnerID,
    selectedResource?.user,
  );
  const { enqueueSnackbar, closeSnackbar } = useSnackbar();
  const isOwner = currentUserID === resourceOwnerID;
  const [meshModels, setMeshModels] = useState<{ name: string; displayName: string }[]>([]);
  const catalogData = selectedResource?.catalogData;
  const savedCompatibility = catalogData?.compatibility;

  useEffect(() => {
    getMeshModels()
      .then((res) => setMeshModels(Array.isArray(res?.models) ? res.models : []))
      .catch((error) =>
        console.error(
          'Error while loading compatibility options',
          error instanceof Error ? error.message : 'Model registry request failed',
        ),
      );
  }, []);

  const technologyModels = useMemo(
    () =>
      _.uniqBy(
        meshModels.filter((model) => model.displayName),
        (model) => _.toLower(model.displayName),
      ),
    [meshModels],
  );
  const hasTechnologyChoices = technologyModels.length > 0;
  const initialCompatibility = useMemo(() => {
    if (!hasTechnologyChoices) return savedCompatibility ?? [];

    const savedNames = new Set((savedCompatibility ?? []).map(_.toLower));
    const savedLabels = new Set(
      meshModels
        .filter((model) => savedNames.has(_.toLower(model.name)))
        .map((model) => _.toLower(model.displayName)),
    );
    return technologyModels
      .filter((model) => savedLabels.has(_.toLower(model.displayName)))
      .map((model) => model.displayName);
  }, [hasTechnologyChoices, meshModels, savedCompatibility, technologyModels]);

  const catalogSchema = useMemo(() => {
    const choices = hasTechnologyChoices
      ? technologyModels.map((model) => model.displayName).sort()
      : _.uniq(initialCompatibility);
    return modifyRJSFSchema(
      { ...publishCatalogItemSchema, required: [] },
      'properties.compatibility.items',
      choices.length ? { type: 'string', enum: choices } : { type: 'string' },
    );
  }, [hasTechnologyChoices, initialCompatibility, technologyModels]);

  useLayoutEffect(() => {
    if (!hasTechnologyChoices || technologyEdited.current) return;

    const applyInitialCompatibility = () => {
      if (!formRef.current || technologyEdited.current) return false;
      previousCompatibility.current = initialCompatibility;
      formRef.current.setFieldValue('compatibility', initialCompatibility);
      return true;
    };

    if (applyInitialCompatibility()) return;

    const maxAttempts = 20;
    let attempts = 0;
    const timer = setInterval(() => {
      attempts += 1;
      if (applyInitialCompatibility() || technologyEdited.current || attempts >= maxAttempts) {
        clearInterval(timer);
      }
    }, 50);

    return () => clearInterval(timer);
  }, [hasTechnologyChoices, initialCompatibility]);

  const TechnologyWidget = useMemo(
    () =>
      function TechnologyWidget(props) {
        return (
          <CustomSelectWidget
            {...props}
            onChange={(value) => {
              technologyEdited.current = true;
              props.onChange(value);
            }}
          />
        );
      },
    [],
  );

  const uiSchema = {
    ...publishCatalogItemUiSchema,
    'ui:readonly': isReadOnly,
    compatibility: {
      ...publishCatalogItemUiSchema.compatibility,
      'ui:disabled': !hasTechnologyChoices,
      'ui:widget': TechnologyWidget,
    },
  };

  const handleCopy = async (event: React.MouseEvent<HTMLElement>) => {
    try {
      await copyTextToClipboard(
        getSharableCommonHostAndprotocolLink(selectedResource),
        event.currentTarget.parentElement ?? undefined,
      );
    } catch {
      notify({ message: 'Failed to copy link', event_type: EVENT_TYPES.ERROR });
      return;
    }
    enqueueSnackbar(`Link to "${selectedResource.name}" is copied to clipboard`, {
      variant: 'info',
      action: (key) => (
        <IconButton aria-label="Close" color="inherit" onClick={() => closeSnackbar(key)}>
          <Close style={iconMedium} />
        </IconButton>
      ),
    });
  };

  const [publishCatalog] = usePublishPatternMutation();

  const isCompatibilityChanged = (labels: string[] = []) =>
    hasTechnologyChoices &&
    (technologyEdited.current || _.xor(labels, initialCompatibility).length > 0);

  const getCompatibilityNames = (labels: string[] = []) => {
    if (!isCompatibilityChanged(labels)) return savedCompatibility ?? [];

    const selectedLabels = new Set(labels.map(_.toLower));
    const visibleLabels = new Set(technologyModels.map((model) => _.toLower(model.displayName)));
    const preservedLabels = new Set<string>();
    const preserved = (savedCompatibility ?? []).filter((name) => {
      const label = meshModels.find(
        (model) => model.displayName && _.toLower(model.name) === _.toLower(name),
      )?.displayName;
      const normalizedLabel = label ? _.toLower(label) : '';
      if (!normalizedLabel || !visibleLabels.has(normalizedLabel)) return true;
      if (selectedLabels.has(normalizedLabel)) {
        preservedLabels.add(normalizedLabel);
        return true;
      }
      return false;
    });
    const selected = technologyModels
      .filter((model) => {
        const normalizedLabel = _.toLower(model.displayName);
        return selectedLabels.has(normalizedLabel) && !preservedLabels.has(normalizedLabel);
      })
      .map((model) => model.name);
    return _.uniq([...preserved, ...selected]);
  };

  const handlePublish = (formData) => {
    const payload = {
      id: selectedResource?.id,
      catalogData: {
        ...formData,
        compatibility: getCompatibilityNames(formData?.compatibility),
        type: _.toLower(formData?.type),
      },
    };
    updateProgress({ showProgress: true });
    return publishCatalog({
      publishBody: JSON.stringify(payload),
    })
      .unwrap()
      .then(() => {
        updateProgress({ showProgress: false });
        setSaveFormLoading(false);
        if (isAdmin) {
          notify({
            message: `${selectedResource.name} Design Published`,
            event_type: EVENT_TYPES.SUCCESS,
          });
        } else {
          notify({
            message:
              'Design queued for publishing into Meshery Catalog. Maintainers notified for review',
            event_type: EVENT_TYPES.SUCCESS,
          });
        }
        handleInfoModalClose();
      })
      .catch(() => {
        updateProgress({ showProgress: false });
        setSaveFormLoading(false);
        notify({
          message: `Error while publishing ${selectedResource.name} Design`,
          event_type: EVENT_TYPES.ERROR,
        });
      });
  };

  const parseDesignFile = (action: 'saving' | 'publishing'): Record<string, unknown> | null => {
    try {
      const designFile = yaml.load(selectedResource.patternFile);
      if (!_.isPlainObject(designFile) || _.isEmpty(designFile)) {
        throw new Error('Design file must be a non-empty YAML object');
      }
      JSON.stringify(designFile);
      return designFile as Record<string, unknown>;
    } catch (error) {
      const detail = error instanceof Error ? error.message : 'Invalid YAML';
      notify({
        message: `Error while ${action} ${selectedResource.name} data: ${detail}`,
        event_type: EVENT_TYPES.ERROR,
      });
      console.error('Error while parsing pattern YAML', error);
      return null;
    }
  };

  const handleSubmit = () => {
    const form = formRef.current;
    if (!form) return;

    const designFile = parseDesignFile('saving');
    if (!designFile) return;

    const { formData } = form.state;
    setSaveFormLoading(true);

    const body = JSON.stringify({
      name: selectedResource.name,
      catalogData: {
        ...formData,
        compatibility: getCompatibilityNames(formData?.compatibility),
        type: formData?.type?.toLowerCase(),
      },
      designFile,
      id: selectedResource.id,
      visibility: visibility,
      expectedUpdatedAt: selectedResource.updatedAt,
    });

    updatePattern({ updateBody: body })
      .unwrap()
      .then(() => {
        setSaveFormLoading(false);
        notify({
          message: `${selectedResource.name} data saved`,
          event_type: EVENT_TYPES.SUCCESS,
        });
        patternFetcher && patternFetcher();
        handleInfoModalClose();
      })
      .catch((error) => {
        setSaveFormLoading(false);
        const isParsingError = error?.status === 'PARSING_ERROR';
        const { message } = isParsingError
          ? {
              message:
                typeof error.originalStatus === 'number'
                  ? `Invalid server response (HTTP ${error.originalStatus})`
                  : 'Invalid server response',
            }
          : formatApiError(error, 'Unknown error');

        notify({
          message: `Error while saving ${selectedResource.name} data: ${message}`,
          event_type: EVENT_TYPES.ERROR,
        });

        console.error('Error while saving pattern data', isParsingError ? message : error);
      });
  };
  const handleFormChange = (data) => {
    const labels = data.compatibility ?? [];
    if (hasTechnologyChoices && _.xor(labels, previousCompatibility.current).length > 0) {
      technologyEdited.current = true;
    }
    previousCompatibility.current = labels;
    setIsCatalogDataEqual(
      (catalogData?.patternCaveats ?? '') === (data.patternCaveats ?? '') &&
        (catalogData?.patternInfo ?? '') === (data.patternInfo ?? '') &&
        _.toLower(catalogData?.type) === _.toLower(data.type) &&
        !isCompatibilityChanged(data.compatibility),
    );
  };

  const initialCatalogData = useMemo(
    () =>
      filterEmptyFields({
        ...catalogData,
        type:
          publishCatalogItemSchema.properties?.type?.enum?.find(
            (option): option is string =>
              typeof option === 'string' && _.toLower(option) === _.toLower(catalogData?.type),
          ) ?? _.startCase(catalogData?.type),
        compatibility: initialCompatibility,
      }),
    [catalogData, initialCompatibility],
  );

  const shouldRenderSaveButton = () => {
    if (!isAdmin) {
      const isPrivate = selectedResource?.visibility === 'private';

      const renderByPermission = isPrivate ? true : isPublished ? false : isOwner;
      return renderByPermission;
    }
    return true;
  };

  const handlePublishController = () => {
    const form = formRef.current;
    if (!form) return;

    if (!parseDesignFile('publishing')) return;

    const effectiveCompatibility = getCompatibilityNames(form.state.formData?.compatibility);
    const hasEffectiveCompatibility = effectiveCompatibility.length > 0;
    const originalSchema = form.state.schema;
    const originalCompatibility = originalSchema?.properties?.compatibility;
    const required = publishCatalogItemSchema.required ?? [];

    form.state.schema = hasEffectiveCompatibility
      ? {
          ...originalSchema,
          required: required.filter((field: string) => field !== 'compatibility'),
          properties: {
            ...originalSchema.properties,
            compatibility: {
              ...originalCompatibility,
              minItems: 0,
            },
          },
        }
      : {
          ...originalSchema,
          required,
        };

    let isValid = false;
    try {
      isValid = form.validateForm();
    } finally {
      form.state.schema = originalSchema;
    }

    if (isValid) {
      setSaveFormLoading(true);
      handlePublish(form.state.formData);
    }
  };

  const isPublished = selectedResource?.visibility === 'published';
  const [imageError, setImageError] = useState(false);
  const version = getDesignVersion(selectedResource);
  const canChangeVisibility = !isPublished && isOwner;
  const [showModalFooterInfo, setModalFooterInfo] = useState(false);
  const handleError = () => {
    setImageError(true);
  };

  return (
    <div style={{ marginBottom: '1rem' }}>
      <Modal
        open={infoModalOpen}
        closeModal={handleInfoModalClose}
        title={selectedResource?.name}
        headerIcon={<PatternIcon style={{ ...iconSmall }} fill={theme.palette.common.white} />}
        maxWidth={false}
        sx={{
          '& .MuiDialog-container': {
            '& .MuiPaper-root': {
              width: '100%',
              maxWidth: '800px',
            },
          },
        }}
      >
        <ModalBody>
          <Grid container spacing={2}>
            <Grid>
              <Button
                variant="outlined"
                disabled
                sx={{
                  border: `0.1px solid ${theme.palette.divider}`,
                  width: '150px',
                  height: '150px',
                  display: 'flex',
                  justifyContent: 'center',
                  alignItems: 'center',
                }}
              >
                {selectedResource?.catalogData?.imageURL && !imageError ? (
                  <img
                    src={selectedResource.catalogData.imageURL[0]}
                    width="140"
                    alt={selectedResource?.name}
                    onError={handleError}
                  />
                ) : (
                  <ServiceMesheryIcon
                    style={{
                      boxShadow: theme.shadows[8],
                      borderRadius: '20px',
                    }}
                    width={100}
                    height={100}
                  />
                )}
              </Button>
              <ResourceName variant="subtitle1">{selectedResource?.name}</ResourceName>
              <Grid size={12} style={{ marginTop: '1rem' }}>
                <Typography style={{ whiteSpace: 'nowrap' }} gutterBottom variant="subtitle1">
                  <CreatAtContainer isBold={true}>Created</CreatAtContainer>
                  <CreatAtContainer isBold={false}>
                    {getFormatDate(selectedResource?.createdAt)}
                  </CreatAtContainer>
                </Typography>
              </Grid>
              <Grid size={12}>
                <Typography style={{ whiteSpace: 'nowrap' }} gutterBottom variant="subtitle1">
                  <CreatAtContainer isBold={true}>Updated</CreatAtContainer>
                  <CreatAtContainer idBold={false}>
                    {getFormatDate(selectedResource?.updatedAt)}
                  </CreatAtContainer>
                </Typography>
              </Grid>
              {version === '' ? null : (
                <Grid size={12}>
                  <Typography style={{ whiteSpace: 'nowrap' }} gutterBottom variant="subtitle1">
                    <CreatAtContainer isBold={true}>Version</CreatAtContainer>
                    <CreatAtContainer isBold={false}>{version}</CreatAtContainer>
                  </Typography>
                </Grid>
              )}
            </Grid>
            <Grid size={{ xs: 8, lg: 'grow' }}>
              <Grid container spacing={2}>
                <Grid size={{ xs: 12, sm: 6 }} sx={{ minWidth: 0 }}>
                  <Typography gutterBottom variant="subtitle1">
                    <CustomTooltip
                      title={
                        resourceUserProfile
                          ? `Owner: ${resourceUserProfile.firstName || ''} ${resourceUserProfile.lastName || ''}`
                          : 'Owner'
                      }
                    >
                      <div>
                        <OwnerChip
                          userProfile={resourceUserProfile}
                          hasCloudProfile={hasCloudProfile}
                        />
                      </div>
                    </CustomTooltip>
                  </Typography>
                </Grid>
                <Grid
                  size={{ xs: 12, sm: 6 }}
                  sx={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: { xs: 'flex-start', sm: 'flex-end' },
                  }}
                >
                  <Typography
                    gutterBottom
                    variant="subtitle1"
                    sx={{ display: 'flex', marginRight: { xs: 0, sm: '2rem' } }}
                  >
                    <VisibilityChipMenu
                      value={visibility}
                      onChange={(value) => {
                        setVisibility(value);
                        setDataIsUpdated(value != selectedResource?.visibility);
                      }}
                      enabled={canChangeVisibility}
                      options={[
                        [VIEW_VISIBILITY.PUBLIC, Public],
                        [VIEW_VISIBILITY.PRIVATE, Lock],
                      ]}
                    />
                  </Typography>
                </Grid>

                <Grid
                  style={{
                    marginLeft: '-1rem',
                    marginTop: '-1rem',
                    maxWidth: '39rem',
                  }}
                >
                  <div>
                    <RJSFWrapper
                      formData={initialCatalogData}
                      jsonSchema={catalogSchema}
                      uiSchema={uiSchema}
                      onChange={handleFormChange}
                      liveValidate={false}
                      formRef={formRef}
                      hideTitle={true}
                      transformErrors={(errors) => {
                        return errors?.map((error) => {
                          if (
                            error.property === '.compatibility' ||
                            (error.name === 'required' &&
                              error.params?.missingProperty === 'compatibility')
                          ) {
                            error.message = 'Please select at least one technology.';
                          }
                          return error;
                        });
                      }}
                    />
                  </div>
                </Grid>
              </Grid>
            </Grid>
          </Grid>
        </ModalBody>
        <ModalFooter variant="filled">
          <Box
            style={{
              alignContent: 'center',
              justifyContent: 'space-between',
              minWidth: 0,
            }}
          >
            <CustomTooltip
              title={
                'Upon submitting your catalog item, an approval flow will be initiated. [Learn More](https://docs.meshery.io/concepts/catalog)'
              }
              open={showModalFooterInfo}
              placement="top"
              onClose={() => setModalFooterInfo(false)}
            >
              <IconButton
                aria-label="Show catalog approval flow help"
                onClick={() => setModalFooterInfo(true)}
              >
                <InfoOutlinedIcon fill={theme.palette.common.white} style={iconMedium} />
              </IconButton>
            </CustomTooltip>
          </Box>
          <ActionContainer
            sx={{
              gap: { xs: '0.25rem', sm: '0.5rem', md: '1rem' },
            }}
          >
            <TooltipButton title={'Copy Design Link'} onClick={handleCopy}>
              <CopyLinkButton>Copy Link</CopyLinkButton>
            </TooltipButton>

            <ModalButtonSecondary
              data-testid="publish-button"
              variant="outlined"
              onClick={handlePublishController}
              disabled={
                isPublished ||
                !(canPublishDesign && currentUser?.id === selectedResource?.userId) ||
                saveFormLoading
              }
            >
              {isPublished ? 'Published' : 'Publish to Catalog'}
            </ModalButtonSecondary>
            <ModalButtonPrimary
              variant="contained"
              color="primary"
              onClick={handleSubmit}
              disabled={
                (isCatalogDataEqual && !dataIsUpdated) ||
                !shouldRenderSaveButton() ||
                saveFormLoading
              }
            >
              {saveFormLoading ? (
                <Box sx={{ display: 'flex' }}>
                  <CircularProgress size="1.4rem" />
                </Box>
              ) : (
                'Save'
              )}
            </ModalButtonPrimary>
          </ActionContainer>
        </ModalFooter>
      </Modal>
    </div>
  );
});

InfoModal_.displayName = 'InfoModal_';

const OwnerChip = ({ userProfile, hasCloudProfile = true }) => {
  if (!userProfile) {
    return (
      <Box style={{ display: 'flex', gap: 10, alignItems: 'center' }}>
        <Skeleton variant="circular" width={40} height={40} />
      </Box>
    );
  }

  const avatar = <Avatar src={userProfile.avatarUrl} />;

  return (
    <Box sx={{ display: 'flex', gap: 1.25, alignItems: 'center', minWidth: 0 }}>
      {hasCloudProfile ? (
        <Link
          href={`${MESHERY_CLOUD_PROD}/user/${userProfile.id}`}
          rel="noopener noreferrer"
          sx={{ flexShrink: 0 }}
        >
          {avatar}
        </Link>
      ) : (
        avatar
      )}
      <Typography noWrap sx={{ minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis' }}>
        {`${userProfile.firstName || ''} ${userProfile.lastName || ''}`}
      </Typography>
    </Box>
  );
};

const InfoModal = (props) => {
  return (
    <ProviderStoreWrapper>
      <InfoModal_ {...props} />
    </ProviderStoreWrapper>
  );
};

export default InfoModal;
