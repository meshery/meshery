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

function stringValue(literal: string, offsets?: number[]): string {
  const raw = literal.slice(1, -1);
  if (literal[0] === '`' || !raw.includes('\\')) return raw;

  const control: Record<string, string> = {
    a: '\x07',
    b: '\b',
    f: '\f',
    n: '\n',
    r: '\r',
    t: '\t',
    v: '\v',
  };
  const chars =
    /((?:\\(?:x[89a-fA-F][\da-fA-F]|[23][0-7]{2}))+)|\\(x[\da-fA-F]{2}|u[\da-fA-F]{4}|U[\da-fA-F]{8}|[0-7]{3}|.)|./gsu;
  let value = '';
  for (const match of raw.matchAll(chars)) {
    const [source, byteEscapes, escape] = match;
    let char = source;
    if (byteEscapes) {
      const bytes = byteEscapes
        .slice(1)
        .split('\\')
        .map((byte) => (byte.startsWith('x') ? parseInt(byte.slice(1), 16) : parseInt(byte, 8)));
      char = new TextDecoder('utf-8', { ignoreBOM: true }).decode(Uint8Array.from(bytes));
    } else if (escape?.length === 1) {
      char = control[escape] ?? escape;
    } else if (escape) {
      const octal = /^[0-7]/.test(escape);
      const code = parseInt(octal ? escape : escape.slice(1), octal ? 8 : 16);
      char = code <= 0x10ffff ? String.fromCodePoint(code) : '\uFFFD';
    }
    value += char;
    if (offsets) {
      for (let i = value.length - char.length + 1; i <= value.length; i++) {
        offsets[i] = match.index + source.length;
      }
    }
  }
  return value;
}

function captureNames(literal: string): Set<string> {
  const pattern = stringValue(literal);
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

function expandReplacement(
  literal: string,
  expand: (source: string) => string,
  captures: Set<string>,
) {
  const offsets: number[] = [];
  const value = stringValue(literal, offsets);
  const referencesAndText = /\$\$|\$\{([\p{L}\p{Nd}_]+)\}|\$([\p{L}\p{Nd}_]+)|[^$]+|\$/gu;
  const sourceOffset = (index: number) => 1 + (offsets[index] ?? index);
  const parts = Array.from(value.matchAll(referencesAndText), (part) => {
    const start = sourceOffset(part.index);
    const source = literal.slice(start, sourceOffset(part.index + part[0].length));
    const name = part[1] ?? part[2];
    const text = name && !captures.has(name) ? expand(source) : source;
    const nameOffset = part[2] ? sourceOffset(part.index + 1) - start : 0;
    const expanded = text !== source;
    const decoded = expanded ? stringValue(literal[0] + text + literal[0]) : part[0];
    return { text, nameOffset, decoded, expanded };
  });
  if (!parts.some((part) => part.expanded)) return literal;
  const expandedValue = parts.map((part) => part.decoded).join('');
  let offset = 0;
  const body = parts.map(({ text, nameOffset, decoded, expanded }, i) => {
    referencesAndText.lastIndex = offset;
    offset += decoded.length;
    // A literal dollar before a brace must stay literal if expansion forms a capture name.
    if (decoded === '$' && referencesAndText.exec(expandedValue)?.[1]) return text + '$';
    if (nameOffset && !expanded && parts[i + 1]?.expanded) {
      return `${text.slice(0, nameOffset)}{${text.slice(nameOffset)}}`;
    }
    return text;
  });
  return literal[0] + body.join('') + literal.slice(sourceOffset(value.length));
}

/** Expand time macros while preserving capture references for Prometheus to resolve. */
export function expandTimeMacros(expr: string, window: TimeWindow): string {
  if (!/\$\{?__/.test(expr)) return expr;
  const macros = timeMacros(window);
  const expand = (token: string) =>
    token.replace(/\$\{(__\w+)\}|\$(__\w+)/g, (ref, braced, bare, offset) => {
      let start = offset;
      while (token[start - 1] === '\\') start--;
      if (token[0] !== '`' && (offset - start) % 2 === 1) return ref;
      const name = braced ?? bare;
      return macros[`$${name}`] ?? ref;
    });

  const tokens: string[] = [];
  const tokenPattern =
    /#[^\r\n]*|"(?:\\[^\n]|[^"\\\n])*"|'(?:\\[^\n]|[^'\\\n])*'|`[^`]*`|\$\{__\w+\}|\$__\w+|[\w:]+|\s+|\S/g;
  const calls: { depth: number; arg: number; replacement?: number }[] = [];
  let depth = 0;
  let previous = '';
  for (const match of expr.matchAll(tokenPattern)) {
    const token = match[0];
    const isString = /^["'`]/.test(token);
    if (isString && token.length === 1) {
      // No closing quote. Leave the rest for Prometheus to diagnose.
      tokens.push(expr.slice(match.index));
      break;
    }
    const i = tokens.length;
    tokens.push(token);
    if (token.startsWith('#') || !token.trim()) continue;
    const call = calls.at(-1);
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
        tokens[call.replacement] = expandReplacement(replacement, expand, captureNames(tokens[i]));
      }
    }
    previous = token;
  }
  return tokens.join('');
}

export type VariableValues = Record<string, string | { allValue: string }>;

/** Resolve time macros and template variables in a Grafana dashboard query. */
export function resolveExpr(expr: string, varValues: VariableValues, window: TimeWindow): string {
  let out = expr;
  for (const [macro, value] of Object.entries(timeMacros(window))) {
    out = out
      .split(macro)
      .join(value)
      .split(`\${${macro.slice(1)}}`)
      .join(value);
  }

  const names = Object.keys(varValues)
    .sort((a, b) => b.length - a.length)
    .map(escapeRegExp);
  const known = names.join('|') || '(?!)';
  const references = new RegExp(
    `\\$\\{(${known})(?::[^}]+)?\\}|\\[\\[(${known})(?::[^\\]]+)?\\]\\]|\\$(${known})\\b` +
      '|\\$\\{(?!__)[A-Za-z_]\\w*(?::[^}]+)?\\}|\\$(?!__)[A-Za-z_]\\w*',
    'g',
  );

  const literals =
    /#[^\r\n]*|(?:([a-zA-Z_]\w*)\s*(!?=)\s*)?("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`[^`]*`)/g;
  out = out.replace(literals, (literal, label, op, quoted: string) => {
    if (!op) return literal;
    for (const [, braced, bracketed, bare] of quoted.matchAll(references)) {
      const name = braced ?? bracketed ?? bare;
      if (name === undefined) continue;
      const value = varValues[name];
      if (value && (typeof value !== 'string' || value === '.*' || value.includes('|'))) {
        return `${label}${op === '=' ? '=~' : '!~'}${quoted}`;
      }
    }
    return literal;
  });

  const expand = (source: string, parents: string[]): string =>
    source.replace(references, (ref, braced, bracketed, bare) => {
      const name = braced ?? bracketed ?? bare;
      const value = name === undefined ? undefined : varValues[name];
      if (value === undefined) return parents.length ? ref : '.*';
      if (typeof value === 'string') return value;
      if (parents.includes(name)) return '.*';
      return expand(value.allValue, [...parents, name]);
    });

  return expand(out, []);
}
