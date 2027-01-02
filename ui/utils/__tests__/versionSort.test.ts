import { describe, expect, it } from 'vitest';
import getMostRecentVersion, {
  describeApiVersions,
  versionSortComparatorFn,
  sortByVersionInDecreasingOrder,
  getGreaterVersion,
  sortAndGroupVersionsInModel,
} from '../versionSort';
import { WILDCARD_V } from '../hooks/useMeshModelComponents';

describe('getMostRecentVersion', () => {
  it('returns undefined when called without a list', () => {
    expect(getMostRecentVersion(undefined)).toBeUndefined();
  });

  it('prefers stable (v1-v9) over beta over alpha', () => {
    expect(getMostRecentVersion(['v1alpha1', 'v1beta1', 'v1'])).toBe('v1');
    expect(getMostRecentVersion(['v1alpha1', 'v1beta1'])).toBe('v1beta1');
    expect(getMostRecentVersion(['v1alpha1'])).toBe('v1alpha1');
  });

  it('returns the highest stable version when multiple stables exist', () => {
    expect(getMostRecentVersion(['v1', 'v2', 'v3'])).toBe('v3');
  });

  it('handles multi-digit stable versions correctly', () => {
    expect(getMostRecentVersion(['v2', 'v10'])).toBe('v10');
    expect(getMostRecentVersion(['v1', 'v9', 'v10'])).toBe('v10');
    expect(getMostRecentVersion(['V2', 'V10'])).toBe('V10');
    expect(getMostRecentVersion(['V2', '10'])).toBe('10');
    expect(getMostRecentVersion(['V2', 'v10'])).toBe('v10');
  });

  it('orders semver pre-release numbers numerically in getMostRecentVersion', () => {
    expect(getMostRecentVersion(['v1.2.0-beta.2', 'v1.2.0-beta.10'])).toBe('v1.2.0-beta.10');
    expect(getMostRecentVersion(['v1.2.0-alpha.2', 'v1.2.0-alpha.10'])).toBe('v1.2.0-alpha.10');
    expect(getMostRecentVersion(['1.0.0-beta', '1.0.0-beta.foo'])).toBe('1.0.0-beta.foo');
    expect(getMostRecentVersion(['1.0.0-beta.1', '1.0.0-beta.1a'])).toBe('1.0.0-beta.1a');
    expect(getMostRecentVersion(['1.0.0-beta.1a', '1.0.0-beta.1'])).toBe('1.0.0-beta.1a');
  });

  it('orders mixed scientific-notation and alphanumeric pre-release segments without cycles', () => {
    const a = '1.0.0-beta.1e2';
    const b = '1.0.0-beta.99';
    const c = '1.0.0-beta.2foo';
    const permutations = [
      [a, b, c],
      [a, c, b],
      [b, a, c],
      [b, c, a],
      [c, a, b],
      [c, b, a],
    ];
    permutations.forEach((list) => {
      expect(getMostRecentVersion(list)).toBe(b);
    });
  });

  it('handles semantic versions for stable releases', () => {
    expect(getMostRecentVersion(['v1.0.0', 'v2.1.0', 'v1.9.0'])).toBe('v2.1.0');
    expect(getMostRecentVersion(['1.0.0', '2.0.0'])).toBe('2.0.0');
  });

  it('ranks group-qualified stable apiVersions above pre-releases', () => {
    expect(getMostRecentVersion(['autoscaling/v1', 'autoscaling/v2beta2', 'autoscaling/v2'])).toBe(
      'autoscaling/v2',
    );
    expect(getMostRecentVersion(['networking.k8s.io/v1beta1', 'networking.k8s.io/v1'])).toBe(
      'networking.k8s.io/v1',
    );
    expect(getMostRecentVersion(['batch/v1beta1', 'batch/v1'])).toBe('batch/v1');
    expect(getMostRecentVersion(['autoscaling/v2', 'autoscaling/v10'])).toBe('autoscaling/v10');
  });

  it('orders a bare pre-release label (no number) by its major version', () => {
    // v2beta has no pre-release number; it defaults to 0 and still outranks v1beta1.
    expect(getMostRecentVersion(['v1beta1', 'v2beta'])).toBe('v2beta');
    expect(getMostRecentVersion(['example.io/v1alpha2', 'example.io/v2alpha'])).toBe(
      'example.io/v2alpha',
    );
    // Within the same major, a numbered pre-release still beats the bare label.
    expect(getMostRecentVersion(['v2beta', 'v2beta1'])).toBe('v2beta1');
  });

  it('orders pre-release numbers numerically, not as strings', () => {
    expect(getMostRecentVersion(['v1beta2', 'v1beta10'])).toBe('v1beta10');
    expect(getMostRecentVersion(['v1alpha9', 'v1alpha10'])).toBe('v1alpha10');
    expect(getMostRecentVersion(['example.io/v1beta9', 'example.io/v1beta11'])).toBe(
      'example.io/v1beta11',
    );
  });

  it('orders pre-releases by major version before pre-release number', () => {
    expect(getMostRecentVersion(['v1beta3', 'v2beta1'])).toBe('v2beta1');
    expect(getMostRecentVersion(['v2alpha1', 'v10alpha1'])).toBe('v10alpha1');
  });

  it('still prefers any beta over any alpha', () => {
    expect(getMostRecentVersion(['example.io/v2alpha1', 'example.io/v1beta1'])).toBe(
      'example.io/v1beta1',
    );
  });

  it('returns the first entry when no stable/beta/alpha can be classified', () => {
    expect(getMostRecentVersion(['unknown', 'mystery'])).toBe('unknown');
  });

  it('handles an empty list (falls back to undefined via optional chaining)', () => {
    expect(getMostRecentVersion([])).toBeUndefined();
  });
});

