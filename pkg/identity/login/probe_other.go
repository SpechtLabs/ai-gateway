//go:build !linux

package login

// keychainMissing says whether this machine has no keychain. macOS and
// Windows always have one.
func keychainMissing() bool {
	return false
}
