import _ from 'lodash';
import humanizeDuration from 'humanize-duration';
import { JsonParse } from './utils';

const humanize = humanizeDuration.humanizer();
humanize.languages['en-mini'] = {
  y: () => 'y',
  mo: () => 'mo',
  w: () => 'w',
  d: () => 'd',
  h: () => 'h',
  m: () => 'm',
  s: () => 's',
  ms: () => 'ms',
};

export const CLUSTER_ACTION_GRACE_PERIOD = 5000; // ms

/**
 * Show the time passed since the given date, in the desired format.
 *
 * @param date - The date since which to calculate the duration.
 * @param options - `format` takes "brief" or "mini". "brief" rounds the date and uses the largest suitable unit (e.g. "4 weeks"). "mini" uses something like "4w" (for 4 weeks).
 * @returns The formatted date.
 */
export function timeAgo(date, options = {}) {
  const fromDate = new Date(date);
  let now = new Date();

  if (process.env.UNDER_TEST === 'true') {
    // For testing, we consider the current moment to be 3 months from the dates we are testing.
    const days = 24 * 3600 * 1000; // in ms
    now = new Date(fromDate.getTime() + 90 * days);
  }

  return formatDuration(now.getTime() - fromDate.getTime(), options);
}

/** Format a duration in milliseconds to a human-readable string.
 *
 * @param duration - The duration in milliseconds.
 * @param options - `format` takes "brief" or "mini". "brief" rounds the date and uses the largest suitable unit (e.g. "4 weeks"). "mini" uses something like "4w" (for 4 weeks).
 * @returns The formatted duration.
 * */
export function formatDuration(duration, options) {
  const { format = 'brief' } = options;

  if (format === 'brief') {
    return humanize(duration, {
      fallbacks: ['en'],
      round: true,
      largest: 1,
    });
  }

  return humanize(duration, {
    language: 'en-mini',
    spacer: '',
    fallbacks: ['en'],
    round: true,
    largest: 1,
  });
}

export function getPercentStr(value, total) {
  if (total === 0) {
    return null;
  }
  const percentage = (value / total) * 100;
  const decimals = percentage % 10 > 0 ? 1 : 0;
  return `${percentage.toFixed(decimals)} %`;
}

export function getReadyReplicas(item) {
  return item.status.readyReplicas || item.status.numberReady || 0;
}

export function getTotalReplicas(item) {
  return item.spec.replicas || item.status.currentNumberScheduled || 0;
}

// compareUnits compares two units and returns true if their numeric value and unit suffix match
const VALID_UNIT_SUFFIXES = new Set([
  '',
  'n',
  'u',
  'm',
  'k',
  'M',
  'G',
  'T',
  'P',
  'E',
  'ki',
  'mi',
  'gi',
  'ti',
  'pi',
  'ei',
]);
const BINARY_UNIT_SUFFIXES = ['ki', 'mi', 'gi', 'ti', 'pi', 'ei'];

