import React from 'react';
import { FlipCard } from '../lifecycle/general';
import { useGetEnvironmentConnectionsQuery } from '../../rtk-query/environments';

import { Keys } from '@meshery/schemas/permissions';
import {
  DeleteIcon,
  EditIcon,
  Grid2,
  SyncAltIcon,
  useTheme,
  IconButton,
  CustomTooltip,
} from '@sistent/sistent';
import { iconMedium } from '../../css/icons.styles';

import {
  Name,
  CardWrapper,
  DateLabel,
  DescriptionLabel,
  EmptyDescription,
  TabCount,
  TabTitle,
  PopupButton,
  AllocationButton,
  BulkSelectCheckbox,
  CardTitle,
} from './styles';

export const formattoLongDate = (date) => {
  if (!date) return '-';
  const parsed = new Date(date);
  if (Number.isNaN(parsed.getTime()) || parsed.getUTCFullYear() <= 1) {
    return '-';
  }
  return parsed.toLocaleDateString('en-US', {
    day: 'numeric',
    month: 'long',
    year: 'numeric',
  });
};

export const TransferButton = ({ title, count, onAssign, permissionKey }) => {
  const theme = useTheme();
  return (
    <PopupButton permissionKey={permissionKey} onClick={onAssign}>
      <Grid2>
        <TabCount>{count}</TabCount>
        <TabTitle>{title}</TabTitle>
        <SyncAltIcon
          style={{
            position: 'absolute',
            top: '10px',
            right: '10px',
          }}
          fill={theme.palette.background?.neutral?.default}
        />
      </Grid2>
    </PopupButton>
  );
};

/**
 * Renders a environment card component.
 *
 * @param {Object} props - The component props.
 * @param {Object} props.environmentDetails - The details of the environment.
 * @param {string} props.environmentDetails.name - The name of the environment.
 * @param {string} props.environmentDetails.description - The description of the environment.
 * @param {Function} props.onDelete - Function to delete the environment.
 * @param {Function} props.onEdit - Function to edit the environment.
 * @param {Function} props.onSelect - Function to select environment for bulk actions.
 * @param {Function} props.onAssignConnection - Function to open connection assignment modal open.
 * @param {Array} props.selectedEnvironments - Selected environments list for delete.
 * @param {String} props.classes - Styles property names for classes.
 *
 */

