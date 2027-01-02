import { URLValidator } from '../../utils/URLValidator';
import { isValidJSON } from '../../utils/validators';

/**
 * State and setter bag for `createPerformanceFormChangeHandler`. The current
 * values provide cross-field validation context; the setters map to the
 * parent component's `useState` hooks.
 */
export interface PerformanceFormSetters {
  setProfileName: (v: string) => void;
  setMeshName: (v: string) => void;
  setC: (v: any) => void;
  setQps: (v: any) => void;
  setHeaders: (v: string) => void;
  setCookies: (v: string) => void;
  setContentType: (v: string) => void;
  setReqBody: (v: string) => void;
  setLoadGenerator: (v: string) => void;
  setUrl: (v: string) => void;
  setCaCertificate: (v: { name: string; file: any }) => void;
  setAdditionalOptions: (v: string) => void;
  setJsonError: (v: boolean) => void;
  setDisableTest: (v: boolean) => void;
  setUrlError: (v: boolean) => void;
  url: string;
  getUrl?: () => string;
  additionalOptions: string;
  beginAdditionalOptionsEdit: () => number;
  isAdditionalOptionsEditCurrent: (version: number) => boolean;
  beginCaCertificateEdit: () => number;
  isCaCertificateEditCurrent: (version: number) => boolean;
  onCaCertificateReadError?: (fileName: string, reason: 'error' | 'abort') => void;
}

export const shouldDisablePerformanceTest = (url: string, additionalOptions: unknown) => {
  if (url && !URLValidator(url)) {
    return true;
  }
  return additionalOptions ? !isValidJSON(additionalOptions) : !URLValidator(url);
};

/**
 * createPerformanceFormChangeHandler builds the `handleChange(name)(event)`
 * curry used by the performance form. The shape mirrors the original inline
 * function in `performance/index.tsx`: dispatch by `name`, with extra branches
 * for `url` validation, `caCertificate` file upload, and `additional_options`
 * JSON parsing.
 *
 * Extracted so the entry point stays under the 600-line size budget and the
 * form's validation transitions can be tested independently.
 */
export const createPerformanceFormChangeHandler = (setters: PerformanceFormSetters) => {
  const {
    setProfileName,
    setMeshName,
    setC,
    setQps,
    setHeaders,
    setCookies,
    setContentType,
    setReqBody,
    setLoadGenerator,
    setUrl,
    setCaCertificate,
    setAdditionalOptions,
    setJsonError,
    setDisableTest,
    setUrlError,
    url,
    getUrl,
    additionalOptions,
    beginAdditionalOptionsEdit,
    isAdditionalOptionsEditCurrent,
    beginCaCertificateEdit,
    isCaCertificateEditCurrent,
    onCaCertificateReadError,
  } = setters;
  let currentUrl = url;
  const getCurrentUrl = () => (getUrl ? getUrl() : currentUrl);

  return (name: string) => (event: any) => {
    if (!event || !event.target) {
      return;
    }

    const { value } = event.target;
    if (name === 'caCertificate') {
      if (!event.target.files?.length) return;

      const file = event.target.files[0];
      const editVersion = beginCaCertificateEdit();
      const reader = new FileReader();
      reader.addEventListener('load', (evt: any) => {
        if (!isCaCertificateEditCurrent(editVersion)) return;
        setCaCertificate({
          name: file.name,
          file: evt?.target?.result,
        });
      });
      const handleReadFailure = (reason: 'error' | 'abort') => {
        if (!isCaCertificateEditCurrent(editVersion)) return;
        onCaCertificateReadError?.(file.name, reason);
      };
      reader.addEventListener('error', () => handleReadFailure('error'));
      reader.addEventListener('abort', () => handleReadFailure('abort'));
      reader.readAsText(file);
    }

    if (name === 'url') {
      currentUrl = value;
      if (value !== '') {
        if (!URLValidator(value)) {
          setUrlError(true);
        } else {
          setUrlError(false);
        }
        setDisableTest(shouldDisablePerformanceTest(value, additionalOptions));
      } else {
        setUrlError(false);
        setDisableTest(shouldDisablePerformanceTest(value, additionalOptions));
      }
    }

    if (name === 'additional_options') {
      // Check if the target event is an input element (typing) or a file input (upload)
      const isFileUpload =
        typeof event.target.getAttribute === 'function'
          ? event.target.getAttribute('type') === 'file'
          : event.target.type === 'file';

      if (isFileUpload) {
        // Handle file upload
        const file = event.target.files?.[0];
        if (file) {
          const editVersion = beginAdditionalOptionsEdit();
          const reader = new FileReader();
          reader.onload = (uploadEvent: any) => {
            if (!isAdditionalOptionsEditCurrent(editVersion)) return;
            try {
              const fileContent = uploadEvent?.target?.result ?? '';
              // Validate JSON (empty file means no options, matching typed input)
              if (fileContent !== '') JSON.parse(fileContent);
              setAdditionalOptions(fileContent);
              setJsonError(false);
              setDisableTest(shouldDisablePerformanceTest(getCurrentUrl(), fileContent));
            } catch {
              setAdditionalOptions(uploadEvent?.target?.result ?? '');
              setJsonError(true);
              setDisableTest(true);
            }
          };
          reader.readAsText(file);
        }
      } else {
        // Handle text input
        beginAdditionalOptionsEdit();
        try {
          // empty text input exception
          if (value !== '') JSON.parse(value);
          setAdditionalOptions(value);
          setJsonError(false);
          setDisableTest(shouldDisablePerformanceTest(getCurrentUrl(), value));
        } catch {
          setAdditionalOptions(value);
          setJsonError(true);
          setDisableTest(true);
        }
      }
    }
    switch (name) {
      case 'profileName':
        setProfileName(value);
        break;
      case 'meshName':
        setMeshName(value);
        break;
      case 'c':
        setC(value);
        break;
      case 'qps':
        setQps(value);
        break;
      case 'headers':
        setHeaders(value);
        break;
      case 'cookies':
        setCookies(value);
        break;
      case 'contentType':
        setContentType(value);
        break;
      case 'reqBody':
        setReqBody(value);
        break;
      case 'loadGenerator':
        setLoadGenerator(value);
        break;
      case 'url':
        setUrl(value);
        break;
      default:
        // Handle any other cases or do nothing if not matched
        break;
    }
  };
};
