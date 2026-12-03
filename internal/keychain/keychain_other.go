//go:build !darwin

package keychain

// System returns a store that fails with ErrUnsupported: only the macOS
// Keychain is supported so far.
func System() Store { return unsupported{} }
