import { describe, expect, it, vi } from 'vitest';
import MUIDataTable from '@sistent/mui-datatables';
import { render, screen, within } from '@testing-library/react';

vi.mock('../../../../utils/k8s-utils', () => ({
  getStatus: (v: any) => `STATUS:${v}`,
  timeAgo: (v: string) => `AGO:${v}`,
}));
vi.mock('../../../../utils/multi-ctx', () => ({
  getK8sContextFromClusterId: () => ({ name: 'ctx' }),
}));
vi.mock('../../../connections/ConnectionChip', () => ({
  TooltipWrappedConnectionChip: () => null,
}));
vi.mock('../sortable-table-cell', () => ({
  DefaultTableCell: () => null,
  SortableTableCell: () => null,
}));
vi.mock('../../../../utils/Enum', () => ({
  CoreConnectionKinds: {
    meshery: 'meshery',
    kubernetes: 'kubernetes',
    prometheus: 'prometheus',
    grafana: 'grafana',
    github: 'github',
  },
}));
vi.mock('@/components/data-formatter', () => ({ FormatId: () => null }));
vi.mock('../../view', () => ({ Title: ({ value }: { value: string }) => value }));
vi.mock('../config', () => ({ SINGLE_VIEW: 'single' }));

import { buildServiceColumns } from './service-columns';

