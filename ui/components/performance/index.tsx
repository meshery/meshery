import React, { useState, useEffect, useRef } from 'react';
import { ModalBody, ModalFooter, NoSsr, useHasPermission } from '@sistent/sistent';
import LoadTestTimerDialog from '../load-test-timer-dialog';
import fetchControlPlanes from '@/graphql/queries/ControlPlanesQuery';
import { getK8sClusterIdsFromCtxId } from '../../utils/multi-ctx';
import { useNotification } from '../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../lib/event-types';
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
import { normalizeLoadTestPrefs } from '../../lib/load-test-prefs';
import PerformanceForm from './PerformanceForm';
import PerformanceFormActions from './PerformanceFormActions';
import PerformanceTestResults from './PerformanceTestResults';
import { generatePerformanceProfile } from './performance-helpers';
import {
  createPerformanceFormChangeHandler,
  shouldDisablePerformanceTest,
} from './performance-handlers';

// Re-export the helper so external/legacy callers that imported it from the
// entry point keep working after the Phase 5.a split.
export { generatePerformanceProfile } from './performance-helpers';

let eventStream = null;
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
  } = props;
  // Create individual state variables for each property
  const [testNameState, setTestName] = useState(testName);
  const [meshNameState, setMeshName] = useState(meshName);
  const [meshModels, setMeshModels] = useState([]);
  const [urlState, setUrl] = useState(url);
  const [endpointsState, setEndpoints] = useState(props.endpoints);
  const [scheduleState, setSchedule] = useState(props.schedule);
  const [qpsState, setQps] = useState(qps);
  const [cState, setC] = useState(c);
  const [tState, setT] = useState(t);
  const [tValueState, setTValue] = useState(t);
  const [loadGeneratorState, setLoadGenerator] = useState(loadGenerator || 'fortio');
  const [additionalOptionsState, setAdditionalOptions] = useState(
    additional_options || metadata?.additional_options?.[0] || '',
  );
  const [testResult, setTestResult] = useState();
  const hasReceivedResultRef = useRef(false);
  const hasReceivedInBandErrorRef = useRef(false);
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
  const latestUrlRef = useRef(urlState);
  latestUrlRef.current = urlState;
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
      setEndpoints((previousEndpoints) =>
        previousEndpoints?.length ? [nextUrl, ...previousEndpoints.slice(1)] : [nextUrl],
      );
    },
    setCaCertificate,
    setAdditionalOptions,
    setJsonError,
    setDisableTest,
    setUrlError,
    url: urlState,
    getUrl: () => latestUrlRef.current,
    additionalOptions: additionalOptionsState,
  });

  const handleDurationChange = (event, newValue) => {
    setTValue(newValue);
    if (newValue !== null) {
      setTError('');
    }
  };

  const handleInputDurationChange = (event, newValue) => {
    setT(newValue);
  };

  const handleSubmit = () => {
    if (urlState === '') {
      setUrlError(true);
      return;
    }

    let err = false;
    let tNum = 0;
    try {
      tNum = parseInt(tState.substring(0, tState.length - 1));
    } catch {
      err = true;
    }

    if (
      tState === '' ||
      tState === null ||
      !(
        tState.toLowerCase().endsWith('h') ||
        tState.toLowerCase().endsWith('m') ||
        tState.toLowerCase().endsWith('s')
      ) ||
      err ||
      tNum <= 0
    ) {
      setTError('error-autocomplete-value');
      closeModal && closeModal();
      return;
    }

    if (!performanceProfileIDState) {
      submitProfile(({ id }) => submitLoadTest(id));
      closeModal && closeModal();
      return;
    }
    submitLoadTest(performanceProfileIDState);
    closeModal && closeModal();
  };

  const submitProfile = (cb) => {
    const profile = generatePerformanceProfile({
      name: profileNameState,
      loadGenerator: loadGeneratorState,
      additional_options: additionalOptionsState,
      endpoint: urlState,
      endpoints: endpointsState,
      schedule: scheduleState,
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
    setProfileName('');
    setLoadGenerator('');
    setAdditionalOptions('');
    setUrl('');
    setEndpoints([]);
    setSchedule(undefined);
    setMeshName('');
    setC(0);
    setQps(0);
    setT('30s');
    setHeaders('');
    setCookies('');
    setReqBody('');
    setContentType('');
    setTestName('');
    setPerformanceProfileID('');
    setDisableTest(true);
    return;
  };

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
        }
      })
      .catch((err) => {
        console.error(err);
        updateProgress({ showProgress: false });
        notify({
          message: 'Failed to create performance profile',
          event_type: EVENT_TYPES.ERROR,
          details: err.toString(),
        });
      });
  };

  const submitLoadTest = (id) => {
    const computedTestName = generateTestName(testNameState, meshNameState);
    setTestName(computedTestName);

    const t1 = tState.substring(0, tState.length - 1);
    const dur = tState.substring(tState.length - 1, tState.length).toLowerCase();

    const data = {
      name: computedTestName,
      mesh: meshName === '' || meshName === 'None' ? '' : meshNameState, // to prevent None from getting to the DB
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
    setBlockRunTest(true); // to block the button
  };

  function handleSuccess() {
    return (result) => {
      if (typeof result !== 'undefined' && (result?.runnerResults || result?.runner_results)) {
        const isFirstResult = !hasReceivedResultRef.current;
        hasReceivedResultRef.current = true;

        if (isFirstResult) {
          notify({
            message: 'fetched the data.',
            event_type: EVENT_TYPES.SUCCESS,
            dataTestID: 'notify-fetch-data',
          });
          setTestUUID(generateUUID());
          setTestResultsOpen(true);
          setTimerDialogOpen(false);
        }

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
              result: result,
            },
          }),
        );

        dispatch(api.util.invalidateTags([PERFORMANCE_RTK_TAG]));
        setTestResult((previousResult) => {
          if (isFirstResult) {
            return [result];
          }
          return [...(Array.isArray(previousResult) ? previousResult : []), result];
        });
      }
    };
  }
  async function startEventStream(url) {
    closeEventStream();
    hasReceivedResultRef.current = false;
    hasReceivedInBandErrorRef.current = false;
    // Clear the previous run's results so an all-error rerun cannot show them as its own.
    setTestResult(undefined);
    eventStream = new EventSource(url);
    eventStream.onmessage = handleEvents();
    // A multi-context run sends one success (or error) per context, so
    // neither closes the stream: results accumulate in handleSuccess and
    // Run stays blocked until finalizeEventStream on stream end.
    // EventSource cannot tell the server's normal close from a disconnect,
    // so after any result or in-band error, onerror finalizes silently
    // instead of showing the disconnect hint.
    eventStream.onerror = (event) => {
      if (hasReceivedResultRef.current || hasReceivedInBandErrorRef.current) {
        finalizeEventStream();
      } else {
        handleError(
          'Connection to the server got disconnected. Load test might be running in the background. Please check the results page in a few.',
        )(event);
      }
    };
    notify({
      message: 'Load test has been submitted',
      event_type: EVENT_TYPES.SUCCESS,
    });
  }

  function handleEvents() {
    let track = 0;
    return (e) => {
      const data = JSON.parse(e.data);

      switch (data.status) {
        case 'info':
          notify({ message: data.message, event_type: EVENT_TYPES.INFO });
          if (track === 0) {
            setTimerDialogOpen(true);
            // setResult({});
            track++;
          }
          break;
        case 'error':
          hasReceivedInBandErrorRef.current = true;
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
          handleSuccess()(data.result);
          break;
      }
    };
  }

  function closeEventStream() {
    if (eventStream && eventStream.close) {
      eventStream.close();
      eventStream = null;
    }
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
    setBlockRunTest(false);
    setTimerDialogOpen(false);
  }

  function handleError(msg) {
    return (error) => {
      finalizeEventStream();
      let finalMsg = msg;
      if (typeof error === 'string') {
        finalMsg = `${msg}: ${error}`;
      }
      notify({
        message: finalMsg,
        event_type: EVENT_TYPES.ERROR,
        details: error.toString(),
      });
    };
  }

  const handleCertificateUpload = (event) => {
    const file = event.target.files[0];

    if (file) {
      const newMetadata = {
        ...metadataState,
        ca_certificate: {
          ...metadataState?.ca_certificate,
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
                  countDownComplete={handleTimerDialogClose}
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
