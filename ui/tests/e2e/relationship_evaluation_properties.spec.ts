import { test, expect, type APIRequestContext } from '@playwright/test';
import { ENV } from './env';
import { RelationshipTestFixtures } from './fixtures/relationships/index';

interface PatchConfig {
  mutatorRef?: string[][];
  mutatedRef?: string[][];
}

interface MatchSelectorItem {
  id?: string;
  mutatorRef?: string[][];
  mutatedRef?: string[][];
}

interface SelectorEndpoint {
  id?: string;
  kind?: string;
  patch?: PatchConfig;
  match?: {
    from?: MatchSelectorItem[];
    to?: MatchSelectorItem[];
  };
}

interface RelationshipDefinition {
  kind?: string;
  type?: string;
  subType?: string;
  status?: string;
  selectors?: Array<{
    allow?: {
      from?: SelectorEndpoint[];
      to?: SelectorEndpoint[];
    };
  }>;
}

interface DesignComponent {
  id: string;
  component?: {
    kind?: string;
  };
  [key: string]: unknown;
}

interface ResolvedAlias {
  resolvedParentId: string;
  resolvedRefFieldPath: string[];
}

interface DesignDocument {
  id: string;
  name: string;
  components?: DesignComponent[];
  relationships?: RelationshipDefinition[];
  metadata?: {
    resolvedAliases?: Record<string, ResolvedAlias>;
  };
  [key: string]: unknown;
}

interface EvaluationAction {
  op?: string;
  value?: {
    relationship?: {
      status?: string;
    };
  };
}

interface EvaluationResponse {
  design: DesignDocument;
  actions?: EvaluationAction[];
}

interface MutationTarget {
  mutatorRef: string[];
  mutatedRef: string[];
  mutatorId: string;
  mutatedId: string;
}

// --- Helpers ---

function getAtPath(obj: unknown, pathSegments: string[]): unknown {
  let current: unknown = obj;
  for (const key of pathSegments) {
    if (current == null || typeof current !== 'object') return undefined;
    current = (current as Record<string, unknown>)[key];
  }
  return current;
}

function findComponent(design: DesignDocument, id: string): DesignComponent | undefined {
  return design.components?.find((c) => c.id === id);
}

function fromSelector(rel: RelationshipDefinition): SelectorEndpoint | undefined {
  return rel.selectors?.[0]?.allow?.from?.[0];
}

function toSelector(rel: RelationshipDefinition): SelectorEndpoint | undefined {
  return rel.selectors?.[0]?.allow?.to?.[0];
}

// Extract mutation targets from a relationship's patch fields.
function extractPatchMutations(rel: RelationshipDefinition): MutationTarget[] {
  const from = fromSelector(rel);
  const to = toSelector(rel);
  if (!from || !to) return [];

  const fromPatch = from.patch;
  const toPatch = to.patch;

  let mutatorRef: string[] | undefined;
  let mutatedRef: string[] | undefined;
  let mutatorId: string | undefined;
  let mutatedId: string | undefined;

  if (fromPatch?.mutatorRef?.[0]) {
    mutatorRef = fromPatch.mutatorRef[0];
    mutatorId = from.id;
  } else if (toPatch?.mutatorRef?.[0]) {
    mutatorRef = toPatch.mutatorRef[0];
    mutatorId = to.id;
  }

  if (toPatch?.mutatedRef?.[0]) {
    mutatedRef = toPatch.mutatedRef[0];
    mutatedId = to.id;
  } else if (fromPatch?.mutatedRef?.[0]) {
    mutatedRef = fromPatch.mutatedRef[0];
    mutatedId = from.id;
  }

  if (!mutatorRef || !mutatedRef || !mutatorId || !mutatedId) return [];
  return [{ mutatorRef, mutatedRef, mutatorId, mutatedId }];
}

// Extract mutation targets from a relationship's match fields (used by binding relationships).
function extractMatchMutations(rel: RelationshipDefinition): MutationTarget[] {
  const results: MutationTarget[] = [];
  const selectorItems = [fromSelector(rel), toSelector(rel)];

  for (const sel of selectorItems) {
    if (!sel?.match) continue;
    const matchFrom = sel.match.from ?? [];
    const matchTo = sel.match.to ?? [];

    // Find the side with mutatorRef and the side with mutatedRef
    for (const mSel of [...matchFrom, ...matchTo]) {
      if (!mSel?.mutatorRef?.length || !mSel.id) continue;
      for (const oSel of [...matchFrom, ...matchTo]) {
        if (oSel === mSel || !oSel?.mutatedRef?.length || !oSel.id) continue;
        const count = Math.min(mSel.mutatorRef.length, oSel.mutatedRef.length);
        for (let i = 0; i < count; i++) {
          const mutatorRef = mSel.mutatorRef[i];
          const mutatedRef = oSel.mutatedRef[i];
          if (!mutatorRef || !mutatedRef) continue;
          // Skip wildcard paths (contain "_")
          if (mutatedRef.includes('_')) continue;
          results.push({
            mutatorRef,
            mutatedRef,
            mutatorId: mSel.id,
            mutatedId: oSel.id,
          });
        }
      }
    }
  }
  return results;
}

