import * as React from 'react';
import {
  alpha,
  Avatar,
  Box,
  Checkbox,
  Collapse,
  CustomTooltip,
  FormattedTime,
  IconButton,
  MoreVertIcon,
  Popover,
  Slide,
  Typography,
  useTheme,
} from '@sistent/sistent';
import {
  OptionList,
  OptionListItem,
  MenuPaper,
  SocialListItem,
  ListButton,
  ActorAvatar,
  Expanded,
  GridItem,
  Message,
  StyledAvatarStack,
  Root,
  Summary,
} from './notificationCenter.style';

import { SEVERITY, SEVERITY_STYLE, STATUS } from './constants';
import { iconLarge, iconMedium } from '../../../css/icons.styles';
import FacebookIcon from '../../../assets/icons/FacebookIcon';
import LinkedInIcon from '../../../assets/icons/LinkedInIcon';
import TwitterIcon from '../../../assets/icons/TwitterIcon';
import ShareIcon from '../../../assets/icons/ShareIcon';
import { DeleteIcon } from '@sistent/sistent';
import ErrorIcon from '@/assets/icons/ErrorIcon';
import {
  useUpdateStatusMutation,
  useDeleteEventMutation,
} from '../../../rtk-query/notificationCenter';
import { useSelector } from 'react-redux';
import {
  selectEventById,
  selectIsEventVisible,
  updateIsEventChecked,
} from '../../../store/slices/events';
import { useGetUserByIdQuery } from '../../../rtk-query/user';
import { FacebookShareButton, LinkedinShareButton, TwitterShareButton } from 'react-share';
import ReadIcon from '../../../assets/icons/ReadIcon';
import UnreadIcon from '../../../assets/icons/UnreadIcon';
import { FormattedLinkMetadata, FormattedMetadata, PropertyLinkFormatters } from './metadata';
import { truncate } from 'lodash';
import { MESHERY_DOCS_URL } from '@/constants/endpoints';
import { getDesignEventErrorSummary, isMeshkitErrorCode } from './formatters/design_event_metadata';
import { eventErrorCode, eventErrorReferenceUrl } from './formatters/event_error';
import { ConditionBadges, ConditionSummary, getEventCondition } from './formatters/condition';
import { useDispatch } from 'react-redux';
import { useIsDeletingAllNotifications } from './deleteAllNotifications';

export const eventPreventDefault = (e) => {
  e.preventDefault();
};

export const eventstopPropagation = (e) => {
  e.stopPropagation();
};

export const MAX_NOTIFICATION_DESCRIPTION_LENGTH = 62;

export const canTruncateDescription = (description) => {
  return description.length > MAX_NOTIFICATION_DESCRIPTION_LENGTH;
};

const AvatarStack = ({ avatars, direction }) => {
  return (
    <StyledAvatarStack
      sx={{
        flexDirection: direction,
      }}
    >
      {avatars.map((avatar, index) => (
        <CustomTooltip title={avatar.tooltip || avatar.name} placement="top" key={index}>
          <Box
            sx={{
              zIndex: avatars.length - index,
              ml: '-0.4rem',
            }}
          >
            <Avatar alt={avatar.name} src={avatar.avatarUrl} />
          </Box>
        </CustomTooltip>
      ))}
    </StyledAvatarStack>
  );
};

