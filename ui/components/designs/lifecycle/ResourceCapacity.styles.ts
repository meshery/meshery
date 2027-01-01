import { Box, Card, Chip, styled } from '@sistent/sistent';
import { alpha } from '@/theme';

export const RootContainer = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexDirection: 'column',
  gap: theme.spacing(2.5),
  padding: theme.spacing(2),
  width: '100%',
  backgroundColor: theme.palette.background.default,
  color: theme.palette.text.primary,
}));

export const HeaderContainer = styled(Box)(({ theme }) => ({
  display: 'flex',
  justifyContent: 'space-between',
  alignItems: 'center',
  flexWrap: 'wrap',
  gap: theme.spacing(1),
  borderBottom: `1px solid ${theme.palette.divider}`,
  paddingBottom: theme.spacing(1.5),
}));

export const SubtitleContainer = styled(Box)(({ theme }) => ({
  display: 'flex',
  alignItems: 'center',
  gap: theme.spacing(1),
  color: theme.palette.text.secondary,
  fontSize: '0.875rem',
}));

export const MetricsGrid = styled(Box)(({ theme }) => ({
  display: 'grid',
  gridTemplateColumns: 'repeat(auto-fit, minmax(200px, 1fr))',
  gap: theme.spacing(2),
}));

export const SummaryCard = styled(Card, {
  shouldForwardProp: (prop) => prop !== 'accentColor',
})<{ accentColor?: string }>(({ theme, accentColor }) => ({
  display: 'flex',
  alignItems: 'center',
  padding: theme.spacing(2),
  gap: theme.spacing(1.5),
  backgroundColor: theme.palette.background.paper,
  border: `1px solid ${accentColor ? alpha(accentColor, 0.4) : theme.palette.divider}`,
  borderRadius: theme.shape.borderRadius,
  transition: 'transform 0.2s ease, box-shadow 0.2s ease',
  '&:hover': {
    transform: 'translateY(-2px)',
    boxShadow: `0 4px 12px ${alpha(accentColor || theme.palette.common.black, 0.15)}`,
  },
}));

export const CapacityOverviewGrid = styled(Box)(({ theme }) => ({
  display: 'grid',
  gridTemplateColumns: 'repeat(auto-fit, minmax(320px, 1fr))',
  gap: theme.spacing(2),
}));

export const CapacityCard = styled(Card, {
  shouldForwardProp: (prop) => prop !== 'status',
})<{ status?: string }>(({ theme, status }) => {
  const isOver = status === 'over_capacity';
  const isWithin = status === 'within_capacity';
  const borderColor = isOver
    ? theme.palette.warning.main
    : isWithin
      ? theme.palette.success.main
      : theme.palette.divider;

  return {
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(1.5),
    padding: theme.spacing(2.5),
    backgroundColor: theme.palette.background.paper,
    border: `1px solid ${alpha(borderColor, 0.5)}`,
    borderRadius: theme.shape.borderRadius,
  };
});

export const CapacityHeader = styled(Box)({
  display: 'flex',
  justifyContent: 'space-between',
  alignItems: 'center',
});

export const ProgressBarContainer = styled(Box)(({ theme }) => ({
  position: 'relative',
  width: '100%',
  height: 10,
  borderRadius: 5,
  backgroundColor: alpha(theme.palette.text.secondary, 0.15),
  overflow: 'hidden',
  marginBlock: theme.spacing(0.5),
}));

export const ProgressBarFill = styled(Box, {
  shouldForwardProp: (prop) => prop !== 'percentage' && prop !== 'status',
})<{ percentage: number; status?: string }>(({ theme, percentage, status }) => {
  const isOver = status === 'over_capacity';
  const color = isOver ? theme.palette.warning.main : theme.palette.success.main;
  const clamped = Math.min(Math.max(percentage, 0), 100);

  return {
    height: '100%',
    width: `${clamped}%`,
    backgroundColor: color,
    borderRadius: 5,
    transition: 'width 0.4s ease-in-out',
  };
});

export const DifferenceText = styled(Box, {
  shouldForwardProp: (prop) => prop !== 'status',
})<{ status?: string }>(({ theme, status }) => {
  const isOver = status === 'over_capacity';
  const isWithin = status === 'within_capacity';
  const color = isOver
    ? theme.palette.warning.main
    : isWithin
      ? theme.palette.success.main
      : theme.palette.text.secondary;

  return {
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(0.75),
    fontSize: '0.85rem',
    fontWeight: 500,
    color,
  };
});

export const TableCard = styled(Card)(({ theme }) => ({
  backgroundColor: theme.palette.background.paper,
  border: `1px solid ${theme.palette.divider}`,
  borderRadius: theme.shape.borderRadius,
  overflow: 'hidden',
}));

export const StatusChipStyled = styled(Chip, {
  shouldForwardProp: (prop) => prop !== 'statusType',
})<{ statusType?: string }>(({ theme, statusType }) => {
  let bgColor = alpha(theme.palette.text.secondary, 0.1);
  let color = theme.palette.text.secondary;
  let borderColor = alpha(theme.palette.divider, 0.6);

  if (statusType === 'within_capacity' || statusType === 'likely_to_fit') {
    bgColor = alpha(theme.palette.success.main, 0.12);
    color = theme.palette.success.main;
    borderColor = alpha(theme.palette.success.main, 0.3);
  } else if (statusType === 'over_capacity' || statusType === 'review') {
    bgColor = alpha(theme.palette.warning.main, 0.12);
    color = theme.palette.warning.main;
    borderColor = alpha(theme.palette.warning.main, 0.3);
  }

  return {
    backgroundColor: bgColor,
    color: color,
    border: `1px solid ${borderColor}`,
    fontWeight: 600,
    fontSize: '0.75rem',
    height: 24,
  };
});

export const NoticeCard = styled(Box)(({ theme }) => ({
  display: 'flex',
  alignItems: 'flex-start',
  gap: theme.spacing(1.5),
  padding: theme.spacing(1.5, 2),
  borderRadius: theme.shape.borderRadius,
  backgroundColor: alpha(theme.palette.warning.main, 0.08),
  border: `1px solid ${alpha(theme.palette.warning.main, 0.25)}`,
  color: theme.palette.text.primary,
  fontSize: '0.875rem',
}));
