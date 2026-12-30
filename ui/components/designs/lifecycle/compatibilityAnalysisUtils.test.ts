import { describe, expect, it } from 'vitest';
import { buildCompatibilityAnalysis, generatePossibleFix } from './compatibilityAnalysisUtils';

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

    it('does not infer an API version issue from a deprecated field', () => {
      expect(generatePossibleFix('configuration uses a deprecated field')).not.toContain(
        'apiVersion',
      );
    });

    it('detects a Kubernetes label error from its structured field path', () => {
      const fix = generatePossibleFix(
        'Invalid value: "deprecated!": a valid label must be an empty string or consist of alphanumeric characters',
        'Deployment',
        'dev-cluster',
        'metadata.labels',
      );

      expect(fix).toContain('label value');
      expect(fix).not.toContain('apiVersion');
    });

    it('detects indexed Kubernetes label paths without matching label-like fields', () => {
      const fix = generatePossibleFix(
        'Invalid value: "deprecated!": a valid label must be an empty string or consist of alphanumeric characters',
        'Deployment',
        'dev-cluster',
        'Deployment.metadata.labels[deprecated!]',
      );
      const unrelatedFix = generatePossibleFix(
        'Invalid value: "deprecated!": a valid label must be an empty string or consist of alphanumeric characters',
        'Deployment',
        'dev-cluster',
        'metadata.labelsSelector',
      );

      expect(fix).toContain('label value');
      expect(unrelatedFix).not.toContain('label value');
    });

    it('detects dot-separated Kubernetes label paths without matching unrelated fields', () => {
      const message =
        'Invalid value: "deprecated!": a valid label must be an empty string or consist of alphanumeric characters';
      expect(
        generatePossibleFix(message, 'Deployment', 'dev-cluster', 'metadata.labels.app'),
      ).toContain('label value');
      expect(
        generatePossibleFix(message, 'Deployment', 'dev-cluster', 'metadata.labelsSelector'),
      ).not.toContain('label value');
      expect(
        generatePossibleFix(message, 'Deployment', 'dev-cluster', 'spec.selector'),
      ).not.toContain('label value');
      expect(
        generatePossibleFix(message, 'Deployment', 'dev-cluster', 'metadata.name'),
      ).not.toContain('label value');
    });

    it('does not give label-value guidance for an overlong label key', () => {
      const longKey = 'k'.repeat(64);
      const fix = generatePossibleFix(
        `Invalid value: "${longKey}": name part must be no more than 63 characters`,
        'Deployment',
        'dev-cluster',
        'metadata.labels[app]',
      );

      expect(fix).not.toContain('label value');
    });

    it('detects quota limit errors', () => {
      const fix = generatePossibleFix(
        'exceeded quota: pods-quota exceeded',
        'Pod',
        'staging-cluster',
      );
      expect(fix).toContain('quota');
    });

    it.each([
      [
        'quota',
        '[Status Code: 403] pods "web" is forbidden: exceeded quota: compute-quota, requested: requests.cpu=2, used: requests.cpu=3, limited: requests.cpu=4',
      ],
      [
        'uncovered quota',
        '[Status Code: 403] pods "web" is forbidden: insufficient quota to consume: requests.cpu',
      ],
      [
        'LimitRange maximum request',
        '[Status Code: 403] persistentvolumeclaims "data" is forbidden: maximum storage usage per PersistentVolumeClaim is 1Gi, but request is 2Gi',
      ],
    ])('detects a Kubernetes %s rejection before namespace/forbidden check', (_, message) => {
      const fix = generatePossibleFix(message, 'Pod', 'prod-cluster');
      expect(fix).toContain('quota exceeded on prod-cluster');
      expect(fix).not.toContain('target namespace may be missing');
    });

    it.each([
      [
        'request below the minimum',
        'pods "web" is forbidden: minimum cpu usage per Container is 100m, but request is 50m',
      ],
      [
        'limit above the maximum',
        'pods "web" is forbidden: maximum cpu usage per Container is 1, but limit is 2',
      ],
      [
        'missing request for a minimum',
        'pods "web" is forbidden: minimum cpu usage per Container is 100m.  No request is specified',
      ],
      [
        'missing limit for a maximum',
        'pods "web" is forbidden: maximum cpu usage per Container is 1.  No limit is specified',
      ],
      [
        'missing value required by a quota',
        'pods "web" is forbidden: failed quota: compute-quota: must specify limits.cpu for: web',
      ],
      [
        'limit to request ratio above the maximum',
        'pods "web" is forbidden: cpu max limit to request ratio per Container is 2, but provided ratio is 4.000000',
      ],
      [
        'combination of minimum and maximum violations',
        'pods "web" is forbidden: [maximum cpu usage per Container is 1, but limit is 2, minimum memory usage per Container is 64Mi, but request is 32Mi]',
      ],
    ])('advises setting or adjusting requests and limits for a %s', (_, message) => {
      expect(generatePossibleFix(`[Status Code: 403] ${message}`, 'Pod', 'prod-cluster')).toBe(
        'The resource requests or limits do not satisfy the ResourceQuota or LimitRange on prod-cluster. Set or adjust them to the values required by the error.',
      );
    });

    it.each(['crdb-0', 'immutable-app'])(
      'detects quota and LimitRange rejections for a pod named "%s"',
      (name) => {
        expect(
          generatePossibleFix(
            `[Status Code: 403] pods "${name}" is forbidden: exceeded quota: compute-quota, requested: requests.cpu=2, used: requests.cpu=3, limited: requests.cpu=4`,
            'Pod',
            'prod-cluster',
          ),
        ).toContain('quota exceeded on prod-cluster');
        expect(
          generatePossibleFix(
            `[Status Code: 403] pods "${name}" is forbidden: maximum cpu usage per Container is 1, but limit is 2`,
            'Pod',
            'prod-cluster',
          ),
        ).toContain('Set or adjust them to the values required by the error');
      },
    );

    it('keeps namespace guidance for other forbidden errors', () => {
      const fix = generatePossibleFix(
        'pods is forbidden: User "dev" cannot create resource "pods" in API group "" in the namespace "limits"',
        'Pod',
        'prod-cluster',
      );
      expect(fix).toContain('target namespace may be missing or unauthorized');
    });

    it.each([
      'exceeded quota: compute-quota, requested: limits.cpu=2, used: limits.cpu=4, limited: limits.cpu=4',
      'minimum cpu usage per Container is 100m, but request is 50m',
    ])(
      'keeps namespace guidance when the default namespace fallback rejects with "%s"',
      (reason) => {
        const fix = generatePossibleFix(
          `[Status Code: 403] namespace "staging" declared by this design does not exist on the cluster, so the dry-run was retried and rejected in namespace "default": pods "web" is forbidden: ${reason}`,
          'Pod',
          'prod-cluster',
        );
        expect(fix).toContain('target namespace may be missing or unauthorized');
      },
    );

    it('detects immutable field errors before namespace/forbidden check', () => {
      const fix = generatePossibleFix(
        'forbidden: field is immutable: spec.clusterIP',
        'Service',
        'prod-cluster',
      );
      expect(fix).toContain('immutable field change was attempted');
      expect(fix).not.toContain('target namespace may be missing');
    });

    it.each([
      [
        'nodePort on a ClusterIP Service',
        "Field 'spec.ports[0].nodePort': Forbidden: may not be used when `type` is 'ClusterIP'",
      ],
      [
        'rollingUpdate on a Recreate Deployment',
        "Field 'spec.strategy.rollingUpdate': Forbidden: may not be specified when strategy `type` is 'Recreate'",
      ],
      ['forbidden namespace', "Field 'metadata.namespace': Forbidden: not allowed on this type"],
    ])('advises correcting the rejected field for a %s', (_, message) => {
      expect(generatePossibleFix(message, 'Resource', 'prod-cluster')).toBe(
        "Kubernetes does not allow this field with the resource's current settings. Remove the field or change the setting it conflicts with.",
      );
    });

    it.each([
      "Field 'spec': Forbidden: updates to statefulset spec for fields other than 'replicas', 'ordinals', 'template' and 'updateStrategy' are forbidden",
      "Field 'spec': Forbidden: pod updates may not change fields other than `spec.containers[*].image`",
    ])('gives immutable field guidance for "%s"', (message) => {
      expect(generatePossibleFix(message, 'Resource', 'prod-cluster')).toContain(
        'immutable field change was attempted',
      );
    });
  });

  describe('buildCompatibilityAnalysis', () => {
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
      expect(analysis.metrics.warningCount).toBe(0);
      expect(analysis.metrics.failedCount).toBe(2); // postgres and ingress

      // Check prod-cluster status on postgres
      const postgresProd = analysis.resources.find((r) => r.resourceName === 'postgres')
        ?.clusterResults['cluster-3'];
      expect(postgresProd?.status).toBe('failed');
      expect(postgresProd?.possibleFix).toContain('Custom Resource Definition');
      expect(postgresProd?.dependencyImpact).toContain('database connectivity');

      // Check staging-cluster status on ingress
      const ingressStaging = analysis.resources.find((r) => r.resourceName === 'ingress')
        ?.clusterResults['cluster-2'];
      expect(ingressStaging?.status).toBe('failed');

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

    it('suggests correcting an invalid label even when its value contains deprecated', () => {
      const message =
        'Field \'metadata.labels\': Invalid value: "deprecated!": a valid label must be an empty string or consist of alphanumeric characters';
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: {
          web: {
            'cluster-1': {
              success: false,
              error: {
                Status: 'Failure',
                Causes: [{ Type: 'FieldValueInvalid', FieldPath: 'web.labels', Message: message }],
              },
            },
          },
        },
      });

      const result = analysis.resources[0].clusterResults['cluster-1'];
      expect(result.status).toBe('failed');
      expect(result.possibleFix).toContain('label value');
      expect(result.possibleFix).not.toContain('apiVersion');
    });

    it('does not infer label guidance from an unrelated invalid field', () => {
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: {
          web: {
            'cluster-1': {
              success: false,
              error: {
                Status: 'Failure',
                Causes: [
                  {
                    Type: 'FieldValueInvalid',
                    FieldPath: 'spec.selector',
                    Message:
                      'Invalid value: "deprecated!": a valid label must be an empty string or consist of alphanumeric characters',
                  },
                ],
              },
            },
          },
        },
      });

      expect(analysis.resources[0].clusterResults['cluster-1']?.possibleFix).not.toContain(
        'label value',
      );
    });

    it('recognizes indexed labels in the Meshery field-prefixed message format', () => {
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: {
          web: {
            'cluster-1': {
              success: false,
              error: {
                Causes: [
                  {
                    FieldPath: 'metadata.labels[deprecated!]',
                    Message:
                      'Field \'metadata.labels[deprecated!]\': Invalid value: "deprecated!": a valid label must be an empty string',
                  },
                ],
              },
            },
          },
        },
      });

      expect(analysis.resources[0].clusterResults['cluster-1']?.possibleFix).toContain(
        'label value',
      );
    });

    it('recognizes field-prefixed indexed labels when FieldPath lacks labels', () => {
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: {
          web: {
            'cluster-1': {
              success: false,
              error: {
                Causes: [
                  {
                    FieldPath: 'web.',
                    Message:
                      'Field \'metadata.labels[deprecated!]\': Invalid value: "deprecated!": a valid label must be an empty string',
                  },
                ],
              },
            },
          },
        },
      });

      expect(analysis.resources[0].clusterResults['cluster-1']?.possibleFix).toContain(
        'label value',
      );
    });

    it('does not misattribute label guidance across multiple causes', () => {
      const longValue = 'a'.repeat(64);
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: {
          web: {
            'cluster-1': {
              success: false,
              error: {
                Status: 'Failure',
                Causes: [
                  {
                    Type: 'FieldValueInvalid',
                    FieldPath: 'metadata.labels[app]',
                    Message: "Field 'metadata.labels[app]': must not be empty",
                  },
                  {
                    Type: 'FieldValueInvalid',
                    FieldPath: 'metadata.name',
                    Message: `Invalid value: "${longValue}": must be no more than 63 characters`,
                  },
                ],
              },
            },
          },
        },
      });

      expect(analysis.resources[0].clusterResults['cluster-1']?.possibleFix).not.toContain(
        'label value',
      );
    });

    it('finds label guidance when a label cause follows another cause', () => {
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: {
          web: {
            'cluster-1': {
              success: false,
              error: {
                Status: 'Failure',
                Causes: [
                  {
                    Type: 'FieldValueInvalid',
                    FieldPath: 'spec.replicas',
                    Message: 'must be positive',
                  },
                  {
                    Type: 'FieldValueInvalid',
                    FieldPath: 'metadata.labels[app]',
                    Message: 'Invalid value: "deprecated!": a valid label must be an empty string',
                  },
                ],
              },
            },
          },
        },
      });

      expect(analysis.resources[0].clusterResults['cluster-1']?.possibleFix).toContain(
        'label value',
      );
    });

    it('gives label guidance for a valid-charset label value exceeding 63 characters', () => {
      const longValue = 'a'.repeat(64);
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: {
          web: {
            'cluster-1': {
              success: false,
              error: {
                Status: 'Failure',
                Causes: [
                  {
                    Type: 'FieldValueInvalid',
                    FieldPath: 'metadata.labels[app]',
                    Message: `Invalid value: "${longValue}": must be no more than 63 characters`,
                  },
                ],
              },
            },
          },
        },
      });

      const result = analysis.resources[0].clusterResults['cluster-1'];
      expect(result.status).toBe('failed');
      expect(result.possibleFix).toContain('label value');
      expect(result.possibleFix).toContain('63 characters');
    });

    it('does not give label guidance when a non-label field exceeds 63 characters', () => {
      const longValue = 'a'.repeat(64);
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: {
          web: {
            'cluster-1': {
              success: false,
              error: {
                Status: 'Failure',
                Causes: [
                  {
                    Type: 'FieldValueInvalid',
                    FieldPath: 'metadata.name',
                    Message: `Invalid value: "${longValue}": must be no more than 63 characters`,
                  },
                ],
              },
            },
          },
        },
      });

      expect(analysis.resources[0].clusterResults['cluster-1']?.possibleFix).not.toContain(
        'label value',
      );
    });

    it.each([
      'configuration uses a deprecated field and is invalid',
      'Warning: invalid configuration',
    ])('keeps an explicit dry-run failure blocking for "%s"', (message) => {
      const analysis = buildCompatibilityAnalysis({
        dryRunResponse: {
          web: { 'cluster-1': { success: false, error: { Status: message } } },
        },
        selectedK8sConnections: [{ id: 'cluster-1', metadata: { name: 'dev-cluster' } }],
      });

      expect(analysis.resources[0].clusterResults['cluster-1']).toMatchObject({
        status: 'failed',
        errorMessage: message,
      });
      expect(analysis.metrics).toMatchObject({ failedCount: 1, warningCount: 0 });
      expect(analysis.clusterSummaries[0]).toMatchObject({ failed: 1, warnings: 0, passed: 0 });
      expect(analysis.nextSteps).toContain('Resolve the failed resource (web) on dev-cluster.');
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