describe('versionSortComparatorFn', () => {
  it('returns undefined when either argument is missing', () => {
    expect(versionSortComparatorFn(undefined, '1.0.0')).toBeUndefined();
    expect(versionSortComparatorFn('1.0.0', undefined)).toBeUndefined();
    expect(versionSortComparatorFn(null, null)).toBeUndefined();
  });

  it('satisfies comparator contract for WILDCARD_V (anti-symmetry and reflexivity)', () => {
    expect(versionSortComparatorFn(WILDCARD_V, '1.0.0')).toBe(-1);
    expect(versionSortComparatorFn('1.0.0', WILDCARD_V)).toBe(1);
    expect(versionSortComparatorFn(WILDCARD_V, WILDCARD_V)).toBe(0);
  });

  it('compares simple semver-style versions numerically', () => {
    expect(versionSortComparatorFn('1.0.0', '2.0.0')).toBeLessThan(0);
    expect(versionSortComparatorFn('2.0.0', '1.0.0')).toBeGreaterThan(0);
  });

  it('returns 0 when versions are equal', () => {
    expect(versionSortComparatorFn('1.2.3', '1.2.3')).toBe(0);
    expect(versionSortComparatorFn('v1.0.0', 'v1.0.0')).toBe(0);
  });

  it('handles a leading v prefix on either operand', () => {
    expect(versionSortComparatorFn('v1.0.0', '2.0.0')).toBeLessThan(0);
    expect(versionSortComparatorFn('v2.0.0', 'v1.0.0')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('v2', '10')).toBeLessThan(0);
    expect(versionSortComparatorFn('v10', '10')).toBe(0);
    expect(versionSortComparatorFn('V2', '10')).toBeLessThan(0);
    expect(versionSortComparatorFn('10', 'V2')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('V10', '10')).toBe(0);
    expect(versionSortComparatorFn('V1.0.0', 'v1.0.0')).toBe(0);
    expect(versionSortComparatorFn('V10', 'V2')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('version2', 'foo2')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('foo2', 'version2')).toBeLessThan(0);
    expect(versionSortComparatorFn('Version2', 'Foo2')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('version10', 'version2')).toBeGreaterThan(0);
  });

  it('compares pre-release segments numerically and ranks stable releases above pre-releases', () => {
    expect(versionSortComparatorFn('v1beta10', 'v1beta2')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('v1beta2', 'v1beta10')).toBeLessThan(0);
    expect(versionSortComparatorFn('v10alpha1', 'v2alpha1')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('v1.2.0-beta.10', 'v1.2.0-beta.2')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('v1', 'v1beta1')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('v1beta1', 'v1')).toBeLessThan(0);
    expect(versionSortComparatorFn('1.0.0', '1.0.0-alpha.1')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('1.0.0-alpha.1', '1.0.0')).toBeLessThan(0);
    expect(versionSortComparatorFn('v1beta1', 'v1beta')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('v1beta1', 'v1alpha2')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('1.0.0-1', '1.0.0-1a')).toBeLessThan(0);
    expect(versionSortComparatorFn('1.0.0-beta.1', '1.0.0-beta.1a')).toBeLessThan(0);
    expect(versionSortComparatorFn('1.0.0-beta.1a', '1.0.0-beta.1')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('1.0.0-beta.1', '1.0.0-beta.1foo')).toBeLessThan(0);
    expect(versionSortComparatorFn('1.0.0-beta.1', '1.0.0-beta.1e2')).toBeLessThan(0);
    expect(versionSortComparatorFn('1.0.0-beta.1', '1.0.0-beta.1-foo')).toBeLessThan(0);
  });

  it('compares the second segment when the first is equal', () => {
    expect(versionSortComparatorFn('1.10.0', '1.2.0')).toBeGreaterThan(0);
  });

  it('resolves unequal version segment lengths correctly', () => {
    expect(versionSortComparatorFn('1.0', '1.0.1')).toBeLessThan(0);
    expect(versionSortComparatorFn('1.0.1', '1.0')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('2.0', '2.0.0')).toBeLessThan(0);
    expect(versionSortComparatorFn('2.0.0', '2.0')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('1', '1.0-alpha')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('1.0-alpha', '1')).toBeLessThan(0);
    expect(versionSortComparatorFn('1.0', '1.0.0-alpha')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('1.0.0-alpha', '1.0')).toBeLessThan(0);
    expect(versionSortComparatorFn('1', '1.0.0-alpha')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('1', '1.0.1-alpha')).toBeLessThan(0);
  });

  it('maintains strict transitive ordering for non-decimal numeric-like segments', () => {
    const a = '1.0.0-beta.1e2';
    const b = '1.0.0-beta.99';
    const c = '1.0.0-beta.2foo';
    // Natural token order: 1 (from 1e2) < 2 (from 2foo) < 99
    expect(versionSortComparatorFn(a, c)).toBeLessThan(0);
    expect(versionSortComparatorFn(c, a)).toBeGreaterThan(0);
    expect(versionSortComparatorFn(c, b)).toBeLessThan(0);
    expect(versionSortComparatorFn(b, c)).toBeGreaterThan(0);
    expect(versionSortComparatorFn(a, b)).toBeLessThan(0);
    expect(versionSortComparatorFn(b, a)).toBeGreaterThan(0);
  });

  it('ignores semver +build metadata for version precedence', () => {
    expect(versionSortComparatorFn('1.0.0+build.1', '1.0.0-rc.1')).toBeGreaterThan(0);
    expect(versionSortComparatorFn('1.0.0-rc.1', '1.0.0+build.1')).toBeLessThan(0);
    expect(versionSortComparatorFn('1.0.0+build.1', '1.0.0')).toBe(0);
    expect(versionSortComparatorFn('1.0.0+build.1', '1.0.0+build.2')).toBe(0);
    expect(versionSortComparatorFn('1.0.0-alpha.1+build.9', '1.0.0-alpha.2+build.1')).toBeLessThan(
      0,
    );
  });

  it('compares oversized digit runs exactly without precision loss or NaN', () => {
    // Above Number.MAX_SAFE_INTEGER (2^53)
    expect(versionSortComparatorFn('r9007199254740992', 'r9007199254740993')).toBeLessThan(0);
    expect(versionSortComparatorFn('r9007199254740993', 'r9007199254740992')).toBeGreaterThan(0);

    // Above IEEE-754 max finite number (309 digits would become Infinity in Number())
    const huge = '9'.repeat(309);
    expect(versionSortComparatorFn(`1.${huge}.2`, `1.${huge}.1`)).toBeGreaterThan(0);
    expect(versionSortComparatorFn(`1.${huge}.1`, `1.${huge}.2`)).toBeLessThan(0);

    // Leading zeros remain numerically equal
    expect(versionSortComparatorFn('01.2', '1.2')).toBe(0);
    expect(versionSortComparatorFn('r01', 'r1')).toBe(0);
  });
});

