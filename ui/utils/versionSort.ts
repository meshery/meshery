import { compose } from 'lodash/fp';
import { WILDCARD_V } from './hooks/useMeshModelComponents';

// Kubernetes API version shape: v<major>[(alpha|beta)[<minor>]], e.g. v2, v1beta1, v2alpha3.
// The pre-release number is optional so a bare label (v2beta) still orders by major.
const KUBE_VERSION = /^v(\d+)(?:(alpha|beta)(\d*))?$/;

/** Drop the API group of a Kubernetes apiVersion ("autoscaling/v2" -> "v2"). */
function versionWithoutGroup(apiVersion: string): string {
  return apiVersion.slice(apiVersion.lastIndexOf('/') + 1);
}

/**
 * Orders two pre-release apiVersions of the same level (both alpha or both beta)
 * in increasing order: numerically by major, then by pre-release number, so
 * v1beta10 > v1beta2 and v2beta1 > v1beta3. Kubernetes-shaped versions rank above
 * free-form ones, which fall back to the natural version comparator.
 */
function preReleaseComparatorFn(a: string, b: string): number {
  const verA = versionWithoutGroup(a);
  const verB = versionWithoutGroup(b);
  const matchA = KUBE_VERSION.exec(verA);
  const matchB = KUBE_VERSION.exec(verB);
  if (matchA && matchB) {
    return (
      Number(matchA[1]) - Number(matchB[1]) || (Number(matchA[3]) || 0) - (Number(matchB[3]) || 0)
    );
  }
  if (matchA) return 1;
  if (matchB) return -1;
  return versionSortComparatorFn(verA, verB) ?? verA.localeCompare(verB);
}

/**
 * returns the API Version that should be used and is most stable
 * Priority Order v1 > v1beta > v1alpha
 *
 * Accepts group-qualified Kubernetes apiVersions ("autoscaling/v2") and returns
 * the matching entry unchanged.
 *
 * @param {Array.<String>} versionList
 */
export default function getMostRecentVersion(versionList: unknown): string | undefined {
  if (!Array.isArray(versionList) || versionList.length === 0) return undefined;

  return rankApiVersions(versionList).selected;
}

function rankApiVersions(versionList: unknown[]) {
  const stableList: string[] = [];
  const alphaList: string[] = [];
  const betaList: string[] = [];

  versionList.forEach((apiVersion) => {
    if (typeof apiVersion !== 'string' || !apiVersion) return;

    const version = versionWithoutGroup(apiVersion);
    const isAlpha = version.includes('alpha'); // returns true if matches alpha in string
    const isBeta = version.includes('beta'); // returns true if matches beta in string
    const isStable = !isAlpha && !isBeta && /^v?[0-9]+(\.[0-9]+)*$/i.test(version);

    isStable && stableList.push(apiVersion);
    isAlpha && alphaList.push(apiVersion);
    isBeta && betaList.push(apiVersion);
  });

  stableList
    .sort((a, b) => versionSortComparatorFn(versionWithoutGroup(a), versionWithoutGroup(b)) ?? 0)
    .reverse();
  alphaList.sort(preReleaseComparatorFn).reverse();
  betaList.sort(preReleaseComparatorFn).reverse();

  // priority order: stable > beta > alpha
  const fallback = versionList.find((v): v is string => typeof v === 'string' && v.length > 0);
  const preferred = stableList[0] || betaList[0] || alphaList[0];
  return { selected: preferred || fallback, preferred, stableList, betaList, alphaList };
}

function stability(version: string) {
  const match = KUBE_VERSION.exec(versionWithoutGroup(version));
  if (!match) return 'Unclassified';
  if (!match[2]) return 'Stable';
  return match[2] === 'beta' ? 'Beta' : 'Alpha';
}

export function describeApiVersions(
  selected: string,
  versions: readonly string[],
  wildcard: boolean,
) {
  const unique = [...new Set(versions.filter((v) => typeof v === 'string' && v.trim()))];
  const { selected: winner, preferred, stableList, betaList, alphaList } = rankApiVersions(unique);
  const inScope = unique.includes(selected);
  const ordered = new Set(inScope ? [selected] : []);
  for (const version of [...stableList, ...betaList, ...alphaList, ...unique]) ordered.add(version);
  const options = Array.from(ordered, (version) => ({ version, stability: stability(version) }));

  const comparison = unique.length > 1 || !inScope;
  let reason = comparison
    ? 'Meshery selected this version, but the available registry data does not show why.'
    : '';
  if (comparison && inScope && (wildcard ? unique[0] : winner) === selected) {
    if (wildcard) {
      reason = 'In All Versions, Meshery uses the first definition returned for this kind.';
    } else if (!preferred) {
      reason = 'Meshery used the first returned version as a fallback.';
    } else if (options.every((option) => option.stability !== 'Unclassified')) {
      if (stableList.length > 1) reason = 'Meshery chose the highest stable version shown.';
      else if (stableList.length)
        reason = 'Meshery prefers stable versions over beta and alpha versions.';
      else if (betaList.length)
        reason = 'With no stable version shown, Meshery chose the highest beta version.';
      else
        reason = 'With no stable or beta version shown, Meshery chose the highest alpha version.';
    }
  }
  return { options, reason, selectedStability: stability(selected) };
}

