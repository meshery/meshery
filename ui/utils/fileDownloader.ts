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
 * @param {string} type - must be a supported type (pattern, filter); throws if invalid
 * @param {string} id - id of the file to download
 * @param {string} name - name of the file to download
 * @param {string} source_type - source type of the file to download
 * @throws {Error} if type is not a supported download type
 * @returns {void}
 */
export default function downloadContent({ id, type, name, source_type, params }) {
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
  downloadFileFromUrl(uri, name);
}

export const downloadFileFromContent = (content, fileName, type) => {
  const blob = new Blob([content], { type: type });
  const url = window.URL.createObjectURL(blob);
  downloadFileFromUrl(url, fileName);
  setTimeout(() => {
    window.URL.revokeObjectURL(url);
  }, 100);
};
