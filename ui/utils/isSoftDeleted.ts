// SPDX-License-Identifier: Apache-2.0

export type DeletedAt =
  | null
  | undefined
  | string
  | { Valid?: boolean | null; Time?: string | null }
  | { valid?: boolean | null; time?: string | null };

/**
 * Whether a record is soft-deleted, across the deletedAt shapes the
 * APIs return: null/undefined, an ISO timestamp string, or a
 * sql.NullTime-like { Valid, Time } object. Never throws on null.
 */
export function isSoftDeleted(deletedAt: DeletedAt): boolean {
  if (deletedAt == null) return false;
  if (typeof deletedAt === 'string') return deletedAt.length > 0;
  if ('Valid' in deletedAt) return deletedAt.Valid === true;
  if ('valid' in deletedAt) return deletedAt.valid === true;
  return false;
}