// Extract all mutation targets from a relationship (patch fields first, then match fields).
function extractAllMutations(rel: RelationshipDefinition): MutationTarget[] {
  const patchMutations = extractPatchMutations(rel);
  if (patchMutations.length > 0) return patchMutations;
  return extractMatchMutations(rel);
}

// Deep clone a JSON-serializable object
function deepClone<T>(obj: T): T {
  return JSON.parse(JSON.stringify(obj)) as T;
}

function isIdempotentCleanupAction(action: EvaluationAction): boolean {
  return action?.op === 'delete_relationship' && action?.value?.relationship?.status === 'deleted';
}

// Delete the value at the given path in an object.
// Returns true if something was deleted.
function deleteAtPath(obj: Record<string, unknown>, pathSegments: string[]): boolean {
  let current: unknown = obj;
  for (let i = 0; i < pathSegments.length - 1; i++) {
    if (current == null || typeof current !== 'object') return false;
    const key = pathSegments[i];
    if (key === undefined) return false;
    current = (current as Record<string, unknown>)[key];
  }
  if (current == null || typeof current !== 'object') return false;
  const lastKey = pathSegments[pathSegments.length - 1];
  if (lastKey === undefined || !(lastKey in current)) return false;
  delete (current as Record<string, unknown>)[lastKey];
  return true;
}

async function evaluateDesign(
  request: APIRequestContext,
  design: DesignDocument,
): Promise<EvaluationResponse> {
  const resp = await request.post(`${ENV.MESHERY_SERVER_URL}/api/registry/relationships/evaluate`, {
    data: {
      design: { ...design, relationships: [] },
      options: { returnDiffOnly: false, enableTrace: false },
    },
  });
  expect(resp.ok()).toBeTruthy();
  return (await resp.json()) as EvaluationResponse;
}

// Cache evaluated designs to avoid redundant API calls across tests for the same fixture.
const evaluationCache = new Map<string, EvaluationResponse>();

async function getEvaluatedDesign(
  request: APIRequestContext,
  fixture: DesignDocument,
): Promise<EvaluationResponse> {
  const key = fixture.id;
  const cached = evaluationCache.get(key);
  if (cached) return cached;
  const response = await evaluateDesign(request, fixture);
  evaluationCache.set(key, response);
  return response;
}

// --- Property-based Tests ---

