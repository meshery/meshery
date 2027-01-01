import React, { useMemo, useState } from 'react';
import {
  Box,
  Button,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Typography,
} from '@sistent/sistent';
import CheckIcon from '@/assets/icons/CheckIcon';
import AlertIcon from '@/assets/icons/AlertIcon';
import CrossCircleIcon from '@/assets/icons/CrossCircleIcon';
import KubernetesIcon from '@/assets/icons/KubernetesIcon';
import { useTheme } from '@/theme';
import {
  CapacityCard,
  CapacityHeader,
  CapacityOverviewGrid,
  DifferenceText,
  HeaderContainer,
  MetricsGrid,
  NoticeCard,
  ProgressBarContainer,
  ProgressBarFill,
  RootContainer,
  StatusChipStyled,
  SubtitleContainer,
  SummaryCard,
  TableCard,
} from './ResourceCapacity.styles';

export interface WorkloadSchedulingEstimate {
  name: string;
  kind: string;
  replicas: number;
  cpuRequest: string;
  memoryRequest: string;
  cpuMillicores?: number;
  memoryBytes?: number;
  estimate: 'likely_to_fit' | 'review' | 'over_capacity' | 'unknown' | string;
}

export interface ResourceMetricComparison {
  requiredFormatted: string;
  availableFormatted: string;
  differenceFormatted: string;
  requiredValue?: number;
  availableValue?: number;
  percentage: number;
  status: 'within_capacity' | 'over_capacity' | 'unknown' | string;
  isUnknown?: boolean;
}

export interface ResourceCapacityPreview {
  clusterId?: string;
  clusterName?: string;
  workloadCount?: number;
  estimatedPods?: number;
  cpu?: ResourceMetricComparison;
  memory?: ResourceMetricComparison;
  workloads?: WorkloadSchedulingEstimate[];
  warnings?: string[];
  status?: string;
}

export interface ResourceCapacityProps {
  resourceCapacity?: Record<string, ResourceCapacityPreview> | ResourceCapacityPreview;
  selectedClusterId?: string;
  onSelectCluster?: (clusterId: string) => void;
  onRefresh?: () => void;
  onContinueDeployment?: () => void;
  isLoading?: boolean;
}

const SINGLE_PREVIEW_FIELDS = [
  'cpu',
  'memory',
  'workloads',
  'status',
  'warnings',
  'clusterId',
  'clusterName',
  'workloadCount',
  'estimatedPods',
] as const;

const isSinglePreviewObject = (
  value: Record<string, ResourceCapacityPreview> | ResourceCapacityPreview,
): value is ResourceCapacityPreview => SINGLE_PREVIEW_FIELDS.some((field) => field in value);

const isUnknownStatus = (status?: string) => status === 'unknown' || status === 'StatusUnknown';

const isMetricUnavailable = (metric: ResourceMetricComparison) =>
  Boolean(metric.isUnknown || isUnknownStatus(metric.status));

const formatEstimateLabel = (estimate: string) => {
  switch (estimate) {
    case 'likely_to_fit':
      return 'Likely to fit';
    case 'review':
      return 'Review';
    case 'over_capacity':
      return 'Exceeds capacity';
    default:
      return 'Unknown';
  }
};

const formatCapacityStatusLabel = (status: string) => {
  switch (status) {
    case 'within_capacity':
      return 'Within capacity';
    case 'over_capacity':
      return 'Over capacity';
    default:
      return 'Unknown';
  }
};

interface ResourceMetricCardProps {
  title: string;
  metric: ResourceMetricComparison;
  defaultZeroFormatted: string;
  testIdPrefix: 'cpu' | 'memory';
}

