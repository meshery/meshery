import React, { useState, useEffect, useRef } from 'react';
import { ModalBody, ModalFooter, NoSsr, useHasPermission } from '@sistent/sistent';
import LoadTestTimerDialog from '../load-test-timer-dialog';
import fetchControlPlanes from '@/graphql/queries/ControlPlanesQuery';
import { getK8sClusterIdsFromCtxId } from '../../utils/multi-ctx';
import { useNotification } from '../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../lib/event-types';
import { formatApiErrorWithContext } from '@/utils/helpers/meshkitError';
import { buildPerformanceRunUrl, generateTestName, generateUUID } from './helper';

import { Keys } from '@meshery/schemas/permissions';
import DefaultError from '@/components/general/error-404/index';
import { api } from '../../rtk-query';
import { useGetUserPrefWithContextQuery } from '@/rtk-query/user';
import { useSavePerformanceProfileMutation } from '@/rtk-query/performance-profile';
import { CenterTimer } from './style';
import { getMeshModels } from '@/api/meshmodel';
import { useDispatch, useSelector } from 'react-redux';
import { updateProgress } from '@/store/slices/mesheryUi';
import { updateLoadTest } from '@/store/slices/prefTest';
import { isRunnableLoadTestDuration, normalizeLoadTestPrefs } from '../../lib/load-test-prefs';
import PerformanceForm from './PerformanceForm';
import PerformanceFormActions from './PerformanceFormActions';
import PerformanceTestResults from './PerformanceTestResults';
import type { TimedRun } from './RunTimerModal';
import { generatePerformanceProfile } from './performance-helpers';
import {
  createPerformanceFormChangeHandler,
  shouldDisablePerformanceTest,
} from './performance-handlers';

// Re-export the helper so external/legacy callers that imported it from the
// entry point keep working after the Phase 5.a split.
export { generatePerformanceProfile } from './performance-helpers';

const PERFORMANCE_RTK_TAG = 'Performance_Profile_performance';

/**
 * MesheryPerformanceComponent_ renders the performance test configuration wizard and runner.
 * Gated on `Keys.PerformanceManagementViewPerformanceProfiles`. Skips queries when denied.
 */
