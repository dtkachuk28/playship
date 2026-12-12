package cli

import (
	"crypto/rand"
	"os"
)

// A privateFile is visible at its destination only after a successful
// close and rename. A symlink at the destination is replaced, never
// followed. Always defer discard immediately after creation.
type privateFile struct {
	*os.File
	root *os.Root
	tmp  string
}

func newPrivateFile(root *os.Root) (*privateFile, error) {
	tmp := ".playship-" + rand.Text() + ".tmp"
	f, err := root.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	return &privateFile{File: f, root: root, tmp: tmp}, nil
}

func (f *privateFile) discard() {
	if f.tmp != "" {
		_ = f.Close()
		_ = f.root.Remove(f.tmp)
	}
}

func (f *privateFile) install(name string) error {
	if err := f.Close(); err != nil {
		return err
	}
	if err := f.root.Rename(f.tmp, name); err != nil {
		return err
	}
	f.tmp = ""
	return nil
}

func writePrivateFile(root *os.Root, name string, data []byte) error {
	f, err := newPrivateFile(root)
	if err != nil {
		return err
	}
	defer f.discard()
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.install(name)
}