const ResourceMetricCard: React.FC<ResourceMetricCardProps> = ({
  title,
  metric,
  defaultZeroFormatted,
  testIdPrefix,
}) => {
  const theme = useTheme();
  const unavailable = isMetricUnavailable(metric);
  const effectiveStatus = unavailable ? 'unknown' : metric.status;

  return (
    <CapacityCard status={effectiveStatus} data-testid={`capacity-card-${testIdPrefix}`}>
      <CapacityHeader>
        <Typography variant="subtitle2" fontWeight={600} color="textSecondary">
          {title}
        </Typography>
        <StatusChipStyled
          statusType={effectiveStatus}
          label={formatCapacityStatusLabel(effectiveStatus)}
          data-testid={`chip-${testIdPrefix}-status`}
        />
      </CapacityHeader>

      <Box sx={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline' }}>
        <Typography variant="h4" fontWeight={700} data-testid={`${testIdPrefix}-required-value`}>
          {metric.requiredFormatted || defaultZeroFormatted}
        </Typography>
        <Typography
          variant="body2"
          color="textSecondary"
          data-testid={`${testIdPrefix}-available-value`}
        >
          Estimated available:{' '}
          {unavailable ? 'Unavailable' : metric.availableFormatted || defaultZeroFormatted}
        </Typography>
      </Box>

      {!unavailable && (
        <Box sx={{ display: 'flex', alignItems: 'center', gap: 1.5 }}>
          <ProgressBarContainer>
            <ProgressBarFill percentage={metric.percentage} status={effectiveStatus} />
          </ProgressBarContainer>
          <Typography
            variant="caption"
            fontWeight={600}
            sx={{ minWidth: 40 }}
            data-testid={`${testIdPrefix}-percentage`}
          >
            {metric.percentage}%
          </Typography>
        </Box>
      )}

      {metric.differenceFormatted && (
        <DifferenceText status={effectiveStatus} data-testid={`${testIdPrefix}-difference`}>
          {unavailable ? (
            <AlertIcon fill={theme.palette.text.secondary} height={16} width={16} />
          ) : effectiveStatus === 'over_capacity' ? (
            <AlertIcon fill={theme.palette.warning.main} height={16} width={16} />
          ) : (
            <CheckIcon fill={theme.palette.success.main} height={16} width={16} />
          )}
          {metric.differenceFormatted}
        </DifferenceText>
      )}
    </CapacityCard>
  );
};

export const ResourceCapacity: React.FC<ResourceCapacityProps> = ({
  resourceCapacity,
  selectedClusterId: controlledClusterId,
  onSelectCluster,
  onRefresh,
  onContinueDeployment,
  isLoading = false,
}) => {
  const theme = useTheme();

  // Normalize previews into an array of ResourceCapacityPreview
  const previews: ResourceCapacityPreview[] = useMemo(() => {
    if (!resourceCapacity || typeof resourceCapacity !== 'object') return [];

    if (isSinglePreviewObject(resourceCapacity)) {
      return [resourceCapacity];
    }

    // Dictionary keyed by cluster/context ID
    return Object.entries(resourceCapacity)
      .filter(([, val]) => Boolean(val && typeof val === 'object'))
      .map(([key, val]) => {
        const p = val as ResourceCapacityPreview;
        return {
          ...p,
          clusterId: p.clusterId || key,
          clusterName: p.clusterName || key,
        };
      });
  }, [resourceCapacity]);

  const [internalClusterId, setInternalClusterId] = useState<string>(() =>
    previews.length > 0 ? previews[0].clusterId || '' : '',
  );

  const selectedClusterId =
    controlledClusterId !== undefined ? controlledClusterId : internalClusterId;

  const handleSelectCluster = (clusterId: string) => {
    if (onSelectCluster) {
      onSelectCluster(clusterId);
    } else {
      setInternalClusterId(clusterId);
    }
  };

  const activePreview = useMemo(() => {
    if (previews.length === 0) return null;
    const found = previews.find((p) => p.clusterId === selectedClusterId);
    return found || previews[0];
  }, [previews, selectedClusterId]);

  const actionsFooter = (onRefresh || onContinueDeployment) && (
    <Box sx={{ display: 'flex', justifyContent: 'flex-end', gap: 1.5, mt: 1 }}>
      {onRefresh && (
        <Button
          variant="outlined"
          size="small"
          onClick={onRefresh}
          disabled={isLoading}
          data-testid="btn-refresh-capacity"
        >
          {isLoading ? 'Refreshing...' : 'Refresh cluster data'}
        </Button>
      )}
      {onContinueDeployment && (
        <Button
          variant="contained"
          size="small"
          color="primary"
          onClick={onContinueDeployment}
          data-testid="btn-continue-deployment"
        >
          Continue to deployment →
        </Button>
      )}
    </Box>
  );

  if (!activePreview) {
    return (
      <RootContainer data-testid="resource-capacity-unavailable">
        <NoticeCard>
          <AlertIcon fill={theme.palette.warning.main} height={20} width={20} />
          <Box>
            <Typography variant="subtitle2" fontWeight={600}>
              Cluster Capacity Unavailable
            </Typography>
            <Typography variant="body2" color="textSecondary">
              Resource capacity metrics have not yet been synchronized from MeshSync or no target
              cluster is selected.
            </Typography>
          </Box>
        </NoticeCard>
        {actionsFooter}
      </RootContainer>
    );
  }

  const {
    clusterName = 'Unknown Cluster',
    workloadCount = 0,
    estimatedPods = 0,
    cpu,
    memory,
    workloads = [],
    warnings = [],
    status,
  } = activePreview;

  const previewUnknown = isUnknownStatus(status);

  return (
    <RootContainer data-testid="resource-capacity-container">
      {/* Header and Cluster Selector */}
      <HeaderContainer>
        <Box>
          <Typography variant="h6" fontWeight={700}>
            Resource Capacity & Scheduling Preview
          </Typography>
          <SubtitleContainer>
            <Typography variant="body2" color="textSecondary">
              Estimate whether this design can fit on the selected Kubernetes cluster.
            </Typography>
          </SubtitleContainer>
        </Box>

        {previews.length > 1 && (
          <Box sx={{ display: 'flex', gap: 1, alignItems: 'center' }}>
            <Typography variant="caption" color="textSecondary">
              Cluster:
            </Typography>
            {previews.map((p) => (
              <Button
                key={p.clusterId}
                size="small"
                variant={p.clusterId === activePreview.clusterId ? 'contained' : 'outlined'}
                onClick={() => handleSelectCluster(p.clusterId || '')}
              >
                {p.clusterName || p.clusterId}
              </Button>
            ))}
          </Box>
        )}
      </HeaderContainer>

      {previewUnknown && (
        <NoticeCard data-testid="status-unknown-notice">
          <AlertIcon fill={theme.palette.warning.main} height={20} width={20} />
          <Box>
            <Typography variant="subtitle2" fontWeight={600}>
              Cluster Capacity Metrics Unavailable
            </Typography>
            <Typography variant="body2" color="textSecondary">
              Cluster node capacity data has not yet been synchronized from MeshSync. Showing
              authored workload request totals until cluster metrics become available.
            </Typography>
          </Box>
        </NoticeCard>
      )}

      {/* Top Summary Cards */}
      <MetricsGrid>
        <SummaryCard data-testid="summary-card-workloads">
          <Box sx={{ display: 'flex', flexDirection: 'column' }}>
            <Typography variant="caption" color="textSecondary">
              Workloads
            </Typography>
            <Typography variant="h5" fontWeight={700} data-testid="metric-workload-count">
              {workloadCount}
            </Typography>
          </Box>
        </SummaryCard>

        <SummaryCard data-testid="summary-card-pods">
          <Box sx={{ display: 'flex', flexDirection: 'column' }}>
            <Typography variant="caption" color="textSecondary">
              Pods (estimated)
            </Typography>
            <Typography variant="h5" fontWeight={700} data-testid="metric-pod-count">
              {estimatedPods}
            </Typography>
          </Box>
        </SummaryCard>

        <SummaryCard accentColor={theme.palette.primary.main} data-testid="summary-card-cluster">
          <KubernetesIcon height={28} width={28} />
          <Box sx={{ display: 'flex', flexDirection: 'column' }}>
            <Typography variant="caption" color="textSecondary">
              Cluster
            </Typography>
            <Typography variant="subtitle1" fontWeight={700} data-testid="metric-cluster-name">
              {clusterName}
            </Typography>
          </Box>
        </SummaryCard>
      </MetricsGrid>

      {/* Resource Capacity Overview */}
      {(cpu || memory) && (
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1.5 }}>
          <Typography variant="subtitle1" fontWeight={700}>
            Resource capacity overview
          </Typography>

          <CapacityOverviewGrid>
            {cpu && (
              <ResourceMetricCard
                title="CPU requests"
                metric={cpu}
                defaultZeroFormatted="0 cores"
                testIdPrefix="cpu"
              />
            )}
            {memory && (
              <ResourceMetricCard
                title="Memory requests"
                metric={memory}
                defaultZeroFormatted="0 GiB"
                testIdPrefix="memory"
              />
            )}
          </CapacityOverviewGrid>
        </Box>
      )}

      {/* Workload Scheduling Estimate Table */}
      <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1.5 }}>
        <Typography variant="subtitle1" fontWeight={700}>
          Workload scheduling estimate
        </Typography>

        <TableCard>
          <TableContainer>
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell sx={{ fontWeight: 600 }}>Workload</TableCell>
                  <TableCell sx={{ fontWeight: 600 }}>Kind</TableCell>
                  <TableCell sx={{ fontWeight: 600 }} align="center">
                    Replicas
                  </TableCell>
                  <TableCell sx={{ fontWeight: 600 }}>CPU request</TableCell>
                  <TableCell sx={{ fontWeight: 600 }}>Memory request</TableCell>
                  <TableCell sx={{ fontWeight: 600 }}>Estimate</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {workloads.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={6} align="center" sx={{ py: 3, color: 'text.secondary' }}>
                      No deployable Kubernetes workloads detected in this design.
                    </TableCell>
                  </TableRow>
                ) : (
                  workloads.map((w, idx) => (
                    <TableRow key={`${w.name}-${w.kind}-${idx}`} hover>
                      <TableCell sx={{ fontWeight: 500 }}>{w.name}</TableCell>
                      <TableCell color="textSecondary">{w.kind}</TableCell>
                      <TableCell align="center">{w.replicas}</TableCell>
                      <TableCell>{w.cpuRequest}</TableCell>
                      <TableCell>{w.memoryRequest}</TableCell>
                      <TableCell>
                        <StatusChipStyled
                          statusType={w.estimate}
                          label={formatEstimateLabel(w.estimate)}
                          icon={
                            w.estimate === 'likely_to_fit' ? (
                              <CheckIcon height={14} width={14} fill="currentColor" />
                            ) : w.estimate === 'over_capacity' ? (
                              <CrossCircleIcon height={14} width={14} fill="currentColor" />
                            ) : (
                              <AlertIcon height={14} width={14} fill="currentColor" />
                            )
                          }
                        />
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </TableContainer>
        </TableCard>
      </Box>

      {/* Warnings & Disclaimer */}
      {warnings.length > 0 && (
        <NoticeCard sx={{ backgroundColor: 'action.hover' }}>
          <AlertIcon fill={theme.palette.warning.main} height={18} width={18} />
          <Box>
            <Typography variant="subtitle2" fontWeight={600}>
              Workload Warnings
            </Typography>
            {warnings.map((warn, i) => (
              <Typography key={i} variant="caption" display="block" color="textSecondary">
                • {warn}
              </Typography>
            ))}
          </Box>
        </NoticeCard>
      )}

      <NoticeCard>
        <Box sx={{ display: 'flex', alignItems: 'center', gap: 1 }}>
          <Typography variant="caption" color="textSecondary">
            ℹ️ This is an estimate based on resource requests and current cluster information.
            Kubernetes scheduling may also depend on node selectors, affinity, taints and
            tolerations.
          </Typography>
        </Box>
      </NoticeCard>

      {actionsFooter}
    </RootContainer>
  );
};

export default ResourceCapacity;
