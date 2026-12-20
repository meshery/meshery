import { describe, expect, it } from 'vitest';
import {
  buildCompatibilityAnalysis,
  generateDependencyImpact,
  generatePossibleFix,
} from './compatibilityAnalysisUtils';

describe('compatibilityAnalysisUtils', () => {
  describe('generatePossibleFix', () => {
    it('detects missing CRD errors', () => {
      const fix = generatePossibleFix(
        'error: no matches for kind "PostgresCluster" in version "postgresql.cnpg.io/v1"',
        'StatefulSet',
        'prod-cluster',
      );
      expect(fix).toContain('Custom Resource Definition (CRD)');
      expect(fix).toContain('prod-cluster');
    });

    it('detects apiVersion deprecation errors', () => {
      const fix = generatePossibleFix(
        'unsupported apiVersion networking.k8s.io/v1beta1 for Ingress',
        'Ingress',
        'dev-cluster',
      );
      expect(fix).toContain('apiVersion');
      expect(fix).toContain('dev-cluster');
    });

    it('detects quota limit errors', () => {
      const fix = generatePossibleFix(
        'exceeded quota: pods-quota exceeded',
        'Pod',
        'staging-cluster',
      );
      expect(fix).toContain('quota');
    });

    it('detects immutable field errors before namespace/forbidden check', () => {
      const fix = generatePossibleFix(
        'forbidden: field is immutable: spec.clusterIP',
        'Service',
        'prod-cluster',
      );
      expect(fix).toContain('immutable field change was attempted');
      expect(fix).not.toContain('target namespace may be missing');
    });
  });

  describe('generateDependencyImpact', () => {
    it('identifies dependent workloads for database failures', () => {
      const impact = generateDependencyImpact('postgres', 'StatefulSet', [
        'frontend',
        'backend',
        'postgres',
        'redis',
      ]);
      expect(impact).toContain('database connectivity');
      expect(impact).toContain('frontend, backend, redis');
    });

    it('identifies external ingress disruption for ingress failures', () => {
      const impact = generateDependencyImpact('app-ingress', 'Ingress', [
        'frontend',
        'app-ingress',
      ]);
      expect(impact).toContain('External ingress routing');
    });
  });

  describe('buildCompatibilityAnalysis', () => {
    const web = { displayName: 'web', component: { kind: 'Deployment' } };
    const note = { displayName: 'note', metadata: { isAnnotation: true } };
    const selectedK8sContexts = ['east', 'west'];

    it('counts a deployable named __proto__ even without a result', () => {
      const result = buildCompatibilityAnalysis({
        design: { components: [{ ...web, displayName: '__proto__' }, note] },
        selectedK8sContexts,
        dryRunResponse: {},
      });

      expect(result.resources.map((row) => row.resourceName)).toEqual(['__proto__']);
      expect(result.metrics).toMatchObject({ totalResources: 1, incompleteCount: 1 });
      expect(result.nextSteps).not.toContain('Design is ready for deployment.');
    });

    it('keeps separate rows for repeated labels and only assigns unambiguous results', () => {
      const result = buildCompatibilityAnalysis({
        design: { components: [{ ...web, id: 'a' }, { ...web, id: 'b' }, note] },
        selectedK8sContexts: ['east'],
        dryRunResponse: { web: { east: { success: true } }, a: { east: { success: true } } },
      });

      expect(result.resources.map((row) => row.component.id)).toEqual(['a', 'b']);
      expect(new Set(result.resources.map((row) => row.resourceName)).size).toBe(2);
      expect(result.resources.map((row) => row.clusterResults.east.status)).toEqual([
        'success',
        'incomplete',
      ]);
      expect(result.nextSteps).not.toContain('Design is ready for deployment.');
    });

    it('excludes visual annotations from resource counts and readiness results', () => {
      const result = buildCompatibilityAnalysis({
        design: { schemaVersion: 'designs.meshery.io/v1beta1', components: [web, note] },
        selectedK8sContexts,
        dryRunResponse: {
          web: { east: { success: true }, west: { success: true } },
          note: { annotationCluster: { success: true } },
        },
      });

      expect(result.resources.map((resource) => resource.resourceName)).toEqual(['web']);
      expect(result.resources[0]?.clusterResults).toMatchObject({
        east: { status: 'success' },
        west: { status: 'success' },
      });
      expect(result.clusters.map((cluster) => cluster.id)).toEqual(['east', 'west']);
      expect(result.metrics).toMatchObject({
        totalClusters: 2,
        totalResources: 1,
        succeededCount: 1,
        warningCount: 0,
        failedCount: 0,
        incompleteCount: 0,
      });
      expect(result.nextSteps).toEqual([
        'All resources successfully validated across all targeted clusters.',
        'Design is ready for deployment.',
      ]);
    });

    it('excludes every annotation alias from response resources and cluster discovery', () => {
      const annotation = {
        displayName: 'note',
        name: 'annotation-name',
        id: 'annotation-id',
        metadata: { isAnnotation: true },
      };
      const result = buildCompatibilityAnalysis({
        design: { components: [web, annotation] },
        selectedK8sContexts: ['east'],
        dryRunResponse: {
          web: { east: { success: true } },
          note: { annotationCluster: { success: true } },
          'annotation-name': { annotationCluster: { success: true } },
          'annotation-id': { annotationCluster: { success: true } },
        },
      });

      expect(result.resources.map((resource) => resource.resourceName)).toEqual(['web']);
      expect(result.clusters.map((cluster) => cluster.id)).toEqual(['east']);
      expect(result.metrics).toMatchObject({
        totalClusters: 1,
        totalResources: 1,
        succeededCount: 1,
        warningCount: 0,
        failedCount: 0,
        incompleteCount: 0,
      });
      expect(result.nextSteps).toEqual([
        'All resources successfully validated across all targeted clusters.',
        'Design is ready for deployment.',
      ]);
    });

    it('maps a shared annotation alias to the deployable component row', () => {
      const deployment = {
        displayName: 'Frontend',
        name: 'web',
        id: 'deployment-id',
        component: { kind: 'Deployment' },
      };
      const annotation = { ...note, name: 'web', id: 'annotation-id' };
      const result = buildCompatibilityAnalysis({
        design: { components: [deployment, annotation] },
        selectedK8sContexts: ['east'],
        dryRunResponse: {
          web: { east: { success: true } },
          'deployment-id': { east: { success: true } },
          note: { annotationCluster: { success: true } },
          'annotation-id': { annotationCluster: { success: true } },
        },
      });

      expect(result.resources.map((resource) => resource.resourceName)).toEqual(['Frontend']);
      expect(result.resources[0]?.clusterResults.east?.status).toBe('success');
      expect(result.clusters.map((cluster) => cluster.id)).toEqual(['east']);
      expect(result.metrics).toMatchObject({
        totalClusters: 1,
        totalResources: 1,
        succeededCount: 1,
        warningCount: 0,
        failedCount: 0,
        incompleteCount: 0,
      });
      expect(result.nextSteps).toEqual([
        'All resources successfully validated across all targeted clusters.',
        'Design is ready for deployment.',
      ]);
    });

    it('prefers an exact resource key over a conflicting alias result', () => {
      const deployment = {
        displayName: 'Frontend',
        name: 'web',
        component: { kind: 'Deployment' },
      };
      const result = buildCompatibilityAnalysis({
        design: { components: [deployment, { ...note, name: 'web' }] },
        selectedK8sContexts: ['east'],
        dryRunResponse: {
          web: { east: { success: true } },
          Frontend: {
            east: {
              success: false,
              error: { Status: 'exact resource result failed' },
            },
          },
        },
      });

      expect(result.resources.map((resource) => resource.resourceName)).toEqual(['Frontend']);
      expect(result.resources[0]?.clusterResults.east?.status).toBe('failed');
      expect(result.resources[0]?.clusterResults.east?.errorMessage).toBe(
        'exact resource result failed',
      );
      expect(result.metrics).toMatchObject({
        totalResources: 1,
        succeededCount: 0,
        failedCount: 1,
      });
      expect(result.nextSteps).not.toContain('Design is ready for deployment.');
    });

    it('does not assign an ambiguous deployable alias result to unrelated resources', () => {
      const result = buildCompatibilityAnalysis({
        design: {
          components: [
            { displayName: 'Frontend', name: 'shared-name' },
            { displayName: 'Backend', name: 'shared-name' },
            { ...note, name: 'shared-name' },
          ],
        },
        selectedK8sContexts: ['east'],
        dryRunResponse: { 'shared-name': { east: { success: true }, phantom: { success: true } } },
      });

      expect(result.resources.map((resource) => resource.resourceName)).toEqual([
        'Frontend',
        'Backend',
      ]);
      expect(result.resources.map((resource) => resource.clusterResults.east?.status)).toEqual([
        'incomplete',
        'incomplete',
      ]);
      expect(result.clusters.map((cluster) => cluster.id)).toEqual(['east']);
      expect(result.metrics).toMatchObject({
        totalClusters: 1,
        totalResources: 2,
        succeededCount: 0,
        warningCount: 0,
        failedCount: 0,
        incompleteCount: 2,
      });
      expect(result.nextSteps).not.toContain('Design is ready for deployment.');
    });

    it('rejects ambiguous aliases even when the key is an exact resource label', () => {
      const result = buildCompatibilityAnalysis({
        design: {
          components: [
            { displayName: 'web' },
            { displayName: 'api', id: 'web' },
          ],
        },
        selectedK8sContexts: ['east'],
        dryRunResponse: {
          web: { phantom: { success: true } },
          api: { east: { success: true } },
        },
      });

      expect(result.resources.map((resource) => resource.resourceName)).toEqual(['web', 'api']);
      expect(result.resources.map((resource) => resource.clusterResults.east?.status)).toEqual([
        'incomplete',
        'success',
      ]);
      expect(result.clusters.map((cluster) => cluster.id)).toEqual(['east']);
      expect(result.metrics).toMatchObject({
        totalClusters: 1,
        totalResources: 2,
        succeededCount: 1,
        warningCount: 0,
        failedCount: 0,
        incompleteCount: 1,
      });
      expect(result.nextSteps).not.toContain('Design is ready for deployment.');
    });

    it('keeps genuine gaps on the affected cluster in an annotated pattern file', () => {
      const result = buildCompatibilityAnalysis({
        design: { pattern_file: { components: [web, note] } },
        selectedK8sContexts,
        dryRunResponse: { web: { east: { success: true } } },
      });

      expect(result.metrics).toMatchObject({ totalResources: 1, incompleteCount: 1 });
      expect(result.resources[0]?.clusterResults.west?.status).toBe('incomplete');
      expect(result.clusterSummaries.map((summary) => summary.incomplete)).toEqual([0, 1]);
      expect(result.nextSteps).not.toContain('Design is ready for deployment.');
    });

    it('keeps a deployable component even when no cluster returns a result for it', () => {
      const result = buildCompatibilityAnalysis({
        design: { components: [web, note] },
        selectedK8sContexts,
        dryRunResponse: {},
      });

      expect(result.resources.map((resource) => resource.resourceName)).toEqual(['web']);
      expect(result.metrics.incompleteCount).toBe(1);
    });

    it('reports no resources or deployment readiness for an annotation-only design', () => {
      const result = buildCompatibilityAnalysis({
        design: { schemaVersion: 'designs.meshery.io/v1beta1', components: [note] },
        selectedK8sContexts,
        dryRunResponse: {},
      });

      expect(result.resources).toHaveLength(0);
      expect(result.nextSteps).toEqual(['No resources found to validate.']);
    });

    it('ignores results returned for an annotation-only design', () => {
      const result = buildCompatibilityAnalysis({
        design: { components: [note] },
        selectedK8sContexts,
        dryRunResponse: { note: { east: { success: true }, west: { success: true } } },
      });

      expect(result.resources).toHaveLength(0);
      expect(result.nextSteps).toEqual(['No resources found to validate.']);
    });

    it('builds a multi-cluster matrix from dryRunResponse', () => {
      const dryRunResponse = {
        frontend: {
          'cluster-1': { success: true },
          'cluster-2': { success: true },
          'cluster-3': { success: true },
        },
        postgres: {
          'cluster-1': { success: true },
          'cluster-2': { success: true },
          'cluster-3': {
            success: false,
            error: {
              Status:
                'error: no matches for kind "PostgresCluster" in version "postgresql.cnpg.io/v1"',
            },
          },
        },
        ingress: {
          'cluster-1': { success: true },
          'cluster-2': {
            success: false,
            error: {
              Status: 'Warning: Ingress class not specified',
            },
          },
          'cluster-3': { success: true },
        },
      };

      const selectedK8sConnections = [
        { id: 'cluster-1', metadata: { name: 'dev-cluster', version: 'v1.29.2' } },
        { id: 'cluster-2', metadata: { name: 'staging-cluster', version: 'v1.28.5' } },
        { id: 'cluster-3', metadata: { name: 'prod-cluster', version: 'v1.27.9' } },
      ];

      const analysis = buildCompatibilityAnalysis({
        dryRunResponse,
        selectedK8sConnections,
      });

      expect(analysis.clusters).toHaveLength(3);
      expect(analysis.resources).toHaveLength(3);
      expect(analysis.metrics.totalClusters).toBe(3);
      expect(analysis.metrics.totalResources).toBe(3);
      expect(analysis.metrics.succeededCount).toBe(1); // frontend
      expect(analysis.metrics.warningCount).toBe(1); // ingress
      expect(analysis.metrics.failedCount).toBe(1); // postgres

      // Check prod-cluster status on postgres
      const postgresProd = analysis.resources.find((r) => r.resourceName === 'postgres')
        ?.clusterResults['cluster-3'];
      expect(postgresProd?.status).toBe('failed');
      expect(postgresProd?.possibleFix).toContain('Custom Resource Definition');
      expect(postgresProd?.dependencyImpact).toContain('database connectivity');

      // Check staging-cluster status on ingress
      const ingressStaging = analysis.resources.find((r) => r.resourceName === 'ingress')
        ?.clusterResults['cluster-2'];
      expect(ingressStaging?.status).toBe('warning');

      // Check cluster summaries
      expect(analysis.clusterSummaries).toHaveLength(3);
      const prodSummary = analysis.clusterSummaries.find((c) => c.clusterId === 'cluster-3');
      expect(prodSummary?.failed).toBe(1);
      expect(prodSummary?.passed).toBe(2);

      // Check next steps
      expect(
        analysis.nextSteps.some((s) => s.includes('postgres') && s.includes('prod-cluster')),
      ).toBe(true);
    });

    it('gracefully handles empty dry-run responses without crashing', () => {
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: null,
        selectedK8sConnections: [],
      });
      expect(analysis.clusters).toHaveLength(1);
      expect(analysis.clusters[0].version).toBe('Unknown');
      expect(analysis.clusters[0].status).toBe('unknown');
      expect(analysis.resources).toHaveLength(0);
      expect(analysis.metrics.totalResources).toBe(0);
      expect(analysis.nextSteps).toContain('No resources found to validate.');
      expect(analysis.nextSteps).not.toContain(
        'All resources successfully validated across all targeted clusters.',
      );
    });

    it('does not treat "all" as a cluster ID when resolving selectedK8sContexts', () => {
      const selectedK8sConnections = [
        { id: 'cluster-1', metadata: { name: 'dev-cluster', version: 'v1.29.0' } },
      ];
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: {
          frontend: { 'cluster-1': { success: true } },
        },
        selectedK8sConnections,
        selectedK8sContexts: ['all'],
      });

      expect(analysis.clusters.some((c) => c.id === 'all')).toBe(false);
      expect(analysis.clusters).toHaveLength(1);
      expect(analysis.clusters[0].id).toBe('cluster-1');
    });

    it('marks missing cluster results as incomplete and does not declare deployment readiness', () => {
      const dryRunResponse = {
        frontend: {
          'cluster-1': { success: true },
          // cluster-2 is absent from response
        },
      };

      const selectedK8sConnections = [
        { id: 'cluster-1', metadata: { name: 'dev-cluster', version: 'v1.29.0' } },
        { id: 'cluster-2', metadata: { name: 'prod-cluster', version: 'v1.28.0' } },
      ];

      const analysis = buildCompatibilityAnalysis({
        dryRunResponse,
        selectedK8sConnections,
      });

      expect(analysis.clusters).toHaveLength(2);
      const frontend = analysis.resources.find((r) => r.resourceName === 'frontend');
      expect(frontend?.clusterResults['cluster-2']?.status).toBe('incomplete');
      expect(frontend?.clusterResults['cluster-2']?.errorMessage).toContain(
        'No dry-run result was returned for prod-cluster',
      );

      // Incomplete cells should not count as succeeded
      expect(analysis.metrics.succeededCount).toBe(0);
      expect(analysis.metrics.incompleteCount).toBe(1);

      // Cluster summary should track incomplete count
      const prodSummary = analysis.clusterSummaries.find((c) => c.clusterId === 'cluster-2');
      expect(prodSummary?.incomplete).toBe(1);
      expect(prodSummary?.passed).toBe(0);

      // Next steps must not declare readiness
      expect(analysis.nextSteps).not.toContain('Design is ready for deployment.');
      expect(
        analysis.nextSteps.some((s) =>
          s.includes('unavailable or incomplete cluster prod-cluster'),
        ),
      ).toBe(true);
    });

    it('uses Unknown and unknown fallback values for missing version and status', () => {
      const selectedK8sConnections = [{ id: 'cluster-anon' }];
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: null,
        selectedK8sConnections,
      });

      expect(analysis.clusters[0].version).toBe('Unknown');
      expect(analysis.clusters[0].status).toBe('unknown');
    });

    it('does not classify errors containing warning substring in field names as warnings', () => {
      const dryRunResponse = {
        backend: {
          'cluster-1': {
            success: false,
            error: {
              Status: 'Invalid value for field warningThreshold: must be greater than 0',
            },
          },
        },
      };

      const analysis = buildCompatibilityAnalysis({
        dryRunResponse,
        selectedK8sConnections: [{ id: 'cluster-1', metadata: { name: 'dev-cluster' } }],
      });

      expect(analysis.resources[0].clusterResults['cluster-1'].status).toBe('failed');
      expect(analysis.metrics.failedCount).toBe(1);
      expect(analysis.metrics.warningCount).toBe(0);
    });

    it('sets next steps appropriately when zero resources were validated', () => {
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: null,
        selectedK8sConnections: [{ id: 'cluster-1' }],
      });

      expect(analysis.resources).toHaveLength(0);
      expect(analysis.nextSteps).toContain('No resources found to validate.');
      expect(analysis.nextSteps).not.toContain('Design is ready for deployment.');
      expect(analysis.nextSteps).not.toContain(
        'All resources successfully validated across all targeted clusters.',
      );
    });
  });
});