describe('sortByVersionInDecreasingOrder', () => {
  it('returns undefined when given undefined / null', () => {
    expect(sortByVersionInDecreasingOrder(undefined)).toBeUndefined();
    expect(sortByVersionInDecreasingOrder(null)).toBeUndefined();
  });

  it('does not inject a wildcard for a single-version list', () => {
    expect(sortByVersionInDecreasingOrder(['1.0.0'])).toEqual(['1.0.0']);
  });

  it('prepends WILDCARD_V when there are multiple versions', () => {
    const result = sortByVersionInDecreasingOrder(['1.0.0', '2.0.0']);
    expect(result?.[0]).toBe(WILDCARD_V);
  });

  it('keeps exactly one WILDCARD_V when the input already contains it', () => {
    expect(sortByVersionInDecreasingOrder([WILDCARD_V, '2.0.0', '1.0.0'])).toEqual([
      WILDCARD_V,
      '2.0.0',
      '1.0.0',
    ]);
    expect(sortByVersionInDecreasingOrder([WILDCARD_V, '2.0.0'])).toEqual([WILDCARD_V, '2.0.0']);
    expect(sortByVersionInDecreasingOrder([WILDCARD_V])).toEqual([WILDCARD_V]);
  });

  it('sorts in decreasing order numerically', () => {
    expect(sortByVersionInDecreasingOrder(['2.2.1', '2.10.11', '10.1.2', '10.1.1'])).toEqual([
      WILDCARD_V,
      '10.1.2',
      '10.1.1',
      '2.10.11',
      '2.2.1',
    ]);
  });

  it('sorts pre-release and stable versions in decreasing numeric order', () => {
    expect(sortByVersionInDecreasingOrder(['v1beta2', 'v1beta10', 'v1alpha10', 'v1'])).toEqual([
      WILDCARD_V,
      'v1',
      'v1beta10',
      'v1beta2',
      'v1alpha10',
    ]);
    expect(
      sortByVersionInDecreasingOrder([
        '1.0.0-alpha.2',
        '1.0.0-alpha.10',
        '1.0.0-beta.1',
        '1.0.0-beta.1a',
        '1.0.0',
      ]),
    ).toEqual([
      WILDCARD_V,
      '1.0.0',
      '1.0.0-beta.1a',
      '1.0.0-beta.1',
      '1.0.0-alpha.10',
      '1.0.0-alpha.2',
    ]);
    expect(sortByVersionInDecreasingOrder(['V2', '10', 'v3'])).toEqual([
      WILDCARD_V,
      '10',
      'v3',
      'V2',
    ]);
  });

  it('does not mutate the input array', () => {
    const input = ['1.0.0', '2.0.0'];
    sortByVersionInDecreasingOrder(input);
    expect(input).toEqual(['1.0.0', '2.0.0']);
  });
});