test.describe('Relationship Evaluation Properties', { tag: '@relationship' }, () => {
  for (const fixture of RelationshipTestFixtures as unknown as DesignDocument[]) {
    test.describe(fixture.name, () => {
      // 1. Structural integrity: every approved relationship's from/to components exist
      test('structural integrity', async ({ request }) => {
        const { design } = await getEvaluatedDesign(request, fixture);
        const approvedRelationships = (design.relationships ?? []).filter(
          (rel) => rel.status === 'approved',
        );
        const fixtureHasApproved = (fixture.relationships ?? []).some(
          (rel) => rel.status === 'approved',
        );
        if (fixtureHasApproved) {
          expect(
            approvedRelationships.length,
            `expected evaluated design for ${fixture.name} to have at least one approved relationship`,
          ).toBeGreaterThan(0);
        }

        for (const rel of approvedRelationships) {
          const from = fromSelector(rel);
          const to = toSelector(rel);
          if (!from?.id || !to?.id) continue;

          expect(
            findComponent(design, from.id),
            `from component ${from.id} (${from.kind}) missing for ${rel.kind}/${rel.type}/${rel.subType}`,
          ).toBeDefined();
          expect(
            findComponent(design, to.id),
            `to component ${to.id} (${to.kind}) missing for ${rel.kind}/${rel.type}/${rel.subType}`,
          ).toBeDefined();
        }
      });

      // 2. Alias resolution: every resolvedAlias points to a valid value in the parent config
      test('alias resolution', async ({ request }) => {
        const { design } = await getEvaluatedDesign(request, fixture);
        const aliasEntries = Object.entries(design.metadata?.resolvedAliases ?? {});
        const fixtureHasAliases = Object.keys(fixture.metadata?.resolvedAliases ?? {}).length > 0;
        if (fixtureHasAliases) {
          expect(
            aliasEntries.length,
            `expected evaluated design for ${fixture.name} to have resolvedAliases`,
          ).toBeGreaterThan(0);
        }
        if (aliasEntries.length === 0) return;

        for (const [aliasId, alias] of aliasEntries) {
          const parent = findComponent(design, alias.resolvedParentId);
          expect(
            parent,
            `parent ${alias.resolvedParentId} missing for alias ${aliasId}`,
          ).toBeDefined();
          if (!parent) continue;

          const val = getAtPath(parent, alias.resolvedRefFieldPath);
          const pathStr = alias.resolvedRefFieldPath.join('.');
          expect(
            val,
            `alias ${aliasId} path ${pathStr} not found on parent ${parent.component?.kind}`,
          ).toBeDefined();
          expect(
            typeof val === 'object' && val !== null,
            `alias ${aliasId} path ${pathStr} should be an object, got ${typeof val}`,
          ).toBe(true);
        }
      });

      // 3. Config patching correctness: use the engine-evaluated design as baseline
      //    (with correctly discovered relationships), clear mutated values, re-evaluate
      //    WITH relationships, and verify the engine patches values back.
      test('config patching correctness', async ({ request }) => {
        // Step 1: Get baseline design with engine-discovered relationships
        const { design: baseline } = await getEvaluatedDesign(request, fixture);

        // Step 2: Extract mutation targets from the engine's relationships
        const patchTargets: Array<MutationTarget & { expectedVal: unknown }> = [];
        for (const rel of baseline.relationships ?? []) {
          if (rel.status !== 'approved') continue;
          for (const info of extractAllMutations(rel)) {
            const mutatorComp = findComponent(baseline, info.mutatorId);
            if (!mutatorComp) continue;
            const expectedVal = getAtPath(mutatorComp, info.mutatorRef);
            if (expectedVal === undefined) continue;
            patchTargets.push({ ...info, expectedVal });
          }
        }

        if (patchTargets.length === 0) return;

        // Step 3: Clone baseline, keep relationships, clear mutated values
        const tampered = deepClone(baseline);
        const cleared: Array<MutationTarget & { expectedVal: unknown }> = [];
        for (const target of patchTargets) {
          const comp = findComponent(tampered, target.mutatedId);
          if (!comp) continue;
          if (target.mutatedRef[0] !== 'configuration') continue;
          if (deleteAtPath(comp, target.mutatedRef)) {
            cleared.push(target);
          }
        }

        expect(cleared.length, 'no mutated values were cleared, nothing to test').toBeGreaterThan(
          0,
        );

        // Step 4: Re-evaluate WITH relationships so the engine patches values back
        const resp = await request.post(
          `${ENV.MESHERY_SERVER_URL}/api/registry/relationships/evaluate`,
          {
            data: {
              design: tampered,
              options: { returnDiffOnly: false, enableTrace: false },
            },
          },
        );
        expect(resp.ok()).toBeTruthy();
        const { design } = (await resp.json()) as EvaluationResponse;

        // Step 5: Verify engine patched the values back
        for (const target of cleared) {
          const mutatedComp = findComponent(design, target.mutatedId);
          if (!mutatedComp) continue;

          const patchedVal = getAtPath(mutatedComp, target.mutatedRef);
          expect(
            patchedVal,
            `engine failed to patch ${target.mutatedRef.join('.')} ` +
              `(expected ${JSON.stringify(target.expectedVal)})`,
          ).toEqual(target.expectedVal);
        }
      });

      // 4. Evaluation idempotency: re-evaluating produces no new meaningful actions
      test('evaluation idempotency', async ({ request }) => {
        const { design } = await getEvaluatedDesign(request, fixture);

        // Pass design WITH relationships intact for re-evaluation
        const resp = await request.post(
          `${ENV.MESHERY_SERVER_URL}/api/registry/relationships/evaluate`,
          {
            data: {
              design,
              options: { returnDiffOnly: false, enableTrace: false },
            },
          },
        );
        expect(resp.ok()).toBeTruthy();
        const secondResponse = (await resp.json()) as EvaluationResponse;

        const meaningfulActions = (secondResponse.actions ?? []).filter(
          (action) => action.op !== 'update_relationship' && !isIdempotentCleanupAction(action),
        );
        expect(
          meaningfulActions,
          `re-evaluation produced ${meaningfulActions.length} unexpected actions`,
        ).toHaveLength(0);
      });
    });
  }
});