describe('buildServiceColumns', () => {
  const cfg = buildServiceColumns({
    switchView: () => {},
    meshSyncResources: [],
    k8sConfig: {},
    connectionMetadataState: {},
    workloadType: 'Service',
    ping: () => {},
  });

  it('returns the Service name and a non-empty columns array', () => {
    expect(cfg.name).toBe('Service');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });

  const renderExternalIP = (status?: object | string, spec?: object | string) => {
    const attributes: Record<string, string | undefined> = {
      'status.attribute': typeof status === 'string' ? status : JSON.stringify(status),
      'spec.attribute': typeof spec === 'string' ? spec : JSON.stringify(spec),
    };
    const rowData = cfg.columns.map(({ name }) => attributes[name]);
    const index = cfg.columns.findIndex(({ label }) => label === 'External IP');
    const cell = cfg.columns[index]!.options.customBodyRender!(rowData[index], {
      rowData,
      rowIndex: 0,
    });
    return render(<>{cell}</>);
  };

  it('shows load balancer ingress IPs and hostnames from status.loadBalancer', () => {
    const { container } = renderExternalIP({
      loadBalancer: { ingress: [{ ip: '203.0.113.10' }, { hostname: 'abc.elb.amazonaws.com' }] },
    });
    expect(container).toHaveTextContent('203.0.113.10,abc.elb.amazonaws.com');
  });

  it('renders nothing when the Service has no external addresses', () => {
    expect(renderExternalIP({ loadBalancer: {} }).container).toBeEmptyDOMElement();
    expect(renderExternalIP().container).toBeEmptyDOMElement();
  });

  it('shows the DNS target of an ExternalName Service without status', () => {
    const spec = { type: 'ExternalName', externalName: 'my.database.example.com' };
    expect(renderExternalIP(undefined, spec).container.textContent).toBe(spec.externalName);
  });

  it.each(['ClusterIP', 'NodePort'])('shows configured external IPs for %s', (type) => {
    const spec = { type, externalIPs: ['198.51.100.32', '2001:db8::1'] };
    expect(renderExternalIP({}, spec).container.textContent).toBe('198.51.100.32,2001:db8::1');
  });

  it('shows both ingress and configured addresses for LoadBalancer Services', () => {
    const spec = { type: 'LoadBalancer', externalIPs: ['198.51.100.32'] };
    const status = { loadBalancer: { ingress: [{ hostname: 'lb.example.com' }] } };
    expect(renderExternalIP(status, spec).container.textContent).toBe(
      'lb.example.com,198.51.100.32',
    );
  });

  it.each(['', ' \t\n'])('shows configured IPs when status is blank (%j)', (blank) => {
    const spec = { type: 'LoadBalancer', externalIPs: ['198.51.100.32'] };
    expect(renderExternalIP(blank, spec).container.textContent).toBe('198.51.100.32');
  });

  it.each(['', ' \t\n'])('shows ingress when spec is blank (%j)', (blank) => {
    const status = { loadBalancer: { ingress: [{ hostname: 'lb.example.com' }] } };
    expect(renderExternalIP(status, blank).container.textContent).toBe('lb.example.com');
  });

  it('renders no external address when neither attribute contains valid JSON', () => {
    expect(renderExternalIP('{', '{').container).toBeEmptyDOMElement();
  });

  it('shows dual-stack Cluster IPs once each and preserves headless None', () => {
    const clusterIpCol = buildServiceColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      ping: () => {},
    }).columns.find((c: { label: string }) => c.label === 'Cluster IP');

    const { container: dual } = render(
      <>
        {clusterIpCol?.options.customBodyRender(
          JSON.stringify({ clusterIP: '10.96.0.1', clusterIPs: ['10.96.0.1', 'fd00::1'] }),
        )}
      </>,
    );
    expect(dual.textContent).toBe('10.96.0.1, fd00::1');

    const { container: headless } = render(
      <>
        {clusterIpCol?.options.customBodyRender(
          JSON.stringify({ clusterIP: 'None', clusterIPs: ['None'] }),
        )}
      </>,
    );
    expect(headless.textContent).toBe('None');
  });

  it('keeps the external address with its Service after a server-side sort', () => {
    const service = (name: string, spec: object) => ({
      metadata: { name },
      cluster_id: name,
      spec: { attribute: JSON.stringify(spec) },
      status: { attribute: '{}' },
    });
    const a = service('a', { type: 'ExternalName', externalName: 'db.example.com' });
    const b = service('b', { type: 'NodePort', externalIPs: ['198.51.100.32'] });
    const c = {
      ...service('c', {}),
      spec: { attribute: ' ' },
      status: {
        attribute: JSON.stringify({ loadBalancer: { ingress: [{ hostname: 'lb.example.com' }] } }),
      },
    };
    const d = {
      ...service('d', { type: 'LoadBalancer', externalIPs: ['198.51.100.64'] }),
      status: { attribute: '' },
    };
    const e = service('e', { type: 'ClusterIP', externalIPs: ['198.51.100.96'] });
    const table = (rows: (typeof a)[], direction: 'asc' | 'desc') => (
      <MUIDataTable
        columns={cfg.columns}
        data={rows}
        options={{
          enableNestedDataAccess: '.',
          serverSide: true,
          onTableChange: () => {},
          sortOrder: { name: 'cluster_id', direction },
          selectableRows: 'none',
        }}
      />
    );
    const addressInRow = (name: string, address: string) => {
      const row = screen.getByText(name).closest('tr')!;
      expect(within(row).getByText(address)).toBeInTheDocument();
    };
    const serviceNames = () => screen.getAllByText(/^[a-e]$/).map((name) => name.textContent);
    const view = render(table([a, b, c, d, e], 'asc'));
    expect(serviceNames()).toEqual(['a', 'b', 'c', 'd', 'e']);
    addressInRow('a', 'db.example.com');
    addressInRow('b', '198.51.100.32');
    addressInRow('c', 'lb.example.com');
    addressInRow('d', '198.51.100.64');
    addressInRow('e', '198.51.100.96');
    const malformedStatus = {
      ...service('d', { type: 'LoadBalancer', externalIPs: ['198.51.100.65'] }),
      status: { attribute: '{' },
    };
    const malformedSpec = {
      ...c,
      spec: { attribute: '{' },
      status: {
        attribute: JSON.stringify({ loadBalancer: { ingress: [{ hostname: 'new.example.com' }] } }),
      },
    };
    const bothMalformed = { ...e, spec: { attribute: '{' }, status: { attribute: '{' } };
    view.rerender(table([bothMalformed, malformedStatus, malformedSpec, b, a], 'desc'));
    expect(serviceNames()).toEqual(['e', 'd', 'c', 'b', 'a']);
    const row = screen.getByText('e').closest('tr')!;
    expect(within(row).getByText('External IP').closest('td')).toHaveTextContent(/^External IP$/);
    addressInRow('d', '198.51.100.65');
    addressInRow('c', 'new.example.com');
    addressInRow('b', '198.51.100.32');
    addressInRow('a', 'db.example.com');
  });
});
