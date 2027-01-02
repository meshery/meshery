import { styled, Box } from '@sistent/sistent';

export const ToolWrapper = styled(Box)(({ theme }) => ({
  marginBottom: '2rem',
  display: 'flex',
  justifyContent: 'space-between',
  alignItems: 'center',
  backgroundColor: theme.palette.background.card,
  boxShadow: '0px 2px 4px -1px rgba(0,0,0,0.2)',
  minHeight: '4rem',
  padding: '0.68rem',
  borderRadius: '0.5rem',
  position: 'relative',
  zIndex: '101',
  [theme.breakpoints.down('md')]: {
    flexWrap: 'wrap',
    gap: '0.5rem',
    padding: '0.5rem',
    marginBottom: '1rem',
  },
  [theme.breakpoints.down('sm')]: {
    flexDirection: 'column',
    alignItems: 'stretch',
    gap: '0.75rem',
    padding: '0.75rem',
  },
}));

export const WorkloadsContainer = styled('div')(() => ({
  height: '100%',
  display: 'flex',
  flexDirection: 'column',
}));

export const MeshModelToolbar = styled(Box)(({ theme }) => ({
  display: 'flex',
  justifyContent: 'space-between',
  alignItems: 'center',
  height: '4rem',
  paddingLeft: '1.5rem',
  paddingRight: '1.5rem',
  borderRadius: '0.5rem',
  position: 'relative',
  zIndex: '125',
  marginBottom: '0.5rem',
  [theme.breakpoints.down('sm')]: {
    paddingLeft: '0.75rem',
    paddingRight: '0.75rem',
    height: 'auto',
    flexWrap: 'wrap',
    gap: '0.5rem',
    paddingTop: '0.5rem',
    paddingBottom: '0.5rem',
  },
}));

export const MainContainer = styled(Box)(() => ({
  borderRadius: '0.25rem',
  display: 'flex',
  flexDirection: 'column',
  position: 'relative',
  flex: 1,
  minHeight: 0,
  overflow: 'hidden',
}));

export const InnerContainer = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexDirection: 'row',
  gap: '0rem',
  alignItems: 'flex-start',
  justifyContent: 'center',
  width: '100%',
  top: '0%',
  paddingX: '2rem',
  transform: 'translate(0%, 0%)',
  left: '0%',
  borderRadius: '0.25rem',
  overflow: 'scroll',
  backgroundColor: 'inherit',
  [theme.breakpoints.down('sm')]: {
    flexDirection: 'row',
    paddingLeft: '1rem',
    overflowX: 'auto',
    padding: '0.4rem',
  },
}));

export const CardStyle = styled(Box, {
  shouldForwardProp: (prop) => prop !== 'isSelected',
})(({ theme, isSelected }) => ({
  background: isSelected
    ? theme.palette.background.card
    : theme.palette.mode === 'dark'
      ? theme.palette.background.default
      : theme.palette.background.hover,
  color: isSelected ? theme.palette.text.default : theme.palette.text.secondary,
  height: '3rem',
  width: '15rem',
  display: 'flex',
  justifyContent: 'center',
  alignItems: 'center',
  margin: '0rem 0.7rem',
  paddingTop: '0.2rem',
  flexDirection: 'row-reverse',
  cursor: 'pointer',
  borderRadius: '8px 8px 0px 0px',
  marginTop: '0.7rem',
  transition: 'background-color 0.2s ease-in-out',
  '&:hover': {
    background: isSelected
      ? theme.palette.background.card
      : theme.palette.mode === 'dark'
        ? theme.palette.background.hover
        : theme.palette.background.default,
  },
  [theme.breakpoints.down('md')]: {
    width: '8.5rem',
  },
  [theme.breakpoints.down('sm')]: {
    padding: '0.1rem',
    flexDirection: 'column',
    margin: '0rem 0.2rem',
    width: '10rem',
  },
}));

export const DetailsContainer = styled(Box, {
  shouldForwardProp: (prop) => prop !== 'isEmpty',
})(({ theme, isEmpty }) => ({
  width: '50%',
  backgroundColor:
    theme.palette.mode === 'dark'
      ? theme.palette.background.constant.table
      : theme.palette.border.default,
  borderRadius: '6px',
  padding: isEmpty ? '2.5rem' : '1rem 2rem',
  overflowY: 'auto',
  ...(isEmpty && {
    display: 'flex',
    flexDirection: 'column',
    alignItems: 'center',
    justifyContent: 'center',
  }),
  [theme.breakpoints.down('sm')]: {
    width: '100%',
    padding: isEmpty ? '0.5rem' : '0.6rem',
  },
}));

export const TreeContainer = styled(Box)(({ theme }) => ({
  width: '50%',
  margin: '1rem',
  display: 'flex',
  justifyContent: 'center',
  [theme.breakpoints.down('sm')]: {
    width: '100%',
  },
}));

export const TreeWrapper = styled(Box)(({ theme }) => ({
  display: 'flex',
  gap: '1rem',
  paddingTop: '0.5rem',
  paddingBottom: '0.5rem',
  paddingLeft: '1rem',
  paddingRight: '1rem',
  flexDirection: 'row',
  width: '100%',
  flex: 1,
  minHeight: 0,
  overflow: 'hidden',
  borderBottomLeftRadius: '0.5rem',
  borderBottomRightRadius: '0.5rem',
  [theme.breakpoints.down('sm')]: {
    flexDirection: 'column',
    overflow: 'auto',
    flex: 1,
  },
}));

export const Segment = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexDirection: 'row',
  [theme.breakpoints.down('sm')]: {
    flexDirection: 'column',
  },
}));

export const FullWidth = styled(Box)(({ theme }) => ({
  width: '50%',
  [theme.breakpoints.down('sm')]: {
    width: '70%',
  },
}));