const EnvironmentCard = ({
  environmentDetails,
  selectedEnvironments,
  onDelete,
  onEdit,
  onSelect,
  onAssignConnection,
}) => {
  const theme = useTheme();
  const { data: environmentConnections, isError: isEnvironmentConnectionsError } =
    useGetEnvironmentConnectionsQuery(
      {
        environmentId: environmentDetails.id,
      },
      { skip: !environmentDetails.id },
    );
  const hasEnvironmentConnectionsCount =
    !isEnvironmentConnectionsError && typeof environmentConnections?.totalCount === 'number';
  const environmentConnectionsCount = hasEnvironmentConnectionsCount
    ? environmentConnections.totalCount
    : '—';

  // this allows to handle cases when deletedAt is:
  // - null or undefined (not deleted)
  // - timestamp string (e.g. ISO date)
  // - object in format {Time: timestamp, Valid: boolean} (e.g. gorm.DeletedAt / sql.NullTime)
  const deleted =
    environmentDetails.deletedAt == null
      ? false
      : typeof environmentDetails.deletedAt === 'object' && 'Valid' in environmentDetails.deletedAt
        ? Boolean(environmentDetails.deletedAt.Valid)
        : Boolean(environmentDetails.deletedAt);

  return (
    <>
      <FlipCard
        disableFlip={
          selectedEnvironments?.filter((id) => id == environmentDetails.id).length === 1
            ? true
            : false
        }
        frontComponents={
          <CardWrapper
            sx={{
              minHeight: '320px',
              height: '320px',
              borderRadius: 2,
            }}
          >
            <Grid2 sx={{ display: 'flex', flexDirection: 'row', pb: 1 }}>
              <Name variant="body2" onClick={(e) => e.stopPropagation()}>
                {environmentDetails?.name}
              </Name>
            </Grid2>
            <Grid2
              sx={{
                display: 'flex',
                flexDirection: 'column',
                justifyContent: 'flex-start',
              }}
            >
              <Grid2
                sx={{ display: 'flex', justifyContent: 'flex-start' }}
                size={{
                  xs: 12,
                  sm: 9,
                  md: 12,
                }}
              >
                {environmentDetails.description ? (
                  <DescriptionLabel
                    onClick={(e) => e.stopPropagation()}
                    sx={{
                      marginBottom: { xs: 2, sm: 0 },
                      paddingRight: { sm: 2, lg: 0 },
                      marginTop: '0px',
                    }}
                  >
                    {environmentDetails.description}
                  </DescriptionLabel>
                ) : (
                  <EmptyDescription
                    onClick={(e) => e.stopPropagation()}
                    sx={{ color: 'rgba(122,132,142,1)' }}
                  >
                    No description
                  </EmptyDescription>
                )}
              </Grid2>
              <Grid2
                size={{
                  xs: 12,
                }}
                sx={{
                  paddingTop: '15px',
                  display: 'flex',
                  alignItems: 'flex-end',
                  justifyContent: 'flex-end',
                  gap: '10px',
                }}
              >
                <AllocationButton onClick={(e) => e.stopPropagation()}>
                  <TransferButton
                    title={
                      isEnvironmentConnectionsError
                        ? 'Connections unavailable'
                        : hasEnvironmentConnectionsCount
                          ? 'Assigned Connections'
                          : 'Connections loading'
                    }
                    count={environmentConnectionsCount}
                    onAssign={onAssignConnection}
                    permissionKey={Keys.WorkspaceManagementViewConnections}
                  />
                </AllocationButton>
                {/* temporary disable workspace allocation button  */}
                {/* {false && (
                  <AllocationButton onClick={(e) => e.stopPropagation()}>
                    <TransferButton
                      title="Assigned Workspaces"
                      count={
                        environmentDetails.workspaces ? environmentDetails.workspaces?.length : 0
                      }
                      onAssign={onAssignConnection}
                      disabled={false} // TODO: re-enable with permissionKey={Keys.WorkspaceManagementViewWorkspace}
                    />
                  </AllocationButton>
                )} */}
              </Grid2>
            </Grid2>
          </CardWrapper>
        }
        backComponents={
          <CardWrapper
            elevation={2}
            sx={{
              minHeight: '320px',
              background: 'linear-gradient(180deg, #007366 0%, #000 100%)',
            }}
          >
            <Grid2 sx={{ display: 'flex', flexDirection: 'row' }} size={{ xs: 12 }}>
              <Grid2 sx={{ display: 'flex', alignItems: 'flex-start' }} size={{ xs: 6 }}>
                <BulkSelectCheckbox
                  onClick={(e) => e.stopPropagation()}
                  onChange={onSelect}
                  disabled={deleted ? true : false}
                />
                <CardTitle
                  sx={{ color: 'white' }}
                  variant="body2"
                  onClick={(e) => e.stopPropagation()}
                >
                  {environmentDetails?.name}
                </CardTitle>
              </Grid2>
              <Grid2
                size={{ xs: 6 }}
                sx={{
                  display: 'flex',
                  alignItems: 'flex-start',
                  justifyContent: 'flex-end',
                }}
              >
                <CustomTooltip title="Edit">
                  <IconButton
                    onClick={(ev) => {
                      ev.stopPropagation();
                      onEdit(ev);
                    }}
                    sx={{ color: 'white' }}
                    disabled={
                      selectedEnvironments?.filter((id) => id == environmentDetails.id).length === 1
                    }
                    permissionKey={Keys.WorkspaceManagementEditEnvironment}
                  >
                    <EditIcon
                      style={{
                        ...iconMedium,
                        margin: '0 2px',
                        opacity:
                          selectedEnvironments?.filter((id) => id == environmentDetails.id)
                            .length === 1
                            ? 0.5
                            : 1,
                      }}
                      fill={theme.palette.common.white}
                    />
                  </IconButton>
                </CustomTooltip>
                <CustomTooltip title="Delete">
                  <IconButton
                    onClick={(ev) => {
                      ev.stopPropagation();
                      onDelete(ev);
                    }}
                    sx={{ color: 'white' }}
                    disabled={
                      selectedEnvironments?.filter((id) => id == environmentDetails.id).length === 1
                    }
                    permissionKey={Keys.WorkspaceManagementDeleteEnvironment}
                  >
                    <DeleteIcon
                      style={{
                        ...iconMedium,
                        margin: '0 2px',
                        opacity:
                          selectedEnvironments?.filter((id) => id == environmentDetails.id)
                            .length === 1
                            ? 0.5
                            : 1,
                      }}
                      fill={theme.palette.common.white}
                    />
                  </IconButton>
                </CustomTooltip>
              </Grid2>
            </Grid2>
            <Grid2 sx={{ display: 'flex', flexDirection: 'row', color: 'white' }}>
              <Grid2 size={{ xs: 6 }} sx={{ textAlign: 'left' }}>
                <DateLabel variant="span" onClick={(e) => e.stopPropagation()}>
                  Updated At: {formattoLongDate(environmentDetails?.updatedAt)}
                </DateLabel>
              </Grid2>
              <Grid2 size={{ xs: 6 }} sx={{ textAlign: 'left' }}>
                <DateLabel variant="span" onClick={(e) => e.stopPropagation()}>
                  Created At: {formattoLongDate(environmentDetails?.createdAt)}
                </DateLabel>
              </Grid2>
            </Grid2>
          </CardWrapper>
        }
      />
    </>
  );
};

export default EnvironmentCard;