describe('getGreaterVersion', () => {
  it('returns the higher of two versions', () => {
    expect(getGreaterVersion('2.0.0', '1.0.0')).toBe('2.0.0');
    expect(getGreaterVersion('1.0.0', '2.0.0')).toBe('2.0.0');
  });

  it('returns the first when versions are equal (comparator returns 0)', () => {
    const result = getGreaterVersion('1.0.0', '1.0.0');
    expect(result).toBe('1.0.0');
  });

  it('ranks stable releases above pre-releases and handles uppercase V prefix', () => {
    expect(getGreaterVersion('v1', 'v1beta1')).toBe('v1');
    expect(getGreaterVersion('v01', 'v1beta')).toBe('v01');
    expect(getGreaterVersion('1.0.0', '1.0.0-beta.1')).toBe('1.0.0');
    expect(getGreaterVersion('1.0.0-beta', '1.0.0-beta.foo')).toBe('1.0.0-beta.foo');
    expect(getGreaterVersion('1.0.0-beta.1', '1.0.0-beta.1a')).toBe('1.0.0-beta.1a');
    expect(getGreaterVersion('v1beta2', 'v1beta10')).toBe('v1beta10');
    expect(getGreaterVersion('V2', 'V10')).toBe('V10');
    expect(getGreaterVersion('V2', '10')).toBe('10');
    expect(getGreaterVersion('V2', 'v10')).toBe('v10');
    expect(getGreaterVersion('version2', 'foo2')).toBe('version2');
    expect(getGreaterVersion('Version2', 'Foo2')).toBe('Version2');
    expect(getGreaterVersion('1.0.0+build.1', '1.0.0-rc.1')).toBe('1.0.0+build.1');
    expect(getGreaterVersion('1.0.0-rc.1', '1.0.0+build.1')).toBe('1.0.0+build.1');
  });

  it('treats v-prefixed versions consistently with bare numbers', () => {
    expect(getGreaterVersion('v2.0.0', 'v1.0.0')).toBe('v2.0.0');
    expect(getGreaterVersion('v2.0.0', '10.0.0')).toBe('10.0.0');
  });
});

