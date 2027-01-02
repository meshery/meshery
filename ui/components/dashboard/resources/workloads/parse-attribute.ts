import _ from 'lodash';
import { safeJsonParse } from '../../../../utils/json-utils';

/**
 * Parses a resource's `spec.attribute` or `status.attribute`. Returns null unless
 * it is a JSON object, so that valid JSON such as `123` or `[]` counts as unreadable.
 */
export function parseAttribute(attribute?: string | null): Record<string, any> | null {
  const parsed = safeJsonParse(attribute);
  return _.isPlainObject(parsed) ? parsed : null;
}
