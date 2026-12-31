import React, { useMemo, useState } from 'react';
import { TooltipIconButton } from '../../utils/TooltipButton';
import {
  ArrowBackIcon as ArrowBack,
  Box,
  ErrorBoundary,
  OperatorDataFormatter,
  Paper,
  styled,
  Typography,
  useHasPermission,
  useResourceCleanData,
} from '@sistent/sistent';
import { Keys } from '@meshery/schemas/permissions';
import { ALL_VIEW } from './resources/config';
import { FALLBACK_MESHERY_IMAGE_PATH } from '@/constants/common';
import {
  getConnectionIconSrc,
  normalizeStaticImagePath,
  type ConnectionMetadataMap,
} from '@/utils/fallback';
import { iconXLarge } from 'css/icons.styles';
import { getK8sContextFromClusterId } from '@/utils/multi-ctx';
import useKubernetesHook from '@/utils/hooks/useKubernetesHook';
import { TooltipWrappedConnectionChip } from '../connections/ConnectionChip';
import ResourceDetailFormatData, { JSONViewFormatter } from './view-component';
import { useRouter } from 'next/router';
import GetKubernetesNodeIcon from './utils';
import { CONNECTION_STATES, CoreConnectionKinds } from '@/utils/Enum';
import { useGetConnectionsQuery } from '@/rtk-query/connection';
import ConsoleActionsCell from '@/components/console/ConsoleActionsCell';

const Container = styled('div')({
  margin: '1rem auto',
});

const Header = styled('div')({
  display: 'flex',
  flexDirection: 'row',
  gap: 10,
  justifyItems: 'center',
  textTransform: 'uppercase',
  fontSize: '.9rem',
  flexWrap: 'wrap',
  alignItems: 'center',
  justifyContent: 'space-between',
});

const HeaderLeft = styled('div')({
  display: 'flex',
  gap: '1rem',
  alignItems: 'center',
});

/** The console actions, then the connection chip they act through. */
const HeaderRight = styled('div')({
  display: 'flex',
  gap: '0.75rem',
  alignItems: 'center',
});

const TitleContainer = styled('div')({
  color: 'inherit',
  cursor: 'pointer',
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'space-between',
});

const TitleContent = styled('div')({
  display: 'inherit',
  alignItems: 'center',
});

type DashboardViewProps = {
  setView: (view: string) => void;
  resource?: Record<string, any> | null;
  k8sConfig: unknown;
  connectionMetadataState?: ConnectionMetadataMap;
};

type DashboardTitleProps = {
  onClick: () => void;
  value: React.ReactNode;
  kind?: string;
  model?: string;
};

