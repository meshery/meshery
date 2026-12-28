export function stringValue(literal: string, offsets?: number[]): string {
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

export function rejectEmbeddedRawStringBacktick(value: string, quote: string): string {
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
