import {
  escapeStringDelimiter,
  escapeStringDelimiterPreservingReferences,
  interpolate,
  LITERAL_TEXTBOX_VARS,
  PRE_ESCAPED_VARS,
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

type CustomAllPart = string | { glob: string } | { literal: string };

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
 * resolveDatasource handles datasource variables separately.
 */
export function buildVarValues(templateVars: TemplateVar[] = []): VariableValues {
  const variables = new Map(
    templateVars
      .filter((v) => v.type !== 'datasource')
      .map((v) => {
        const custom = v.current?.[0] === ALL_VALUE ? v.allValue : undefined;
        const current = (v.current ?? []).filter(
          (value) => value !== ALL_VALUE && (value !== '' || v.type === 'textbox'),
        );
        return [v.name, { current, custom, type: v.type }] as const;
      }),
  );
  const references = variableReferences([...variables.keys()], true);
  const renderCustom =
    (root: string, allValue: string): RenderCustomAll =>
    (quote, withWindow, charge, replacement) => {
      const generated = (text: string) => {
        charge(0, text.length, 0);
        return text;
      };
      const textOf = (parts: CustomAllPart[]) =>
        parts
          .map((part) =>
            typeof part === 'string' ? part : 'literal' in part ? part.literal : part.glob,
          )
          .join('');
      const expand = (
        source: string,
        parents: string[],
        deferGlob = false,
        escapeLiteral = false,
      ): CustomAllPart[] => {
        charge(parents.length, source.length);
        const render = ([
          ref,
          braced,
          format,
          bracketed,
          bracketFormat,
          bare,
        ]: RegExpExecArray): CustomAllPart[] => {
          charge(parents.length);
          const name = (braced ?? bracketed ?? bare)!;
          const { current, custom } = variables.get(name)!;
          if (parents.includes(name))
            return [replacement && !deferGlob ? escapeStringDelimiter(ref, quote) : ref];
          const path = [...parents, name];
          if (custom) return expand(custom, path, deferGlob, false);
          if (!current.length) return ['.*'];
          const regex = (format ?? bracketFormat) === 'regex';
          const defer = deferGlob || regex || current.length > 1;
          const values = current.map((value) => expand(value, path, defer, !defer));
          if (values.length === 1) {
            return regex ? [generated(quotedRegexValue(textOf(values[0]!), quote))] : values[0]!;
          }
          if (!regex) return [{ glob: generated(`{${values.map(textOf).join(',')}}`) }];
          const patterns = values.map((parts) => generated(quotedRegexValue(textOf(parts), quote)));
          charge(0, patterns.length + 1, 0);
          return ['(' + patterns.join('|') + ')'];
        };
        const format = deferGlob ? textOf : formatParts;
        if (replacement) {
          const input = escapeLiteral
            ? escapeStringDelimiterPreservingReferences(source, quote, references)
            : source;
          return [replacement(input, references, (match) => format(render(match)))];
        }
        const expanded = withWindow(source);
        charge(0, Math.max(0, expanded.length - source.length), 0);
        if (!escapeLiteral) return interpolate(expanded, references, render);
        const parts: CustomAllPart[] = [];
        let offset = 0;
        for (const match of expanded.matchAll(references)) {
          if (match.index > offset) parts.push({ literal: expanded.slice(offset, match.index) });
          parts.push(...render(match));
          offset = match.index + match[0].length;
        }
        if (offset < expanded.length) parts.push({ literal: expanded.slice(offset) });
        return parts;
      };
      const formatParts = (parts: CustomAllPart[]) =>
        parts
          .map((part) => {
            if (typeof part === 'string') return part;
            const text = 'literal' in part ? part.literal : part.glob;
            if (quote !== '"' && quote !== "'") return text;
            const escaped = JSON.stringify(text).slice(1, -1);
            return quote === '"' ? escaped : escaped.replaceAll('\\"', '"').replaceAll("'", "\\'");
          })
          .join('');
      const parts = expand(allValue, [root]);
      const value = generated(formatParts(parts));
      const pattern = parts.some(
        (part) => typeof part === 'string' && /[\\^$*+?()[\]{}|]/.test(part),
      );
      return {
        value,
        pattern,
        get regex() {
          return parts
            .map((part) => {
              if (typeof part === 'string') return part;
              const text = 'literal' in part ? part.literal : part.glob;
              const escaped = quotedRegexValue(text, quote);
              charge(0, Math.max(0, escaped.length - text.length), 0);
              return escaped;
            })
            .join('');
        },
      };
    };

  const preEscaped = new Map<string, string>();
  const literalTextboxes = new Set<string>();
  const result: VariableValues = Object.fromEntries(
    Array.from(variables, ([name, { current, custom, type }]) => {
      if (custom) return [name, renderCustom(name, custom)];
      if (current.length > 1) {
        const value = current.map(escapePromqlRegexLiteral).join('|');
        preEscaped.set(name, value);
        return [name, value];
      }
      if (type === 'textbox' && current.length === 1) literalTextboxes.add(name);
      return [name, current[0] ?? '.*'];
    }),
  );
  if (preEscaped.size > 0) {
    Object.defineProperty(result, PRE_ESCAPED_VARS, { value: preEscaped });
  }
  if (literalTextboxes.size > 0) {
    Object.defineProperty(result, LITERAL_TEXTBOX_VARS, { value: literalTextboxes });
  }
  return result;
}

const varName = (ref?: string): string | null => {
  if (!ref) return null;
  const m = ref.match(/^(?:\$\{(\w+)(?::[^}]+)?\}|\[\[(\w+)(?::[^\]]+)?\]\]|\$(\w+))$/);
  return m ? (m[1] ?? m[2] ?? m[3])! : null;
};

