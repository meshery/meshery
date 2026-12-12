import type { TimeWindow } from './types';

export const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

function timeMacros(window: TimeWindow): Record<string, string> {
  const step = Math.max(1, window.step);
  const rangeSec = Math.max(1, window.end - window.start);
  const rateInterval = Math.max(step * 4, step + 15);

  return {
    $__rate_interval_ms: String(rateInterval * 1000),
    $__rate_interval: `${rateInterval}s`,
    $__interval_ms: String(step * 1000),
    $__interval: `${step}s`,
    $__range_ms: String(rangeSec * 1000),
    $__range_s: String(rangeSec),
    $__range: `${rangeSec}s`,
  };
}

function captureNames(literal: string): Set<string> {
  let pattern = literal.slice(1, -1);
  if (literal[0] !== '`') {
    const control: Record<string, string> = {
      a: '\x07',
      b: '\b',
      f: '\f',
      n: '\n',
      r: '\r',
      t: '\t',
      v: '\v',
    };
    pattern = pattern.replace(
      /\\(x[\da-fA-F]{2}|u[\da-fA-F]{4}|U[\da-fA-F]{8}|[0-7]{3}|.)/gs,
      (_, escape: string) => {
        if (escape.length === 1) return control[escape] ?? escape;
        const octal = /^[0-7]/.test(escape);
        const code = parseInt(octal ? escape : escape.slice(1), octal ? 8 : 16);
        return code <= 0x10ffff ? String.fromCodePoint(code) : '\uFFFD';
      },
    );
  }

  const names = new Set<string>();
  const syntax = /\\Q.*?(?:\\E|$)|\\.|\[:\^?[a-z]+:\]|\[|\]|\(\?P?<(\w+)>/gsu;
  let inClass = false;
  let match: RegExpExecArray | null;
  while ((match = syntax.exec(pattern))) {
    if (match[0] === '[' && !inClass) {
      inClass = true;
      if (pattern[syntax.lastIndex] === '^') syntax.lastIndex++;
      if (pattern[syntax.lastIndex] === ']') syntax.lastIndex++;
    } else if (match[0] === ']') {
      inClass = false;
    } else if (!inClass && match[1]) {
      names.add(match[1]);
    }
  }
  return names;
}

/** Expand the supported time macros without interpreting native PromQL label replacements. */
export function expandTimeMacros(expr: string, window: TimeWindow): string {
  const macros = timeMacros(window);
  const expand = (token: string, captures?: Set<string>) =>
    token.replace(/\$\{(__\w+)\}|\$(__\w+)/g, (ref, braced, bare) => {
      const name = braced ?? bare;
      return captures?.has(name) ? ref : (macros[`$${name}`] ?? ref);
    });

  const tokens =
    expr.match(
      /#[^\n]*|"(?:\\[\s\S]|[^"\\])*"|'(?:\\[\s\S]|[^'\\])*'|`[^`]*`|\$\{__\w+\}|\$__\w+|[\w:]+|\s+|\S/g,
    ) ?? [];
  const calls: { depth: number; arg: number; replacement?: number }[] = [];
  let depth = 0;
  let previous = '';
  for (const [i, token] of tokens.entries()) {
    if (token.startsWith('#') || !token.trim()) continue;
    const call = calls.at(-1);
    const isString = /^["'`]/.test(token);
    if (token === '(' || token === '[' || token === '{') {
      depth++;
      if (token === '(' && previous === 'label_replace') calls.push({ depth, arg: 1 });
    } else if (token === ')' || token === ']' || token === '}') {
      if (call?.depth === depth) calls.pop();
      depth--;
    } else if (token === ',' && call?.depth === depth) {
      call.arg++;
    } else if (call?.arg === 3 && isString) {
      call.replacement = i;
    } else {
      tokens[i] = expand(token);
      if (call?.arg === 5 && call.replacement !== undefined && isString) {
        const replacement = tokens[call.replacement];
        tokens[call.replacement] = expand(replacement, captureNames(tokens[i]));
      }
    }
    previous = token;
  }
  return tokens.join('');
}

/** Resolve time macros and template variables in a Grafana dashboard query. */
export function resolveExpr(
  expr: string,
  varValues: Record<string, string>,
  window: TimeWindow,
): string {
  let out = expr;
  for (const [macro, value] of Object.entries(timeMacros(window))) {
    out = out.split(macro).join(value).split(`\${${macro.slice(1)}}`).join(value);
  }

  // A variable that resolves to a regex — the match-all `.*` (unset / "All") or a
  // multi-value alternation `a|b` — is only meaningful inside a regex matcher.
  // Dashboards frequently use an exact matcher (e.g. `cluster="$cluster"`), which
  // would become `cluster=".*"` and match the literal string `.*` (returning no
  // data). Upgrade `=`/`!=` to `=~`/`!~` for matchers referencing such variables
  // before substituting, so the query returns data as Grafana would.
  for (const [name, value] of Object.entries(varValues)) {
    if (value !== '.*' && !value.includes('|')) continue; // concrete single value: leave `=` as-is
    const n = escapeRegExp(name);
    const ref = `(?:\\$\\{${n}(?::[^}]+)?\\}|\\[\\[${n}(?::[^\\]]+)?\\]\\]|\\$${n}\\b)`;
    const exactMatcher = new RegExp(`([a-zA-Z_]\\w*)\\s*(!?=)(?!~)\\s*("[^"]*${ref}[^"]*")`, 'g');
    out = out.replace(
      exactMatcher,
      (_m, label, op, quoted) => `${label}${op === '=' ? '=~' : '!~'}${quoted}`,
    );
  }

  // Known template variables: ${name}, $name, [[name]] / [[name:format]].
  for (const [name, value] of Object.entries(varValues)) {
    const n = escapeRegExp(name);
    const re = new RegExp(`\\$\\{${n}(?::[^}]+)?\\}|\\[\\[${n}(?::[^\\]]+)?\\]\\]|\\$${n}\\b`, 'g');
    out = out.replace(re, value);
  }

  // Any leftover non-macro variable -> match-all, so the query still runs.
  out = out.replace(/\$\{(?!__)[A-Za-z_]\w*(?::[^}]+)?\}|\$(?!__)[A-Za-z_]\w*/g, '.*');

  return out;
}