const BasicMenu = ({ event }) => {
  const [anchorEl, setAnchorEl] = React.useState(null);
  const open = Boolean(anchorEl);
  // Every notification renders its own menu, so the ids must be unique per instance.
  const menuId = React.useId();
  const buttonId = `${menuId}-button`;

  const handleClick = (event) => {
    event.stopPropagation();
    setAnchorEl(event.currentTarget);
  };
  const handleClose = (e) => {
    e.stopPropagation();
    setAnchorEl(null);
  };

  const [isSocialShareOpen, setIsSocialShareOpen] = React.useState(false);
  const toggleSocialShare = (e) => {
    e.stopPropagation();
    setIsSocialShareOpen((prev) => !prev);
  };
  const theme = useTheme();
  const links = Object.entries(event.metadata || {})
    .map(([key, value]) => PropertyLinkFormatters[key]?.(value))
    .filter(Boolean);
  const errorCodes = getErrorCodesFromEvent(event);
  return (
    <div className="mui-fixed" onClick={(e) => e.stopPropagation()}>
      <IconButton
        id={buttonId}
        aria-label="Notification actions"
        aria-controls={open ? menuId : undefined}
        aria-haspopup="true"
        aria-expanded={open ? 'true' : undefined}
        onClick={handleClick}
      >
        <MoreVertIcon />
      </IconButton>
      <Popover
        id={menuId}
        open={open}
        anchorEl={anchorEl}
        onClose={handleClose}
        anchorOrigin={{
          vertical: 'bottom',
          horizontal: 'left',
        }}
      >
        <MenuPaper>
          <OptionList>
            <OptionListItem sx={{ width: '100%' }}>
              <ListButton onClick={toggleSocialShare}>
                <ShareIcon {...iconMedium} fill={theme.palette.icon.secondary} />
                <Typography variant="body1" sx={{ marginLeft: '0.5rem' }}>
                  Share
                </Typography>
              </ListButton>
            </OptionListItem>
            <Collapse in={isSocialShareOpen}>
              <SocialListItem>
                <FacebookShareButton url={'https://meshery.io'} quote={event.description || ''}>
                  <FacebookIcon {...iconMedium} fill={theme.palette.icon.secondary} />
                </FacebookShareButton>
                <LinkedinShareButton url={'https://meshery.io'} summary={event.description || ''}>
                  <LinkedInIcon {...iconMedium} fill={theme.palette.icon.secondary} />
                </LinkedinShareButton>
                <TwitterShareButton url={'https://meshery.io'} title={event.description || ''}>
                  <TwitterIcon {...iconMedium} fill={theme.palette.icon.secondary} />
                </TwitterShareButton>
              </SocialListItem>
            </Collapse>
          </OptionList>
          {errorCodes?.length > 0 && (
            <OptionList>
              <ListButton
                component="a"
                href={
                  eventErrorReferenceUrl(event.metadata?.error) ||
                  `${MESHERY_DOCS_URL}/reference/error-codes#${errorCodes[0]}`
                }
                target="_blank"
                rel="noopener noreferrer"
                onClick={(e) => e.stopPropagation()}
              >
                <ErrorIcon {...iconMedium} fill={theme.palette.icon.secondary} />
                <Typography variant="body1" sx={{ marginLeft: '0.5rem' }}>
                  Error Docs
                </Typography>
              </ListButton>
            </OptionList>
          )}
          <OptionList>
            {links.map((link, index) => {
              const IconComponent = link.icon;
              return (
                <OptionListItem key={index} sx={{ width: '100%' }}>
                  <ListButton
                    component="a"
                    href={link.href}
                    target="_blank"
                    rel="noopener noreferrer"
                    onClick={(e) => e.stopPropagation()}
                  >
                    {IconComponent && (
                      <IconComponent {...iconMedium} fill={theme.palette.icon.secondary} />
                    )}
                    <Typography variant="body1" sx={{ marginLeft: '0.5rem' }}>
                      {link.label}
                    </Typography>
                  </ListButton>
                </OptionListItem>
              );
            })}
          </OptionList>
          <DeleteEvent event={event} />
          <ChangeStatus event={event} />
        </MenuPaper>
      </Popover>
    </div>
  );
};

export const DeleteEvent = ({ event }) => {
  const theme = useTheme();
  const [deleteEventMutation] = useDeleteEventMutation();
  const isDeletingAll = useIsDeletingAllNotifications();

  const handleDelete = (e) => {
    e.stopPropagation();
    if (isDeletingAll) return;
    deleteEventMutation({ id: event.id });
  };
  return (
    <OptionList>
      <ListButton onClick={handleDelete} disabled={isDeletingAll}>
        <DeleteIcon {...iconMedium} fill={theme.palette.icon.secondary} />
        <Typography variant="body1" sx={{ marginLeft: '0.5rem' }}>
          {' '}
          Delete{' '}
        </Typography>
      </ListButton>
    </OptionList>
  );
};

