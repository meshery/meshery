import type { Route } from '@playwright/test';
import environmentsResponse from './mockData/environments.json';
import connectionsResponse from './mockData/connections.json';

export const mockEnvironmentsApi = async (route: Route): Promise<void> => {
  await route.fulfill({
    status: 200,
    body: JSON.stringify(environmentsResponse),
  });
};

export const mockConnectionsApi = async (route: Route): Promise<void> => {
  await route.fulfill({
    status: 200,
    body: JSON.stringify(connectionsResponse),
  });
};
