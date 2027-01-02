import { buildVarValues } from '../dashboards/resolve';
import { describe, expect, it } from 'vitest';
import { expandTimeMacros, resolveExpr } from './promql';
import type { TimeWindow } from './types';

const win: TimeWindow = { start: 1000, end: 4600, step: 15 }; // range 3600s

describe('expandTimeMacros', () => {
  it.each(["'", '"', '`'])('preserves an unterminated %s literal', (quote) => {
    const tail = quote === '"' ? "'job', '.*'" : '"job", ".*"';
    const loneQuote = `sum by (service) (label_replace(up, "service", ${quote}, ${tail}))`;
    const unfinishedReplacement = `label_replace(up, "service", ${quote}$__interval, ${tail})`;
    const unfinishedPattern = `label_replace(up, "service", "$__interval", "job", ${quote}`;
    expect(expandTimeMacros(loneQuote, win)).toBe(loneQuote);
    expect(expandTimeMacros(unfinishedReplacement, win)).toBe(unfinishedReplacement);
    expect(expandTimeMacros(unfinishedPattern, win)).toBe(unfinishedPattern);
  });

  it.each(["'", '"'])(
    'stops at an unfinished %s string after expanding earlier macros',
    (quote) => {
      const partial = quote + 'escaped ' + '\\' + quote + ' $__interval';
      const prefix = 'rate(up[$__interval]) + count(up{job=';
      const expanded = 'rate(up[15s]) + count(up{job=';
      expect(expandTimeMacros(prefix + partial, win)).toBe(expanded + partial);
      expect(expandTimeMacros(prefix + partial + quote + '})', win)).toBe(
        expanded + partial.replace('$__interval', '15s') + quote + '})',
      );
    },
  );

  it.each(['\r', '\n', '\r\n'])('resumes macro expansion after a %j line ending', (ending) => {
    const comment = `# Window filter: $__interval${ending}`;
    expect(expandTimeMacros(comment + 'up{window="$__interval"}', win)).toBe(
      comment + 'up{window="15s"}',
    );
  });

  it.each(["'", '"', '`'])('respects newlines inside %s literals', (quote) => {
    const query = (step: string) =>
      `label_replace(up, "service", ${quote}line\n${step}${quote}, "job", ".*")`;
    expect(expandTimeMacros(query('$__interval'), win)).toBe(
      query(quote === '`' ? '15s' : '$__interval'),
    );
  });

  it.each(['$__interval_service', '${__interval_service}', '$__interval', '${__interval}'])(
    'preserves the native service capture %s while expanding the rate window',
    (replacement) => {
      const group = replacement.includes('service') ? '__interval_service' : '__interval';
      const args = `"service", "${replacement}", "job", "(?P<${group}>[^:]+):.*"`;
      expect(
        expandTimeMacros(
          `sum by (service) (label_replace(rate(x[$__rate_interval]), ${args}))`,
          win,
        ),
      ).toBe(`sum by (service) (label_replace(rate(x[60s]), ${args}))`);
    },
  );

  it.each(['$__interval', '${__interval}'])(
    'expands %s in the replacement when the pattern has no such capture',
    (macro) => {
      const query = `label_replace(up, "window", "step-${macro}", "job", ".*")`;
      expect(expandTimeMacros(query, win)).toBe(
        'label_replace(up, "window", "step-15s", "job", ".*")',
      );
    },
  );

  it('scopes replacements to each call and expands only complete macros', () => {
    const innerArgs = "'service', '$__range-$__interval', 'job', '(?P<__range>.+)'";
    const outerArgs = '"copy", `${__interval}-${__range}`, "service", "(?<__interval>.+)"';
    const selector = 'x{step="$__interval", alias="$__interval_service"}';
    expect(
      expandTimeMacros(
        `label_replace(label_replace(${selector}, ${innerArgs}), ${outerArgs})`,
        win,
      ),
    ).toBe(
      'label_replace(label_replace(x{step="15s", alias="$__interval_service"}, ' +
        "'service', '$__range-15s', 'job', '(?P<__range>.+)'), " +
        '"copy", `${__interval}-3600s`, "service", "(?<__interval>.+)")',
    );
  });

  it.each([
    String.raw`"\\(\\?P<__interval>.*\\)"`,
    '"[[:alpha:](?P<__interval>)]+"',
    '`\\Q(?P<__interval>.*)\\E`',
  ])('expands a macro when %s only matches literal group syntax', (pattern) => {
    const query = `label_replace(up, "window", "$__interval", "job", ${pattern})`;
    expect(expandTimeMacros(query, win)).toBe(
      `label_replace(up, "window", "15s", "job", ${pattern})`,
    );
  });

  it('recognizes a group after PromQL string unescaping', () => {
    const query = String.raw`label_replace(up, "service", "$__interval", "job", "\x28?P<\x5f_interval>.+)")`;
    expect(expandTimeMacros(query, win)).toBe(query);
  });

  it.each([
    ['$__interval_ms毫秒', '15000毫秒'],
    ['${__interval_ms}毫秒', '15000毫秒'],
    [String.raw`\x24__interval`, String.raw`\x24__interval`],
    [String.raw`\044{__interval}`, String.raw`\044{__interval}`],
    [String.raw`$\x5f_interval`, String.raw`$\x5f_interval`],
    [String.raw`\$__interval_ms`, String.raw`\$__interval_ms`],
    [String.raw`\\$__interval_ms`, String.raw`\\15000`],
  ])('uses the source spelling of %s in matchers and replacements', (source, expected) => {
    const query = (value: string) =>
      `label_replace(up{step="${value}"}, "window", "${value}", "job", ".*")`;
    expect(expandTimeMacros(query(source), win)).toBe(query(expected));
  });

  it.each([
    ["'\\$__interval_ms'", "'\\$__interval_ms'"],
    ['`\\$__interval_ms`', '`\\15000`'],
  ])('respects the quoting of %s in matchers and replacements', (literal, expected) => {
    const query = (arg: string) => `label_replace(up{step=${arg}}, "window", ${arg}, "job", ".*")`;
    expect(expandTimeMacros(query(literal), win)).toBe(query(expected));
  });

  it.each([
    ['${region-name}:$__interval', '${region-name}:15s'],
    ['${a-$__interval}/${b${__range_s}}', '${a-15s}/$${b3600}'],
    ['${name$__interval}', '$${name15s}'],
    ['${name${__interval}}', '$${name15s}'],
    ['$${name$__interval}', '$${name15s}'],
    ['$name$__interval', '${name}15s'],
    ['$name${__interval}', '${name}15s'],
    ['$1$__interval', '${1}15s'],
    ['$1${__interval}', '${1}15s'],
    ['${name}$__interval', '${name}15s'],
    ['$__range$__interval', '${__range}15s'],
    ['$name$__range', '$name$__range'],
    ['$__interval$name$__interval_ms', '15s${name}15000'],
    ['$__interval$__interval_ms', '15s15000'],
    ['$$name$__interval', '$$name15s'],
    ['$name$$__interval', '$name$$__interval'],
    ['$name$__interval_ms毫秒', '${name}15000毫秒'],
    [String.raw`$name\x24__interval`, String.raw`$name\x24__interval`],
    [String.raw`\x24na\x6de$__interval`, String.raw`\x24{na\x6de}15s`],
    [String.raw`\$name$__interval`, '\\${name}15s'],
    [String.raw`$na\me$__interval`, '${na\\me}15s'],
    ['\\044\\061${__interval}', String.raw`\044{\061}15s`],
    [String.raw`$name$__interval\xe2\x80\x94$1$__interval`, '${name}15s\\xe2\\x80\\x94${1}15s'],
  ])('keeps capture boundaries when expanding %s', (replacement, expected) => {
    const query = (value: string) =>
      `label_replace(up, "service", "${value}", "job", "(?P<name>[^:]+):(?P<__range>.+)")`;
    expect(expandTimeMacros(query(replacement), win)).toBe(query(expected));
  });
});

