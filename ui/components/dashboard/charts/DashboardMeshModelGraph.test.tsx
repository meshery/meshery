import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi, beforeEach } from 'vitest';

let modelsCount = 1;
let componentsCount = 2;
let relationshipsCount = 3;
let registrantsCount = 4;
let categorySummary: Record<string, number> = {};

const bbChartSpy = vi.fn();
const canSpy = vi.fn((_key?: unknown) => true);
const routerPushSpy = vi.fn();
const getMeshModelsSpy = vi.fn();
const getComponentsSpy = vi.fn();
const getRelationshipsSpy = vi.fn();
const getRegistrantsSpy = vi.fn();
const getCategoriesSummarySpy = vi.fn();

vi.mock('billboard.js', () => ({ donut: () => 'donut' }));

vi.mock('../../general/BBChart', () => ({
  default: (props: { options: unknown }) => {
    bbChartSpy(props.options);
    return <div data-testid="bb-chart" />;
  },
}));

vi.mock('../../../utils/charts', () => ({ dataToColors: () => ({}) }));

vi.mock('next/link', () => ({
  default: ({
    children,
    href,
    style,
  }: {
    children: React.ReactNode;
    href: string;
    style?: React.CSSProperties;
  }) => (
    <a href={href} style={style}>
      {children}
    </a>
  ),
}));

vi.mock('../../../css/icons.styles', () => ({ iconSmall: {} }));

