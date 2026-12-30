import React, { useMemo } from 'react';
import { donut } from 'billboard.js';
import BBChart from '../../general/BBChart';
import { dataToColors } from '../../../utils/charts';
import Link from 'next/link';
import { iconSmall } from '../../../css/icons.styles';
import { CustomTextTooltip } from '@/components/meshery-mesh-interface/PatternService/CustomTextTooltip';
import { useGetPatternsQuery } from '@/rtk-query/design';
import { useGetFiltersQuery } from '@/rtk-query/filter';
import { useFetchViewsQuery } from '@/rtk-query/view';
import { Keys } from '@meshery/schemas/permissions';
import { useRouter } from 'next/router';
import { DashboardSection } from '../style';
import ConnectCluster from './ConnectCluster';

import { Box, InfoOutlinedIcon, Typography, useHasPermission, useTheme } from '@sistent/sistent';

type ChartColumn = [string, number];

/**
 * Displays summary counts of Meshery Designs, WASM Filters, and Views.
 * Skips each query unless its respective view permission (`CatalogManagementViewDesigns`
 * / `CatalogManagementViewFilters` / `KanvasViewViews`) is granted.
 */
export default function MesheryConfigurationChart() {
  const router = useRouter();
  const theme = useTheme();
  const canViewDesigns = useHasPermission(Keys.CatalogManagementViewDesigns);
  const canViewFilters = useHasPermission(Keys.CatalogManagementViewFilters);
  const canViewViews = useHasPermission(Keys.KanvasViewViews);

  const { data: patternsData, error: patternsError } = useGetPatternsQuery(
    {
      page: 0,
      pagesize: 1,
    },
    {
      skip: !canViewDesigns,
    },
  );

  const { data: filtersData, error: filtersError } = useGetFiltersQuery(
    {
      page: 0,
      pagesize: 1,
    },
    {
      skip: !canViewFilters,
    },
  );

  const { data: viewsData, error: viewsError } = useFetchViewsQuery(
    {
      page: 0,
      pagesize: 1,
    },
    {
      skip: !canViewViews,
    },
  );

  const chartData = useMemo<ChartColumn[]>(() => {
    const nextChartData: ChartColumn[] = [];

    if (canViewDesigns && !patternsError && patternsData?.patterns) {
      nextChartData.push(['Designs', patternsData.totalCount ?? 0]);
    }

    if (canViewFilters && !filtersError && filtersData?.filters) {
      nextChartData.push(['Filters', filtersData.totalCount ?? 0]);
    }

    if (canViewViews && !viewsError && viewsData?.views) {
      nextChartData.push(['Views', viewsData.totalCount ?? 0]);
    }

    return nextChartData;
  }, [
    canViewDesigns,
    canViewFilters,
    canViewViews,
    filtersData?.filters,
    filtersData?.totalCount,
    filtersError,
    patternsData?.patterns,
    patternsData?.totalCount,
    patternsError,
    viewsData?.totalCount,
    viewsData?.views,
    viewsError,
  ]);

  const chartOptions = useMemo(
    () => ({
      data: {
        columns: chartData,
        type: donut(),
        colors: dataToColors(chartData, theme),
        onclick: (dataPoint: { name: string }) => {
          const isAllowed =
            dataPoint.name === 'Designs'
              ? canViewDesigns
              : dataPoint.name === 'Filters'
                ? canViewFilters
                : false;
          if (!isAllowed) return;
          const routeName = dataPoint.name.charAt(0).toLowerCase() + dataPoint.name.slice(1);
          router.push(`/configuration/${routeName}`);
        },
      },
      arc: {
        cornerRadius: {
          ratio: 0.05,
        },
      },
      donut: {
        title: 'Content\nby Type',
        padAngle: 0.03,
        label: {
          format: (value: number) => value,
        },
      },
      tooltip: {
        format: {
          value: (value: number) => value,
        },
      },
    }),
    [chartData, canViewDesigns, canViewFilters, router, theme],
  );

  const section = (
    <DashboardSection>
      <div style={{ display: 'flex', justifyContent: 'space-between' }}>
        <Typography variant="h6" gutterBottom>
          Configuration
        </Typography>
        <div onClick={(e) => e.stopPropagation()}>
          <CustomTextTooltip
            placement="left"
            title={`Meshery Designs are descriptive, declarative characterizations of how your Kubernetes infrastructure should be configured. [Learn more](https://docs.meshery.io/concepts/logical/designs)`}
          >
            <div>
              <InfoOutlinedIcon
                color={theme.palette.icon.default}
                style={{ ...iconSmall, marginLeft: '0.5rem', cursor: 'pointer' }}
              />
            </div>
          </CustomTextTooltip>
        </div>
      </div>
      <Box
        sx={{
          display: 'flex',
          justifyContent: 'center',
          alignItems: 'center',
          alignContent: 'center',
          height: '100%',
        }}
      >
        {!canViewDesigns && !canViewFilters && !canViewViews ? (
          <Typography variant="body1" align="center">
            You do not have permission to view Designs, Filters, or Views.
          </Typography>
        ) : chartData.length > 0 ? (
          <BBChart options={chartOptions} />
        ) : (
          <ConnectCluster message={'No connections found in your clusters'} />
        )}
      </Box>
    </DashboardSection>
  );

  let configurationHref: string | null = null;
  if (canViewDesigns) {
    configurationHref = '/configuration/designs';
  } else if (canViewFilters) {
    configurationHref = '/configuration/filters';
  }

  return configurationHref ? (
    <Link href={configurationHref} style={{ textDecoration: 'none' }}>
      {section}
    </Link>
  ) : (
    section
  );
}
