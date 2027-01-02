import { styled, AppBar, Toolbar, Paper, MenuIcon, IconButton, darkTeal } from '@sistent/sistent';

export const HeaderAppBar = styled(AppBar)(({ theme }) => ({
  backgroundColor: theme.palette.background.tabs,
  shadowColor: '#808080',
}));

export const StyledToolbar = styled(Toolbar, {
  shouldForwardProp: (prop) => prop !== 'isDrawerCollapsed',
})(({ theme, isDrawerCollapsed }) => ({
  minHeight: 59,
  padding: 16,
  paddingLeft: isDrawerCollapsed ? 0 : 14,
  paddingRight: 14,
  backgroundColor: theme.palette.mode === 'dark' ? theme.palette.background.card : darkTeal.main,
  boxShadow: `3px 0px 4px ${theme.palette.background.brand.default}`,
  [theme.breakpoints.down('sm')]: {
    paddingLeft: isDrawerCollapsed ? 0 : 8,
    paddingRight: 8,
  },
  ...(isDrawerCollapsed
    ? {
        [theme.breakpoints.down('xs')]: {
          padding: 0,
        },
      }
    : {
        [theme.breakpoints.between(620, 732)]: {
          minHeight: 68,
          paddingLeft: 20,
          paddingRight: 20,
        },
      }),
}));

export const UserContainer = styled('div')(({ theme }) => ({
  paddingLeft: 1,
  display: 'flex',
  alignItems: 'center',
  flexShrink: 0,
  [theme.breakpoints.down('sm')]: {
    justifyContent: 'flex-end',
    marginBlock: '0.5rem',
  },
}));

export const SettingsWrapper = styled('div')(({ isDesktop }) => ({
  display: isDesktop ? 'block' : 'none',
}));

export const PageTitleWrapper = styled('div')({
  flexGrow: 1,
  marginRight: 'auto',
  flexWrap: 'nowrap',
  marginBlock: '0.5rem',
  minWidth: 0,
  overflow: 'hidden',
});

export const MenuIconButton = styled(IconButton)(({ theme }) => ({
  marginLeft: -theme.spacing(1),
}));

export const UserSpan = styled('span')(({ theme }) => ({
  marginLeft: theme.spacing(1),
  [theme.breakpoints.down('sm')]: {
    marginLeft: 0,
  },
}));

export const HeaderIcons = styled(MenuIcon)(({ theme }) => ({
  fontSize: '1.5rem',
  height: '24px',
  width: '24px',
  fill: theme.palette.background.constant.white,
  '&:hover': {
    fill: theme.palette.background.brand.default,
  },
}));

export const CBadge = styled('span')({
  fontSize: '0.65rem',
  backgroundColor: 'white',
  borderRadius: '50%',
  color: 'black',
  height: '1.30rem',
  width: '1.30rem',
  display: 'flex',
  justifyContent: 'center',
  alignItems: 'center',
  position: 'absolute',
  zIndex: 1,
  right: '-0.75rem',
  top: '-0.29rem',
});

export const CBadgeContainer = styled('div')({
  display: 'flex',
  justifyContent: 'center',
  alignItems: 'center',
  position: 'relative',
});

export const CMenuContainer = styled(Paper)(({ theme }) => ({
  backgroundColor: theme.palette.background.card,
  borderRadius: '3px',
  padding: '1rem',
  boxShadow: '20px #979797',
  transition: 'linear .2s',
  transitionProperty: 'height',
  maxWidth: 'calc(100vw - 32px)',
  boxSizing: 'border-box',
  [theme.breakpoints.down('sm')]: {
    padding: '0.75rem',
    '& .MuiChip-root': {
      maxWidth: '100%',
    },
  },
}));

export const IconButtonAvatar = styled(IconButton)(({ theme }) => ({
  padding: 2,
  color: theme.palette.common.white,
}));

export const IconButtonMenu = styled(IconButton)(({ theme }) => ({
  padding: 6,
  color: theme.palette.common.white,
}));

export const UserInfoContainer = styled('div')(({ theme }) => ({
  display: 'flex',
  alignItems: 'center',
  '& .k8s-icon-button': {
    marginRight: theme.spacing(1),
  },
  [theme.breakpoints.down('sm')]: {
    gap: theme.spacing(0.5),
    '& .MuiIconButton-root': {
      padding: theme.spacing(0.5),
    },
    '& .k8s-icon-button': {
      marginRight: theme.spacing(0.5),
    },
    '& .MuiAvatar-root': {
      width: 30,
      height: 30,
    },
  },
}));