const isExtendedVarSyntax = (ref?: string): boolean =>
  !!ref && (/^\[\[\w+(?::[^\]]+)?\]\]$/.test(ref) || /^\$\{\w+:[^}]+\}$/.test(ref));

interface DatasourceQueryType {
  type: string;
  // The variable reference that could not be turned into a concrete type.
  unresolved?: string;
}

// Resolves a datasource type value, following references to other template
// variables (e.g. a `$dsType` variable whose current value is "prometheus").
const resolveTypeValue = (
  value: string | undefined,
  templateVars: TemplateVar[],
  seen: Set<string>,
): string | null => {
  const text = value?.trim() ?? '';
  if (!text) return null;
  const ref = varName(text);
  if (!ref) return text;
  if (seen.has(ref)) return null;
  const next = templateVars.find((v) => v.name === ref);
  const current = (next?.current ?? []).find((c) => c && c !== ALL_VALUE);
  return resolveTypeValue(current, templateVars, new Set([...seen, ref]));
};

// A datasource variable stores the plugin type it is restricted to in its
// `query` field (for example "prometheus" or "$dsType"). The board endpoint
// already flattens Grafana's string and object query forms to a plain string.
const datasourceQueryType = (
  dsVar: TemplateVar | undefined,
  templateVars: TemplateVar[],
): DatasourceQueryType => {
  const raw = dsVar?.query?.trim() ?? '';
  if (!raw) return { type: '' };
  const ref = varName(raw);
  if (!ref) {
    // A `$` prefix that is not a resolvable reference names no concrete type.
    return raw.startsWith('$') ? { type: '', unresolved: raw } : { type: raw };
  }
  const refVar = templateVars.find((v) => v.name === ref);
  const current = (refVar?.current ?? []).find((c) => c && c !== ALL_VALUE);
  const type = resolveTypeValue(current, templateVars, new Set([ref]));
  return type ? { type } : { type: '', unresolved: raw };
};