const View = ({ setView, resource, k8sConfig, connectionMetadataState }: DashboardViewProps) => {
  const ping = useKubernetesHook();
  const { getResourceCleanData } = useResourceCleanData();
  const router = useRouter();
  const cleanData = useMemo(() => {
    let conditions: { type: string; status: string; reason?: string; message?: string }[] = [];
    let safeResource = resource;
    if (
      (resource?.kind === 'Node' || resource?.component?.kind === 'Node') &&
      typeof resource?.status?.attribute === 'string'
    ) {
      try {
        const parsed = JSON.parse(resource.status.attribute);
        if (Array.isArray(parsed?.conditions)) {
          conditions = parsed.conditions.filter(
            (entry): entry is { type: string; status: string; reason?: string; message?: string } =>
              typeof entry?.type === 'string' && typeof entry?.status === 'string',
          );
          if (conditions.length !== parsed.conditions.length) {
            safeResource = {
              ...resource,
              status: {
                ...resource.status,
                attribute: JSON.stringify({ ...parsed, conditions }),
              },
            };
          }
        } else if (parsed && typeof parsed === 'object') {
          safeResource = {
            ...resource,
            status: {
              ...resource.status,
              attribute: JSON.stringify({ ...parsed, conditions: [] }),
            },
          };
        } else {
          safeResource = {
            ...resource,
            status: { ...resource.status, attribute: '{}' },
          };
        }
      } catch {
        safeResource = {
          ...resource,
          status: { ...resource.status, attribute: '{}' },
        };
      }
    }

    const data = getResourceCleanData({ resource: safeResource, router });
    if (data.kind !== 'Node') return data;

    const readiness = conditions.find(({ type }) => type === 'Ready')?.status;
    const status = readiness === 'True' ? 'Ready' : readiness === 'False' ? 'NotReady' : 'Unknown';

    return {
      ...data,
      status,
      conditions: conditions.map(({ type, status, reason, message }) =>
        [`${type}: ${status}`, reason, message].filter(Boolean).join(' - '),
      ),
    };
  }, [getResourceCleanData, resource, router]);

  const canViewConnections = useHasPermission(Keys.WorkspaceManagementViewConnections);

  // kind is a plain repeated query param (?kind=kubernetes) — not JSON-encoded.
  const { data: connectionsData } = useGetConnectionsQuery(
    {
      page: 0,
      pageSize: 'all',
      search: '',
      order: '',
      status: '',
      kind: CoreConnectionKinds.kubernetes,
    },
    {
      skip: !canViewConnections || !resource,
    },
  );

  if (!resource) return null;

  const context = getK8sContextFromClusterId(resource.cluster_id, k8sConfig);
  const connection = canViewConnections
    ? connectionsData?.connections?.find((conn) => conn.id === context?.connectionId)
    : undefined;
  const connectionStatus = connection?.status || CONNECTION_STATES.DISCONNECTED;
  const iconSrc = normalizeStaticImagePath(resource.component_metadata?.styles?.svgColor);

  return (
    <Container>
      <Paper>
        <Box sx={{ padding: '1rem 1.5rem' }}>
          <Header>
            <HeaderLeft>
              <TooltipIconButton
                title="Back"
                placement="left"
                onClick={() => {
                  router.back();
                  setView(ALL_VIEW);
                }}
              >
                <ArrowBack />
              </TooltipIconButton>
              <img
                src={iconSrc || FALLBACK_MESHERY_IMAGE_PATH}
                alt={resource?.kind}
                onError={(event: React.SyntheticEvent<HTMLImageElement>) => {
                  event.currentTarget.src = FALLBACK_MESHERY_IMAGE_PATH;
                }}
                {...iconXLarge}
              />
              <Typography variant="h6">{resource?.metadata?.name}</Typography>
            </HeaderLeft>
            <HeaderRight>
              {/*
               * Consoles open in the shared panel rather than in a tab of their
               * own, so a shell keeps running — and stays reachable — once the user
               * navigates off this resource. It is also the only console surface
               * that docks, floats and minimizes, and Kanvas already opens onto it.
               */}
              <ConsoleActionsCell resource={resource} k8sConfig={k8sConfig} />
              <TooltipWrappedConnectionChip
                title={context?.name}
                width="100%"
                handlePing={
                  context?.connectionId
                    ? () => ping(context?.name, context?.server, context?.connectionId)
                    : undefined
                }
                status={connectionStatus}
                iconSrc={getConnectionIconSrc(
                  connection?.kind || CoreConnectionKinds.kubernetes,
                  connectionMetadataState,
                  normalizeStaticImagePath(
                    (connection as { kindLogo?: string } | undefined)?.kindLogo,
                  )
                    ? (connection as { kindLogo?: string }).kindLogo
                    : (context as { kindLogo?: string } | undefined)?.kindLogo,
                )}
              />
            </HeaderRight>
          </Header>
          <ErrorBoundary>
            <OperatorDataFormatter
              data={cleanData}
              FormatStructuredData={ResourceDetailFormatData}
              ReactJsonFormatter={JSONViewFormatter}
            />
          </ErrorBoundary>
        </Box>
      </Paper>
    </Container>
  );
};

export default View;

export const Title = ({ onClick, value, kind, model }: DashboardTitleProps) => {
  const [isHovered, setHovered] = useState(false);

  return (
    <TitleContainer
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
      style={{ textDecoration: isHovered ? 'underline' : 'none' }}
    >
      <TitleContent onClick={onClick}>
        <div>
          <GetKubernetesNodeIcon kind={kind} model={model} />
        </div>
        <Typography style={{ marginLeft: '0.50rem' }} variant="body2">
          {value}
        </Typography>
      </TitleContent>
    </TitleContainer>
  );
};