// Pure decimal-digit segment (excludes scientific notation like "1e2", hex like "0x10", and "").
const DECIMAL_DIGITS = /^\d+$/;

// Compares decimal digit runs exactly, without Number precision loss or Infinity - Infinity NaN.
function compareDigitRuns(a: string, b: string): number {
  const digitsA = a.replace(/^0+(?=\d)/, '');
  const digitsB = b.replace(/^0+(?=\d)/, '');
  if (digitsA.length !== digitsB.length) return digitsA.length - digitsB.length;
  return digitsA < digitsB ? -1 : digitsA > digitsB ? 1 : 0;
}

function stripBuildMetadata(version: string): string {
  const plusIndex = version.indexOf('+');
  return plusIndex > 0 ? version.slice(0, plusIndex) : version;
}

/**
 * Sorts version in "INCREASING ORDER", apply reverse if wanted to sort in decreasing order
 *
 * @param {string} versionA
 * @param {string} versionB
 * @returns
 */
export function versionSortComparatorFn(versionA: unknown, versionB: unknown): number | undefined {
  if (typeof versionA !== 'string' || typeof versionB !== 'string' || !versionA || !versionB) {
    return;
  }

  if (versionA === versionB) {
    return 0;
  }

  if (versionA === WILDCARD_V) {
    return -1;
  }

  if (versionB === WILDCARD_V) {
    return 1;
  }

  const normalizedA = stripBuildMetadata(versionA);
  const normalizedB = stripBuildMetadata(versionB);

  if (normalizedA === normalizedB) {
    return 0;
  }

  const verA = normalizedA.split('.');
  const verB = normalizedB.split('.');
  const maxLen = Math.max(verA.length, verB.length);
  let inPrerelease = false;

  for (let i = 0; i < maxLen; i++) {
    let segA = verA[i];
    let segB = verB[i];

    // At the start of the version, remove v/V only when it prefixes a numeric version.
    if (i === 0) {
      if (segA !== undefined) segA = removeVFromVersion(segA);
      if (segB !== undefined) segB = removeVFromVersion(segB);
    }

    // Missing numeric release segments behave as "0" so shorter stable releases (e.g. "1" or "1.0")
    // still outrank pre-releases of the same base version ("1.0-alpha", "1.0.0-alpha"). Once inside
    // pre-release identifiers, a missing trailing segment stays "" so longer pre-releases rank higher.
    const effectiveA = segA ?? (inPrerelease ? '' : '0');
    const effectiveB = segB ?? (inPrerelease ? '' : '0');

    const isNumA = DECIMAL_DIGITS.test(effectiveA);
    const isNumB = DECIMAL_DIGITS.test(effectiveB);

    if (isNumA && isNumB) {
      const diff = compareDigitRuns(effectiveA, effectiveB);
      if (diff !== 0) {
        return diff;
      }
    } else {
      const cmp = compareSegmentNaturally(effectiveA, effectiveB, !inPrerelease);
      if (cmp !== 0) {
        return cmp;
      }
      inPrerelease = true;
    }
  }

  if (verA.length !== verB.length) {
    return verA.length - verB.length;
  }

  return 0;
}