const ofType = (datasources: Datasource[], type: string): Datasource[] => {
  const normalized = type.toLowerCase();
  return datasources.filter((d) => (d.type ?? '').toLowerCase() === normalized);
};

const pickDefault = (datasources: Datasource[]): string => {
  if (datasources.length === 0) return '';
  const def = datasources.find((d) => d.isDefault);
  if (def) return def.uid;
  const prom = datasources.find((d) => d.type === 'prometheus');
  return (prom ?? datasources[0]!).uid;
};

// Picks a datasource of the required type, preferring that type's default.
const pickForType = (type: string, datasources: Datasource[]): string | undefined => {
  const matches = ofType(datasources, type);
  if (matches.length === 0) return undefined;
  const def = matches.find((d) => d.isDefault);
  return (def ?? matches[0]!).uid;
};

const matchDatasource = (
  value: string,
  datasources: Datasource[],
  type = '',
): string | undefined => {
  const candidates = type ? ofType(datasources, type) : datasources;
  if (!value || value === 'default') {
    return type ? pickForType(type, datasources) : pickDefault(datasources);
  }
  const byUid = candidates.find((d) => d.uid === value);
  if (byUid) return byUid.uid;
  const byName = candidates.find((d) => d.name === value);
  if (byName) return byName.uid;
  // A selection outside the required type cannot run this query; resolve
  // within the type instead.
  if (type) return pickForType(type, datasources);
  return value; // unknown but concrete — let the backend try
};

export interface DatasourceResolution {
  uid: string;
  error?: string;
}

export interface ResolveDatasourceOptions {
  // When false, skip the type constraint and pass a saved value through when
  // the catalog cannot confirm it (the behavior before type-aware resolution).
  // Callers use this while the datasource catalog is not available.
  typed?: boolean;
}

/**
 * resolveDatasource turns a panel/target datasource reference (which may be a
 * concrete UID, a `$datasource` variable, a name, or empty) into a concrete
 * datasource UID. A datasource variable is resolved within the type its query
 * requires; when no datasource of that type exists, it returns a resolution
 * error instead of silently using an incompatible default.
 */
export function resolveDatasource(
  ref: string | undefined,
  templateVars: TemplateVar[] = [],
  datasources: Datasource[] = [],
  { typed = true }: ResolveDatasourceOptions = {},
): DatasourceResolution {
  const name = varName(ref);
  if (name) {
    const dsVar = templateVars.find((v) => v.name === name && v.type === 'datasource');
    if (dsVar || !isExtendedVarSyntax(ref)) {
      const queryType: DatasourceQueryType = typed
        ? datasourceQueryType(dsVar, templateVars)
        : { type: '' };
      // An unresolved type reference must not silently fall back to the default
      // datasource of another type.
      if (typed && queryType.unresolved) {
        return {
          uid: '',
          error: `Unable to resolve datasource type "${queryType.unresolved}" for the "${name}" variable.`,
        };
      }
      const requiredType = queryType.type;
      const current = (dsVar?.current ?? []).filter((c) => c && c !== ALL_VALUE);
      const uid = matchDatasource(current[0] ?? '', datasources, requiredType);
      if (uid) return { uid };
      return {
        uid: '',
        error: requiredType
          ? `No datasource of type "${requiredType}" is available for the "${name}" variable.`
          : `Could not resolve a datasource for the "${name}" variable.`,
      };
    }
  }
  const uid = matchDatasource(ref ?? '', datasources) ?? '';
  if (!uid) {
    return { uid: '', error: 'Could not resolve a datasource for the target.' };
  }
  return { uid };
}

/**
 * resolveDatasourceUid is the string form of resolveDatasource: the resolved
 * UID, or an empty string when no compatible datasource exists.
 */
export function resolveDatasourceUid(
  ref: string | undefined,
  templateVars: TemplateVar[] = [],
  datasources: Datasource[] = [],
): string {
  return resolveDatasource(ref, templateVars, datasources).uid;
}