const MesheryPerformanceComponent_ = (props) => {
  const hasPermission = useHasPermission(Keys.PerformanceManagementViewPerformanceProfiles);
  const {
    testName = '',
    meshName = '',
    url = '',
    qps = '0',
    c = '0',
    t = '30s',
    performanceProfileID,
    profileName,
    loadGenerator,
    additional_options,
    headers,
    cookies,
    reqBody,
    contentType,
    metadata,
    closeModal,
    onRunStart,
    onRunEnd,
    onRunComplete,
  } = props;
  // Create individual state variables for each property
  const [testNameState, setTestName] = useState(testName);
  const [meshNameState, setMeshName] = useState(meshName);
  const [meshModels, setMeshModels] = useState([]);
  const [urlState, setUrl] = useState(url);
  const [qpsState, setQps] = useState(qps);
  const [cState, setC] = useState(c);
  const [tState, setT] = useState(t);
  const [tValueState, setTValue] = useState(t);
  const [loadGeneratorState, setLoadGenerator] = useState(loadGenerator || 'fortio');
  const [additionalOptionsState, setAdditionalOptions] = useState(
    additional_options || metadata?.additional_options?.[0] || '',
  );
  const [testResult, setTestResult] = useState<any[] | undefined>();
  const [testResultsOpen, setTestResultsOpen] = useState(false);
  const { selectedK8sContexts, k8sConfig } = useSelector((state) => state.ui);
  const [headersState, setHeaders] = useState(headers || '');
  const [cookiesState, setCookies] = useState(cookies || '');
  const [reqBodyState, setReqBody] = useState(reqBody || '');
  const [contentTypeState, setContentType] = useState(contentType || '');
  const [caCertificateState, setCaCertificate] = useState(metadata?.ca_certificate || {});
  const [profileNameState, setProfileName] = useState(profileName || '');
  const [performanceProfileIDState, setPerformanceProfileID] = useState(performanceProfileID || '');
  const [timerDialogOpenState, setTimerDialogOpen] = useState(false);
  const [blockRunTestState, setBlockRunTest] = useState(false);
  const [urlErrorState, setUrlError] = useState(false);
  const [tErrorState, setTError] = useState('');
  const [jsonErrorState, setJsonError] = useState(false);
  const [disableTestState, setDisableTest] = useState(
    shouldDisablePerformanceTest(urlState, additionalOptionsState),
  );
  const eventStreamRef = useRef<EventSource | null>(null);
  const runActiveRef = useRef(false);
  const runRef = useRef<TimedRun | null>(null);
  const runResultsRef = useRef<any[]>([]);
  const latestUrlRef = useRef(urlState);
  latestUrlRef.current = urlState;
  const additionalOptionsEditVersionRef = useRef(0);
  const caCertificateEditVersionRef = useRef(0);
  const [testUUIDState, setTestUUID] = useState(generateUUID());
  const [selectedMeshState, setSelectedMesh] = useState('');
  const [metadataState, setMetadata] = useState({
    ...metadata,
    ca_certificate: metadata?.ca_certificate || {},
  });
  const { notify } = useNotification();
  const dispatch = useDispatch();
  const { data: userData, isSuccess: isUserDataFetched } = useGetUserPrefWithContextQuery(
    selectedK8sContexts,
    {
      skip: !hasPermission,
    },
  );

  const [savePerformanceProfile] = useSavePerformanceProfileMutation();

  useEffect(() => {
    if (!hasPermission) return;
    /**
     * Fetches available mesh models to populate test form selections.
     */
    const fetchMeshModels = async () => {
      const { models } = await getMeshModels();
      const modelNames = models.map((model) => model.displayName);
      setMeshModels(modelNames);
    };
    fetchMeshModels();
  }, [hasPermission]);

  const handleChange = createPerformanceFormChangeHandler({
    setProfileName,
    setMeshName,
    setC,
    setQps,
    setHeaders,
    setCookies,
    setContentType,
    setReqBody,
    setLoadGenerator,
    setUrl: (nextUrl) => {
      latestUrlRef.current = nextUrl;
      setUrl(nextUrl);
    },
    setCaCertificate,
    setAdditionalOptions,
    setJsonError,
    setDisableTest,
    setUrlError,
    url: urlState,
    getUrl: () => latestUrlRef.current,
    additionalOptions: additionalOptionsState,
    beginAdditionalOptionsEdit: () => {
      additionalOptionsEditVersionRef.current += 1;
      return additionalOptionsEditVersionRef.current;
    },
    isAdditionalOptionsEditCurrent: (version) =>
      additionalOptionsEditVersionRef.current === version,
    beginCaCertificateEdit: () => {
      caCertificateEditVersionRef.current += 1;
      return caCertificateEditVersionRef.current;
    },
    isCaCertificateEditCurrent: (version) => caCertificateEditVersionRef.current === version,
    onCaCertificateReadError: (fileName, reason) => {
      setCaCertificate({});
      setMetadata((prev) => ({
        ...prev,
        ca_certificate: {},
      }));
      notify({
        message:
          reason === 'abort'
            ? `Reading CA certificate ${fileName} was aborted`
            : `Failed to read CA certificate ${fileName}`,
        event_type: EVENT_TYPES.ERROR,
      });
    },
  });

  const handleDurationChange = (event, newValue) => {
    setTValue(newValue);
    if (newValue !== null) {
      setTError('');
    }
  };

  const handleInputDurationChange = (event, newValue) => {
    setT(newValue);
    setTError('');
  };

  const handleSubmit = () => {
    if (urlState === '') {
      setUrlError(true);
      return;
    }

    // Keep the form open, as for a missing URL, so the duration error stays visible.
    if (!isRunnableLoadTestDuration(tState)) {
      setTError('error-autocomplete-value');
      return;
    }

    beginRun();
    if (!performanceProfileIDState) {
      submitProfile(({ id }) => submitLoadTest(id));
      closeModal && closeModal();
      return;
    }
    submitLoadTest(performanceProfileIDState);
    closeModal && closeModal();
  };

  const submitProfile = (cb) => {
    // Save Profile comes here without handleSubmit, and a profile saved with a
    // duration the run endpoint cannot parse fails on every later run.
    if (!isRunnableLoadTestDuration(tState)) {
      setTError('error-autocomplete-value');
      return;
    }
    const profile = generatePerformanceProfile({
      name: profileNameState,
      loadGenerator: loadGeneratorState,
      additional_options: additionalOptionsState,
      endpoint: urlState,
      serviceMesh: meshNameState,
      concurrentRequest: +cState || 1,
      qps: +qpsState || 0,
      duration: tState,
      requestHeaders: headersState,
      requestCookies: cookiesState,
      requestBody: reqBodyState,
      contentType: contentTypeState,
      caCertificate: caCertificateState,
      testName: testNameState,
      id: performanceProfileIDState,
    });

    handleProfileUpload(profile, true, cb);
  };

  const handleAbort = () => {
    additionalOptionsEditVersionRef.current += 1;
    caCertificateEditVersionRef.current += 1;
    setTError('');
    setUrlError(false);
    setJsonError(false);
    setProfileName('');
    setLoadGenerator('fortio');
    setAdditionalOptions('');
    setUrl('');
    setMeshName('');
    setC(0);
    setQps(0);
    setT('30s');
    setHeaders('');
    setCookies('');
    setReqBody('');
    setContentType('');
    setCaCertificate({});
    setMetadata((prev) => ({
      ...prev,
      ca_certificate: {},
    }));
    setTestName('');
    setPerformanceProfileID('');
    setDisableTest(true);
    return;
  };

  // Only Run Test passes cb, so a failed save with cb also ends the run.
  const handleProfileUpload = (body, generateNotif, cb) => {
    if (generateNotif) updateProgress({ showProgress: true });
    savePerformanceProfile({ body: body })
      .unwrap()
      .then((result) => {
        if (result) {
          updateProgress({ showProgress: false });
          setPerformanceProfileID(result.id);
          if (cb) cb(result);
          if (generateNotif) {
            notify({
              message: `Performance profile ${result.name} has been created`,
              event_type: EVENT_TYPES.SUCCESS,
            });
          }
        } else if (cb) {
          endRun();
        }
      })
      .catch((err) => {
        console.error(err);
        updateProgress({ showProgress: false });
        notify({
          message: formatApiErrorWithContext(err, 'Failed to create performance profile'),
          event_type: EVENT_TYPES.ERROR,
        });
        if (cb) endRun();
      });
  };

  const submitLoadTest = (id) => {
    const computedTestName = generateTestName(testNameState, meshNameState);
    setTestName(computedTestName);

    const t1 = tState.substring(0, tState.length - 1);
    const dur = tState.substring(tState.length - 1, tState.length).toLowerCase();

    const data = {
      name: computedTestName,
      mesh: !meshNameState || meshNameState === 'None' ? '' : meshNameState, // to prevent None from getting to the DB
      url: urlState,
      qps: qpsState,
      c: cState,
      t: t1,
      dur,
      uuid: testUUIDState,
      loadGenerator: loadGeneratorState,
      additional_options: additionalOptionsState,
      headers: headersState,
      cookies: cookiesState,
      reqBody: reqBodyState,
      contentType: contentTypeState,
    };
    const params = Object.keys(data)
      .map((key) => `${encodeURIComponent(key)}=${encodeURIComponent(data[key])}`)
      .join('&');

    const runURL = buildPerformanceRunUrl(id, selectedK8sContexts, params);
    startEventStream(runURL);
  };

  // Runs on click, before an unsaved profile is saved, so the wait has a timer too.
  function beginRun() {
    setBlockRunTest(true); // to block the button
    setTimerDialogOpen(true);
    // A host that unmounts us on submit has to show the timer itself.
    runRef.current = { id: generateUUID(), duration: tState };
    onRunStart?.(runRef.current);
  }

  function endRun() {
    setBlockRunTest(false);
    setTimerDialogOpen(false);
    onRunEnd?.(runRef.current);
  }

  function handleSuccess(result) {
    if (!runActiveRef.current || !(result?.runnerResults || result?.runner_results)) {
      return;
    }

    // Announce the run once, not once per context.
    if (runResultsRef.current.length === 0) {
      notify({
        message: 'fetched the data.',
        event_type: EVENT_TYPES.SUCCESS,
        dataTestID: 'notify-fetch-data',
      });
      setTestUUID(generateUUID());
    }
    const results = [...runResultsRef.current, result];
    runResultsRef.current = results;
    setTestResult(results);
    dispatch(
      updateLoadTest({
        loadTest: {
          testName: testNameState,
          meshName: meshNameState,
          url: urlState,
          qps: qpsState,
          c: cState,
          t: tState,
          loadGenerator: loadGeneratorState,
          result,
        },
      }),
    );
    dispatch(api.util.invalidateTags([PERFORMANCE_RTK_TAG]));
  }

  function startEventStream(url) {
    closeEventStream();
    runResultsRef.current = [];
    runActiveRef.current = true;
    // Clear the previous run's results so an all-error rerun cannot show them as its own.
    setTestResult(undefined);
    setTestResultsOpen(false);
    // Deliberately not tied to this component's lifetime: the wizard unmounts us
    // right after submit, and the run must report until `complete` or an error.
    try {
      const stream = new EventSource(url);
      eventStreamRef.current = stream;
      stream.onmessage = handleEvents();
      stream.onerror = handleTransportError;
    } catch (error) {
      handleTransportError(error);
      return;
    }
    notify({
      message: 'Load test has been submitted',
      event_type: EVENT_TYPES.SUCCESS,
    });
  }

  function handleEvents() {
    return (e) => {
      if (!runActiveRef.current) return;
      let data;
      try {
        data = JSON.parse(e.data);
      } catch (err) {
        handleTransportError(err);
        return;
      }
      if (!data || typeof data !== 'object') {
        return;
      }

      switch (data.status) {
        case 'info':
          notify({ message: data.message, event_type: EVENT_TYPES.INFO });
          break;
        case 'error':
          // A target can fail while other targets or contexts are still running.
          notify({
            message:
              typeof data.message === 'string' && data.message.length > 0
                ? `Load test did not run with msg: ${data.message}`
                : 'Load test did not run with msg',
            event_type: EVENT_TYPES.ERROR,
            details: data.message?.toString(),
          });
          break;
        case 'success':
          handleSuccess(data.result);
          break;
        case 'complete':
          finishLoadTest();
          break;
      }
    };
  }

  function closeEventStream() {
    const stream = eventStreamRef.current;
    eventStreamRef.current = null;
    stream?.close();
  }

  function finishLoadTest() {
    if (!runActiveRef.current) return;
    runActiveRef.current = false;
    finalizeEventStream();
    if (runResultsRef.current.length === 0) return;
    // A host that unmounts us on submit has to show the results itself.
    if (onRunComplete) onRunComplete(runResultsRef.current);
    else setTestResultsOpen(true);
  }

  function handleTransportError(error) {
    if (!runActiveRef.current) return;
    runActiveRef.current = false;
    finalizeEventStream();
    const details = typeof error === 'string' ? error : error?.message;
    notify({
      message:
        'Connection to the server got disconnected. Load test might be running in the background. Please check the results page in a few.',
      event_type: EVENT_TYPES.ERROR,
      details,
    });
  }
  useEffect(() => {
    if (!hasPermission) return;
    getLoadTestPrefs();
    if (props.runTestOnMount) handleSubmit();
  }, [userData, isUserDataFetched, hasPermission]);

  useEffect(() => {
    if (!hasPermission) return;
    const subscription = scanForMeshes();
    return () => {
      subscription?.unsubscribe?.();
    };
  }, [hasPermission, k8sConfig, selectedK8sContexts]);

  const getLoadTestPrefs = () => {
    if (!isUserDataFetched || !userData) return;
    if (props.performanceProfileID) return;

    const loadTestPrefs = normalizeLoadTestPrefs(userData.loadTestPrefs);

    setQps(loadTestPrefs.qps);
    setC(loadTestPrefs.c);
    setT(loadTestPrefs.t);
    setLoadGenerator(loadTestPrefs.gen);
  };

  const getK8sClusterIds = () => {
    return getK8sClusterIdsFromCtxId(selectedK8sContexts, k8sConfig);
  };

  const scanForMeshes = () => {
    if (!Array.isArray(k8sConfig) || k8sConfig.length === 0) {
      return;
    }
    const k8sClusterIDs = getK8sClusterIds();
    if (k8sClusterIDs.length === 0) {
      return;
    }
    /**
     * ALL_MESH indicates that we are interested in control plane
     * component of all of the service meshes supported by meshsync v2
     */

    const ALL_MESH = {
      type: 'ALL_MESH',
      k8sClusterIDs,
    };

    return fetchControlPlanes(ALL_MESH).subscribe({
      next: (res) => {
        let result = res?.controlPlanesState;
        if (typeof result !== 'undefined' && Object.keys(result).length > 0) {
          result.forEach((mesh) => {
            setSelectedMesh(mesh?.name);
          });
        }
      },
      error: (err) => console.error(err),
    });
  };

  function finalizeEventStream() {
    closeEventStream();
    endRun();
  }

  const handleCertificateUpload = (event) => {
    const file = event.target.files[0];

    if (file) {
      const newMetadata = {
        ...metadataState,
        ca_certificate: {
          name: file.name,
        },
      };

      setMetadata(newMetadata);
      setCaCertificate(newMetadata.ca_certificate);
    }
  };

  const handleTimerDialogClose = () => {
    setTimerDialogOpen(false);
  };
  let chartStyle = {};
  if (timerDialogOpenState) {
    chartStyle = { opacity: 0.3 };
  }

  if (testResultsOpen) {
    return (
      <PerformanceTestResults
        testResult={testResult}
        chartStyle={chartStyle}
        onBack={() => setTestResultsOpen(false)}
      />
    );
  }

  return (
    <NoSsr>
      {hasPermission ? (
        <>
          <React.Fragment>
            <ModalBody>
              <PerformanceForm
                profileName={profileNameState}
                meshName={meshNameState}
                selectedMesh={selectedMeshState}
                meshModels={meshModels}
                url={urlState}
                urlError={urlErrorState}
                c={cState}
                qps={qpsState}
                t={tState}
                tValue={tValueState}
                tError={tErrorState}
                headers={headersState}
                cookies={cookiesState}
                contentType={contentTypeState}
                reqBody={reqBodyState}
                additionalOptions={additionalOptionsState}
                jsonError={jsonErrorState}
                caCertificate={caCertificateState}
                metadata={metadataState}
                loadGenerator={loadGeneratorState}
                handleChange={handleChange}
                handleDurationChange={handleDurationChange}
                handleInputDurationChange={handleInputDurationChange}
                handleCertificateUpload={handleCertificateUpload}
              />
            </ModalBody>
            <ModalFooter variant="filled">
              <React.Fragment>
                <PerformanceFormActions
                  disableTest={disableTestState}
                  blockRunTest={blockRunTestState}
                  hasTestResult={!!testResult}
                  onAbort={handleAbort}
                  onShowResults={() => setTestResultsOpen(true)}
                  onSaveProfile={() => submitProfile()}
                  onRunTest={handleSubmit}
                />
              </React.Fragment>
            </ModalFooter>

            {timerDialogOpenState ? (
              <CenterTimer>
                <LoadTestTimerDialog
                  open={timerDialogOpenState}
                  t={tState}
                  onClose={handleTimerDialogClose}
                />
              </CenterTimer>
            ) : null}
          </React.Fragment>
        </>
      ) : (
        <DefaultError permissionKey={Keys.PerformanceManagementViewPerformanceProfiles} />
      )}
    </NoSsr>
  );
};

export const MesheryPerformanceComponentWithStyles = MesheryPerformanceComponent_;

export const MesheryPerformanceComponent = (props) => {
  return <MesheryPerformanceComponentWithStyles {...props} />;
};

export default MesheryPerformanceComponent;
