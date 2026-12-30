import React, { useMemo, useState } from 'react';
import { Keys } from '@meshery/schemas/permissions';
import { useGetLoggedInUserQuery, useGetProviderCapabilitiesQuery } from '@/rtk-query/user';
import { isLocalProvider } from '@/utils/provider';
import {
  Box,
  CatalogIcon,
  DesignIcon,
  EditIcon,
  GithubIcon,
  useHasPermission,
  useTheme,
  DesignCard,
} from '@sistent/sistent';
import { useGetUserDesignsQuery } from '@/rtk-query/design';
import { MESHERY_CLOUD_PROD } from '@/constants/endpoints';
import WidgetErrorFallback from './WidgetErrorFallback';

type DashboardIconProps = {
  fill?: string;
  primaryFill?: string;
  secondaryFill?: string;
  width?: number | string;
  height?: number | string;
};

type MyDesignsWidgetProps = {
  iconsProps?: DashboardIconProps;
};

const DEFAULT_SORT_ORDER = 'updated_at desc';

const cardData = [
  {
    id: 1,
    title: 'Create a design from scratch',
    image: <EditIcon width={24} fill={'white'} />,
    redirect: '/extension/meshmap',
  },
  {
    id: 2,
    title: 'Choose a template to start with',
    image: <CatalogIcon width={24} />,
    redirect: '/configuration/catalog',
  },
  {
    id: 3,
    title: 'Import design from github',
    image: <GithubIcon width={24} height={24} />,
    redirect: `${MESHERY_CLOUD_PROD}/connect/github/new`,
  },
];

const MyDesignsWidget = ({ iconsProps }: MyDesignsWidgetProps) => {
  const [sortOrder, setSortOrder] = useState(DEFAULT_SORT_ORDER);
  const canViewDesigns = useHasPermission(Keys.CatalogManagementViewDesigns);
  const { data: userData } = useGetLoggedInUserQuery();
  const { data: providerCapabilities } = useGetProviderCapabilitiesQuery();
  const isLocal = isLocalProvider(providerCapabilities);
  const {
    data: patternsData,
    isFetching: isPatternsFetching,
    isError: isPatternsError,
  } = useGetUserDesignsQuery(
    {
      expandUser: true,
      page: 0,
      pagesize: 7,
      order: sortOrder,
      userId: userData?.id,
      metrics: true,
    },
    { skip: !canViewDesigns || !userData?.id || !providerCapabilities || isLocal },
  );
  const theme = useTheme();

  const resources = useMemo(
    () =>
      canViewDesigns
        ? (patternsData?.patterns?.map((pattern) => ({
            name: pattern.name,
            timestamp: pattern.updatedAt,
            link: `/extension/meshmap?mode=design&design=${pattern.id}`,
            icon: (
              <DesignIcon
                width="15px"
                height="15px"
                primaryFill="currentColor"
                secondaryFill="currentColor"
              />
            ),
          })) ?? [])
        : [],
    [canViewDesigns, patternsData?.patterns],
  );

  if (canViewDesigns && isPatternsError) {
    return (
      <WidgetErrorFallback
        widgetTitle="My Recent Designs"
        message="Unable to load your designs. Please try again later."
      />
    );
  }

  return (
    <Box
      sx={{
        height: '100%',
        '& > .MuiPaper-root': {
          overflow: 'auto',
        },
      }}
    >
      <DesignCard
        isPatternsFetching={canViewDesigns && isPatternsFetching}
        cardData={cardData}
        resources={resources}
        icon={
          <DesignIcon
            {...iconsProps}
            fill={theme.palette.icon.default}
            primaryFill={theme.palette.icon.default}
            secondaryFill={theme.palette.icon.default}
          />
        }
        title="MY RECENT DESIGNS"
        actionButton={true}
        href={`${MESHERY_CLOUD_PROD}/catalog/content/my-designs`}
        btnTitle="See All Designs"
        sortOrder={sortOrder}
        setSortOrder={setSortOrder}
      />
    </Box>
  );
};

export default MyDesignsWidget;
