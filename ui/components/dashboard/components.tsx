import React from 'react';
import {
  Box,
  useTheme,
  Typography,
  Stack,
  AddIcon,
  IconButton,
  Card,
  CardContent,
  CustomTooltip,
  DeleteIcon,
  DragIcon,
  type Theme,
  useMediaQuery,
} from '@sistent/sistent';
import { useSelector } from 'react-redux';

import type { RootState } from '../../store';
import { iconMedium } from 'css/icons.styles';
import { ActionButton } from './style';

type Widget = {
  key: string;
  title: string;
  thumbnail?: string;
  component?: React.ReactNode;
};

const layoutIconProps = (theme: Theme) => ({
  fill: theme.palette.background.neutral.default,
  primaryFill: theme.palette.background.neutral.default,
  width: '30',
  height: '30',
});

const actionIconProps = (theme: Theme) => ({
  fill: theme.palette.background.neutral.default,
  primaryFill: theme.palette.background.neutral.default,
  ...iconMedium,
});

type AddWidgetsToLayoutPanelProps = {
  widgetsToAdd: Widget[];
  editMode: boolean;
  onAddWidget: (widget: Widget, key: string) => void;
};

export const AddWidgetsToLayoutPanel = ({
  widgetsToAdd,
  editMode,
  onAddWidget,
}: AddWidgetsToLayoutPanelProps) => {
  const theme = useTheme();
  const iconsProps = layoutIconProps(theme);

  if (!editMode) {
    return null;
  }
  return (
    <Box
      display="flex"
      flexDirection="column"
      gap="0.5rem"
      p={2}
      width="100%"
      bgcolor={theme.palette.background.card}
      boxShadow="0px 2px 10px rgba(0, 0, 0, 0.2)"
      marginBlock={'1rem'}
      minHeight={'17rem'}
    >
      <Typography variant="h5"> Widgets</Typography>
      {widgetsToAdd.length == 0 && (
        <Box marginInline={'auto'} marginTop={'5%'}>
          <Typography variant="h6"> All widgets added to the layout </Typography>
        </Box>
      )}

      <Box
        sx={{
          display: 'flex',
          flexWrap: 'wrap',
          gap: '1rem',
        }}
      >
        {widgetsToAdd.map(({ key, ...widget }) => (
          <StyledCard
            key={key}
            sx={{
              height: '18rem',
              width: '100%',
              maxWidth: '16rem',
            }}
          >
            <Stack direction="row" alignItems="center" justifyContent="space-between">
              <Typography variant="button">{widget.title}</Typography>
              <IconButton
                aria-label={`Add ${widget.title}`}
                onClick={() => onAddWidget(widget, key)}
              >
                <AddIcon {...iconsProps} />
              </IconButton>
            </Stack>
            <img
              src={widget.thumbnail}
              alt={widget.title}
              style={{
                width: '100%',
                height: 'auto',
                objectFit: 'contain',
              }}
            />
          </StyledCard>
        ))}
      </Box>
    </Box>
  );
};

type StyledCardProps = {
  title?: React.ReactNode;
  icon?: React.ReactNode;
  children?: React.ReactNode;
  sx?: object;
  button?: React.ReactNode;
};

export const StyledCard = ({ title, icon, children, sx = {}, button }: StyledCardProps) => {
  const theme = useTheme();
  return (
    <Card
      sx={{
        minWidth: 275,
        height: '100%',
        ...sx,
        backgroundColor: theme.palette.background.elevatedComponents,
      }}
    >
      <CardContent>
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
          }}
        >
          <Box
            sx={{
              display: 'flex',
              mb: 1.5,
            }}
          >
            {icon}
            <Typography variant="h6" fontWeight="700" component="div" sx={{ mx: 1 }}>
              {title}
            </Typography>
          </Box>
          {button}
        </div>

        {children}
      </CardContent>
    </Card>
  );
};

type LayoutActionButtonProps = {
  Icon: React.ComponentType<{
    fill?: string;
    primaryFill?: string;
    width?: string | number;
    height?: string | number;
  }>;
  label: string;
  action: () => void;
  description: React.ReactNode;
  isShown: boolean;
  alwaysShowLabel?: boolean;
};

export const LayoutActionButton = ({
  Icon,
  label,
  action,
  description,
  isShown,
  alwaysShowLabel = false,
}: LayoutActionButtonProps) => {
  const theme = useTheme();
  const iconsProps = actionIconProps(theme);
  const { isDrawerCollapsed } = useSelector((state: RootState) => state.ui);
  const isSmallTablet = useMediaQuery(theme.breakpoints.down('md'));
  const isMobile = useMediaQuery(theme.breakpoints.down('sm'));

  if (!isShown) {
    return null;
  }

  // `describeChild` makes the tooltip the button's accessible description, not
  // its name. Without it, CustomTooltip (which passes MUI a non-string title)
  // sets aria-labelledby on the child while the tooltip is open, so hovering
  // "Cancel" renames the button to its description text.
  if (!alwaysShowLabel && ((isSmallTablet && !isDrawerCollapsed) || isMobile)) {
    return (
      <CustomTooltip title={description} variant="standard" describeChild>
        <ActionButton
          variant="text"
          onClick={action}
          aria-label={label}
          endIcon={<Icon {...iconsProps} />}
        ></ActionButton>
      </CustomTooltip>
    );
  }

  return (
    <ActionButton variant="text" onClick={action} endIcon={<Icon {...iconsProps} />}>
      <CustomTooltip title={description} variant="standard" describeChild>
        <div>{label}</div>
      </CustomTooltip>
    </ActionButton>
  );
};

type LayoutWidgetProps = {
  widget: Widget;
  removeWidget: (key: string) => void;
  isEditMode: boolean;
};

export const LayoutWidget = ({ widget, removeWidget, isEditMode }: LayoutWidgetProps) => {
  const theme = useTheme();
  const iconsProps = layoutIconProps(theme);

  return (
    <>
      {isEditMode && (
        <Box
          justifyContent="end"
          alignItems="center"
          gap="1"
          display="flex"
          backgroundColor={theme.palette.background.default}
        >
          <IconButton aria-label="Remove widget" onClick={() => removeWidget(widget.key)}>
            <DeleteIcon {...iconsProps} {...iconMedium} />
          </IconButton>
          <IconButton aria-label="Drag widget" className="react-grid-dragHandleExample">
            <DragIcon fill={iconsProps.fill} {...iconMedium} />
          </IconButton>
        </Box>
      )}
      {widget.component}
    </>
  );
};
