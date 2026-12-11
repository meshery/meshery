import pick from 'lodash/pick';

export function relationshipModelReference(record) {
  return pick(record, ['id', 'name', 'displayName', 'version', 'model.version', 'registrant.kind']);
}

export function modelOptionLabel(record) {
  return `${record.displayName || record.name} (${record.model?.version}, definition ${record.version}) · ${record.id}`;
}
