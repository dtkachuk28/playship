package metadata

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// CheckPullTargets checks the whole selection before any listing is written.
// An os.Root confines writes to dir, but a link inside it could still
// redirect a selected language's files to another language.
func CheckPullTargets(dir string, languages []string, images bool) error {
	want := make(map[string]string, len(languages))
	for _, lang := range languages {
		if err := CheckLanguage(lang); err != nil {
			return err
		}
		want[strings.ToLower(lang)] = lang
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // The writer will create the missing directory.
	}
	if err != nil {
		return err
	}
	defer root.Close()
	// On case-insensitive filesystems, writing en-US can overwrite en-us.
	// A subsequent diff or push selects by the actual directory spelling.
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if lang, ok := want[strings.ToLower(entry.Name())]; ok && lang != entry.Name() {
			return fmt.Errorf("local path %s conflicts with language %s, use the exact capitalization shown by Play", filepath.Join(dir, entry.Name()), lang)
		}
	}
	for _, lang := range languages {
		if err := checkPullDir(root, lang); err != nil {
			return err
		}
		for file := range ListingFiles {
			if _, err := pullFile(root, filepath.Join(lang, file)); err != nil {
				return err
			}
		}
		if images {
			base := filepath.Join(lang, "images")
			if err := checkPullDir(root, base); err != nil {
				return err
			}
			for _, kind := range ImageTypes() {
				if _, err := pullImageFiles(root, base, kind); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func checkPullDir(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected a directory at %s, refusing to follow links or replace files", filepath.Join(root.Name(), name))
	}
	return nil
}

// pullFile returns nil for an absent file. Never replace a link, device,
// directory or read-only draft, even when its parent directory is writable.
func pullFile(root *os.Root, name string) (fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o222 == 0 {
		return nil, fmt.Errorf("expected a writable regular file at %s", filepath.Join(root.Name(), name))
	}
	// A writable directory can allow replacing a file the caller cannot
	// write. Ask the OS to check access without truncating the draft.
	f, err := root.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return info, nil
}

// Collect and check the whole group before removing even one stale image.
func pullImageFiles(root *os.Root, base, kind string) ([]string, error) {
	var candidates, files []string
	if isSingleImageType(kind) {
		for ext := range ImageContentTypes {
			candidates = append(candidates, filepath.Join(base, kind+ext))
		}
	} else {
		target := filepath.Join(base, kind)
		if err := checkPullDir(root, target); err != nil {
			return nil, err
		}
		entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(target))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, entry := range entries {
			if isImageFile(entry.Name()) {
				candidates = append(candidates, filepath.Join(target, entry.Name()))
			}
		}
	}
	for _, name := range candidates {
		info, err := pullFile(root, name)
		if err != nil {
			return nil, err
		}
		if info != nil {
			files = append(files, name)
		}
	}
	return files, nil
}

// Replace the directory entry after a complete write. Truncating the file
// in place would also change any hard-linked draft in a different language.
func writeListingText(root *os.Root, name, text string) error {
	info, err := pullFile(root, name)
	if err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if info != nil {
		mode = info.Mode().Perm()
	}
	tmp := filepath.Join(filepath.Dir(name), ".playship-"+rand.Text()+".tmp")
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text + "\n")
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		_ = root.Remove(tmp)
	}
	return err
}
