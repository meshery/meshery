// Errors the UI raises itself exist only in the browser, so their ids must never
// be sent to Meshery Server, which accepts only the UUIDs of stored events.
const LOCAL_EVENT_ID_PREFIX = 'rtk-error-';

// The counter keeps errors raised in the same millisecond apart.
let localEventCount = 0;

export const createLocalEventId = () =>
  `${LOCAL_EVENT_ID_PREFIX}${Date.now()}-${++localEventCount}`;

export const isLocalEventId = (id: string) => id.startsWith(LOCAL_EVENT_ID_PREFIX);
