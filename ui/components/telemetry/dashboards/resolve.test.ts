/* eslint-disable max-lines */
import { describe, expect, it } from 'vitest';
import { buildVarValues, resolveDatasource, resolveDatasourceUid, resolveExpr } from './resolve';
import { type RenderCustomAll, variableReferences } from '../common/promql';
import type { Datasource, TemplateVar, TimeWindow } from './types';

const win: TimeWindow = { start: 1000, end: 4600, step: 15 };

const decodePromqlString = (query: string): string => {
  const quoted = query.match(/label=~("(?:\\.|[^"\\])*")/)?.[1];
  if (!quoted) throw new Error('Expected a quoted PromQL label matcher');
  return JSON.parse(quoted) as string;
};

describe('buildVarValues', () => {
  it('resolves single, multi, all/unset, and skips datasource vars', () => {
    const vars: TemplateVar[] = [
      { name: 'job', type: 'query', current: ['api'] },
      { name: 'instance', type: 'query', current: ['a', 'b'], multi: true },
      { name: 'env', type: 'query', current: ['$__all'], includeAll: true },
      { name: 'empty', type: 'query', current: [] },
      { name: 'datasource', type: 'datasource', current: ['uid-1'] },
    ];
    expect(buildVarValues(vars)).toEqual({
      job: 'api',
      instance: 'a|b',
      env: '.*',
      empty: '.*',
    });
  });

  it.each<[Omit<TemplateVar, 'name'>, string]>([
    [{ type: 'textbox', current: [''] }, 'api'],
    [{ type: 'textbox', current: ['-blue'] }, 'api-blue'],
    [{ type: 'textbox' }, 'api.*'],
    [{ type: 'query', current: [''] }, 'api.*'],
  ])('resolves a saved suffix %j to %s', (variable, matcher) => {
    const values = buildVarValues([{ name: 'suffix', ...variable }]);
    expect(resolveExpr('sum(up{job=~"api${suffix}"})', values, win)).toBe(
      `sum(up{job=~"${matcher}"})`,
    );
  });

  it.each(['=', '!=', '=~', '!~'])(
    'preserves adjacent variable boundaries in %s matchers in either declaration order',
    (op) => {
      const vars: TemplateVar[] = [
        { name: 'suffix', type: 'textbox', current: [''] },
        { name: 'job', type: 'query', current: ['api'] },
        { name: 'scope', current: ['$__all'], allValue: 'prod' },
      ];
      for (const ordered of [vars, [...vars].reverse()]) {
        const values = buildVarValues(ordered);
        for (const quote of ['"', "'", '`']) {
          for (const suffix of ['${suffix}', '[[suffix]]']) {
            const query = (label: string, body: string) =>
              `up{${label}${op}${quote}${body}${quote}}`;
            expect(resolveExpr(query('job', `$job${suffix}_blue`), values, win)).toBe(
              query('job', 'api_blue'),
            );
            expect(resolveExpr(query('job', `$job${suffix}_blue-$scope`), values, win)).toBe(
              query('job', 'api_blue-prod'),
            );
          }
        }
      }
    },
  );

  it('keeps reference boundaries inside saved aliases in either declaration order', () => {
    const vars: TemplateVar[] = [
      { name: 'alias', current: ['$job${suffix}'] },
      { name: 'suffix', type: 'textbox', current: [''] },
      { name: 'job', type: 'query', current: ['api'] },
    ];
    for (const ordered of [vars, [...vars].reverse()]) {
      expect(
        resolveExpr('up{"$job${suffix}_label"="${alias}_blue"}', buildVarValues(ordered), win),
      ).toBe('up{"api_label"="api_blue"}');
    }
  });

  it.each(['=', '!='])('keeps unset and empty suffixes distinct through aliases with %s', (op) => {
    const regexOp = op === '=' ? '=~' : '!~';
    for (const [current, expected] of [
      [undefined, `up{job${regexOp}"api.*"}`],
      [[''], `up{job${op}"api"}`],
    ] as const) {
      const vars: TemplateVar[] = [
        { name: 'suffix', type: 'textbox', current: current ? [...current] : undefined },
        { name: 'alias', current: ['api${suffix}'] },
        { name: 'saved', current: ['[[alias]]'] },
      ];
      for (const ordered of [vars, [...vars].reverse()]) {
        expect(resolveExpr(`up{job${op}"$saved"}`, buildVarValues(ordered), win)).toBe(expected);
      }
    }
  });

  it.each(['=', '!='])('keeps fixed text literal in an alias promoted from %s', (op) => {
    const query = `up{job${op}"$alias"}`;
    const alias = { name: 'alias', current: ['api.v1${suffix}'] };
    const values = buildVarValues([alias, { name: 'suffix', type: 'textbox' }]);
    const resolved = resolveExpr(query, values, win);
    const pattern = JSON.parse(resolved.slice(resolved.indexOf('"'), -1));
    const re = new RegExp(`^(?:${pattern})$`);
    expect(resolved).toContain(op === '=' ? '=~' : '!~');
    expect(['api.v1', 'api.v1-blue', 'apiXv1'].filter((name) => re.test(name))).toEqual([
      'api.v1',
      'api.v1-blue',
    ]);
    expect(resolveExpr('up{job=~"$alias"}', values, win)).toBe('up{job=~"api.v1.*"}');
    const empty = buildVarValues([alias, { name: 'suffix', type: 'textbox', current: [''] }]);
    expect(resolveExpr(query, empty, win)).toBe(`up{job${op}"api.v1"}`);
  });

  it.each(['east|west', '.*'])(
    'keeps a saved text box value of %s literal in exact aliases',
    (text) => {
      const vars: TemplateVar[] = [
        { name: 'alias', current: ['region-${suffix}'] },
        { name: 'suffix', type: 'textbox', current: [text] },
        { name: 'scope', current: ['$__all'], allValue: '-prod' },
        { name: 'regions', current: ['east', 'west'], multi: true },
      ];
      for (const ordered of [vars, [...vars].reverse()]) {
        const values = buildVarValues(ordered);
        for (const op of ['=', '!=']) {
          expect(resolveExpr(`up{job${op}"$alias",env${op}"$alias$scope"}`, values, win)).toBe(
            `up{job${op}"region-${text}",env${op}"region-${text}-prod"}`,
          );
          const regexOp = op === '=' ? '=~' : '!~';
          expect(resolveExpr(`up{job${regexOp}"$alias",env${op}"$regions"}`, values, win)).toBe(
            `up{job${regexOp}"region-${text}",env${regexOp}"east|west"}`,
          );
        }
      }
    },
  );

  it.each(['=', '!='])('keeps saved backslashes literal when promoting %s', (op) => {
    const saved = String.raw`C:\x2e`;
    const values = buildVarValues([
      { name: 'alias', type: 'textbox', current: [saved + '${suffix}'] },
      { name: 'suffix', type: 'textbox' },
      { name: 'scope', current: ['$__all'], allValue: '-prod.*' },
    ]);
    const regexOp = op === '=' ? '=~' : '!~';
    for (const scope of ['', '$scope']) {
      const query = resolveExpr(String.raw`up{job${op}"\x41${'$alias' + scope}"}`, values, win);
      expect(query.startsWith(`up{job${regexOp}"`)).toBe(true);
      const pattern = JSON.parse(query.slice(query.indexOf('"'), -1));
      const re = new RegExp(`^(?:${pattern})$`);
      const labels = ['A' + saved + '-prod-1', 'AC:.-prod-1'];
      expect(labels.filter((label) => re.test(label) === (op === '='))).toEqual([
        labels[op === '=' ? 0 : 1],
      ]);
    }
  });

  it('reuses a shared acyclic alias in a query', () => {
    let reads = 0;
    const vars = {
      get suffix() {
        reads++;
        return '';
      },
      left: 'left${suffix}',
      right: 'right${suffix}',
    };
    expect(resolveExpr('up{job="${left}-${right}"}', vars, win)).toBe('up{job="left-right"}');
    // One read classifies the variable and one expands it for both branches.
    expect(reads).toBe(2);
  });

  it('keeps ordinary alias cycles local to each matcher', () => {
    const vars = { a: 'pre${b}', b: 'post${a}' };
    expect(resolveExpr('up{first=~"$a",second!~"$b"}', vars, win)).toBe(
      'up{first=~"prepost.*",second!~"postpre.*"}',
    );
  });

  it('checks the full alias depth in either matcher order', () => {
    const vars: Record<string, string> = { a0: 'api' };
    for (let i = 1; i < 130; i++) vars['a' + i] = '$a' + (i - 1);
    expect(resolveExpr('up{job="$a127"}', vars, win)).toBe('up{job="api"}');
    for (const first of ['$a119', '$a129']) {
      const second = first === '$a119' ? '$a129' : '$a119';
      expect(() => resolveExpr(`up{job="${first}",old!="${second}"}`, vars, win)).toThrow(
        'Grafana variable expansion exceeds the query limit',
      );
    }
  });

  it('counts escape growth from both saved and inline literals only on promotion', () => {
    // Leave a small allowance so this exercises the real counter with short inputs.
    const reserve: RenderCustomAll = (_quote, _window, charge) => {
      charge(0, 1_048_576 - 100, 0);
      return { value: 'ok', regex: 'ok', pattern: false };
    };
    const dots = '.'.repeat(60);
    const vars = { reserve, alias: dots, jobs: 'api|web' };
    const query = (body: string) => `up{first="$reserve",job="${body}"}`;
    expect(resolveExpr(query('$alias'), vars, win)).toBe(`up{first="ok",job="${dots}"}`);
    for (const body of ['$alias$jobs', dots + '$jobs']) {
      expect(() => resolveExpr(query(body), vars, win)).toThrow(
        'expansion exceeds the query limit',
      );
    }
  });

  it('renders large Custom All literals within the budget when no promotion is needed', () => {
    const dots = '.'.repeat(210_000);
    const values = buildVarValues([
      { name: 'scope', current: ['$__all'], allValue: '$selected' },
      { name: 'selected', current: [dots] },
    ]);
    for (const op of ['=', '!=', '=~', '!~']) {
      expect(resolveExpr(`up{job${op}"$scope"}`, values, win)).toBe(`up{job${op}"${dots}"}`);
    }
    expect(resolveExpr('"$scope"', values, win)).toBe(`"${dots}"`);
    expect(resolveExpr('label_replace(up, "scope", "$scope", "job", ".*")', values, win)).toBe(
      `label_replace(up, "scope", "${dots}", "job", ".*")`,
    );
  });

  it('charges Custom All literal escape growth when promoting an exact matcher', () => {
    const values = buildVarValues([
      { name: 'scope', current: ['$__all'], allValue: '${selected}.*' },
      { name: 'selected', current: ['.'.repeat(300_000)] },
    ]);
    expect(() => resolveExpr('up{job="$scope"}', values, win)).toThrow(
      'Grafana variable expansion exceeds the query limit',
    );
  });

  it('counts terminal unset and cyclic Custom All substitutions', () => {
    const { scope } = buildVarValues([
      { name: 'scope', current: ['$__all'], allValue: '${unset}${scope}' },
      { name: 'unset', current: [] },
    ]);
    if (typeof scope !== 'function') throw new Error('Expected a Custom All renderer');
    let work = 0;
    scope(
      '"',
      (text) => text,
      (_depth, _size, units = 1) => {
        work += units;
      },
    );
    expect(work).toBeGreaterThanOrEqual(3); // Template entry and both terminal references.
  });

  it('charges a quoted exact matcher name once', () => {
    const label = 'a'.repeat(550_000);
    expect(resolveExpr('up{"$label"="api"}', { label }, win)).toBe(`up{"${label}"="api"}`);
  });

  it.each([
    'up{job="$alias"}',
    'up{job=~"$scope"}',
    'label_replace(up, "service", "$alias", "job", ".*")',
    'label_replace(up, "service", $alias, "job", ".*")',
    'label_replace(up, "service", "$scope", "job", ".*")',
  ])('reports a query error for oversized alias expansion in %s', (query) => {
    const values = buildVarValues([
      { name: 'alias', current: ['a'.repeat(1_048_577)] },
      { name: 'scope', current: ['$__all'], allValue: '$alias' },
    ]);
    expect(() => resolveExpr(query, values, win)).toThrow(
      'Grafana variable expansion exceeds the query limit',
    );
  });

  it('keeps the caller’s variable order when building references', () => {
    const names = ['a', 'alphabet'];
    variableReferences(names);
    expect(names).toEqual(['a', 'alphabet']);
  });

  it('resolves every saved entry through aliases in either declaration order', () => {
    const vars = [
      { name: 'region', current: ['us.east'] },
      { name: 'alias', current: ['$region'] },
      { name: 'regions', current: ['$alias', 'eu'] },
      { name: 'single', current: ['$__all'], allValue: '$alias' },
      { name: 'glob', current: ['$__all'], allValue: '$regions' },
      { name: 'pattern', current: ['$__all'], allValue: '${regions:regex}' },
    ];
    for (const order of [vars, [...vars].reverse()]) {
      const values = buildVarValues(order);
      expect(resolveExpr('"$single $glob"', values, win)).toBe('"us.east {us.east,eu}"');
      const pattern = decodePromqlString(resolveExpr('up{label=~"$pattern"}', values, win));
      expect(
        ['us.east', 'usXeast', 'eu'].filter((v) => new RegExp('^' + pattern + '$').test(v)),
      ).toEqual(['us.east', 'eu']);
    }
  });

  it.each(['=', '!='])('preserves exact text and comments around %s', (op) => {
    const values = buildVarValues([{ name: 'service', current: ['$__all'], allValue: 'prod-.*' }]);
    const between = ' # label comment\n ';
    const after = ' # operator comment\n ';
    const expr = 'up{pod' + between + op + after + '"api.v1-$service"}';
    const query = resolveExpr(expr, values, win);
    const regexOp = op === '=' ? '=~' : '!~';
    expect(query).toContain('pod' + between + regexOp + after);
    const pattern = JSON.parse(query.slice(query.indexOf('"'), -1));
    const re = new RegExp('^(?:' + pattern + ')$');
    expect(['api.v1-prod-worker', 'apiXv1-prod-worker'].filter((v) => re.test(v))).toEqual([
      'api.v1-prod-worker',
    ]);
    const alreadyRegex = 'up{pod' + regexOp + '"api.v1-$service"}';
    expect(resolveExpr(alreadyRegex, values, win)).toBe('up{pod' + regexOp + '"api.v1-prod-.*"}');
  });

  it('retains equality and inequality for a dotted literal Custom all value', () => {
    const values = buildVarValues([{ name: 'workload', current: ['$__all'], allValue: 'api.v1' }]);
    expect(resolveExpr('up{pod="$workload",old!="$workload"}', values, win)).toBe(
      'up{pod="api.v1",old!="api.v1"}',
    );
  });

  it.each(['=', '!='])('keeps fixed text in aliases under a templated label with %s', (op) => {
    const values = buildVarValues([
      { name: 'dimension', current: ['pod'] },
      { name: 'alias', current: ['api.v1-$service'] },
      { name: 'service', current: ['$__all'], allValue: 'prod-.*' },
    ]);
    for (const label of ['$dimension', '${dimension}', '[[dimension]]']) {
      const query = resolveExpr('up{' + label + op + ' # selected\n "$alias"}', values, win);
      const prefix = 'up{pod' + (op === '=' ? '=~' : '!~') + ' # selected\n ';
      expect(query.startsWith(prefix)).toBe(true);
      const re = new RegExp('^(?:' + JSON.parse(query.slice(prefix.length, -1)) + ')$');
      expect(['api.v1-prod-0', 'apiXv1-prod-0'].filter((value) => re.test(value))).toEqual([
        'api.v1-prod-0',
      ]);
    }
  });

  it.each(['=~', '!~'])('preserves an interpolated repetition in an explicit %s matcher', (op) => {
    const values = buildVarValues([
      { name: 'bounds', current: ['2', '4'] },
      { name: 'scope', current: ['$__all'], allValue: '$bounds' },
    ]);
    expect(resolveExpr('up{pod' + op + '"api-[0-9]$scope"}', values, win)).toBe(
      'up{pod' + op + '"api-[0-9]{2,4}"}',
    );
  });

  it.each(['$ports', '${ports}', '[[ports]]'])('preserves the generated glob from %s', (ref) => {
    const values = buildVarValues([
      { name: 'ports', current: ['80', '443'] },
      { name: 'scope', current: ['$__all'], allValue: ref },
      { name: 'alias', current: ['$scope'] },
      { name: 'suffix', current: ['$__all'], allValue: '-.*' },
      { name: 'combined', current: ['$__all'], allValue: '$scope-.*' },
    ]);
    for (const op of ['=', '!=']) {
      const query = (body: string) => resolveExpr('up{port' + op + '"' + body + '"}', values, win);
      expect(query('$alias')).toBe('up{port' + op + '"{80,443}"}');
      const prefix = 'up{port' + (op === '=' ? '=~' : '!~');
      for (const body of ['$alias$suffix', '$combined']) {
        const expr = query(body);
        expect(expr.startsWith(prefix)).toBe(true);
        const re = new RegExp('^(?:' + JSON.parse(expr.slice(prefix.length, -1)) + ')$', 'u');
        expect(['{80,443}-tcp', '80-tcp', '443-tcp'].filter((value) => re.test(value))).toEqual([
          '{80,443}-tcp',
        ]);
      }
    }
  });

  it.each(['=', '!='])('preserves literal labels in mixed %s matchers', (op) => {
    const values = buildVarValues([
      { name: 'service', current: ['$__all'], allValue: 'api.v1' },
      { name: 'dimension', current: ['$__all'], allValue: 'service.name' },
      { name: 'env', current: [] },
      { name: 'regions', current: ['us.east', 'eu'] },
    ]);
    const gap = ' # selected label\n ';
    const regexOp = op === '=' ? '=~' : '!~';
    const prefix = 'up{"service.name"' + gap;
    for (const q of ['"', "'", '`']) {
      const query = (body: string) =>
        resolveExpr('up{"$dimension"' + gap + op + gap + q + body + q + '}', values, win);
      expect(query('fixed')).toBe(prefix + op + gap + q + 'fixed' + q + '}');
      expect(query('$service')).toBe(prefix + op + gap + q + 'api.v1' + q + '}');
      const expr = query('$regions.$service-$env');
      const start = prefix + regexOp + gap;
      expect(expr.startsWith(start)).toBe(true);
      const quoted = expr.slice(start.length, -1);
      const body = quoted.slice(1, -1);
      const pattern = q === '`' ? body : JSON.parse('"' + body + '"');
      const re = new RegExp('^(?:' + pattern + ')$');
      const labels = ['us.east.api.v1-prod', 'eu.api.v1-dev', 'us.east', 'euXapiXv1-dev'];
      expect(labels.filter((label) => re.test(label))).toEqual([
        'us.east.api.v1-prod',
        'eu.api.v1-dev',
      ]);
    }
  });

  it.each(['=', '!='])('scopes embedded flags and decodes UTF-8 escapes under %s', (op) => {
    const values = buildVarValues([{ name: 'service', current: ['$__all'], allValue: '(?i)api' }]);
    for (const q of ['"', "'"]) {
      for (const prefix of [String.raw`caf\xC3\xA9`, String.raw`caf\303\251`]) {
        const expr = 'up{pod' + op + q + prefix + '-$service-prod' + q + '}';
        const regexOp = op === '=' ? '=~' : '!~';
        expect(resolveExpr(expr, values, win)).toBe(
          'up{pod' + regexOp + q + 'café-((?i)api)-prod' + q + '}',
        );
      }
    }
  });

  it('uses custom All only for saved All selections in a workload matcher', () => {
    const workload = { type: 'query', includeAll: true, allValue: '()' };
    const values = buildVarValues([
      { ...workload, name: 'Deployment', current: ['$__all'] },
      { ...workload, name: 'Statefulset', current: ['api'] },
      { ...workload, name: 'Daemonset', current: ['$__all'] },
      { ...workload, name: 'unset', current: [] },
      { ...workload, name: 'blank', current: ['$__all'], allValue: '' },
    ]);
    expect(values.unset).toBe('.*');
    expect(values.blank).toBe('.*');
    expect(resolveExpr('up{pod=~"^$Deployment$Statefulset$Daemonset.*$"}', values, win)).toBe(
      'up{pod=~"^()api().*$"}',
    );
  });

  it('uses a leading All selection for direct and nested custom values', () => {
    const mixed = { type: 'query', current: ['$__all', 'api'] };
    const values = buildVarValues([
      { ...mixed, name: 'workload', allValue: 'prod-.*' },
      { ...mixed, name: 'nested', allValue: '$workload' },
      { ...mixed, name: 'ordinary' },
      { ...mixed, name: 'trailing', current: ['api', '$__all'], allValue: 'prod-.*' },
    ]);
    const expr = 'up{a="$workload",b!="$nested",c="$ordinary",d="$trailing"}';
    expect(resolveExpr(expr, values, win)).toBe('up{a=~"prod-.*",b!~"prod-.*",c="api",d="api"}');
  });

  it.each(['$region', '${region}', '[[region]]'])(
    'uses glob formatting for the unformatted custom All reference %s',
    (ref) => {
      const values = buildVarValues([
        { name: 'region', current: ['us.east', 'eu+west'] },
        { name: 'scope', current: ['$__all'], allValue: ref },
      ]);
      expect(resolveExpr('label_replace(up, "scope", "$scope", "job", ".*")', values, win)).toBe(
        'label_replace(up, "scope", "{us.east,eu+west}", "job", ".*")',
      );
    },
  );

  it('resolves chained custom All references in either declaration order', () => {
    const vars = [
      { name: 'parent', type: 'query', current: ['api'] },
      { name: 'service', type: 'query', current: ['$__all'], allValue: '${parent:regex}' },
      { name: 'workload', type: 'query', current: ['$__all'], allValue: '[[service]]-.*' },
    ];
    for (const ordered of [vars, [...vars].reverse()]) {
      expect(resolveExpr('up{pod=~"$workload"}', buildVarValues(ordered), win)).toBe(
        'up{pod=~"api-.*"}',
      );
    }
  });

  it.each(['${parent:regex}', '[[parent:regex]]'])(
    'applies the workload suffix to every alternative in %s',
    (ref) => {
      const values = buildVarValues([
        { name: 'parent', current: ['api.v1', 'worker'] },
        { name: 'workload', current: ['$__all'], allValue: `${ref}-.*` },
      ]);
      const pattern = decodePromqlString(resolveExpr('up{label=~"$workload"}', values, win));
      const re = new RegExp(`^(?:${pattern})$`);
      const pods = ['api.v1-0', 'worker-0', 'api.v1', 'apiXv1-0', 'worker'];
      expect(pods.filter((pod) => re.test(pod))).toEqual(['api.v1-0', 'worker-0']);
    },
  );

  it.each(['${parent:regex}', '[[parent:regex]]'])(
    'matches formatted selections through %s in each PromQL string literal',
    (ref) => {
      const instances = ['[::1]:9090', "O'Reilly", 'tick`host'];
      for (const current of [instances, ...instances.map((instance) => [instance])]) {
        const values = buildVarValues([
          { name: 'workload', current: ['$__all'], allValue: ref },
          { name: 'parent', current },
        ]);
        for (const q of ['"', "'", '`']) {
          const query = resolveExpr(`up{instance!~${q}$workload${q}}`, values, win);
          const literal = query.match(
            /^up\{instance!~("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`[^`]*`)\}$/,
          )?.[1];
          if (!literal) throw new Error(`Invalid instance matcher: ${query}`);
          const body = literal.slice(1, -1);
          const pattern = q === '`' ? body : JSON.parse(`"${body.replace(/\\'/g, "'")}"`);
          const re = new RegExp(`^(?:${pattern})$`);
          expect([...instances, ':9090', 'OReilly'].filter((v) => re.test(v))).toEqual(current);
        }
      }
    },
  );

  it('resolves ordinary aliases inside custom All and preserves literal dollars', () => {
    const vars = [
      { name: 'alias', current: ['$cluster'] },
      { name: 'cluster', current: ['prod[$&]'] },
      { name: 'workload', current: ['$__all'], allValue: '[[alias]]' },
    ];
    expect(resolveExpr('up{cluster=~"$workload"}', buildVarValues(vars), win)).toBe(
      'up{cluster=~"prod[$&]"}',
    );
  });

  it.each(['${parent:csv}', '[[parent:csv]]'])('leaves the unsupported format %s intact', (ref) => {
    const values = buildVarValues([
      { name: 'workload', current: ['$__all'], allValue: ref },
      { name: 'parent', current: ['api', 'worker'] },
    ]);
    expect(resolveExpr('up{pod=~"$workload"}', values, win)).toBe(`up{pod=~"${ref}"}`);
  });

  it.each(['$workload', '${workload:regex}', '[[workload]]'])(
    'preserves the unresolved reference %s in a cyclic custom All value',
    (ref) => {
      for (const custom of [ref, '$service']) {
        const values = buildVarValues([
          { name: 'workload', current: ['$__all'], allValue: custom },
          { name: 'service', current: ['$__all'], allValue: ref },
        ]);
        expect(resolveExpr('up{pod="$workload"}', values, win)).toBe(`up{pod=~"${ref}"}`);
      }
    },
  );

  it.each(['${duration:regex}', '[[duration:regex]]'])(
    'expands time macros before formatting saved selections with %s',
    (ref) => {
      for (const current of [['${__range_s}'], ['$__range_s', '${__interval}']]) {
        const values = buildVarValues([
          { name: 'duration', current },
          { name: 'inner', current: ['$__all'], allValue: ref },
          { name: 'outer', current: ['$__all'], allValue: '$inner' },
        ]);
        const pattern = decodePromqlString(resolveExpr('up{label=~"$outer"}', values, win));
        const re = new RegExp(`^(?:${pattern})$`);
        const matches = ['3600', '15s', '${__range_s}', '$__range_s'].filter((v) => re.test(v));
        expect(matches).toEqual(current.length === 1 ? ['3600'] : ['3600', '15s']);
      }
    },
  );

  it.each(['$__range', '${__range}'])(
    'expands %s in direct and nested custom All values',
    (macro) => {
      const values = buildVarValues([
        { name: 'lookback', current: ['$__all'], allValue: '$duration' },
        { name: 'duration', current: ['$__all'], allValue: macro },
        { name: 'saved', current: [macro] },
        { name: 'indirect', current: ['$__all'], allValue: '$saved' },
      ]);
      for (const ref of ['$lookback', '$duration', '$indirect']) {
        expect(resolveExpr(`increase(requests_total[${ref}])`, values, win)).toBe(
          'increase(requests_total[3600s])',
        );
      }
    },
  );

  it.each(['"', "'", '`'])(
    'upgrades both exact matchers with quoted label names and %s values',
    (q) => {
      const values = buildVarValues([{ name: 'service', current: ['$__all'], allValue: '.+' }]);
      const expr = `up{"service.name"=${q}$service${q},"old.name"!=${q}$service${q}}`;
      expect(resolveExpr(expr, values, win)).toBe(
        `up{"service.name"=~${q}.+${q},"old.name"!~${q}.+${q}}`,
      );
    },
  );

  it('keeps ordinary substitution order and quote handling alongside custom All', () => {
    const vars = [
      { name: 'alias', current: ['$cluster'] },
      { name: 'cluster', current: ['prod'] },
      { name: 'jobs', current: ['api', 'worker'] },
      { name: 'empty', current: [] },
    ];
    const expr = 'up{a="$alias",b=\'$jobs\',c!=`$empty`,d="$jobs",e!="$empty"}';
    const expected = 'up{a="prod",b=\'api|worker\',c!=`.*`,d=~"api|worker",e!~".*"}';
    const custom = { name: 'service', current: ['$__all'], allValue: '.+' };
    for (const selections of [vars, [...vars, custom]]) {
      expect(resolveExpr(expr, buildVarValues(selections), win)).toBe(expected);
    }
  });

  it.each(['=', '!='])('preserves ordinary-only matcher interpolation under %s', (op) => {
    const vars = [
      { name: 'dimension', current: ['job'] },
      { name: 'jobs', current: ['api', 'worker'] },
    ];
    const custom = { name: 'service', current: ['$__all'], allValue: 'prod-.*' };
    for (const selections of [vars, [...vars, custom]]) {
      const values = buildVarValues(selections);
      const regexOp = op === '=' ? '=~' : '!~';
      expect(resolveExpr(`up{job${op}"^$jobs$"}`, values, win)).toBe(
        `up{job${regexOp}"\\\\^(api|worker)\\\\$"}`,
      );
      for (const quote of ["'", '`']) {
        expect(resolveExpr(`up{$dimension${op}${quote}$jobs${quote}}`, values, win)).toBe(
          `up{job${op}${quote}api|worker${quote}}`,
        );
      }
    }
  });

  it.each(['$symbol', '${symbol}', '${symbol:regex}', '[[symbol]]', '[[symbol:regex]]'])(
    'inserts the configured regex literally for %s in every matcher',
    (ref) => {
      const values = buildVarValues([
        { name: 'symbol', type: 'query', current: ['$__all'], allValue: '[$&]' },
      ]);
      for (const [op, expected] of [
        ['=', '=~'],
        ['!=', '!~'],
        ['=~', '=~'],
        ['!~', '!~'],
      ]) {
        expect(resolveExpr(`up{symbol${op}"${ref}"}`, values, win)).toBe(
          `up{symbol${expected}"[$&]"}`,
        );
      }
    },
  );

  it('distinguishes custom All from an identical single selection in exact matchers', () => {
    const variable = { type: 'query', allValue: '.+' };
    const values = buildVarValues([
      { ...variable, name: 'all', current: ['$__all'] },
      { ...variable, name: 'single', current: ['.+'] },
    ]);
    expect(resolveExpr('up{a="$all",b!="$all",c="$single",d!="$single"}', values, win)).toBe(
      'up{a=~".+",b!~".+",c=".+",d!=".+"}',
    );
  });

  it('escapes regex metacharacters in multi-value selections', () => {
    const vars: TemplateVar[] = [
      { name: 'cluster', type: 'query', current: ['prod.eu', 'dev'], multi: true },
      {
        name: 'special',
        type: 'query',
        current: ['a+b*c?d(e)[0]{1}^$f|g\\h', 'a"b', 'plain'],
        multi: true,
      },
    ];
    expect(buildVarValues(vars)).toEqual({
      cluster: 'prod[.]eu|dev',
      special: String.raw`a[+]b[*]c[?]d[(]e[)][[]0\\][{]1[}]\\^[$]f[|]g\\\\h|a\"b|plain`,
    });
  });

  it('matches only selected values in positive and negative regex matchers', () => {
    const varValues = buildVarValues([
      { name: 'cluster', type: 'query', current: ['prod.eu', 'dev'], multi: true },
      {
        name: 'special',
        type: 'query',
        current: ['a+b*c?d(e)[0]{1}^$f|g\\h', 'a"b', 'plain'],
        multi: true,
      },
    ]);

    const positive = resolveExpr('sum(up{cluster=~"$cluster"})', varValues, win);
    const negative = resolveExpr('sum(up{cluster!~"$cluster"})', varValues, win);
    const upgradedPositive = resolveExpr('sum(up{cluster="$cluster"})', varValues, win);
    const upgradedNegative = resolveExpr('sum(up{cluster!="$cluster"})', varValues, win);

    expect(positive).toBe('sum(up{cluster=~"prod[.]eu|dev"})');
    expect(negative).toBe('sum(up{cluster!~"prod[.]eu|dev"})');
    expect(upgradedPositive).toBe('sum(up{cluster=~"prod[.]eu|dev"})');
    expect(upgradedNegative).toBe('sum(up{cluster!~"prod[.]eu|dev"})');

    const expectedSpecial = String.raw`a[+]b[*]c[?]d[(]e[)][[]0\\][{]1[}]\\^[$]f[|]g\\\\h|a\"b|plain`;
    const specialPositive = resolveExpr('sum(up{label=~"$special"})', varValues, win);
    expect(specialPositive).toBe(`sum(up{label=~"${expectedSpecial}"})`);
    expect(resolveExpr('sum(up{label!~"$special"})', varValues, win)).toBe(
      `sum(up{label!~"${expectedSpecial}"})`,
    );
    expect(resolveExpr('sum(up{label="$special"})', varValues, win)).toBe(
      `sum(up{label=~"${expectedSpecial}"})`,
    );
    expect(resolveExpr('sum(up{label!="$special"})', varValues, win)).toBe(
      `sum(up{label!~"${expectedSpecial}"})`,
    );

    const pattern = positive.match(/cluster=~"([^"]+)"/)![1];
    const re = new RegExp(`^(?:${pattern})$`, 'u');
    const available = ['prod.eu', 'dev', 'prod-eu'];
    expect(available.filter((v) => re.test(v))).toEqual(['prod.eu', 'dev']);
    expect(available.filter((v) => !re.test(v))).toEqual(['prod-eu']);

    const specialPattern = decodePromqlString(specialPositive);
    const specialRe = new RegExp(`^(?:${specialPattern})$`, 'u');
    const selected = ['a+b*c?d(e)[0]{1}^$f|g\\h', 'a"b', 'plain'];
    const nearMisses = [
      'a+b*c?d(e)[0]{1}^$f|g/h',
      'a+b*c?d(e)[0]{1}^$f|g\\\\h',
      'a-b',
      'a"c',
      'plane',
    ];
    expect(selected.filter((value) => specialRe.test(value))).toEqual(selected);
    expect(nearMisses.filter((value) => specialRe.test(value))).toEqual([]);
  });

  it('does not re-escape or demote nested regex, wildcard, custom All, or cycle results', () => {
    const cases: [TemplateVar[], string][] = [
      [
        [
          { name: 'a', current: ['us.east'] },
          { name: 'b', current: ['$__all'], allValue: '${a:regex}' },
          { name: 'alias', current: ['$b'] },
          { name: 'scope', current: ['$__all'], allValue: '$alias' },
        ],
        String.raw`up{pod=~"us\\.east"}`,
      ],
      [
        [
          { name: 'a', current: ['api', 'web'] },
          { name: 'b', current: ['$__all'], allValue: '${a:regex}' },
          { name: 'alias', current: ['$b'] },
          { name: 'scope', current: ['$__all'], allValue: '$alias' },
        ],
        'up{pod=~"(api|web)"}',
      ],
      [
        [
          { name: 'empty', current: [] },
          { name: 'alias', current: ['$empty'] },
          { name: 'scope', current: ['$__all'], allValue: '$alias' },
        ],
        'up{pod=~".*"}',
      ],
      [
        [
          { name: 'workload', current: ['$__all'], allValue: 'prod-.*' },
          { name: 'alias', current: ['$workload'] },
          { name: 'scope', current: ['$__all'], allValue: '$alias' },
        ],
        'up{pod=~"prod-.*"}',
      ],
      [
        [
          { name: 'workload', current: ['$__all'], allValue: '$workload' },
          { name: 'alias', current: ['$workload'] },
          { name: 'scope', current: ['$__all'], allValue: '$alias' },
        ],
        'up{pod=~"$workload"}',
      ],
      [
        [
          { name: 'empty', current: [] },
          { name: 'alias', current: ['pre"-$empty-post"'] },
          { name: 'scope', current: ['$__all'], allValue: '$alias' },
        ],
        String.raw`up{pod=~"pre\\x22-.*-post\\x22"}`,
      ],
    ];
    for (const [vars, expected] of cases) {
      expect(resolveExpr('up{pod="$scope"}', buildVarValues(vars), win)).toBe(expected);
    }
  });

  it('matches single-selection literals verbatim when a custom All matcher upgrades to regex', () => {
    for (const [value, match, nonMatch] of [
      ['a.b', 'a.b-1', 'axb-1'],
      ['a\\b', 'a\\b-1', 'a-1'],
      ['a[b', 'a[b-1', 'ab-1'],
      ['a`b', 'a`b-1', 'ab-1'],
    ] as const) {
      const vars = buildVarValues([
        { name: 'inner', current: [value] },
        { name: 'empty', current: [] },
        { name: 'alias', current: ['$inner-$empty'] },
        { name: 'scope', current: ['$__all'], allValue: '$alias' },
      ]);
      for (const quote of ['"', "'", '`'] as const) {
        const query = resolveExpr(`up{pod=${quote}$scope${quote}}`, vars, win);
        expect(query.startsWith(`up{pod=~${quote}`)).toBe(true);
        const body = query.slice(`up{pod=~${quote}`.length, -(quote.length + 1));
        const pattern =
          quote === '`' ? body : (JSON.parse(`"${body.replaceAll("\\'", "'")}"`) as string);
        const re = new RegExp(`^(?:${pattern})$`);
        expect(re.test(match)).toBe(true);
        expect(re.test(nonMatch)).toBe(false);
      }
    }
  });

  it('escapes literal backslash escape sequences verbatim in exact custom All matchers', () => {
    for (const seq of [
      String.raw`a\x22b`,
      String.raw`a\x24b`,
      String.raw`a\u0041b`,
      String.raw`a\U00000041b`,
      String.raw`a\044b`,
    ]) {
      const vars = buildVarValues([
        { name: 'inner', current: [seq] },
        { name: 'scope', current: ['$__all'], allValue: '$inner' },
      ]);
      const escaped = seq.replaceAll('\\', '\\\\');
      expect(resolveExpr('up{pod="$scope"}', vars, win)).toBe(`up{pod="${escaped}"}`);
      expect(resolveExpr("up{pod='$scope'}", vars, win)).toBe(`up{pod='${escaped}'}`);
      expect(resolveExpr('up{pod=`$scope`}', vars, win)).toBe(`up{pod=\`${seq}\`}`);
    }
  });

  it('escapes nested single-value literals once inside label_replace', () => {
    const vars = buildVarValues([
      { name: 'inner', current: ['a"b\\c'] },
      { name: 'mid', current: ['$inner'] },
      { name: 'scope', current: ['$__all'], allValue: '$mid' },
      { name: 'whole', current: ['$__all'], allValue: '"$mid"' },
    ]);
    const query = (arg: string) => `label_replace(up, "service", ${arg}, "job", "(?P<app>.+)")`;
    expect(resolveExpr(query('"$scope"'), vars, win)).toBe(query(String.raw`"a\"b\\c"`));
    expect(resolveExpr(query('$whole'), vars, win)).toBe(query(String.raw`"a\"b\\c"`));
  });

  it('does not double-escape pre-escaped multi-value variables inside label_replace', () => {
    const vars = buildVarValues([
      { name: 'jobs', current: ['a"b', "a'b", 'a\\b', 'a^b', 'a]b', 'c'], multi: true },
      { name: 'alias', current: ['$jobs'] },
      { name: 'single', current: ['a"b'] },
    ]);
    const expectedDouble = String.raw`a\"b|a'b|a\\\\b|a\\^b|a\\]b|c`;
    const expectedSingle = String.raw`a"b|a\'b|a\\\\b|a\\^b|a\\]b|c`;
    const expectedBacktick = String.raw`a"b|a'b|a\\b|a\^b|a\]b|c`;
    const query = (arg: string) => `label_replace(up, "service", ${arg}, "job", ".*")`;

    expect(resolveExpr(query('"$jobs"'), vars, win)).toBe(query(`"${expectedDouble}"`));
    expect(resolveExpr(query('"$alias"'), vars, win)).toBe(query(`"${expectedDouble}"`));
    expect(resolveExpr(query("'$jobs'"), vars, win)).toBe(query(`'${expectedSingle}'`));
    expect(resolveExpr(query('`$jobs`'), vars, win)).toBe(query('`' + expectedBacktick + '`'));
    expect(resolveExpr(query('"$single"'), vars, win)).toBe(query(String.raw`"a\"b"`));

    const mutated = Object.assign(
      buildVarValues([{ name: 'jobs', current: ['a"b', 'c'], multi: true }]),
      { jobs: 'x"y' },
    );
    expect(resolveExpr(query('"$jobs"'), mutated, win)).toBe(query(String.raw`"x\"y"`));
  });
});

describe('resolveDatasourceUid', () => {
  const datasources: Datasource[] = [
    { uid: 'prom-uid', name: 'Prometheus', type: 'prometheus', isDefault: true },
    { uid: 'loki-uid', name: 'Loki', type: 'loki' },
  ];

  it('resolves a $datasource variable to its current value (by name or uid)', () => {
    const vars: TemplateVar[] = [
      { name: 'datasource', type: 'datasource', current: ['Prometheus'] },
    ];
    expect(resolveDatasourceUid('$datasource', vars, datasources)).toBe('prom-uid');
    expect(resolveDatasourceUid('${datasource}', vars, datasources)).toBe('prom-uid');
    expect(resolveDatasourceUid('${datasource:raw}', vars, datasources)).toBe('prom-uid');
    expect(resolveDatasourceUid('[[datasource]]', vars, datasources)).toBe('prom-uid');
    expect(resolveDatasourceUid('[[datasource:raw]]', vars, datasources)).toBe('prom-uid');
  });

  it('falls back to the default datasource for unset var, empty, or "default"', () => {
    expect(resolveDatasourceUid('$datasource', [], datasources)).toBe('prom-uid');
    expect(resolveDatasourceUid('', [], datasources)).toBe('prom-uid');
    expect(resolveDatasourceUid('default', [], datasources)).toBe('prom-uid');
  });

  it('passes through a concrete uid, known or unknown', () => {
    expect(resolveDatasourceUid('loki-uid', [], datasources)).toBe('loki-uid');
    expect(resolveDatasourceUid('not-listed', [], datasources)).toBe('not-listed');
  });

  it('matches literal extended-syntax datasource names without template variables', () => {
    const catalog: Datasource[] = [
      { uid: 'prom-default', name: 'Prometheus', type: 'prometheus', isDefault: true },
      { uid: 'literal-bracket', name: '[[metrics]]', type: 'prometheus' },
      { uid: 'literal-braced-format', name: '${metrics:raw}', type: 'prometheus' },
      { uid: 'literal-bracket-format', name: '[[metrics:raw]]', type: 'prometheus' },
    ];
    expect(resolveDatasource('[[metrics]]', [], catalog)).toEqual({ uid: 'literal-bracket' });
    expect(resolveDatasource('${metrics:raw}', [], catalog)).toEqual({
      uid: 'literal-braced-format',
    });
    expect(resolveDatasource('[[metrics:raw]]', [], catalog)).toEqual({
      uid: 'literal-bracket-format',
    });
  });

  it('prefers a declared datasource variable over a literal extended-syntax name', () => {
    const catalog: Datasource[] = [
      { uid: 'prom-default', name: 'Prometheus', type: 'prometheus', isDefault: true },
      { uid: 'literal-bracket', name: '[[metrics]]', type: 'prometheus' },
    ];
    const vars: TemplateVar[] = [
      { name: 'metrics', type: 'datasource', query: 'prometheus', current: ['Prometheus'] },
    ];
    expect(resolveDatasource('[[metrics]]', vars, catalog)).toEqual({ uid: 'prom-default' });
  });

  const mixed: Datasource[] = [
    { uid: 'logs-main', name: 'Loki', type: 'loki', isDefault: true },
    { uid: 'metrics-prod', name: 'Prometheus', type: 'prometheus' },
  ];

  it('resolves an unset variable within the type its query requires, not the default', () => {
    const vars: TemplateVar[] = [{ name: 'source', type: 'datasource', query: 'prometheus' }];
    expect(resolveDatasource('$source', vars, mixed)).toEqual({ uid: 'metrics-prod' });
    expect(resolveDatasourceUid('$source', vars, mixed)).toBe('metrics-prod');
  });

  it('keeps the required type when the saved selection is another type', () => {
    const vars: TemplateVar[] = [
      { name: 'source', type: 'datasource', query: 'prometheus', current: ['Loki'] },
    ];
    expect(resolveDatasource('$source', vars, mixed).uid).toBe('metrics-prod');
  });

  it('matches the datasource type case-insensitively', () => {
    const vars: TemplateVar[] = [{ name: 'source', type: 'datasource', query: 'Prometheus' }];
    expect(resolveDatasource('$source', vars, mixed).uid).toBe('metrics-prod');
  });

  it('resolves a saved selection of the required type to that datasource, not the type default', () => {
    const datasources: Datasource[] = [
      { uid: 'metrics-default', name: 'Prometheus default', type: 'prometheus', isDefault: true },
      { uid: 'metrics-saved', name: 'Prometheus saved', type: 'prometheus' },
    ];
    const vars: TemplateVar[] = [
      { name: 'source', type: 'datasource', query: 'prometheus', current: ['Prometheus saved'] },
    ];
    expect(resolveDatasource('$source', vars, datasources).uid).toBe('metrics-saved');
  });

  it('resolves two datasource variables of different types on the same board', () => {
    const vars: TemplateVar[] = [
      { name: 'metrics', type: 'datasource', query: 'prometheus' },
      { name: 'logs', type: 'datasource', query: 'loki' },
    ];
    expect(resolveDatasource('$metrics', vars, mixed).uid).toBe('metrics-prod');
    expect(resolveDatasource('$logs', vars, mixed).uid).toBe('logs-main');
  });

  it('reports a resolution error when no datasource of the required type exists', () => {
    const vars: TemplateVar[] = [{ name: 'source', type: 'datasource', query: 'prometheus' }];
    const onlyLoki: Datasource[] = [
      { uid: 'logs-main', name: 'Loki', type: 'loki', isDefault: true },
    ];
    const result = resolveDatasource('$source', vars, onlyLoki);
    expect(result.uid).toBe('');
    expect(result.error).toMatch(/prometheus/);
    expect(resolveDatasourceUid('$source', vars, onlyLoki)).toBe('');
  });

  it('reports a resolution error when there are no datasources at all', () => {
    const vars: TemplateVar[] = [{ name: 'source', type: 'datasource', query: 'prometheus' }];
    expect(resolveDatasource('$source', vars, [])).toEqual({
      uid: '',
      error: 'No datasource of type "prometheus" is available for the "source" variable.',
    });
    expect(resolveDatasourceUid('$source', vars, [])).toBe('');
  });

  it.each(['$dsType', '${dsType}', '${dsType:raw}', '[[dsType]]', '[[dsType:raw]]'])(
    'resolves a %s query type from the referenced variable, not the default',
    (query) => {
      const vars: TemplateVar[] = [
        { name: 'dsType', type: 'custom', current: ['prometheus'] },
        { name: 'source', type: 'datasource', query },
      ];
      expect(resolveDatasource('$source', vars, mixed)).toEqual({ uid: 'metrics-prod' });
      expect(resolveDatasourceUid('$source', vars, mixed)).toBe('metrics-prod');
    },
  );

  it.each(['$dsType', '${dsType}', '${dsType:raw}', '[[dsType]]', '[[dsType:raw]]'])(
    'reports an error instead of using the default for an unresolved %s query type',
    (query) => {
      const vars: TemplateVar[] = [
        { name: 'dsType', type: 'custom', current: [] },
        { name: 'source', type: 'datasource', query },
      ];
      const result = resolveDatasource('$source', vars, mixed);
      expect(result.uid).toBe('');
      expect(result.error).toMatch(/Unable to resolve datasource type/);
      expect(result.error).toMatch(/dsType/);
      expect(result.error).not.toMatch(/No datasource of type/);
      expect(resolveDatasourceUid('$source', vars, mixed)).toBe('');
    },
  );

  it('reports a resolution error when the catalog failed and a datasource variable is unset', () => {
    const vars: TemplateVar[] = [{ name: 'source', type: 'datasource', query: 'prometheus' }];
    const result = resolveDatasource('$source', vars, [], { typed: false });
    expect(result.uid).toBe('');
    expect(result.error).toMatch(/Could not resolve a datasource for the "source" variable/);
  });

  it('keeps a saved concrete datasource uid when the catalog failed', () => {
    const vars: TemplateVar[] = [
      { name: 'source', type: 'datasource', query: 'prometheus', current: ['saved-uid'] },
    ];
    expect(resolveDatasource('$source', vars, [], { typed: false })).toEqual({ uid: 'saved-uid' });
  });

  it.each(['', 'default'])(
    'reports a resolution error for an unresolvable direct datasource reference %j',
    (ref) => {
      const result = resolveDatasource(ref, [], [], { typed: false });
      expect(result.uid).toBe('');
      expect(result.error).toMatch(/Could not resolve a datasource for the target/);
    },
  );
});
