//go:build !production

package auth

// testStubBuildAllowed permits the strictly non-production CI OAuth stub to be
// enabled in development and test builds when APP_ENV != production and
// ENABLE_TEST_OAUTH_STUB=true with a valid shared secret.
const testStubBuildAllowed = true
