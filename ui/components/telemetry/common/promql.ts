import type { TimeWindow } from './types';

export const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

const timeMacroReference = /\$\{(__\w+)\}|\$(__\w+)/g;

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

function rejectEmbeddedRawStringBacktick(value: string, quote: string): string {
  if (quote === '`' && value.includes('`')) {
    throw new Error('PromQL raw string replacement cannot contain a backtick');
  }
  return value;
}

export function escapeStringDelimiter(value: string, quote: string): string {
  // Backtick strings are raw and cannot represent an embedded backtick.
  rejectEmbeddedRawStringBacktick(value, quote);
  if (quote !== '"' && quote !== "'") return value;

  let result = '';
  for (let i = 0; i < value.length; i++) {
    const char = value[i];

    if (char === '\n') {
      result += '\\n';
      continue;
    }

    if (char === '\\') {
      if (value[i + 1] === '\\') {
        result += '\\\\\\\\';
        i++;
        continue;
      }

      const escape = value
        .slice(i)
        .match(/^\\(?:x[\da-fA-F]{2}|u[\da-fA-F]{4}|U[\da-fA-F]{8}|[0-7]{3})/);

      if (escape) {
        result += escape[0];
        i += escape[0].length - 1;
        continue;
      }

      result += '\\\\';
      continue;
    } else if (char === quote) {
      result += '\\';
    }

    result += char;
  }

  return result;
}

