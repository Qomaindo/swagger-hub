// Drops the test_e2e_ schemas the run created. On Windows Playwright kills the server instead
// of stopping it, so the server cannot clean up after itself.
const { execFileSync } = require('child_process');

module.exports = async () => {
  try {
    execFileSync('go', ['run', './cmd/e2eserver', '-cleanup'], { stdio: 'inherit' });
  } catch (err) {
    console.warn('e2e teardown: could not drop the test schemas:', err.message);
  }
};