export function compareUnits(quantity1, quantity2) {
  const parseUnit = (raw) => {
    if (typeof raw !== 'string') {
      return null;
    }

    const compact = raw.replace(/\s/g, '');
    const match = compact.match(/^([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)(.*)$/);
    if (!match) {
      return null;
    }

    const suffix = match[2];
    const unit = VALID_UNIT_SUFFIXES.has(suffix)
      ? suffix
      : BINARY_UNIT_SUFFIXES.find((candidate) => candidate.toLowerCase() === suffix.toLowerCase());
    if (unit === undefined) {
      return null;
    }

    const decimalMatch = match[1].match(
      /^([+-]?)(?:(\d+)(?:\.(\d*))?|\.(\d+))(?:[eE]([+-]?\d+))?$/,
    );
    if (!decimalMatch) {
      return null;
    }

    const [, sign, whole, decimal, decimalOnly, exponentText] = decimalMatch;
    const integer = whole ?? '0';
    const fraction = decimal ?? decimalOnly ?? '';
    let digits = `${integer}${fraction}`.replace(/^0+/, '');
    let scale = (exponentText ? BigInt(exponentText) : 0n) - BigInt(fraction.length);

    if (!digits) {
      return { sign: '', digits: '0', scale: 0n, unit };
    }

    const trailingZeros = digits.match(/0+$/)?.[0].length ?? 0;
    if (trailingZeros) {
      digits = digits.slice(0, -trailingZeros);
      scale += BigInt(trailingZeros);
    }

    return {
      sign: sign === '-' ? '-' : '',
      digits,
      scale,
      unit,
    };
  };

  const qty1 = parseUnit(quantity1);
  const qty2 = parseUnit(quantity2);
  if (!qty1 || !qty2) {
    return false;
  }

  return (
    qty1.sign === qty2.sign &&
    qty1.digits === qty2.digits &&
    qty1.scale === qty2.scale &&
    qty1.unit === qty2.unit
  );
}

export function normalizeUnit(resourceType, quantity) {
  let type = resourceType;

  if (type.includes('.')) {
    type = type.split('.')[1];
  }

  let normalizedQuantity = '';
  let bytes = 0;
  switch (type) {
    case 'cpu':
      normalizedQuantity = quantity?.endsWith('m')
        ? `${Number(quantity.substring(0, quantity.length - 1)) / 1000}`
        : `${quantity}`;
      if (normalizedQuantity === '1') {
        normalizedQuantity = normalizedQuantity + ' ' + 'core';
      } else {
        normalizedQuantity = normalizedQuantity + ' ' + 'cores';
      }
      break;

    case 'memory':
      /**
       * Decimal: m | n | "" | k | M | G | T | P | E
       * Binary: Ki | Mi | Gi | Ti | Pi | Ei
       * Refer https://github.com/kubernetes-client/csharp/blob/840a90e24ef922adee0729e43859cf6b43567594/src/KubernetesClient.Models/ResourceQuantity.cs#L211
       */

      bytes = parseInt(quantity);
      if (quantity.endsWith('Ki')) {
        bytes *= 1024;
      } else if (quantity.endsWith('Mi')) {
        bytes *= 1024 * 1024;
      } else if (quantity.endsWith('Gi')) {
        bytes *= 1024 * 1024 * 1024;
      } else if (quantity.endsWith('Ti')) {
        bytes *= 1024 * 1024 * 1024 * 1024;
      } else if (quantity.endsWith('Pi')) {
        bytes *= 1024 * 1024 * 1024 * 1024 * 1024;
      } else if (quantity.endsWith('Ei')) {
        bytes *= 1024 * 1024 * 1024 * 1024 * 1024 * 1024;
      } else if (quantity.endsWith('m')) {
        bytes /= 1000;
      } else if (quantity.endsWith('u')) {
        bytes /= 1000 * 1000;
      } else if (quantity.endsWith('n')) {
        bytes /= 1000 * 1000 * 1000;
      } else if (quantity.endsWith('k')) {
        bytes *= 1000;
      } else if (quantity.endsWith('M')) {
        bytes *= 1000 * 1000;
      } else if (quantity.endsWith('G')) {
        bytes *= 1000 * 1000 * 1000;
      } else if (quantity.endsWith('T')) {
        bytes *= 1000 * 1000 * 1000 * 1000;
      } else if (quantity.endsWith('P')) {
        bytes *= 1000 * 1000 * 1000 * 1000 * 1000;
      } else if (quantity.endsWith('E')) {
        bytes *= 1000 * 1000 * 1000 * 1000 * 1000 * 1000;
      }

      if (bytes === 0) {
        normalizedQuantity = '0 Bytes';
      } else {
        const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB', 'PB', 'EB', 'ZB', 'YB'];
        const k = 1000;
        const dm = 2;
        const i = Math.floor(Math.log(bytes) / Math.log(k));
        console.debug('debug bytes:', bytes, i, sizes);
        normalizedQuantity = parseFloat((bytes / Math.pow(k, i)).toFixed(dm)) + ' ' + sizes[i];
      }
      break;

    default:
      normalizedQuantity = quantity;
      break;
  }
  return normalizedQuantity;
}

const RAM_TYPES = ['Bi', 'Ki', 'Mi', 'Gi', 'Ti', 'Pi', 'Ei'];
const UNITS = ['B', 'K', 'M', 'G', 'T', 'P', 'E'];

export const TO_GB = 1024 * 1024 * 1024;
export const TO_ONE_M_CPU = 1000000;
export const TO_ONE_CPU = 1000000000;

export function parseDiskSpace(value) {
  return parseUnitsOfBytes(value);
}

export function parseRam(value) {
  return parseUnitsOfBytes(value);
}

// A Kubernetes quantity: an optionally signed decimal number (which may have a
// fractional part, e.g. "1.5Gi" or "+1Gi"), then an exponent ("1.5e9"), a binary or decimal suffix
// ("Ki", "k", "M"), a byte suffix ("B"), or the milli suffix ("m").
const QUANTITY_PATTERN =
  /^([+-]?(?:\d+(?:\.\d*)?|\.\d+))(?:([eE][+-]?\d+)|((?:[KMGTPE]i|[KMGTPEkB]))|(m))?$/;

function parseUnitsOfBytes(value) {
  const result = parseQuantityBytes(value);
  // Reject non-finite results, as parseCpu does: "1e400", or a 301-digit
  // mantissa with an "Ei" suffix, is not a byte quantity and would render as "InfinityEi".
  return Number.isFinite(result) ? result : 0;
}

function parseQuantityBytes(value) {
  if (!value) return 0;

  const groups = String(value).trim().match(QUANTITY_PATTERN);
  if (!groups) return 0;

  const [, rawNumber, exponent, suffix, milli] = groups;
  const number = parseFloat(rawNumber);

  // number with exponent ex. 1e3, 1.5e9
  if (exponent !== undefined) {
    return parseFloat(rawNumber + exponent);
  }

  // milli ex. 500m
  if (milli !== undefined) {
    return number / 1000;
  }

  // number ex. 1000
  if (suffix === undefined) {
    return number;
  }

  const binary = suffix.endsWith('i');
  const unit = binary ? suffix.slice(0, -1) : suffix;
  if (unit === 'B') {
    return number;
  }

  const unitIndex = _.indexOf(UNITS, unit === 'k' ? 'K' : unit);

  // Unit + i ex. 1Ki, 1.5Gi
  if (binary) {
    return number * 1024 ** unitIndex;
  }

  // Unit ex. 1K, 1.5G
  return number * 1000 ** unitIndex;
}

export function unparseRam(value) {
  let i = 0;
  while (value >= 1024 && i < RAM_TYPES.length - 1) {
    i++;
    value /= 1024;
  }

  return {
    value: _.round(value, 1),
    unit: RAM_TYPES[i],
  };
}

// A CPU quantity: an optionally signed decimal number (which may have a
// fractional part or an exponent, e.g. "0.5" or "1e3"), then an optional
// nano ("n"), micro ("u") or milli ("m") suffix.
const CPU_QUANTITY_PATTERN = /^([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)([num])?$/;

const CPU_SUFFIX_TO_NANOCORES = {
  n: 1,
  u: 1000,
  m: 1000 * 1000,
};

// parseCpu converts a CPU quantity to nanocores. Like parseUnitsOfBytes, it
// accepts a string or a number, trims surrounding whitespace, and returns 0
// for anything that is not a whole valid quantity (e.g. "12abc").
export function parseCpu(value) {
  if (value === undefined || value === null) return 0;

  const groups = String(value).trim().match(CPU_QUANTITY_PATTERN);
  if (!groups) return 0;

  const [, rawNumber, suffix] = groups;
  const multiplier = suffix ? CPU_SUFFIX_TO_NANOCORES[suffix] : 1000 * 1000 * 1000;
  // isFinite catches an overflowing exponent ("1e400") and a value that is
  // finite as parsed but overflows once converted ("1e303m").
  const result = parseFloat(rawNumber) * multiplier;
  return Number.isFinite(result) ? result : 0;
}

export function unparseCpu(value) {
  const result = parseFloat(value);

  return {
    value: _.round(result / 1000000, 2),
    unit: 'm',
  };
}

export const resourceParsers = {
  cpu: parseCpu,
  memory: parseRam,
};

export function getResourceStr(value, resourceType) {
  const resourceFormatters = {
    cpu: unparseCpu,
    memory: unparseRam,
  };

  const valueInfo = resourceFormatters[resourceType](value);
  return `${valueInfo.value}${valueInfo.unit}`;
}

export const getStatus = (status) => {
  if (!status || typeof status !== 'string') {
    return false;
  }

  try {
    const attribute = JsonParse(status);

    if (!attribute) {
      return false;
    }
    if (attribute.phase) {
      return attribute.phase;
    }
    if (Array.isArray(attribute.conditions) && attribute.conditions.length > 0) {
      const readyCondition = attribute.conditions.find((condition) => condition?.type === 'Ready');
      return readyCondition?.status === 'True' ? 'Ready' : false;
    }

    return false;
  } catch (error) {
    console.error('Error parsing status:', error);
    return false;
  }
};

/**
 * Formats a Kubernetes memory quantity (e.g. "16284032Ki", "512Mi", or a plain
 * byte count) as GiB with two decimal places. Missing or invalid values are
 * shown as "N/A" rather than a misleading 0.00 GiB.
 */
export function formatMemoryGiB(memory?: string | null): string {
  const quantity = memory?.trim();
  if (!quantity || quantity.endsWith('B') || !QUANTITY_PATTERN.test(quantity)) {
    return 'N/A';
  }
  const bytes = parseQuantityBytes(quantity);
  if (!Number.isFinite(bytes)) {
    return 'N/A';
  }
  return `${(bytes / 1024 ** 3).toFixed(2)} GiB`;
}