describe('sortAndGroupVersionsInModel', () => {
  it.each(['constructor', 'toString', '__proto__'])('groups model %s', (name) => {
    const result = sortAndGroupVersionsInModel([
      { name, version: 'v1' },
      { name, version: 'v2' },
    ]);

    expect(result).toEqual([{ name, version: [WILDCARD_V, 'v2', 'v1'] }]);
  });

  it('sorts pre-release and stable versions numerically inside grouped models', () => {
    const result = sortAndGroupVersionsInModel([
      { name: 'foo', version: ['v1beta2', 'v1beta10', 'v1'] },
      { name: 'bar', version: ['1.0.0-beta.1', '1.0.0-beta.1a', '1.0.0'] },
    ]);

    expect(result[0].version).toEqual([WILDCARD_V, 'v1', 'v1beta10', 'v1beta2']);
    expect(result[1].version).toEqual([WILDCARD_V, '1.0.0', '1.0.0-beta.1a', '1.0.0-beta.1']);
  });

  it('groups duplicate model names and de-duplicates versions', () => {
    const models = [
      { name: 'foo', version: '1.0.0' },
      { name: 'foo', version: '2.0.0' },
      { name: 'foo', version: '1.0.0' },
      { name: 'bar', version: '0.5.0' },
    ];

    const grouped = sortAndGroupVersionsInModel(models);
    expect(grouped).toHaveLength(2);

    const foo = grouped.find((m) => m.name === 'foo');
    expect(foo).toBeDefined();
    // wildcard appears at the front and duplicates are removed
    expect(foo!.version[0]).toBe(WILDCARD_V);
    expect(foo!.version).toContain('1.0.0');
    expect(foo!.version).toContain('2.0.0');
    // de-duplication: should not contain two '1.0.0' entries
    expect(foo!.version.filter((v) => v === '1.0.0')).toHaveLength(1);

    const bar = grouped.find((m) => m.name === 'bar');
    expect(bar).toBeDefined();
    expect(bar!.version).toEqual(['0.5.0']); // single version, no wildcard
  });

  it('does not mutate input model objects in-place', () => {
    const original = [
      { name: 'foo', version: '1.0.0' },
      { name: 'foo', version: '2.0.0' },
    ];

    sortAndGroupVersionsInModel(original);
    expect(original[0].version).toBe('1.0.0');
    expect(original[1].version).toBe('2.0.0');
  });

  it('returns an empty array when given null/undefined', () => {
    expect(sortAndGroupVersionsInModel(null)).toEqual([]);
    expect(sortAndGroupVersionsInModel(undefined)).toEqual([]);
  });

  it('handles an empty array', () => {
    expect(sortAndGroupVersionsInModel([])).toEqual([]);
  });
});