describe('resolveExpr', () => {
  it('preserves a long metric identifier with static, templated and quoted matcher names', () => {
    const metric = 'container_' + 'network_receive_'.repeat(64) + 'bytes_total';
    const plain = `sum by (namespace) (rate(${metric}{job="kubelet"}[5m]))`;
    expect(resolveExpr(plain, {}, win)).toBe(plain);
    const expr = metric + '{kube_[[dimension]]="$job","k8s.$dimension"=~"$job"}';
    expect(resolveExpr(expr, { dimension: 'namespace', job: 'kubelet' }, win)).toBe(
      metric + '{kube_namespace="kubelet","k8s.namespace"=~"kubelet"}',
    );
  });

  it.each(['${alias}', '[[alias]]', '${.alias:raw}', '[[.alias:raw]]'])(
    'keeps the expansion of %s separate from an adjoining label suffix',
    (ref) => {
      const vars = { alias: '$base', '.alias': '$base', base: 'pod', base_name: 'namespace' };
      const label = ref + '_name';
      const expr = `sum by (${label}) (${label}{${label}=~"api",${label}!~"worker"})`;
      expect(resolveExpr(expr, vars, win)).toBe(
        'sum by (pod_name) (pod_name{pod_name=~"api",pod_name!~"worker"})',
      );
    },
  );

  it.each([
    ['=', '=~'],
    ['!=', '!~'],
  ])('preserves the %s upgrade decision for long label names', (op, regexOp) => {
    const label = 'kube_'.repeat(256);
    const vars = { dimension: 'pod', job: 'api|worker' };
    for (const quote of ['"', "'", '`']) {
      const name = quote + label + quote;
      expect(resolveExpr(`up{${name}${op}"$job"}`, vars, win)).toBe(`up{${name}${op}"api|worker"}`);
    }
    for (const ref of ['${dimension}', '[[dimension]]']) {
      expect(resolveExpr(`up{${label}${ref}${op}"$job"}`, vars, win)).toBe(
        `up{${label}pod${op}"api|worker"}`,
      );
    }
    expect(resolveExpr(`up{${label}42${op}"$job"}`, vars, win)).toBe(
      `up{${label}42${regexOp}"api|worker"}`,
    );
  });

  it('preserves regex anchors alongside references with unusual registered names', () => {
    const staticExpr = 'up{job=~"^api$"}';
    expect(resolveExpr(staticExpr, {}, win)).toBe(staticExpr);
    expect(resolveExpr(staticExpr + ' + up{pod!~"^$.alias$"}', { '.alias': 'worker' }, win)).toBe(
      staticExpr + ' + up{pod!~"^worker$"}',
    );
  });

  it('substitutes time macros', () => {
    expect(resolveExpr('rate(x[$__rate_interval])', {}, win)).toBe('rate(x[60s])');
    expect(resolveExpr('x[$__interval]', {}, win)).toBe('x[15s]');
    expect(resolveExpr('x[$__range]', {}, win)).toBe('x[3600s]');
    expect(resolveExpr('${__interval_ms}', {}, win)).toBe('15000');
  });

  it('substitutes known variables and falls back to .* for unknowns', () => {
    const vars = { job: '.*', instance: 'a|b' };
    expect(resolveExpr('m{job=~"$job", instance=~"$instance", state="x"}', vars, win)).toBe(
      'm{job=~".*", instance=~"a|b", state="x"}',
    );
    expect(resolveExpr('m{pod=~"${pod}"}', vars, win)).toBe('m{pod=~".*"}');
  });

  it('does not treat $__ macros as unknown variables', () => {
    expect(resolveExpr('rate(x[$__rate_interval_ms])', {}, win)).toBe('rate(x[60000])');
  });

  it('upgrades exact matchers to regex when a variable resolves to match-all or multi-value', () => {
    const vars = { cluster: '.*', namespace: '.*', pod: '.*' };
    // Real kube-prometheus panel: exact matchers must become =~ so .* matches.
    expect(
      resolveExpr(
        'container_memory_rss{namespace="$namespace", pod="$pod", cluster="$cluster", container != ""}',
        vars,
        win,
      ),
    ).toBe('container_memory_rss{namespace=~".*", pod=~".*", cluster=~".*", container != ""}');
    // != upgrades to !~
    expect(resolveExpr('m{ns!="$namespace"}', vars, win)).toBe('m{ns!~".*"}');
    // multi-value (a|b) also needs a regex matcher
    expect(resolveExpr('m{instance="$instance"}', { instance: 'a|b' }, win)).toBe(
      'm{instance=~"a|b"}',
    );
  });

  it('leaves matchers untouched for concrete single values and non-variable literals', () => {
    // concrete value -> keep exact `=`
    expect(resolveExpr('m{job="$job"}', { job: 'api' }, win)).toBe('m{job="api"}');
    // already a regex matcher stays regex
    expect(resolveExpr('m{job=~"$job"}', { job: '.*' }, win)).toBe('m{job=~".*"}');
    // literal matchers with no variable are never rewritten
    expect(resolveExpr('m{container != "", container != "POD"}', { pod: '.*' }, win)).toBe(
      'm{container != "", container != "POD"}',
    );
  });
});

