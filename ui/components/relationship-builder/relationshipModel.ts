import pick from 'lodash/pick';

export function relationshipModelReference(record) {
  return pick(record, ['id', 'name', 'displayName', 'version', 'model.version', 'registrant.kind']);
}

export function modelOptionLabel(record) {
  const versions = [record.model?.version, record.version && `definition ${record.version}`]
    .filter(Boolean)
    .join(', ');
  return `${record.displayName || record.name}${versions ? ` (${versions})` : ''} · ${record.id}`;
}