describe('getMostRecentVersion – defensive type guards', () => {
  it('returns undefined for non-array inputs', () => {
    expect(getMostRecentVersion(null)).toBeUndefined();
    expect(getMostRecentVersion(123)).toBeUndefined();
    expect(getMostRecentVersion('v1.0.0')).toBeUndefined();
    expect(getMostRecentVersion({})).toBeUndefined();
    expect(getMostRecentVersion(true)).toBeUndefined();
  });

  it('safely skips nullish and non-string elements inside array', () => {
    expect(getMostRecentVersion(['v1', null, undefined, 42, {}])).toBe('v1');
    expect(getMostRecentVersion([null, undefined, 42])).toBeUndefined();
    expect(getMostRecentVersion(['v1alpha1', null, 'v1'])).toBe('v1');
    expect(getMostRecentVersion([null, '', 'mystery'])).toBe('mystery');
    expect(getMostRecentVersion([''])).toBeUndefined();
  });
});

describe('versionSortComparatorFn – defensive type guards', () => {
  it('returns undefined when either argument is not a string', () => {
    expect(versionSortComparatorFn(42, '1.0.0')).toBeUndefined();
    expect(versionSortComparatorFn('1.0.0', 42)).toBeUndefined();
    expect(versionSortComparatorFn({}, '1.0.0')).toBeUndefined();
    expect(versionSortComparatorFn('1.0.0', [])).toBeUndefined();
    expect(versionSortComparatorFn(null, '1.0.0')).toBeUndefined();
    expect(versionSortComparatorFn('1.0.0', null)).toBeUndefined();
    expect(versionSortComparatorFn('', '1.0.0')).toBeUndefined();
    expect(versionSortComparatorFn('1.0.0', '')).toBeUndefined();
  });
});

describe('sortByVersionInDecreasingOrder – defensive type guards', () => {
  it('returns undefined for non-array inputs', () => {
    expect(sortByVersionInDecreasingOrder(123)).toBeUndefined();
    expect(sortByVersionInDecreasingOrder('1.0.0')).toBeUndefined();
    expect(sortByVersionInDecreasingOrder({})).toBeUndefined();
    expect(sortByVersionInDecreasingOrder(true)).toBeUndefined();
  });

  it('filters out non-string elements when sorting', () => {
    expect(sortByVersionInDecreasingOrder(['1.0.0', null, undefined, 42])).toEqual(['1.0.0']);
    expect(sortByVersionInDecreasingOrder([null, undefined])).toEqual([]);
    expect(sortByVersionInDecreasingOrder(['1.0.0', '2.0.0', null])).toEqual([
      WILDCARD_V,
      '2.0.0',
      '1.0.0',
    ]);
  });
});

describe('getGreaterVersion – defensive type guards', () => {
  it('falls back gracefully when non-string arguments are provided', () => {
    expect(getGreaterVersion(42, '1.0.0')).toBe('1.0.0');
    expect(getGreaterVersion('1.0.0', 42)).toBe('1.0.0');
    expect(getGreaterVersion('', '1.0.0')).toBe('1.0.0');
    expect(getGreaterVersion('1.0.0', '')).toBe('1.0.0');
    expect(getGreaterVersion(null, undefined)).toBeUndefined();
  });
});