vi.mock('@/components/meshery-mesh-interface/PatternService/CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

vi.mock('@/rtk-query/meshModel', () => ({
  useGetMeshModelsQuery: (...args: unknown[]) => {
    return getMeshModelsSpy(...args) ?? { data: { totalCount: modelsCount } };
  },
  useGetComponentsQuery: (...args: unknown[]) => {
    return getComponentsSpy(...args) ?? { data: { totalCount: componentsCount } };
  },
  useGetRelationshipsQuery: (...args: unknown[]) => {
    return getRelationshipsSpy(...args) ?? { data: { totalCount: relationshipsCount } };
  },
  useGetRegistrantsQuery: (...args: unknown[]) => {
    return getRegistrantsSpy(...args) ?? { data: { totalCount: registrantsCount } };
  },
  useGetCategoriesSummary: (...args: unknown[]) => {
    getCategoriesSummarySpy(...args);
    return categorySummary;
  },
}));

vi.mock('next/router', () => ({ useRouter: () => ({ push: routerPushSpy }) }));

vi.mock('../style', () => ({
  DashboardSection: ({ children }: { children?: React.ReactNode }) => <section>{children}</section>,
}));

vi.mock('@sistent/sistent', () => ({
  Button: 'button',
  CircularProgress: 'progress',
  Grid2: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  InfoOutlinedIcon: () => <svg data-testid="info-icon" />,
  Typography: ({ children }: { children?: React.ReactNode }) => <p>{children}</p>,
  useTheme: () => ({ palette: { icon: { default: '#000' } } }),
  // Forward the requested key so tests can pin *which* permission the Registry
  // link authorizes against, not just that it asked for one.
  useHasPermission: (key: unknown) => canSpy(key),
}));

import { Keys } from '@meshery/schemas/permissions';
import MeshModelGraph from './DashboardMeshModelGraph';

describe('DashboardMeshModelGraph', () => {
  beforeEach(() => {
    bbChartSpy.mockReset();
    routerPushSpy.mockReset();
    getMeshModelsSpy.mockClear();
    getComponentsSpy.mockClear();
    getRelationshipsSpy.mockClear();
    getRegistrantsSpy.mockClear();
    getCategoriesSummarySpy.mockClear();
    canSpy.mockClear();
    canSpy.mockReturnValue(true);
    modelsCount = 1;
    componentsCount = 2;
    relationshipsCount = 3;
    registrantsCount = 4;
    categorySummary = { Networking: 5, Security: 3 };
  });

  it('shows loading while retrying a missing count', async () => {
    const data = undefined;
    const refetch = vi.fn();
    getMeshModelsSpy.mockReturnValueOnce({ data, isError: true, error: { status: 503 }, refetch });
    const { rerender } = render(<MeshModelGraph />);
    expect(bbChartSpy).not.toHaveBeenCalledWith(
      expect.objectContaining({
        data: expect.objectContaining({ columns: expect.arrayContaining([['Models', 0]]) }),
      }),
    );
    expect(screen.getByRole('alert')).toHaveTextContent('Could not load registry counts');
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(refetch).toHaveBeenCalledOnce();

    getMeshModelsSpy.mockReturnValueOnce({
      data,
      isFetching: true,
      isLoading: false,
      isError: false,
    });
    rerender(<MeshModelGraph />);
    expect(screen.getByLabelText('Loading registry counts')).toBeInTheDocument();
    expect(screen.getAllByTestId('bb-chart')).toHaveLength(1);

    rerender(<MeshModelGraph />);
    expect(screen.queryByLabelText('Loading registry counts')).not.toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(bbChartSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        data: expect.objectContaining({ columns: expect.arrayContaining([['Models', 1]]) }),
      }),
    );
  });

  it('keeps cached counts visible during a refresh and after it fails', () => {
    const data = { totalCount: 7 };
    const cachedChart = expect.objectContaining({
      data: expect.objectContaining({ columns: expect.arrayContaining([['Models', 7]]) }),
    });
    getMeshModelsSpy.mockReturnValueOnce({ data, isFetching: true });
    const { rerender } = render(<MeshModelGraph />);
    expect(screen.getByLabelText('Loading registry counts')).toBeVisible();
    expect(screen.getAllByTestId('bb-chart')).toHaveLength(2);
    expect(bbChartSpy).toHaveBeenCalledWith(cachedChart);

    bbChartSpy.mockClear();
    getMeshModelsSpy.mockReturnValueOnce({ data, isError: true });
    rerender(<MeshModelGraph />);
    expect(screen.queryByLabelText('Loading registry counts')).not.toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(bbChartSpy).toHaveBeenCalledWith(cachedChart);
  });

  it('retries exactly the two failed requests', async () => {
    const models = vi.fn();
    const components = vi.fn();
    const relationships = vi.fn();
    const registrants = vi.fn();
    getMeshModelsSpy.mockReturnValueOnce({ isError: true, refetch: models });
    getComponentsSpy.mockReturnValueOnce({ data: { totalCount: 2 }, refetch: components });
    getRelationshipsSpy.mockReturnValueOnce({ isError: true, refetch: relationships });
    getRegistrantsSpy.mockReturnValueOnce({ data: { totalCount: 4 }, refetch: registrants });

    render(<MeshModelGraph />);
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(models).toHaveBeenCalledOnce();
    expect(relationships).toHaveBeenCalledOnce();
    expect(components).not.toHaveBeenCalled();
    expect(registrants).not.toHaveBeenCalled();
  });
  it('waits for the models count and accepts a successful zero', () => {
    getMeshModelsSpy.mockReturnValueOnce({ isFetching: true });
    const { rerender } = render(<MeshModelGraph />);
    expect(screen.getByLabelText('Loading registry counts')).toBeInTheDocument();
    modelsCount = 0;
    rerender(<MeshModelGraph />);
    expect(screen.queryByLabelText('Loading registry counts')).not.toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getAllByTestId('bb-chart')).toHaveLength(2);
  });
  it('authorizes the Registry link against MesherySystemViewRegistry', () => {
    render(<MeshModelGraph />);
    expect(canSpy).toHaveBeenCalledWith(Keys.MesherySystemViewRegistry);
    expect(getMeshModelsSpy).toHaveBeenCalledWith(
      { params: { page: 0, pagesize: '1' } },
      { skip: false },
    );
    expect(getComponentsSpy).toHaveBeenCalledWith(
      { params: { page: 0, pagesize: '1' } },
      { skip: false },
    );
    expect(getRelationshipsSpy).toHaveBeenCalledWith(
      { params: { page: 0, pagesize: '1' } },
      { skip: false },
    );
    expect(getRegistrantsSpy).toHaveBeenCalledWith(
      { params: { page: 0, pagesize: '1' } },
      { skip: false },
    );
    expect(getCategoriesSummarySpy).toHaveBeenCalledWith({ skip: false });
    expect(screen.getAllByRole('link').map((link) => link.getAttribute('href'))).toEqual(
      expect.arrayContaining([
        '/settings?settingsCategory=Registry',
        '/settings?settingsCategory=Registry&tab=Models',
      ]),
    );
  });

  it('omits Registry links and skips all registry queries when the registry permission is denied', async () => {
    const user = userEvent.setup();
    canSpy.mockReturnValue(false);
    render(<MeshModelGraph />);
    expect(screen.queryAllByRole('link')).toHaveLength(0);
    await user.tab();
    expect(document.activeElement).toBe(document.body);
    expect(getMeshModelsSpy).toHaveBeenCalledWith(
      { params: { page: 0, pagesize: '1' } },
      { skip: true },
    );
    expect(getComponentsSpy).toHaveBeenCalledWith(
      { params: { page: 0, pagesize: '1' } },
      { skip: true },
    );
    expect(getRelationshipsSpy).toHaveBeenCalledWith(
      { params: { page: 0, pagesize: '1' } },
      { skip: true },
    );
    expect(getRegistrantsSpy).toHaveBeenCalledWith(
      { params: { page: 0, pagesize: '1' } },
      { skip: true },
    );
    expect(getCategoriesSummarySpy).toHaveBeenCalledWith({ skip: true });

    const callArgs = bbChartSpy.mock.calls.map((c) => c[0]) as Array<{
      data: { columns: Array<[string, number]>; onclick: (d?: { name: string }) => void };
    }>;
    const registryCall = callArgs.find((call) => call.data.columns.some(([k]) => k === 'Models'));
    const categoryCall = callArgs.find((call) => !call.data.columns.some(([k]) => k === 'Models'));
    expect(registryCall?.data.columns).toEqual([
      ['Models', 0],
      ['Components', 0],
      ['Relationships', 0],
      ['Registrants', 0],
    ]);
    expect(categoryCall?.data.columns).toEqual([]);
    registryCall?.data.onclick({ name: 'Models' });
    categoryCall?.data.onclick();
    expect(routerPushSpy).not.toHaveBeenCalled();
  });

  it('renders both subcharts (Models by Category and Registry)', () => {
    render(<MeshModelGraph />);
    expect(screen.getAllByTestId('bb-chart')).toHaveLength(2);
    expect(screen.getByText('Models by Category')).toBeInTheDocument();
    expect(screen.getByText('Registry')).toBeInTheDocument();
  });

  it('passes the registry counts into the Registry donut chart', () => {
    render(<MeshModelGraph />);
    // The Registry chart is the second BBChart rendered (after Models by Category).
    const callArgs = bbChartSpy.mock.calls.map((c) => c[0]) as Array<{
      data: { columns: Array<[string, number]> };
    }>;
    // One of the calls includes Models/Components/Relationships/Registrants
    const registryCall = callArgs.find((call) => call.data.columns.some(([k]) => k === 'Models'));
    expect(registryCall).toBeDefined();
    expect(registryCall!.data.columns).toEqual([
      ['Models', 1],
      ['Components', 2],
      ['Relationships', 3],
      ['Registrants', 4],
    ]);
  });

  it('passes the category summary into the Models by Category chart', () => {
    render(<MeshModelGraph />);
    const callArgs = bbChartSpy.mock.calls.map((c) => c[0]) as Array<{
      data: { columns: Array<[string, number]> };
    }>;
    const categoryCall = callArgs.find((call) =>
      call.data.columns.some(([k]) => k === 'Networking'),
    );
    expect(categoryCall).toBeDefined();
    const map = Object.fromEntries(categoryCall!.data.columns);
    expect(map).toEqual({ Networking: 5, Security: 3 });
  });

  it('falls back to 0 counts when the queries return undefined data', () => {
    modelsCount = 0;
    componentsCount = 0;
    relationshipsCount = 0;
    registrantsCount = 0;
    render(<MeshModelGraph />);
    const callArgs = bbChartSpy.mock.calls.map((c) => c[0]) as Array<{
      data: { columns: Array<[string, number]> };
    }>;
    const registryCall = callArgs.find((call) => call.data.columns.some(([k]) => k === 'Models'));
    expect(registryCall!.data.columns).toEqual([
      ['Models', 0],
      ['Components', 0],
      ['Relationships', 0],
      ['Registrants', 0],
    ]);
  });
});
