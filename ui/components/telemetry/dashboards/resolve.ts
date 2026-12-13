import {
  interpolate,
  quotedRegexValue,
  variableReferences,
  type RenderCustomAll,
  type VariableValues,
} from '../common/promql';
import type { Datasource, TemplateVar } from './types';

// Keep the existing import path for dashboard consumers.
export { resolveExpr } from '../common/promql';

// Grafana's "all" sentinel for template variables.
const ALL_VALUE = '$__all';

type CustomAllPart = string | { glob: string };

// Escapes regex metacharacters so multi-value selections match literally inside
// PromQL regex matchers (`=~` / `!~`). Character classes (`[.]`, `[$]`, ...)
// avoid invalid single-backslash PromQL string escapes and `String.replace` `$`
// expansion; `^`, `]`, and `\` use PromQL-escaped backslashes so both RE2 and
// JS `RegExp` accept them.
const escapePromqlRegexLiteral = (value: string): string =>
  value
    .replace(/[.*+?^${}()|[\]\\]/g, (ch) => {
      if (ch === '\\') return '\\\\\\\\';
      if (ch === '^' || ch === ']') return `\\\\${ch}`;
      return `[${ch}]`;
    })
    .replace(/"/g, '\\"');

/**
 * buildVarValues collects the saved selections used to resolve panel queries.
 * Custom All values are rendered per query because time macros depend on the
 * panel's time window and regex escaping depends on the surrounding quotes.
 * resolveDatasourceUid handles datasource variables separately.
 */
export function buildVarValues(templateVars: TemplateVar[] = []): VariableValues {
  const variables = new Map(
    templateVars
      .filter((v) => v.type !== 'datasource')
      .map((v) => {
        const custom = v.current?.[0] === ALL_VALUE ? v.allValue : undefined;
        const current = (v.current ?? []).filter((value) => value && value !== ALL_VALUE);
        return [v.name, { current, custom }] as const;
      }),
  );
  const references = variableReferences([...variables.keys()], true);
  const renderCustom =
    (root: string, allValue: string): RenderCustomAll =>
    (quote, withWindow) => {
      const textOf = (parts: CustomAllPart[]) =>
        parts.map((part) => (typeof part === 'string' ? part : part.glob)).join('');
      const expand = (source: string, parents: string[]): CustomAllPart[] =>
        interpolate(
          withWindow(source),
          references,
          ([ref, braced, format, bracketed, bracketFormat, bare]) => {
            const name = (braced ?? bracketed ?? bare)!;
            const { current, custom } = variables.get(name)!;
            if (parents.includes(name)) return [ref];
            const path = [...parents, name];
            if (custom) return expand(custom, path);
            if (!current.length) return ['.*'];
            const regex = (format ?? bracketFormat) === 'regex';
            const values = current.map((value) => expand(value, path));
            if (values.length === 1) {
              return regex ? [quotedRegexValue(textOf(values[0]!), quote)] : values[0]!;
            }
            if (!regex) return [{ glob: `{${values.map(textOf).join(',')}}` }];
            const patterns = values.map((parts) => quotedRegexValue(textOf(parts), quote));
            return ['(' + patterns.join('|') + ')'];
          },
        );
      const parts = expand(allValue, [root]);
      const value = parts
        .map((part) => {
          if (typeof part === 'string') return part;
          if (quote !== '"' && quote !== "'") return part.glob;
          const escaped = JSON.stringify(part.glob).slice(1, -1);
          return quote === '"' ? escaped : escaped.replaceAll('\\"', '"').replaceAll("'", "\\'");
        })
        .join('');
      const regex = parts
        .map((part) => (typeof part === 'string' ? part : quotedRegexValue(part.glob, quote)))
        .join('');
      const pattern = parts.some(
        (part) => typeof part === 'string' && /[\\^$*+?()[\]{}|]/.test(part),
      );
      return { value, regex, pattern };
    };

  return Object.fromEntries(
    Array.from(variables, ([name, { current, custom }]) => {
      if (custom) return [name, renderCustom(name, custom)];
      const value =
        current.length > 1 ? current.map(escapePromqlRegexLiteral).join('|') : current[0];
      return [name, value ?? '.*'];
    }),
  );
}

const varName = (ref?: string): string | null => {
  if (!ref) return null;
  const m = ref.match(/^\$\{?(\w+)\}?$/);
  return m ? m[1]! : null;
};

const pickDefault = (datasources: Datasource[]): string => {
  if (datasources.length === 0) return '';
  const def = datasources.find((d) => d.isDefault);
  if (def) return def.uid;
  const prom = datasources.find((d) => d.type === 'prometheus');
  return (prom ?? datasources[0]!).uid;
};

const matchDatasource = (value: string, datasources: Datasource[]): string => {
  if (!value || value === 'default') return pickDefault(datasources);
  const byUid = datasources.find((d) => d.uid === value);
  if (byUid) return byUid.uid;
  const byName = datasources.find((d) => d.name === value);
  if (byName) return byName.uid;
  return value; // unknown but concrete — let the backend try
};

/**
 * resolveDatasourceUid turns a panel/target datasource reference (which may be a
 * concrete UID, a `$datasource` variable, a name, or empty) into a concrete
 * datasource UID, falling back to the default datasource.
 */
export function resolveDatasourceUid(
  ref: string | undefined,
  templateVars: TemplateVar[] = [],
  datasources: Datasource[] = [],
): string {
  const name = varName(ref);
  if (name) {
    const dsVar = templateVars.find((v) => v.name === name && v.type === 'datasource');
    const current = (dsVar?.current ?? []).filter((c) => c && c !== ALL_VALUE);
    if (current.length > 0) {
      return matchDatasource(current[0]!, datasources);
    }
    return pickDefault(datasources);
  }
  return matchDatasource(ref ?? '', datasources);
}
