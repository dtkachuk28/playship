//go:build !darwin && !linux && !windows

package keychain

// System returns a store that fails with ErrUnsupported: this platform has
// no credential store playship knows how to use.
func System() Store { return unsupported{} }
