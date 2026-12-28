import React from 'react';
import { CustomTooltip, IconButton, OutlinedPinIcon, PinIcon, styled } from '@sistent/sistent';

export interface PinToggleButtonProps {
  id: string;
  title: string;
  pinned: boolean;
  onToggle: (id: string) => void;
  testId?: string;
}

interface StyledPinButtonProps {
  pinned?: boolean;
}

export const NavRowWrapper = styled('div', {
  shouldForwardProp: (prop) => prop !== 'show',
})<{ show?: boolean }>(({ show }) => ({
  position: 'relative',
  display: 'flex',
  flexWrap: 'wrap',
  alignItems: 'center',
  ...(show === false && {
    cursor: 'not-allowed',
  }),
  '& > :first-child': {
    flex: '1 1 0%',
    minWidth: 0,
    width: 'auto',
  },
  '& > ul, & > .MuiCollapse-root': {
    flexBasis: '100%',
    width: '100%',
  },
  '& .MuiListItemIcon-root svg': {
    width: '19.36px',
    height: '19.36px',
  },
  '&:hover > [data-pin-toggle], &:focus-within > [data-pin-toggle]': {
    opacity: 1,
  },
}));

export const StyledPinButton = styled(IconButton, {
  shouldForwardProp: (prop) => prop !== 'pinned',
})<StyledPinButtonProps>(({ theme, pinned }) => ({
  flexShrink: 0,
  marginRight: 8,
  background: 'transparent',
  border: 'none',
  borderRadius: 4,
  cursor: 'pointer',
  padding: 4,
  display: 'inline-flex',
  alignItems: 'center',
  justifyContent: 'center',
  opacity: pinned ? 1 : 0,
  outline: 'none',
  transition: 'opacity 150ms ease-in-out',
  color: pinned ? theme.palette.icon.brand : theme.palette.background.constant.white,
  '& svg': {
    width: '16px',
    height: '16px',
  },
  '&:hover': {
    opacity: 1,
    color: pinned ? theme.palette.icon.brand : theme.palette.common.white,
  },
  '&:focus-within': {
    opacity: 1,
  },
  '&:focus-visible': {
    opacity: 1,
    outline: `2px solid ${theme.palette.icon.brand}`,
    outlineOffset: 2,
    color: pinned ? theme.palette.icon.brand : theme.palette.common.white,
  },
  '@media (hover: none)': {
    opacity: 1,
  },
}));

export const PinToggleButton = React.forwardRef<HTMLButtonElement, PinToggleButtonProps>(
  ({ id, title, pinned, onToggle, testId }, ref) => {
    const label = pinned ? `Unpin ${title} from Favorites` : `Pin ${title} to Favorites`;

    return (
      <CustomTooltip title={label}>
        <StyledPinButton
          ref={ref}
          data-pin-toggle="true"
          type="button"
          data-testid={testId || `pin-button-${id}`}
          aria-pressed={pinned}
          aria-label={label}
          onClick={(e) => {
            e.preventDefault();
            e.stopPropagation();
            onToggle(id);
          }}
          pinned={pinned}
        >
          {pinned ? (
            <PinIcon width="16px" height="16px" fill="currentColor" />
          ) : (
            <OutlinedPinIcon width="16px" height="16px" fill="currentColor" />
          )}
        </StyledPinButton>
      </CustomTooltip>
    );
  },
);

PinToggleButton.displayName = 'PinToggleButton';

export default PinToggleButton;