describe('sortAndGroupVersionsInModel – defensive type guards', () => {
  it('returns empty array for non-array inputs', () => {
    expect(sortAndGroupVersionsInModel(123)).toEqual([]);
    expect(sortAndGroupVersionsInModel('models')).toEqual([]);
    expect(sortAndGroupVersionsInModel({})).toEqual([]);
  });

  it('de-duplicates duplicate versions in a single model entry without adding a wildcard', () => {
    const singleModelWithDuplicates = [{ name: 'foo', version: ['1.0.0', '1.0.0'] }];
    const result = sortAndGroupVersionsInModel(singleModelWithDuplicates);
    expect(result).toHaveLength(1);
    expect(result[0].name).toBe('foo');
    expect(result[0].version).toEqual(['1.0.0']);
  });

  it('safely ignores null or invalid elements in array', () => {
    const mixed = [
      null,
      undefined,
      42,
      { name: 'foo', version: '1.0.0' },
      { notAModel: true },
      { name: '', version: '2.0.0' },
    ];
    const result = sortAndGroupVersionsInModel(mixed);
    expect(result).toHaveLength(1);
    expect(result[0].name).toBe('foo');
    expect(result[0].version).toEqual(['1.0.0']);
  });
});

describe('configurator selection contract', () => {
  it.each([
    [['autoscaling/v1', 'autoscaling/v2beta1', 'autoscaling/v2'], 'autoscaling/v2'],
    [['example.io/v1', 'example.io/v2beta1'], 'example.io/v1'],
    [['example.io/v1alpha1', 'example.io/v1beta1', 'example.io/v1beta2'], 'example.io/v1beta2'],
    [['example.io/v1beta2', 'example.io/v1beta10'], 'example.io/v1beta10'],
    [['v1alpha2', 'v1alpha10'], 'v1alpha10'],
    [['custom', 'next'], 'custom'],
    [[null, undefined, ''], undefined],
    [[], undefined],
  ])('preserves the choice for %j', (versions, expected) => {
    expect(getMostRecentVersion(Object.freeze(versions))).toBe(expected);
  });
});

describe('API version details', () => {
  it.each([
    [['v2', 'v10', 'v2'], 'highest stable'],
    [['apps/v1', 'apps/v2beta1'], 'prefers stable'],
    [['apps/v1', 'apps/v2alpha1'], 'prefers stable'],
    [['v1', 'latest'], 'registry data'],
    [['1.2.3', 'v1.2'], 'registry data'],
    [['v1beta2', 'v1beta10', 'v2alpha1'], 'highest beta'],
    [['v1alpha2', 'v1alpha10'], 'highest alpha'],
    [['custom', 'next'], 'fallback'],
  ] as const)('explains the resolver choice for %j', (versions, reason) => {
    const selected = getMostRecentVersion(versions);
    if (!selected) throw new Error('Missing selection');
    const details = describeApiVersions(selected, Object.freeze(versions), false);
    expect(details.options[0]?.version).toBe(selected);
    expect(details.options).toHaveLength(new Set(versions).size);
    expect(details.reason).toContain(reason);
  });

  it('does not infer a reason from incomplete or inconsistent input', () => {
    expect(describeApiVersions('v1', ['v2'], false).reason).toContain('registry data');
    expect(describeApiVersions('v1', ['v1', 'v2'], false).reason).toContain('registry data');
    expect(describeApiVersions('custom', ['custom', 'next'], false).options[0]?.stability).toBe(
      'Unclassified',
    );
  });
});

it('avoids comparison claims for a single version and preserves numeric alternative order', () => {
  expect(describeApiVersions('v1', ['v1', 'v1'], false).reason).toBe('');
  expect(
    describeApiVersions('v1', ['v1', 'v2', 'v10'], true).options.map(({ version }) => version),
  ).toEqual(['v1', 'v10', 'v2']);
});

it.each(['custom', 'latest', '1.2.3', 'v1.2', 'unknown'])('keeps %s unclassified', (version) => {
  expect(describeApiVersions(version, [version], false).selectedStability).toBe('Unclassified');
});
