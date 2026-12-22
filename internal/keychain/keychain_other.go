//go:build !darwin && !linux && !windows

package keychain

// System returns a store that fails with ErrUnsupported: this platform has
// no credential store playship knows how to use.
func System() Store { return unsupported{} }

type unsupported struct{}

func (unsupported) Set(string, []byte) error   { return ErrUnsupported }
func (unsupported) Get(string) ([]byte, error) { return nil, ErrUnsupported }
func (unsupported) Delete(string) error        { return ErrUnsupported }
