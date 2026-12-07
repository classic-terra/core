//go:build !recoverylock_test

package recoverylock

// testConfigOverride never overrides the embedded configuration in a build
// without the recoverylock_test tag.
func testConfigOverride() (listed, paramsJSON []byte, ok bool) {
	return nil, nil, false
}
