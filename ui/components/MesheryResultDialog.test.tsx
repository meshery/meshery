import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import MesheryResultDialog from './MesheryResultDialog';

vi.mock('@sistent/sistent', () => ({
  styled: (Component: any) => () => (props: any) => {
    if (typeof Component === 'string') {
      const Tag = Component as any;
      return <Tag {...props} />;
    }
    return <Component {...props} />;
  },
  Grid2: ({ children }: any) => <div>{children}</div>,
  Table: ({ children, 'aria-label': ariaLabel }: any) => <table aria-label={ariaLabel}>{children}</table>,
  TableBody: ({ children }: any) => <tbody>{children}</tbody>,
  TableRow: ({ children }: any) => <tr>{children}</tr>,
  TableCell: ({ children, component }: any) => component === 'th' ? <th>{children}</th> : <td>{children}</td>,
  Typography: ({ children, variant, id }: any) => <div id={id} data-variant={variant}>{children}</div>,
  NoSsr: ({ children }: any) => <>{children}</>,
  Dialog: ({ open, children, 'aria-labelledby': ariaLabelledBy }: any) => open ? <div role="dialog" aria-labelledby={ariaLabelledBy}>{children}</div> : null,
  DialogTitle: ({ children, id }: any) => <h2 id={id}>{children}</h2>,
  DialogContent: ({ children }: any) => <div>{children}</div>,
  DialogContentText: ({ children }: any) => <div>{children}</div>,
  DialogActions: ({ children }: any) => <div>{children}</div>,
  Button: ({ children, onClick }: any) => <button type="button" onClick={onClick}>{children}</button>,
}));

vi.mock('./general/MesheryChartDialog', () => ({ default: ({ content }: any) => <div>{content}</div> }));

const baseRunnerResults = { URL: 'http://localhost:8080', RequestedQPS: '10', ActualQPS: 9.8, NumThreads: 2, SocketCount: 2, RequestedDuration: '10s', ActualDuration: 10000000000, DurationHistogram: { Avg: 0.012, Max: 0.045, Percentiles: [{ Percentile: 99, Value: 0.04 }] } };

describe('MesheryResultDialog', () => {
  it('renders Kubernetes server version and node details', () => {
    const rowData = { name: 'k8s-perf-test', runner_results: { ...baseRunnerResults, kubernetes: { server_version: 'v1.29.2', nodes: [{ uniqueID: 'node-uid-1', internalIp: '10.0.0.15', hostname: 'worker-node-1', osImage: 'Ubuntu 22.04 LTS', containerRuntimeVersion: 'containerd://1.7.2' }] } } };
    render(<MesheryResultDialog rowData={rowData} close={vi.fn()} />);
    expect(screen.getByText('Details - k8s-perf-test')).toBeInTheDocument();
    expect(screen.getByText(/Node\s*1/)).toBeInTheDocument();
    expect(screen.getByText('10.0.0.15')).toBeInTheDocument();
    expect(screen.getByText('worker-node-1')).toBeInTheDocument();
    expect(screen.getByText('Ubuntu 22.04 LTS')).toBeInTheDocument();
    expect(screen.getByText('containerd://1.7.2')).toBeInTheDocument();
  });
  it('renders detected service meshes', () => {
    const rowData = { name: 'mesh-perf-test', runner_results: { ...baseRunnerResults, 'detected-meshes': { Istio: '1.20.1', Linkerd: '2.14.0' } } };
    render(<MesheryResultDialog rowData={rowData} close={vi.fn()} />);
    expect(screen.getByText('Service Meshes')).toBeInTheDocument();
    expect(screen.getByText('Istio')).toBeInTheDocument();
    expect(screen.getByText('Linkerd')).toBeInTheDocument();
  });
  it('handles missing Kubernetes and mesh data', () => {
    const rowData = { name: 'minimal-test', runner_results: { ...baseRunnerResults, kubernetes: undefined, 'detected-meshes': undefined } };
    render(<MesheryResultDialog rowData={rowData} close={vi.fn()} />);
    expect(screen.getByText('Details - minimal-test')).toBeInTheDocument();
    expect(screen.queryByText('Environment')).not.toBeInTheDocument();
  });
  it('invokes the close callback', async () => {
    const handleClose = vi.fn();
    render(<MesheryResultDialog rowData={{ name: 'close-test', runner_results: baseRunnerResults }} close={handleClose} />);
    await userEvent.setup().click(screen.getByRole('button', { name: 'Close' }));
    expect(handleClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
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
});
