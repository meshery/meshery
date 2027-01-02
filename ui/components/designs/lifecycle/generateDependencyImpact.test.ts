import { describe, expect, it } from 'vitest';
import { generateDependencyImpact } from './compatibilityAnalysisUtils';

describe('generateDependencyImpact', () => {
  it('identifies dependent workloads for database failures', () => {
    const impact = generateDependencyImpact('postgres', 'StatefulSet', [
      'frontend',
      'backend',
      'postgres',
      'redis',
    ]);
    expect(impact).toContain('database connectivity');
    expect(impact).toContain('frontend, backend, redis');
  });

  it('identifies external ingress disruption for ingress failures', () => {
    const impact = generateDependencyImpact('app-ingress', 'Ingress', ['frontend', 'app-ingress']);
    expect(impact).toContain('External ingress routing');
  });

  it('describes service discovery impact for a Service', () => {
    expect(generateDependencyImpact('web', 'Service')).toContain('Internal service discovery');
  });

  it.each(['ServiceAccount', 'ServiceMonitor'])('uses the general impact for a %s', (kind) => {
    expect(generateDependencyImpact('web', kind)).toContain(
      'Components that depend on or communicate with web',
    );
  });

  it.each(['orders-db', 'db-0', 'userdb', 'userdb2', 'mongodb-0', 'orders_db_0', 'Orders DB'])(
    'treats a resource named "%s" as a database',
    (name) => {
      expect(generateDependencyImpact(name, 'Deployment')).toContain('database connectivity');
    },
  );

  it.each(['sandbox', 'feedback'])('does not treat a resource named "%s" as a database', (name) => {
    expect(generateDependencyImpact(name, 'Deployment')).toContain(
      `Components that depend on or communicate with ${name}`,
    );
    expect(generateDependencyImpact(name, 'Service')).toContain('Internal service discovery');
  });
});