function compareSegmentNaturally(
  segA: string,
  segB: string,
  allowReleaseBoundary: boolean,
): number {
  const tokensA = segA.match(/\d+|\D+/g) ?? [];
  const tokensB = segB.match(/\d+|\D+/g) ?? [];
  const minLen = Math.min(tokensA.length, tokensB.length);

  for (let i = 0; i < minLen; i++) {
    const tokA = tokensA[i];
    const tokB = tokensB[i];
    const isNumA = DECIMAL_DIGITS.test(tokA);
    const isNumB = DECIMAL_DIGITS.test(tokB);

    if (isNumA && isNumB) {
      const numDiff = compareDigitRuns(tokA, tokB);
      if (numDiff !== 0) {
        return numDiff;
      }
    } else if (!isNumA && !isNumB) {
      const lowerA = tokA.toLowerCase();
      const lowerB = tokB.toLowerCase();
      if (lowerA !== lowerB) {
        return lowerA < lowerB ? -1 : 1;
      }
      if (tokA !== tokB) {
        return tokA < tokB ? -1 : 1;
      }
    } else {
      return tokA < tokB ? -1 : 1;
    }
  }

  if (tokensA.length !== tokensB.length) {
    const extraToken = tokensA.length > tokensB.length ? tokensA[minLen] : tokensB[minLen];
    const extraIsPrereleaseSuffix = !DECIMAL_DIGITS.test(extraToken);
    const isReleaseBoundary =
      allowReleaseBoundary && minLen === 1 && DECIMAL_DIGITS.test(tokensA[0]);
    if (isReleaseBoundary && extraIsPrereleaseSuffix) {
      // A release without a pre-release suffix (e.g. "1" or "0") sorts higher than
      // one carrying a pre-release tag (e.g. "1beta1" or "0-alpha").
      return tokensA.length > tokensB.length ? -1 : 1;
    }
    return tokensA.length - tokensB.length;
  }

  return 0;
}

function removeVFromVersion(version: unknown): string | undefined {
  if (typeof version !== 'string' || !version) return;
  if (/^v(?=\d)/i.test(version)) {
    return version.substring(1);
  }
  return version;
}

/**
 * usually when you sort the version by string, the version 10.0.0 < 2.0.0, because of string sort,
 * ideally, it should be 10.0.0 > 2.0.0
 *
 * [ "2.2.1", "2.10.11", "10.1.2", "10.1.1" ] using this comparator function returns [ '10.1.2', '10.1.1', '2.10.11', '2.2.1' ]
 * @param {Array.<string>} versions
 * @returns Versions sorted in decreasing order
 */
export const sortByVersionInDecreasingOrder = (versions: unknown): string[] | undefined => {
  if (!Array.isArray(versions)) {
    return;
  }

  const validVersions = versions.filter((v): v is string => typeof v === 'string' && v.length > 0);

  // Count only concrete versions: a WILDCARD_V already in the input must not
  // trigger a second prepended copy, and it must stay first in the result.
  const concreteVersions = validVersions.filter((v) => v !== WILDCARD_V);
  const hasWildcard = concreteVersions.length !== validVersions.length;
  if (concreteVersions.length > 1 || hasWildcard) {
    return [WILDCARD_V, ...[...concreteVersions].sort(versionSortComparatorFn).reverse()];
  }

  return [...concreteVersions].sort(versionSortComparatorFn).reverse();
};

/**
 * Get Greater version between the two versions passed
 *
 * @param {string} v1
 * @param {string} v2
 */
export function getGreaterVersion(v1: unknown, v2: unknown): unknown {
  const comparatorResult = versionSortComparatorFn(v1, v2);

  if (comparatorResult === undefined) {
    if (typeof v1 === 'string' && v1.length > 0) return v1;
    if (typeof v2 === 'string' && v2.length > 0) return v2;
    return typeof v1 === 'string' ? v1 : v2;
  }

  if (comparatorResult >= 0) {
    return v1;
  }

  return v2;
}

/*
    MeshModel Specific
*/

/**
 *
 * @param {Array} models
 * @returns {Array} the de-duplicated models array with all the versions available
 */
function groupModelsByVersion(models: unknown): Array<any> {
  if (!Array.isArray(models)) {
    return [];
  }

  const modelMap: Record<string, any> = Object.create(null);
  models.forEach((model) => {
    if (!model || typeof model !== 'object' || !('name' in model)) return;
    const modelName = (model as any).name;
    if (typeof modelName !== 'string' || !modelName) return;

    const rawVersion = (model as any).version;
    const versionList = Array.isArray(rawVersion)
      ? [...new Set(rawVersion)]
      : rawVersion !== undefined
        ? [rawVersion]
        : [];

    const modelMapCurr = modelMap[modelName];
    if (modelMapCurr) {
      modelMap[modelName] = {
        ...modelMapCurr,
        version: [...new Set([...modelMapCurr.version, ...versionList])],
      };
    } else {
      modelMap[modelName] = {
        ...model,
        version: versionList,
      };
    }
  });

  return Object.values(modelMap);
}

function sortVersionsInModel(models: unknown) {
  if (!Array.isArray(models)) {
    return [];
  }
  return [...models].map((model) => ({
    ...model,
    version: sortByVersionInDecreasingOrder((model as any)?.version),
  }));
}

export const sortAndGroupVersionsInModel = compose(sortVersionsInModel, groupModelsByVersion);