describe('label_replace in Grafana dashboards', () => {
  it('scopes captures to the replacement and still expands neighboring variables', () => {
    const vars = { app: 'frontend', env: 'prod' };
    const label = (source: string, value: string, pattern: string) =>
      `label_replace(${source}, "service", "${value}", "job", "${pattern}")`;
    const inner = label('up{app="$app"}', '${app}-$env', '(?P<app>.*)');
    const expected = label('up{app="frontend"}', '${app}-prod', '(?P<app>.*)');
    expect(resolveExpr(label(inner, '$app-$env', '(?P<env>.*)'), vars, win)).toBe(
      label(expected, 'frontend-$env', '(?P<env>.*)'),
    );
  });

  it('distinguishes macro-shaped captures, numbered groups and escaped dollars', () => {
    const query = (replacement: string) =>
      `label_replace(up, "service", "${replacement}", "job", "(?P<__interval>.*)")`;
    expect(resolveExpr(query('$__interval-$1$__range_s-$$app'), {}, win)).toBe(
      query('$__interval-${1}3600-$$app'),
    );
  });

  it('retains Grafana formatting and legacy references alongside a native capture', () => {
    const query = (replacement: string) =>
      `label_replace(up, "service", "${replacement}", "job", "(?<app>.*)")`;
    expect(resolveExpr(query('$app-${env:regex}-[[env]]'), { env: 'prod' }, win)).toBe(
      query('$app-prod-prod'),
    );
  });

  it('uses the resolved pattern to identify captures and keeps multi-value selectors', () => {
    const expr = 'label_replace(up{job="$jobs"}, "service", "$app", "job", "$pattern")';
    const vars = { jobs: 'api|web', pattern: '(?P<app>.+)' };
    expect(resolveExpr(expr, vars, win)).toBe(
      'label_replace(up{job=~"api|web"}, "service", "$app", "job", "(?P<app>.+)")',
    );
  });

  const query = (arg: string, pattern = '"(?P<app>.+)"') =>
    `label_replace(up, "service", ${arg}, "job", ${pattern})`;

  it('resolves aliases with quoted identifiers before escaping replacement data', () => {
    const vars = { 'a"b': 'ok', outer: '[[a"b]]' };
    expect(resolveExpr('label_replace(up, "service", "$outer", "job", ".*")', vars, win)).toBe(
      'label_replace(up, "service", "ok", "job", ".*")',
    );
  });

  it.each(['[[a"b]]', '${a"b}'])('diagnoses quoted alias syntax %s', (alias) => {
    const vars = { 'a"b': 'ok', outer: alias };
    expect(resolveExpr('label_replace(up, "service", "$outer", "job", ".*")', vars, win)).toBe(
      'label_replace(up, "service", "ok", "job", ".*")',
    );
  });

  it('escapes delimiters and newlines in cyclic references inside label_replace', () => {
    expect(
      resolveExpr(
        'label_replace(up, "service", "$outer", "job", ".*")',
        { 'a"b': '[[a"b]]', outer: '[[a"b]]' },
        win,
      ),
    ).toBe(String.raw`label_replace(up, "service", "[[a\"b]]", "job", ".*")`);
    expect(
      resolveExpr('label_replace(up, "service", "$a", "job", ".*")', { a: '${a:x"y}' }, win),
    ).toBe('label_replace(up, "service", "${a:x\\"y}", "job", ".*")');
    expect(
      resolveExpr('label_replace(up, "service", "$a", "job", ".*")', { a: '${a:x\ny}' }, win),
    ).toBe('label_replace(up, "service", "${a:x\\ny}", "job", ".*")');
  });

  it('escapes delimiters in cyclic custom All references inside label_replace', () => {
    const vars = buildVarValues([
      { name: 'a"b', type: 'query', current: ['[[a"b]]'] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '[[a"b]]' },
    ]);
    expect(resolveExpr('label_replace(up, "service", "$scope", "job", ".*")', vars, win)).toBe(
      String.raw`label_replace(up, "service", "[[a\"b]]", "job", ".*")`,
    );
  });

  it('escapes line feeds in quoted ordinary and pre-escaped replacements', () => {
    const ordinary = { value: 'first\nsecond' };
    expect(resolveExpr('label_replace(up, "service", "$value", "job", ".*")', ordinary, win)).toBe(
      String.raw`label_replace(up, "service", "first\nsecond", "job", ".*")`,
    );

    const multi = buildVarValues([
      { name: 'scope', type: 'query', current: ['first\nsecond', 'third\nfourth'] },
    ]);
    expect(resolveExpr('label_replace(up, "service", "$scope", "job", ".*")', multi, win)).toBe(
      String.raw`label_replace(up, "service", "first\nsecond|third\nfourth", "job", ".*")`,
    );
  });

  it('preserves literal line feeds in backtick replacements', () => {
    const vars = { value: 'first\nsecond' };
    expect(resolveExpr('label_replace(up, "service", `$value`, "job", ".*")', vars, win)).toBe(
      'label_replace(up, "service", `first\nsecond`, "job", ".*")',
    );
  });

  it.each([
    ['a"b', String.raw`a\"b`],
    [String.raw`a\b`, String.raw`a\\b`],
  ])('keeps a literal custom-All selection %s as an exact matcher', (selection, escaped) => {
    const vars = buildVarValues([
      { name: 'inner', type: 'query', current: [selection] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner' },
    ]);
    expect(resolveExpr('up{pod="$scope"}', vars, win)).toBe(`up{pod="${escaped}"}`);
  });

  it('escapes single selections returned by custom All in replacements and matchers', () => {
    const vars = buildVarValues([
      { name: 'inner', type: 'query', current: ['a"b\\c'] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner' },
    ]);
    expect(resolveExpr('label_replace(up, "service", "$scope", "job", ".*")', vars, win)).toBe(
      String.raw`label_replace(up, "service", "a\"b\\c", "job", ".*")`,
    );
    expect(resolveExpr('up{pod="$scope"}', vars, win)).toBe(String.raw`up{pod="a\"b\\c"}`);
  });

  it('preserves outer delimiters supplied by inner and split custom All values', () => {
    const cases: [Parameters<typeof buildVarValues>[0], string][] = [
      [
        [
          { name: 'inner', type: 'query', current: ['"ok"'] },
          { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner' },
        ],
        '"ok"',
      ],
      [
        [
          { name: 'inner', type: 'query', current: ["'ok'"] },
          { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner' },
        ],
        "'ok'",
      ],
      [
        [
          { name: 'x', type: 'query', current: ['ok'] },
          { name: 'inner', type: 'query', current: ['"$x"'] },
          { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner' },
        ],
        '"ok"',
      ],
      [
        [
          { name: 'x', type: 'query', current: ['ok'] },
          { name: 'inner', type: 'query', current: ['`$x`'] },
          { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner' },
        ],
        '`ok`',
      ],
      [
        [
          { name: 'inner', type: 'query', current: ['"ok'] },
          { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner"' },
        ],
        '"ok"',
      ],
      [
        [
          { name: 'inner', type: 'query', current: ['`ok'] },
          { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner`' },
        ],
        '`ok`',
      ],
    ];
    for (const [vars, expected] of cases) {
      expect(resolveExpr(query('$scope'), buildVarValues(vars), win)).toBe(query(expected));
    }
  });

  it('rejects embedded backticks in raw replacement strings', () => {
    expect(() => resolveExpr(query('`$q`'), { q: 'a`b' }, win)).toThrow(
      'PromQL raw string replacement cannot contain a backtick',
    );
  });

  it('rejects embedded backticks in nested custom All values', () => {
    const vars = buildVarValues([
      { name: 'scope', type: 'query', current: ['$__all'], allValue: 'a`b' },
    ]);

    expect(() => resolveExpr(query('`$scope`'), vars, win)).toThrow(
      'PromQL raw string replacement cannot contain a backtick',
    );
  });

  it('allows valid whole backtick custom All values and rejects embedded backticks', () => {
    const validNested = buildVarValues([
      { name: 'inner', type: 'query', current: ['ok'] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '`$inner`' },
    ]);
    const validFixed = buildVarValues([
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '`fixed`' },
    ]);
    const validEmpty = buildVarValues([
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '``' },
    ]);
    const validInnerQuoted = buildVarValues([
      { name: 'inner', type: 'query', current: ['`ok`'] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner' },
    ]);
    const invalidEmbedded = buildVarValues([
      { name: 'inner', type: 'query', current: ['a`b'] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '`$inner`' },
    ]);
    const invalidDoubleWrapped = buildVarValues([
      { name: 'inner', type: 'query', current: ['`ok`'] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '`$inner`' },
    ]);
    const invalidLiteralAll = buildVarValues([
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '`a`b`' },
    ]);
    const invalidInnerLiteral = buildVarValues([
      { name: 'inner', type: 'query', current: ['`a`b`'] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner' },
    ]);
    const invalidCommentedLiteral = buildVarValues([
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '`a`b` # comment' },
    ]);

    expect(resolveExpr(query('$scope'), validNested, win)).toBe(query('`ok`'));
    expect(resolveExpr(query('$scope'), validFixed, win)).toBe(query('`fixed`'));
    expect(resolveExpr(query('$scope'), validEmpty, win)).toBe(query('``'));
    expect(resolveExpr(query('$scope'), validInnerQuoted, win)).toBe(query('`ok`'));
    expect(resolveExpr(query('"$scope"'), invalidLiteralAll, win)).toBe(query('"`a`b`"'));
    expect(resolveExpr(query('`a`b`'), {}, win)).toBe(query('`a`b`'));
    expect(() => resolveExpr(query('$scope'), invalidEmbedded, win)).toThrow(
      'PromQL raw string replacement cannot contain a backtick',
    );
    expect(() => resolveExpr(query('$scope'), invalidDoubleWrapped, win)).toThrow(
      'PromQL raw string replacement cannot contain a backtick',
    );
    expect(() => resolveExpr(query('$scope'), invalidLiteralAll, win)).toThrow(
      'PromQL raw string replacement cannot contain a backtick',
    );
    expect(() => resolveExpr(query('$scope'), invalidInnerLiteral, win)).toThrow(
      'PromQL raw string replacement cannot contain a backtick',
    );
    expect(() => resolveExpr(query('$scope'), invalidCommentedLiteral, win)).toThrow(
      'PromQL raw string replacement cannot contain a backtick',
    );
    expect(() => resolveExpr(query('$q'), { q: '`a`b`' }, win)).toThrow(
      'PromQL raw string replacement cannot contain a backtick',
    );
  });

  it.each([
    { quote: '"', value: '"', expected: String.raw`\"` },
    { quote: '"', value: 'a"b', expected: String.raw`a\"b` },
    { quote: "'", value: "'", expected: String.raw`\'` },
    { quote: "'", value: "a'b", expected: String.raw`a\'b` },
    { quote: '"', value: "'", expected: "'" },
    { quote: "'", value: '"', expected: '"' },
    { quote: '"', value: String.raw`a\"b`, expected: String.raw`a\\\"b` },
    { quote: '"', value: String.raw`a\\"b`, expected: String.raw`a\\\\\"b` },
    { quote: '"', value: String.raw`\n`, expected: String.raw`\\n` },
    { quote: '"', value: String.raw`\t`, expected: String.raw`\\t` },
    { quote: '"', value: String.raw`\z`, expected: String.raw`\\z` },
    { quote: '"', value: String.raw`\\x24`, expected: String.raw`\\\\x24` },
    { quote: '"', value: String.raw`\\x24app`, expected: String.raw`\\\\x24app` },
    { quote: '"', value: String.raw`\\x22`, expected: String.raw`\\\\x22` },
    { quote: '"', value: String.raw`\\u0041`, expected: String.raw`\\\\u0041` },
    { quote: '"', value: String.raw`\\U00000041`, expected: String.raw`\\\\U00000041` },
    { quote: '"', value: String.raw`\\044`, expected: String.raw`\\\\044` },
    { quote: '"', value: String.raw`\\\\x24`, expected: String.raw`\\\\\\\\x24` },
    { quote: '"', value: String.raw`\\\x24`, expected: String.raw`\\\\\x24$` },
    { quote: "'", value: String.raw`\\x24`, expected: String.raw`\\\\x24` },
    { quote: '`', value: '"', expected: '"' },
  ])(
    'preserves string delimiter semantics for $value inside $quote strings',
    ({ quote, value, expected }) => {
      const vars = { q: value };
      expect(resolveExpr(query(`${quote}$q$1${quote}`), vars, win)).toBe(
        query(`${quote}${expected}$1${quote}`),
      );
    },
  );

  it('escapes nested ordinary aliases once and preserves named and numbered captures', () => {
    const vars = { inner: 'a"b', middle: '$inner', outer: '$middle' };
    expect(resolveExpr(query('"$outer$1$app"'), vars, win)).toBe(query(String.raw`"a\"b$1$app"`));
  });

  it('matches dashboard names at source boundaries around native references', () => {
    const vars = { '.alias': 'worker', 'region-name': 'east', env: 'prod' };
    expect(
      resolveExpr(
        query(String.raw`"[[$app]]-$.alias-$region-name-$env\x5fblue-$__interval_bucket"`),
        vars,
        win,
      ),
    ).toBe(query(String.raw`"[[$app]]-worker-east-prod\x5fblue-15s_bucket"`));
    expect(resolveExpr('up{window="$__interval_bucket"}', {}, win)).toBe('up{window="15s_bucket"}');
  });

  it('ignores quoted text in comments before a raw replacement argument', () => {
    const comment = '# use "saved" for $env\n  ';
    const vars = { replacement: '"fixed"', env: 'prod' };
    expect(resolveExpr(query(comment + '${replacement:raw}'), vars, win)).toBe(
      query(comment + '"fixed"'),
    );
  });

  it('resolves complete arguments and saved aliases before capture classification', () => {
    const vars = {
      app: 'frontend',
      alias: '$replacement',
      replacement: '"$app"',
      pattern: '"(?P<app>.+)"',
      start: '"$app',
      end: '-$env"',
      env: 'prod',
      saved: '$app',
    };
    expect(resolveExpr(query('${alias:raw}', '${pattern:raw}'), vars, win)).toBe(query('"$app"'));
    expect(resolveExpr(query('"${saved:raw}"'), vars, win)).toBe(query('"$app"'));
    expect(resolveExpr(query('${start:raw}${end:raw}'), vars, win)).toBe(query('"$app-prod"'));
  });

  it.each([
    ["'$app'", "'$app'"],
    ['$app', '$app'],
    ['${app}', '${app}'],
    ['$1', '$1'],
    ['$$app', '$$app'],
    ['${app:raw}', 'frontend'],
    ['${saved:raw}_blue', '${app}_blue'],
    ['${saved:raw}${suffix:raw}', '${app}_blue'],
    ['${numbered:raw}${suffix:raw}', '${1}_blue'],
    ['${escaped:raw}_blue', '$$app_blue'],
  ])('keeps capture boundaries in a split raw replacement %s', (body, expected) => {
    const vars = {
      open: '"',
      close: '"',
      app: 'frontend',
      '1': 'first',
      saved: '$app',
      numbered: '$1',
      escaped: '$$app',
      suffix: '_blue',
    };
    expect(resolveExpr(query('${open:raw}' + body + '${close:raw}'), vars, win)).toBe(
      query('"' + expected + '"'),
    );
  });

  it.each([
    ['$app', '${app}_blue'],
    ['api-$1', 'api-${1}_blue'],
    ['$$app', '$$app_blue'],
    ['${app}', '${app}_blue'],
    [String.raw`\x24app`, String.raw`\x24{app}_blue`],
  ])('keeps the suffix separate from a saved replacement %s', (saved, expected) => {
    const vars = buildVarValues([
      { name: 'saved', current: [saved] },
      { name: 'scope', current: ['$__all'], allValue: '$saved' },
      { name: 'nested', current: ['$__all'], allValue: '${scope}_blue' },
    ]);
    for (const arg of ['${saved:raw}_blue', '${scope}_blue', '$nested']) {
      expect(resolveExpr(query(`"${arg}"`), vars, win)).toBe(query(`"${expected}"`));
    }
  });

  it('keeps a capture sharing the opening delimiter variable prefix', () => {
    const vars = { appQuote: '"', close: '"', app: 'frontend' };
    expect(resolveExpr(query('$appQuote$app${close:raw}'), vars, win)).toBe(query('"$app"'));
  });

  it.each([
    ['${close:raw}', '"'],
    ['"', '${open:raw}'],
    ['${alias:raw}', '${quote:raw}'],
  ])('resolves shared delimiter aliases with open=%s and close=%s', (open, close) => {
    const vars = { open, close, alias: '${quote:raw}', quote: '"', app: 'frontend', saved: '$1' };
    expect(resolveExpr(query('${open:raw}$app${close:raw}'), vars, win)).toBe(query('"$app"'));
    expect(resolveExpr(query('${open:raw}${saved:raw}_blue${close:raw}'), vars, win)).toBe(
      query('"${1}_blue"'),
    );
  });

  it('stops circular delimiter aliases without expanding the capture', () => {
    const vars = { open: '${close:raw}', close: '${open:raw}', app: 'frontend' };
    const expr = query('${open:raw}$app${close:raw}');
    expect(resolveExpr(expr, vars, win)).toBe(expr);
  });

  it('escapes a quote in a nested glob once at the PromQL string boundary', () => {
    const vars = buildVarValues([
      { name: 'inner', current: ['a"b', 'c'] },
      { name: 'outer', current: ['$inner', 'other'] },
      { name: 'scope', current: ['$__all'], allValue: '$outer' },
      { name: 'whole', current: ['$__all'], allValue: '"$outer"' },
    ]);
    for (const arg of ['"$scope"', '${whole:raw}']) {
      expect(resolveExpr(query(arg), vars, win)).toBe(query(String.raw`"{{a\"b,c},other}"`));
    }
  });

  it.each(['"', "'", '`'])('renders custom selections inside %s quotes once', (quote) => {
    const vars = buildVarValues([
      { name: 'app', type: 'query', current: ['frontend'] },
      { name: 'region', type: 'query', current: ['us.east'] },
      {
        name: 'scope',
        type: 'query',
        current: ['$__all'],
        allValue: '$app-$$app-${region:regex}-${region:csv}',
      },
      { name: 'prefix', type: 'query', current: ['$__all'], allValue: 'US$' },
    ]);
    const region = quote === '`' ? 'us\\.east' : 'us\\\\.east';
    expect(resolveExpr(query(quote + '$scope' + quote), vars, win)).toBe(
      query(quote + '$app-$$app-' + region + '-${region:csv}' + quote),
    );
    for (const suffix of ['$app', '$1', '${app}', '${1}', '{app}', '{1}']) {
      for (const values of [vars, { prefix: 'US$' }]) {
        expect(resolveExpr(query(quote + '${prefix}' + suffix + quote), values, win)).toBe(
          query(quote + 'US$$' + suffix + quote),
        );
      }
    }
    for (const prefix of [vars.prefix!, 'US$', 'US$$']) {
      const split = '${open:raw}${prefix:raw}{app}-${prefix:raw}{1}${close:raw}';
      expect(resolveExpr(query(split), { open: quote, prefix, close: quote }, win)).toBe(
        query(quote + 'US$${app}-US$${1}' + quote),
      );
    }
  });
});