export const ChangeStatus = ({ event }) => {
  const newStatus = event.status === STATUS.READ ? STATUS.UNREAD : STATUS.READ;
  const [updateStatusMutation] = useUpdateStatusMutation();
  const theme = useTheme();
  const updateStatus = (e) => {
    e.stopPropagation();
    updateStatusMutation({ id: event.id, status: newStatus });
  };
  return (
    <OptionList>
      <ListButton onClick={updateStatus}>
        {newStatus === STATUS.READ ? (
          <ReadIcon {...iconMedium} fill={theme.palette.icon.secondary} />
        ) : (
          <UnreadIcon {...iconMedium} fill={theme.palette.icon.secondary} />
        )}
        <Typography variant="body1" sx={{ marginLeft: '0.5rem' }}>
          {' '}
          Mark as {newStatus}{' '}
        </Typography>
      </ListButton>
    </OptionList>
  );
};
export const getErrorCodesFromEvent = (event) => {
  if (!event || !event.metadata) return null;

  let errorCodes = new Set();
  // metadata.error is the schemas EventError (`code`) or, on rows recorded
  // before it, MeshKit's error with Go field names (`Code`).
  if (event.metadata.error) {
    const errors = Array.isArray(event.metadata.error)
      ? event.metadata.error
      : [event.metadata.error];
    errors.forEach((err) => {
      const code = eventErrorCode(err);
      if (code) errorCodes.add(code);
    });
  }

  // Pattern events list {code, componentId} errors (#22764); only a MeshKit
  // code has an error code reference entry.
  getDesignEventErrorSummary(event.metadata)?.errors.forEach(({ code }) => {
    if (isMeshkitErrorCode(code)) errorCodes.add(code);
  });

  if (event.metadata.ModelDetails) {
    Object.values(event.metadata.ModelDetails).forEach((detail) => {
      if (Array.isArray(detail.Errors)) {
        detail.Errors.forEach((error) => {
          if (error.error?.Code) {
            errorCodes.add(error.error.Code);
          }
        });
      }
    });
  }

  return [...errorCodes];
};
export const Notification = ({ event_id }) => {
  const event = useSelector((state) => selectEventById(state, event_id));
  const isVisible = useSelector((state) => selectIsEventVisible(state, event?.id));
  const severityStyles = SEVERITY_STYLE[event?.severity] || SEVERITY_STYLE[SEVERITY.INFO];
  const eventStyle = SEVERITY_STYLE[event?.severity] || {};
  const notificationColor = severityStyles?.color;
  const theme = useTheme();
  const dispatch = useDispatch();
  const [expanded, setExpanded] = React.useState(false);
  const handleExpandClick = (e) => {
    e.stopPropagation();
    setExpanded(!expanded);
  };

  const uiConfig = useSelector((state) => state.events.ui);

  // MeshKit's events.Event names the acting user `owner` and the Meshery
  // instance `systemId` (schemas v1beta3 Event); `userID` / `systemID` were
  // the spellings of an older MeshKit and are never sent.
  const { data: user } = useGetUserByIdQuery(event?.owner);

  if (!event) {
    return null;
  }

  const userName = `${user?.firstName || ''} ${user?.lastName || ''}`;
  const userAvatarUrl = user?.avatarUrl || '';

  const handleSelectEvent = (e, value) => {
    e.stopPropagation();
    dispatch(
      updateIsEventChecked({
        id: event.id,
        value,
      }),
    );
  };

  const eventActors = [
    ...(event.owner && user
      ? [{ name: userName, avatarUrl: userAvatarUrl, tooltip: userName }]
      : []),
    ...(event.systemId
      ? [
          {
            name: 'Meshery',
            avatarUrl: '/static/img/meshery-logo/meshery-logo.png',
            tooltip: `System ID: ${event.systemId}`,
          },
        ]
      : []),
  ];

  const title =
    uiConfig?.history_mode && event.metadata?.history_title
      ? event.metadata.history_title
      : event.description;

  // A repeated condition is about its latest occurrence, so the summary row
  // shows when it was last seen.
  const condition = getEventCondition(event);
  const summaryTime =
    condition && condition.occurrenceCount > 1 && condition.lastSeenAt
      ? condition.lastSeenAt
      : event.createdAt;

  const Detail = () => (
    <Expanded
      container
      style={{
        backgroundColor: alpha(eventStyle?.color || SEVERITY_STYLE['informational'].color, 0.1),
        color: theme.palette.text.default,
        borderTop: `1px solid ${notificationColor}`,
      }}
    >
      <Box
        sx={{
          padding: '1rem',
          width: '100%',
        }}
      >
        <Box
          sx={{
            width: '100%',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
          }}
        >
          <ActorAvatar item style={{ marginBottom: '0.5rem' }}>
            <AvatarStack
              avatars={eventActors}
              direction={{
                xs: 'row',
                md: 'row',
              }}
            />
          </ActorAvatar>
          <FormattedLinkMetadata event={event} />
        </Box>
        <ConditionSummary condition={condition} />
        <FormattedMetadata event={event} />
      </Box>
    </Expanded>
  );
  return (
    <Slide
      in={isVisible}
      timeout={250}
      direction="left"
      appear={false}
      enter={false}
      mountOnEnter
      unmountOnExit
    >
      <Root notificationcolor={notificationColor} status={event?.status}>
        <Summary
          container
          notificationcolor={notificationColor}
          onClick={handleExpandClick}
          spacing={0}
          style={{ flexWrap: 'nowrap' }}
        >
          <GridItem item xs="auto">
            <Checkbox
              onClick={eventstopPropagation}
              checked={Boolean(event.checked)}
              onChange={handleSelectEvent}
              sx={{
                margin: '0rem',
                padding: '0rem',
                paddingLeft: '0.5rem',
                paddingRight: '0.25rem',
              }}
            />

            <severityStyles.icon
              {...iconLarge}
              fill={severityStyles?.color}
              style={{ paddingRight: '0.25rem' }}
            />
          </GridItem>
          <GridItem item xs>
            <Message variant="body1" style={{ paddingRight: '1rem' }}>
              {truncate(title, {
                length: MAX_NOTIFICATION_DESCRIPTION_LENGTH,
              })}
            </Message>
          </GridItem>
          <GridItem item xs="auto" style={{ gap: '0.5rem', marginLeft: 'auto', flexShrink: 0 }}>
            <ConditionBadges condition={condition} />
            <Box sx={{ display: { xs: 'none', sm: 'block' } }}>
              <FormattedTime date={summaryTime} />
            </Box>
            <BasicMenu event={event} />
          </GridItem>
        </Summary>
        <Collapse in={expanded}>{expanded && <Detail />}</Collapse>
      </Root>
    </Slide>
  );
};

export default Notification;