export function escapeStringDelimiterPreservingReferences(
  value: string,
  quote: string,
  references: RegExp,
): string {
  const pattern = new RegExp(references.source, 'g');
  let result = '';
  let offset = 0;

  for (const match of value.matchAll(pattern)) {
    const index = match.index!;
    result += escapeStringDelimiter(value.slice(offset, index), quote);
    result += match[0];
    offset = index + match[0].length;
  }

  return result + escapeStringDelimiter(value.slice(offset), quote);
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
  references?: RegExp,
  render?: (match: RegExpExecArray) => string,
  append?: (size: number) => void,
) {
  const offsets: number[] = [];
  const value = stringValue(literal, offsets);
  const native = /\$\$|\$\{([\p{L}\p{Nd}_]+)\}|\$([\p{L}\p{Nd}_]+)/uy;
  const sourceOffset = (index: number) => 1 + (offsets[index] ?? index);
  const parts: { text: string; nameOffset: number; decoded: string; expanded: boolean }[] = [];
  for (let i = 0; i < value.length; ) {
    const start = sourceOffset(i);
    native.lastIndex = i;
    const part = value[i] === '$' ? native.exec(value) : null;
    const name = part?.[1] ?? part?.[2];
    const protectedRef = part && (!name || captures.has(name) || /^\d+$/.test(name));
    let end = i + (part?.[0].length ?? 1);
    let match: RegExpExecArray | null = null;
    if (!protectedRef && references && (literal[start] === '$' || literal[start] === '[')) {
      references.lastIndex = start;
      match = references.exec(literal);
      if (match) {
        end = i + 1;
        while (end < value.length && sourceOffset(end) < start + match[0].length) end++;
      }
    }
    const source = literal.slice(start, sourceOffset(end));
    const text = protectedRef
      ? source
      : match && render
        ? render(match)
        : name
          ? expand(source)
          : source;
    const nameOffset = part?.[2] ? sourceOffset(i + 1) - start : 0;
    const expanded = text !== source;
    if (expanded) append?.(text.length);
    const decoded = expanded ? stringValue(literal[0] + text + literal[0]) : value.slice(i, end);
    parts.push({ text, nameOffset, decoded, expanded });
    i = end;
  }
  if (!parts.some((part) => part.expanded)) return literal;
  const expandedValue = parts.map((part) => part.decoded).join('');
  let offset = 0;
  const body = parts.map(({ text, nameOffset, decoded, expanded }, i) => {
    offset += decoded.length;
    // A trailing literal dollar must not combine with the next part to form a capture.
    if (decoded === '$' || (expanded && /(?:^|[^$])(?:\$\$)*\$$/.test(decoded))) {
      native.lastIndex = offset - 1;
      if ((expanded && expandedValue[offset] === '$') || native.exec(expandedValue)?.[1])
        return text + '$';
    }
    // Prometheus reads $app_blue as one name. Brace a saved capture before a name suffix.
    if (expanded && render && /^[\p{L}\p{Nd}_]/u.test(expandedValue.slice(offset))) {
      const name = /(?:^|[^$])(?:\$\$)*\$([\p{L}\p{Nd}_]+)$/u.exec(decoded)?.[1];
      if (name && (captures.has(name) || /^\d+$/.test(name))) {
        const boundary = decoded.length - name.length;
        const positions: number[] = [];
        stringValue(literal[0] + text + literal[0], positions);
        const start = positions[boundary] ?? boundary;
        return `${text.slice(0, start)}{${text.slice(start)}}`;
      }
    }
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
  return expandQuery(expr, window);
}

function expandQuery(
  expr: string,
  window: TimeWindow,
  dashboard?: {
    resolve: (source: string) => string;
    replacement: (source: string, captures: Set<string>) => string;
  },
): string {
  const macros = timeMacros(window);
  const expand = (token: string) =>
    token.replace(timeMacroReference, (ref, braced, bare, offset) => {
      let start = offset;
      while (token[start - 1] === '\\') start--;
      if (token[0] !== '`' && (offset - start) % 2 === 1) return ref;
      const name = braced ?? bare;
      return macros[`$${name}`] ?? ref;
    });

  // Matchers need to be resolved as a whole. Flush complete spans on either side
  // of a replacement, whose capture names are determined by the fifth argument.
  const spans: string[] = [];
  let start = 0;
  const tokens: string[] = [];
  const tokenPattern =
    /#[^\r\n]*|"(?:\\[^\n]|[^"\\\n])*"|'(?:\\[^\n]|[^'\\\n])*'|`[^`]*`|\$\{__\w+\}|\$__\w+|[\w:]+|\s+|\S/g;
  const calls: {
    depth: number;
    arg: number;
    replacement?: number;
    end?: number;
    pattern?: number;
  }[] = [];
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
      if (call?.depth === depth) {
        calls.pop();
        if (
          call.replacement !== undefined &&
          call.end !== undefined &&
          call.pattern !== undefined
        ) {
          const raw = tokens.slice(call.replacement, call.end).join('');
          const pattern = tokens.slice(call.pattern, i).join('');
          const quoted = (dashboard ? dashboard.resolve(pattern) : pattern)
            .match(tokenPattern)
            ?.find((t) => /^["'`]/.test(t) && t.length > 1);
          if (quoted) {
            const captures = captureNames(quoted);
            if (dashboard) {
              spans.push(
                dashboard.resolve(tokens.slice(start, call.replacement).join('')),
                dashboard.replacement(raw, captures),
              );
              start = call.end;
            } else {
              tokens[call.replacement] = raw.replace(tokenPattern, (t) =>
                /^["'`]/.test(t) ? expandReplacement(t, expand, captures) : t,
              );
              tokens.fill('', call.replacement + 1, call.end);
            }
          }
        }
      }
      depth--;
    } else if (token === ',' && call?.depth === depth) {
      call.arg++;
      if (call.arg === 3) call.replacement = i + 1;
      if (call.arg === 4) call.end = i;
      if (call.arg === 5) call.pattern = i + 1;
    } else if (!dashboard && call?.arg !== 3) {
      tokens[i] = expand(token);
    }
    previous = token;
  }
  if (!dashboard) return tokens.join('');
  spans.push(dashboard.resolve(tokens.slice(start).join('')));
  return spans.join('');
}

type ChargeExpansion = (depth: number, size?: number, work?: number) => void;

export type RenderCustomAll = (
  quote: string,
  withWindow: (source: string) => string,
  charge: ChargeExpansion,
  replacement?: (
    source: string,
    refs: RegExp,
    render: (match: RegExpExecArray) => string,
  ) => string,
) => { value: string; regex: string; pattern: boolean };
export const PRE_ESCAPED_VARS = Symbol('preEscapedVars');
export type VariableValues = Record<string, string | RenderCustomAll> & {
  [PRE_ESCAPED_VARS]?: ReadonlyMap<string, string>;
};

export function interpolate<T>(
  source: string,
  references: RegExp,
  replacement: (match: RegExpExecArray) => (string | T)[],
): (string | T)[] {
  const parts: (string | T)[] = [];
  let offset = 0;
  for (const match of source.matchAll(references)) {
    if (match.index > offset) parts.push(source.slice(offset, match.index));
    parts.push(...replacement(match));
    offset = match.index + match[0].length;
  }
  if (offset < source.length) parts.push(source.slice(offset));
  return parts;
}

export function variableReferences(names: readonly string[], nested = false): RegExp {
  const known =
    [...names]
      .sort((a, b) => b.length - a.length)
      .map(escapeRegExp)
      .join('|') || '(?!)';
  const bracedFormat = nested ? 'regex' : '[^}]+';
  const bracketFormat = nested ? 'regex' : '[^\\]]+';
  return new RegExp(
    `\\$\\{(${known})(?::(${bracedFormat}))?\\}|\\[\\[(${known})(?::(${bracketFormat}))?\\]\\]|\\$(${known})\\b`,
    'g',
  );
}

function quoteRegexPattern(regex: string, quote: string): string {
  const pattern = regex.replace(
    /["'`\p{Cc}]/gu,
    (ch) => `\\x${ch.charCodeAt(0).toString(16).padStart(2, '0')}`,
  );
  return quote === '"' || quote === "'" ? pattern.replaceAll('\\', '\\\\') : pattern;
}

export function quotedRegexValue(value: string, quote: string): string {
  return quoteRegexPattern(escapeRegExp(value), quote);
}

/** Resolve time macros and template variables in a Grafana dashboard query. */
export function resolveExpr(expr: string, varValues: VariableValues, window: TimeWindow): string {
  if (!expr.includes('$') && !expr.includes('[[')) return expr;
  const known = variableReferences(Object.keys(varValues));
  const unknown = /\$\{(?!__)[A-Za-z_]\w*(?::[^}]+)?\}|\$(?!__)[A-Za-z_]\w*/g;
  const references = new RegExp(known.source + '|' + unknown.source, 'g');
  if (expr.search(references) === -1 && expr.search(timeMacroReference) === -1) return expr;
  const macros = timeMacros(window);
  const custom = new Map<string, RenderCustomAll>();
  for (const [name, value] of Object.entries(varValues)) {
    if (typeof value !== 'string') custom.set(name, value);
  }
  const customRefs = variableReferences([...custom.keys()]);
  const remaining = new RegExp(customRefs.source + '|' + unknown.source, 'g');
  const withWindow = (source: string) =>
    source.replace(
      timeMacroReference,
      (ref, braced, bare) => macros['$' + (braced ?? bare)] ?? ref,
    );

  let remainingWork = 16_384;
  let remainingChars = 1_048_576;
  const limitError = () => new Error('Grafana variable expansion exceeds the query limit');
  const charge: ChargeExpansion = (depth, size = 0, work = 1) => {
    remainingWork -= work;
    remainingChars -= size;
    if (depth > 128 || remainingWork < 0 || remainingChars < 0) {
      throw limitError();
    }
  };

  type SavedLiteral = { value: string };
  function customParts(source: string | SavedLiteral, quote: string) {
    const text = typeof source === 'string' ? source : source.value;
    return interpolate(text, remaining, (match) => {
      const render = custom.get(match[1] ?? match[3] ?? match[5]!);
      return [
        render ? render(quote, withWindow, charge) : { value: '.*', regex: '.*', pattern: true },
      ];
    }).map((part) =>
      typeof part === 'string' && typeof source !== 'string' ? { value: part } : part,
    );
  }

  const textOf = (part: string | { value: string }) =>
    typeof part === 'string' ? part : part.value;
  const regexOf = (part: string | SavedLiteral | { regex: string }) =>
    typeof part !== 'string' && 'regex' in part ? part.regex : textOf(part);
  type SavedPattern = { pattern: string[] };
  type OrdinaryPart = string | SavedLiteral | SavedPattern;
  const ordinaryText = (parts: OrdinaryPart[]) =>
    parts.flatMap<string | SavedLiteral>((part) =>
      typeof part !== 'string' && 'pattern' in part ? part.pattern : [part],
    );

  // Expand references in each saved value before joining the surrounding text.
  // A variable may refer to a later or earlier declaration in the dashboard.
  type Expansion = { parts: OrdinaryPart[]; size: number; depth: number };
  const completed = new Map<string, Expansion>();
  const active = new Set<string>();
  let cycles = 0;
  const expandOrdinary = (
    source: string,
    saved = false,
  ): { parts: OrdinaryPart[]; depth: number } => {
    let depth = 0;
    const parts = interpolate<SavedLiteral | SavedPattern>(source, known, (match) => {
      charge(active.size);
      const name = (match[1] ?? match[3] ?? match[5])!;
      if (active.has(name)) {
        cycles++;
        return [{ value: match[0] }];
      }
      let expansion = completed.get(name);
      if (!expansion) {
        const value = varValues[name]!;
        if (typeof value !== 'string') return [{ value: '${' + name + '}' }];
        charge(active.size + 1, 0, 0);
        if (value.length > remainingChars) throw limitError();
        active.add(name);
        const before = cycles;
        const nested = expandOrdinary(value, true);
        active.delete(name);
        const text = ordinaryText(nested.parts).map(textOf);
        expansion = {
          parts: value === '.*' || value.includes('|') ? [{ pattern: text }] : nested.parts,
          size: text.reduce((size, part) => size + part.length + 1, 0),
          depth: nested.depth + 1,
        };
        // A cycle's remaining reference depends on the current path.
        if (cycles === before) completed.set(name, expansion);
      }
      charge(active.size + expansion.depth, expansion.size, expansion.parts.length);
      depth = Math.max(depth, expansion.depth);
      return expansion.parts;
    });
    return {
      parts: saved
        ? parts.map((part) => (typeof part === 'string' ? { value: part } : part))
        : parts,
      depth,
    };
  };

  const stringLiteral = /"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|\x60[^\x60]*\x60/.source;
  const label = '(?:' + stringLiteral + '|(?:[a-zA-Z_0-9]|' + known.source + ')+)';
  const gap = '\\s*(?:#[^\\r\\n]*[\\r\\n]\\s*)*';
  // Always consume the whole label, even when no exact matcher follows it.
  const matcher = `(?<name>${label})(?:(?<before>${gap})(?<op>!?=)(?<after>${gap})(?<quoted>${stringLiteral}))?`;
  const fragments = new RegExp([matcher, '#[^\\r\\n]*', unknown.source].join('|'), 'g');
  const checkRawMatcher = (value: string, quote: string) => {
    if (quote === '`' && value.includes('`')) {
      throw new Error('PromQL raw string matcher cannot contain a backtick');
    }
    return value;
  };
  const checkWholeRawMatcher = (value: string) => {
    if (value.startsWith('`') && value.endsWith('`')) {
      checkRawMatcher(value.slice(1, -1), '`');
    }
    return value;
  };
  const resolveAtom = (text: string) => {
    let hasCustom = false;
    if (text.search(references) === -1) return { value: text, hasCustom };
    const quote = /^["'\x60]/.test(text) ? text[0]! : '';
    const expand = (part: string) => {
      const parts = ordinaryText(expandOrdinary(part).parts);
      hasCustom ||= parts.some((part) => textOf(part).search(customRefs) !== -1);
      const value = parts
        .flatMap((part) => customParts(part, quote))
        .map(textOf)
        .join('');
      return quote ? value : checkWholeRawMatcher(value);
    };
    const value = quote
      ? quote + checkRawMatcher(expand(text.slice(1, -1)), quote) + quote
      : checkWholeRawMatcher(text.replace(references, expand));
    return { value, hasCustom };
  };
  const resolveFragment = (match: RegExpExecArray) => {
    const { name = '', before, op, after, quoted = '' } = match.groups!;
    const source = match[0];
    if (!op) return [source.startsWith('#') ? source : resolveAtom(source).value];
    const resolvedName = resolveAtom(name);
    const quote = quoted[0]!;
    const body = quoted.slice(1, -1);
    const prefix = resolvedName.value + before;
    const regexOp = op === '=' ? '=~' : '!~';
    const saved = expandOrdinary(body).parts;
    const ordinaryBody = ordinaryText(saved);
    if (
      !resolvedName.hasCustom &&
      !ordinaryBody.some((part) => textOf(part).search(customRefs) !== -1)
    ) {
      const bareLabel = /[a-zA-Z_]\d*$/.test(name) && !before?.trim() && !after?.trim();
      const upgrade =
        bareLabel &&
        quote === '"' &&
        saved.some((part) => typeof part !== 'string' && 'pattern' in part);
      if (!upgrade) {
        const value = checkRawMatcher(
          ordinaryBody.map((part) => textOf(part).replace(unknown, '.*')).join(''),
          quote,
        );
        return [prefix + op + after + quote + value + quote];
      }
      // A promoted exact matcher needs the same literal escaping as Custom All.
    }

    const parts = saved.flatMap((part) => {
      if (typeof part === 'string' || 'value' in part) return customParts(part, quote);
      const nested = part.pattern.flatMap((text) => customParts(text, '"'));
      const value = nested.map(textOf).join('');
      const pattern = nested.map(regexOf).join('');
      const regex =
        quote === '"' ? pattern : quoteRegexPattern(stringValue('"' + pattern + '"'), quote);
      return [{ value, regex, pattern: true }];
    });
    const upgrade = parts.some(
      (part) => typeof part !== 'string' && 'pattern' in part && part.pattern,
    );
    if (!upgrade) {
      const value = checkRawMatcher(parts.map(textOf).join(''), quote);
      return [prefix + op + after + quote + value + quote];
    }

    let fixed = '';
    let result = '';
    const literal = () => quotedRegexValue(stringValue(quote + fixed + quote), quote);
    for (const part of parts) {
      if (typeof part === 'string') {
        fixed += part;
      } else if (!('regex' in part)) {
        result += literal() + quotedRegexValue(part.value, quote);
        fixed = '';
      } else if (!part.pattern) {
        result += literal() + quotedRegexValue(stringValue(quote + part.value + quote), quote);
        fixed = '';
      } else {
        result +=
          literal() +
          (parts.length === 1 || part.regex === '.*' ? part.regex : '(' + part.regex + ')');
        fixed = '';
      }
    }
    const value = checkRawMatcher(result + literal(), quote);
    return [prefix + regexOp + after + quote + value + quote];
  };
  const macrosIn = (source: string) => {
    for (const [macro, value] of Object.entries(macros)) {
      source = source
        .split(macro)
        .join(value)
        .split('${' + macro.slice(1) + '}')
        .join(value);
    }
    return source;
  };
  const resolve = (source: string) =>
    interpolate(macrosIn(source), fragments, resolveFragment).join('');
  if (!expr.includes('label_replace')) return resolve(expr);

  const preEscaped = varValues[PRE_ESCAPED_VARS];
  const refs = new RegExp(references.source + '|' + timeMacroReference.source, 'y');
  const replacement = (source: string, captures: Set<string>) => {
    const append = (size: number) => charge(0, size, 0);
    const comment = '#[^\\r\\n]*';
    const strings = new RegExp(stringLiteral + '|' + comment, 'g');
    const rawRefs = new RegExp(comment + '|' + references.source, 'g');
    const keyOf = (m: RegExpExecArray) => m[1] ?? m[3] ?? m[5] ?? m[0];
    // Sharing a variable across delimiters is valid. Only revisiting it on the same side is a cycle.
    const seenOpen = new Set<string>();
    const seenClose = new Set<string>();
    const quoted = new RegExp('^(?:' + stringLiteral + ')$');
    let whole: RenderCustomAll | undefined;
    let hasExpanded = false;
    for (;;) {
      // Only a string outside a comment can supply the replacement argument.
      const masked = source.replace(strings, (s) => (s.startsWith('#') ? ' '.repeat(s.length) : s));
      const argument = masked.trim();
      if (quoted.test(argument)) break;
      if (
        hasExpanded &&
        argument.length >= 2 &&
        argument.startsWith('`') &&
        argument.endsWith('`')
      ) {
        rejectEmbeddedRawStringBacktick(argument.slice(1, -1), '`');
      }
      const start = masked.length - masked.trimStart().length;
      const end = start + argument.length;
      let expanded = false;
      source = source.replace(rawRefs, (ref, braced, _f, bracket, _bf, bare, offset) => {
        if (ref.startsWith('#')) return ref;
        // Resolve the delimiters first. Keep interior references and their boundaries
        // intact for expandReplacement once the quote style is known.
        if (offset !== start && offset + ref.length !== end) return ref;
        const key = braced ?? bracket ?? bare;
        const seen = offset === start ? seenOpen : seenClose;
        if (!key || seen.has(key)) return ref;
        seen.add(key);
        charge(seen.size);
        expanded = true;
        const v = varValues[key]!;
        if (typeof v === 'string') {
          append(v.length);
          return v;
        }
        const raw = v('', macrosIn, charge, (text) => text).value;
        if (argument === ref && quoted.test(raw)) whole = v;
        return raw;
      });
      if (!expanded) break;
      hasExpanded = true;
    }
    return source.replace(strings, (literal) => {
      if (literal.startsWith('#')) return literal;
      const quote = literal[0]!;
      const nested = (raw: string, pattern: RegExp, render: (match: RegExpExecArray) => string) =>
        expandReplacement(
          quote + raw + quote,
          macrosIn,
          captures,
          new RegExp(pattern.source, 'y'),
          render,
          append,
        ).slice(1, -1);
      if (whole) {
        const rendered = whole(quote, macrosIn, charge, (raw, pattern, render) =>
          raw === literal
            ? quote + nested(literal.slice(1, -1), pattern, render) + quote
            : nested(raw, pattern, render),
        ).value;
        const inner =
          rendered.length >= 2 && rendered.startsWith(quote) && rendered.endsWith(quote)
            ? rendered.slice(1, -1)
            : rendered;
        rejectEmbeddedRawStringBacktick(inner, quote);
        return rendered;
      }
      const body = (raw: string, parents: string[]): string =>
        expandReplacement(
          quote + raw + quote,
          macrosIn,
          captures,
          refs,
          (match) => {
            const macro = macrosIn(match[0]);
            if (macro !== match[0]) return macro;
            const key = keyOf(match);
            if (parents.includes(key)) return escapeStringDelimiter(match[0], quote);
            if (!Object.hasOwn(varValues, key))
              return match[0].startsWith('$__') || match[0].startsWith('${__') ? match[0] : '.*';
            const v = varValues[key]!;
            charge(parents.length + 1);
            if (typeof v !== 'string')
              return rejectEmbeddedRawStringBacktick(
                v(quote, macrosIn, charge, nested).value,
                quote,
              );
            if (v.length > remainingChars) throw limitError();
            const text =
              preEscaped?.get(key) === v
                ? quote === '"'
                  ? v.replace(/\n/g, '\\n')
                  : escapeStringDelimiter(stringValue('"' + v + '"'), quote)
                : escapeStringDelimiterPreservingReferences(v, quote, refs);
            return body(text, [...parents, key]);
          },
          append,
        ).slice(1, -1);
      return quote + body(literal.slice(1, -1), []) + quote;
    });
  };
  return expandQuery(expr, window, { resolve, replacement });
}
