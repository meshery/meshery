// Starts the pre-React loading screen. External (not inline) so the
// Content-Security-Policy can keep script-src free of 'unsafe-inline'.
// Must be loaded synchronously, after /loadingMessages.js and before hydration.
(function () {
  try {
    if (window.Loader && window.Loader.initializePreReactLoader) {
      window.Loader.initializePreReactLoader();
    }
  } catch (e) {
    console.log('Failed to initialize pre-react loader', e);
  }
})();
