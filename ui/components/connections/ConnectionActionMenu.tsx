import { useEffect, useRef, type MouseEvent } from 'react';
import { Popover, Typography, SettingsIcon, CopyLinkIcon } from '@sistent/sistent';
import { ActionButton, ActionListItem } from './styles';
import { Keys } from '@meshery/schemas/permissions';
import { iconMedium } from '../../css/icons.styles';

type ConnectionActionMenuProps = {
  anchorEl: HTMLElement | null;
  open: boolean;
  onClose: () => void;
  onConfigure?: () => void;
  onConfigureControllers?: () => void;
  onCopyLink?: (container?: HTMLElement) => Promise<void> | void;
};

export const ConnectionActionMenu = ({
  anchorEl,
  open,
  onClose,
  onConfigure,
  onConfigureControllers,
  onCopyLink,
}: ConnectionActionMenuProps) => {
  // Counts each opening of the menu, so a copy that finishes after the menu was
  // closed and opened again does not close the newer one.
  const session = useRef(0);
  useEffect(() => {
    if (open) session.current += 1;
  }, [open, anchorEl]);

  return (
    <Popover
      open={open}
      anchorEl={anchorEl}
      onClose={onClose}
      anchorOrigin={{
        vertical: 'bottom',
        horizontal: 'left',
      }}
    >
      {onConfigure && (
        <ActionListItem>
          <ActionButton
            type="button"
            onClick={onConfigure}
            data-cy="btnConfigureConnection"
            permissionKey={Keys.LifecycleManagementEditConnection}
          >
            <SettingsIcon {...iconMedium} />
            <Typography variant="body1" style={{ marginLeft: '0.5rem' }}>
              Configure
            </Typography>
          </ActionButton>
        </ActionListItem>
      )}
      {onConfigureControllers && (
        <ActionListItem>
          <ActionButton
            type="button"
            onClick={onConfigureControllers}
            data-cy="btnConfigureConnectionControllers"
            permissionKey={Keys.LifecycleManagementEditConnection}
          >
            <SettingsIcon {...iconMedium} />
            <Typography variant="body1" style={{ marginLeft: '0.5rem' }}>
              Configure Controllers
            </Typography>
          </ActionButton>
        </ActionListItem>
      )}
      {onCopyLink && (
        <ActionListItem>
          <ActionButton
            type="button"
            onClick={async (event: MouseEvent<HTMLElement>) => {
              // Close only once the copy has finished: its fallback needs this
              // menu still on the page, inside the popover's focus trap.
              const openedIn = session.current;
              try {
                await onCopyLink(event.currentTarget.parentElement ?? undefined);
              } finally {
                if (session.current === openedIn) onClose();
              }
            }}
            data-cy="btnCopyConnectionLink"
          >
            <CopyLinkIcon {...iconMedium} />
            <Typography variant="body1" style={{ marginLeft: '0.5rem' }}>
              Copy link
            </Typography>
          </ActionButton>
        </ActionListItem>
      )}
    </Popover>
  );
};
