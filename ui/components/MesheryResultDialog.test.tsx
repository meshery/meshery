import React from 'react';
import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import MesheryResultDialog from './MesheryResultDialog';

vi.mock('@sistent/sistent', () => {
  const styled = (Component: any) => () => (props: any) => {
    const { children } = props;
    return <Component>{children}</Component>;
  };
  const Passthrough = ({ children }: any) => <div>{children}</div>;
  return {
    styled,
    Grid2: Passthrough,
    Table: ({ children }: any) => <table>{children}</table>,
    TableBody: ({ children }: any) => <tbody>{children}</tbody>,
    TableRow: ({ children }: any) => <tr>{children}</tr>,
    TableCell: ({ children }: any) => <td>{children}</td>,
    Typography: ({ children }: any) => <h6>{children}</h6>,
    NoSsr: ({ children }: any) => <>{children}</>,
  };
});

vi.mock('./general/MesheryChartDialog', () => ({
  default: ({ content }: any) => <div>{content}</div>,
}));

describe('MesheryResultDialog', () => {
  it('separates the heading from the 1-based index', () => {
    const rowData = {
      name: 'test',
      runner_results: {
        DurationHistogram: { Avg: 1, Max: 2 },
        kubernetes: {
          server_version: 'v1',
          nodes: [{ uniqueID: 'a' }, { uniqueID: 'b' }],
        },
        'detected-meshes': { istio: '1.0', linkerd: '2.0' },
      },
    };
    render(<MesheryResultDialog rowData={rowData} close={() => {}} />);
    expect(screen.getByText('Node 1')).toBeTruthy();
    expect(screen.getByText('Node 2')).toBeTruthy();
    expect(screen.getByText('Service Mesh 1')).toBeTruthy();
    expect(screen.getByText('Service Mesh 2')).toBeTruthy();
  });

  it('shows no numbered service mesh row when a single mesh is detected', () => {
    const rowData = {
      name: 'test',
      runner_results: {
        DurationHistogram: { Avg: 1, Max: 2 },
        kubernetes: { server_version: 'v1', nodes: [{ uniqueID: 'a' }] },
        'detected-meshes': { istio: '1.0' },
      },
    };
    render(<MesheryResultDialog rowData={rowData} close={() => {}} />);
    expect(screen.queryByText('Service Mesh 1')).toBeNull();
  });

  it('shows the kubeproxy version row only when the node reports one', () => {
    const rowData = {
      name: 'test',
      runner_results: {
        DurationHistogram: { Avg: 1, Max: 2 },
        kubernetes: {
          server_version: 'v1',
          nodes: [
            { uniqueID: 'a', kubeletVersion: 'v1.31.2', kubeproxyVersion: 'v1.30.9' },
            { uniqueID: 'b', kubeletVersion: 'v1.34.0' },
          ],
        },
      },
    };
    render(<MesheryResultDialog rowData={rowData} close={() => {}} />);
    expect(screen.getAllByText('Kubelet version:')).toHaveLength(2);
    expect(screen.getAllByText('Kubeproxy version:')).toHaveLength(1);
    expect(screen.getByText('v1.30.9')).toBeTruthy();
  });

  it('renders without crashing when kubernetes.nodes or runner_results.DurationHistogram is missing', () => {
    render(
      <MesheryResultDialog
        close={vi.fn()}
        rowData={{
          name: 'test-run',
          runner_results: {
            URL: 'http://example.com',
            RequestedQPS: '10',
            ActualQPS: 10,
            NumThreads: 2,
            SocketCount: 2,
            RequestedDuration: '5s',
            ActualDuration: 5000000000,
            kubernetes: {
              server_version: 'v1.30.0',
            },
          },
        }}
      />,
    );

    expect(screen.getByText('Environment')).toBeInTheDocument();
    expect(screen.getByText('v1.30.0')).toBeInTheDocument();
    expect(screen.getByText('Load Profile')).toBeInTheDocument();
    expect(screen.getByText('Average Response Time:')).toBeInTheDocument();
    expect(screen.getByText('Maximum Response Time:')).toBeInTheDocument();
  });

  it('renders without crashing when kubernetes.nodes is a non-array and renders DurationHistogram values when present', () => {
    render(
      <MesheryResultDialog
        close={vi.fn()}
        rowData={{
          name: 'non-array-nodes-run',
          runner_results: {
            URL: 'http://example.com/2',
            RequestedQPS: '20',
            ActualQPS: 20,
            NumThreads: 4,
            SocketCount: 4,
            RequestedDuration: '10s',
            ActualDuration: 10000000000,
            DurationHistogram: {
              Avg: 0.015,
              Max: 0.09,
            },
            kubernetes: {
              server_version: 'v1.31.0',
              nodes: { unexpected: true },
            },
          },
        }}
      />,
    );

    expect(screen.getByText('v1.31.0')).toBeInTheDocument();
    expect(screen.getByText('0.015')).toBeInTheDocument();
    expect(screen.getByText('0.09')).toBeInTheDocument();
  });
});
