// Errors the UI raises itself exist only in the browser, so their ids must never
// be sent to Meshery Server, which accepts only the UUIDs of stored events.
const LOCAL_EVENT_ID_PREFIX = 'rtk-error-';

export const createLocalEventId = () => `${LOCAL_EVENT_ID_PREFIX}${Date.now()}`;

export const isLocalEventId = (id: string) => id.startsWith(LOCAL_EVENT_ID_PREFIX);
