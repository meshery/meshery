import React from 'react';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { SistentThemeProvider, useTheme } from '@sistent/sistent';
import { afterEach, describe, expect, it, vi } from 'vitest';
import PingStatus from './PingStatus';

afterEach(() => {
  cleanup();
});

const renderPingStatus = (
  props: React.ComponentProps<typeof PingStatus>,
  themeProbe?: React.ReactNode,
) =>
  render(
    <SistentThemeProvider initialMode="light">
      {themeProbe}
      <PingStatus {...props} />
    </SistentThemeProvider>,
  );

const normalizeCssColor = (color: string) => {
  if (!color.startsWith('#') || color.length !== 7) {
    return color;
  }

  const red = Number.parseInt(color.slice(1, 3), 16);
  const green = Number.parseInt(color.slice(3, 5), 16);
  const blue = Number.parseInt(color.slice(5, 7), 16);
  return `rgb(${red}, ${green}, ${blue})`;
};

describe('PingStatus', () => {
  it('renders nothing when connectionID is empty', () => {
    const usePingQuery = vi.fn(() => ({
      isFetching: false,
      isError: false,
      isUninitialized: false,
    }));

    const { container } = renderPingStatus({
      connectionID: '',
      usePingQuery,
      productName: 'Prometheus',
    });

    expect(container).toBeEmptyDOMElement();
    expect(usePingQuery).toHaveBeenCalledWith(
      { connectionID: '' },
      { skip: true, refetchOnMountOrArgChange: true },
    );
  });

  it('renders nothing when the ping query is uninitialized', () => {
    const usePingQuery = vi.fn(() => ({
      isFetching: false,
      isError: false,
      isUninitialized: true,
    }));

    const { container } = renderPingStatus({
      connectionID: 'conn-1',
      usePingQuery,
      productName: 'Grafana',
    });

    expect(container).toBeEmptyDOMElement();
    expect(screen.queryByText('Connected')).not.toBeInTheDocument();
  });

  it('renders "Checking…" while the ping query is fetching', () => {
    const usePingQuery = vi.fn(() => ({
      isFetching: true,
      isError: false,
      isUninitialized: false,
    }));

    renderPingStatus({
      connectionID: 'conn-1',
      usePingQuery,
      productName: 'Grafana',
    });

    expect(screen.getByText('Checking…')).toBeInTheDocument();
  });

  it('renders "Unreachable" when the ping query errors', () => {
    const usePingQuery = vi.fn(() => ({
      isFetching: false,
      isError: true,
      isUninitialized: false,
      error: { data: { error: 'connection refused' } },
    }));
    let errorMain = '';
    const ThemeProbe = () => {
      errorMain = useTheme().palette.error.main;
      return null;
    };

    const { container } = renderPingStatus(
      {
        connectionID: 'conn-1',
        usePingQuery,
        productName: 'Prometheus',
      },
      <ThemeProbe />,
    );

    expect(screen.getByText('Unreachable')).toBeInTheDocument();
    const icon = container.querySelector('svg');
    expect(icon).not.toBeNull();
    expect(icon?.style.color).toBe(normalizeCssColor(errorMain));
  });

  it('renders "Connected" when the ping query succeeds', () => {
    const usePingQuery = vi.fn(() => ({
      isFetching: false,
      isError: false,
      isUninitialized: false,
    }));

    renderPingStatus({
      connectionID: 'conn-1',
      usePingQuery,
      productName: 'Grafana',
    });

    expect(screen.getByText('Connected')).toBeInTheDocument();
  });

  it.each([
    ['raw data code', { data: { code: 'meshery-server-1548', error: 'not connected' } }],
    ['meshkit envelope', { meshkit: { code: 'meshery-server-1548', message: 'not connected' } }],
  ])('shows Not connected with connect-first guidance for %s', async (_, error) => {
    const usePingQuery = vi.fn(() => ({
      isFetching: false,
      isError: true,
      isUninitialized: false,
      error,
    }));

    renderPingStatus({
      connectionID: 'conn-1',
      usePingQuery,
      productName: 'Grafana',
    });

    const label = screen.getByText('Not connected');
    expect(label).toBeInTheDocument();
    expect(screen.queryByText('Unreachable')).not.toBeInTheDocument();
    fireEvent.mouseOver(label);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      /Connect it from Lifecycle → Connections/,
    );
  });

  it('keeps Unreachable tooltip for reachability failures', async () => {
    const usePingQuery = vi.fn(() => ({
      isFetching: false,
      isError: true,
      isUninitialized: false,
      error: { data: { code: 'meshery-server-1500', error: 'connection refused' } },
    }));

    renderPingStatus({
      connectionID: 'conn-1',
      usePingQuery,
      productName: 'Grafana',
    });

    const label = screen.getByText('Unreachable');
    expect(label).toBeInTheDocument();
    expect(screen.queryByText('Not connected')).not.toBeInTheDocument();
    fireEvent.mouseOver(label);
    expect(await screen.findByRole('tooltip')).toHaveTextContent('connection refused');
  });
});
