//go:build production

package auth

// testStubBuildAllowed unconditionally disables the CI OAuth test stub in
// production-tagged binaries (-tags production) regardless of runtime env vars.
const testStubBuildAllowed = false
