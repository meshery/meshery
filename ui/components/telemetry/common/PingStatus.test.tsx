import React from 'react';
import { cleanup, render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterEach, describe, expect, it, vi } from 'vitest';
import PingStatus from './PingStatus';

afterEach(() => {
  cleanup();
});

const renderPingStatus = (props: React.ComponentProps<typeof PingStatus>) =>
  render(
    <SistentThemeProvider initialMode="light">
      <PingStatus {...props} />
    </SistentThemeProvider>,
  );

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

    const { container } = renderPingStatus({
      connectionID: 'conn-1',
      usePingQuery,
      productName: 'Prometheus',
    });

    expect(screen.getByText('Unreachable')).toBeInTheDocument();
    const icon = container.querySelector('svg');
    expect(icon).not.toBeNull();
    expect(icon?.style.color).not.toBe('');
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
});
