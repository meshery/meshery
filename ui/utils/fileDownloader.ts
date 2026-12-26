import { FILTER, PATTERN } from '@/constants/navigator';

const DOWNLOAD_PATH = {
  [PATTERN]: ({ id, source_type, params }) =>
    source_type
      ? `/api/pattern/download/${id}/${source_type}`
      : params
        ? `/api/pattern/download/${id}?${params}`
        : `/api/pattern/download/${id}`,
  [FILTER]: ({ id }) => `/api/filter/download/${id}`,
};

export const downloadFileFromUrl = (url, name) => {
  let linkElement = document.createElement('a');
  linkElement.setAttribute('href', url);
  linkElement.setAttribute('download', name);
  linkElement.click();
  linkElement.remove();
};

/*
 * Fetches the file before initiating a browser download. Rejections let callers
 * distinguish request failures from successful retrieval; resolution does not
 * confirm that the browser has saved the file to disk.
 * @param {string} type - must be a supported type (pattern, filter); throws if invalid
 * @param {string} id - id of the file to download
 * @param {string} name - fallback filename when Content-Disposition has no filename
 * @param {string} source_type - source type of the file to download
 * @throws {Error} if type is not a supported download type
 * @returns {Promise<void>}
 */
export default async function downloadContent({ id, type, name, source_type, params }) {
  const downloadFn = Object.prototype.hasOwnProperty.call(DOWNLOAD_PATH, type)
    ? DOWNLOAD_PATH[type]
    : undefined;
  if (typeof downloadFn !== 'function') {
    throw new Error(`Invalid type of content to download: ${type}`);
  }
  const uri = downloadFn({ id, source_type, params });
  if (!uri) {
    throw new Error(`Invalid type of content to download: ${type}`);
  }
  const response = await fetch(uri, { redirect: 'error' });
  if (!response.ok) {
    throw new Error(`Download failed (HTTP ${response.status})`);
  }
  const disposition = response.headers.get('Content-Disposition');
  const filename = disposition?.match(/(?:^|;)\s*filename\s*=\s*(?:"((?:[^"\\]|\\.)*)"|([^;]*))/i);
  const rawDownloadName = filename?.[1]?.replace(/\\(.)/g, '$1') || filename?.[2]?.trim() || name;
  const downloadName = (() => {
    if (![...rawDownloadName].every((char) => char.charCodeAt(0) <= 255)) {
      return rawDownloadName;
    }
    try {
      return new TextDecoder('utf-8', { fatal: true }).decode(
        Uint8Array.from(rawDownloadName, (char) => char.charCodeAt(0)),
      );
    } catch {
      return rawDownloadName;
    }
  })();
  const blob = await response.blob();
  if (blob.size === 0) {
    throw new Error('Download failed: Response is empty');
  }
  const url = window.URL.createObjectURL(blob);
  try {
    downloadFileFromUrl(url, downloadName);
  } finally {
    setTimeout(() => window.URL.revokeObjectURL(url), 100);
  }
}

export const downloadFileFromContent = (content, fileName, type) => {
  if (!content || (typeof content === 'string' && content.trim() === '')) {
    throw new Error('Cannot download empty content');
  }
  const blob = new Blob([content], { type: type });
  const url = window.URL.createObjectURL(blob);
  downloadFileFromUrl(url, fileName);
  setTimeout(() => {
    window.URL.revokeObjectURL(url);
  }, 100);
};
