// Google Tag Manager bootstrap.
//
// Kept as an external, same-origin file (rather than an inline <script> in
// pages/_document.tsx) so the Content-Security-Policy served by Meshery Server
// can restrict script-src to 'self' without 'unsafe-inline'.
(function (w, d, s, l, i) {
  w[l] = w[l] || [];
  w[l].push({ 'gtm.start': new Date().getTime(), event: 'gtm' });
  var f = d.getElementsByTagName(s)[0],
    j = d.createElement(s),
    dl = l != 'dataLayer' ? '&l=' + l : '';
  j.async = true;
  j.src = 'https://www.googletagmanager.com/gtm.js?id=' + i + dl;
  f.parentNode.insertBefore(j, f);

  // Honour the user's usage-statistics preference.
  fetch('/api/user/prefs', { credentials: 'include' })
    .then(function (res) {
      return res.json();
    })
    .then(function (res) {
      if (res && res.anonymousUsageStats === false) {
        // User opted out of tracking, disable GTM
        w[l] = []; // Clear the dataLayer array
        w['ga-disable-' + i] = true; // Disable Google Analytics tracking
      }
    })
    .catch(function (err) {
      console.error('error while fetching user prefs for googletagmanager', err);
    });
})(window, document, 'script', 'dataLayer', 'GTM-TFLZDSQ');
