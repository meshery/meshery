import { describe, expect, it, vi } from 'vitest';

vi.mock('../../../../utils/k8s-utils', () => ({ timeAgo: (v: string) => `AGO:${v}` }));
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
vi.mock('../../view', () => ({ Title: () => null }));
vi.mock('../config', () => ({ SINGLE_VIEW: 'single' }));

import { buildMutatingWebhookConfigurationColumns } from './mutating-webhook-configuration-columns';

describe('buildMutatingWebhookConfigurationColumns', () => {
  it('returns the MutatingWebhookConfiguration name and non-empty columns', () => {
    const cfg = buildMutatingWebhookConfigurationColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'MutatingWebhookConfiguration',
      ping: () => {},
    });
    expect(cfg.name).toBe('MutatingWebhookConfiguration');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });
  // Oracle: MutatingWebhookConfiguration (admissionregistration.k8s.io/v1) is a cluster-scoped Kubernetes resource, so
  // metadata.namespace is never set and no Namespace column or view belongs here.
  it('has no Namespace column or view for the cluster-scoped MutatingWebhookConfiguration kind', () => {
    const cfg = buildMutatingWebhookConfigurationColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'MutatingWebhookConfiguration',
      ping: () => {},
    });
    const columnNames = cfg.columns.map((c: { name: string }) => c.name);
    const viewNames = cfg.colViews.map(([name]: [string, string]) => name);

    expect(columnNames).not.toContain('metadata.namespace');
    expect(viewNames).not.toContain('metadata.namespace');
    // Every configured view maps to a real column, and the useful columns remain.
    for (const name of viewNames) expect(columnNames).toContain(name);
    expect(columnNames).toEqual(
      expect.arrayContaining(['metadata.name', 'cluster_id', 'metadata.creationTimestamp']),
    );
  });
});
