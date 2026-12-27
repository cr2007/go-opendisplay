package opendisplay

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

var errNoHome = errors.New("the home directory is unknown, so the key files cannot be read; set HOME or name a key file")

// KeyPath is the default key file of a device:
// ~/.config/go-opendisplay/keys/<MAC without colons>.key. It is "" when the
// home directory is unknown.
func KeyPath(mac string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "go-opendisplay", "keys", strings.ToUpper(strings.ReplaceAll(mac, ":", ""))+".key")
}

// CheckNamed refuses a display that a name target or an empty target found when
// it has no key file ([KeyPath]) but the key folder holds keys of other
// displays: it can be a spoof. An address target or a display with a key passes.
func CheckNamed(target, mac string) error {
	if strings.EqualFold(target, mac) {
		return nil
	}
	path := KeyPath(mac)
	if path == "" {
		return errNoHome
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot read the key folder: %w", bareErr(err))
	}
	if !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return strings.HasSuffix(e.Name(), ".key") }) {
		return nil
	}
	found := fmt.Sprintf("%q found %s", target, mac)
	if target == "" {
		found = "the only display in range is " + mac
	}
	return fmt.Errorf("%s, which has no key file, but other displays have one; target %s by address to use it without a key", found, mac)
}

// LoadKey reads a 16-byte key stored as 32 hex characters. An empty path
// means KeyPath(mac), and a missing default file means no key (nil, nil). A
// missing explicit path or an unknown home directory is an error. Errors do not name the file, because the
// default path holds the device MAC.
func LoadKey(path, mac string) ([]byte, error) {
	explicit := path != ""
	if !explicit {
		if path = KeyPath(mac); path == "" {
			return nil, errNoHome
		}
	}
	var b []byte
	err := untilFree(fileHeld, func() (err error) {
		b, err = os.ReadFile(path)
		return err
	})
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the key file: %w", bareErr(err))
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != 16 {
		return nil, errors.New("the key file must hold 32 hex characters")
	}
	return key, nil
}

// SaveKey writes a 16-byte key as 32 hex characters, mode 0600. It writes a
// temporary file and renames it, so the file holds the old key or the new
// key, never a part. Errors do not name the file.
func SaveKey(path string, key []byte) error {
	// Step 1: check the key and make the directory
	if len(key) != 16 {
		return fmt.Errorf("a key must be 16 bytes, got %d", len(key))
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("cannot make the key directory: %w", bareErr(err))
	}
	// Step 2: write and sync a temporary file
	f, err := os.CreateTemp(dir, ".key-*")
	if err != nil {
		return fmt.Errorf("cannot write the key file: %w", bareErr(err))
	}
	_, err = f.WriteString(hex.EncodeToString(key) + "\n")
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	// Step 3: replace the old file
	if err == nil {
		err = untilFree(fileHeld, func() error { return os.Rename(f.Name(), path) })
	}
	if err == nil && runtime.GOOS != "windows" {
		err = syncDir(dir)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return fmt.Errorf("cannot write the key file: %w", bareErr(err))
	}
	return nil
}

// untilFree calls f again while it fails with an error that held reports, for
// about 2 s. It gives the last error of f.
func untilFree(held func(error) bool, f func() error) error {
	err := f()
	for wait, start := time.Millisecond, time.Now(); err != nil && held(err) && time.Since(start) < 2*time.Second; wait *= 2 {
		time.Sleep(wait)
		err = f()
	}
	return err
}

// syncDir writes the entries of dir to disk, so that a rename in it stays
// after a power loss.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

// bareErr removes the path from an [os.PathError] or [os.LinkError], so that
// an error does not name the key file.
func bareErr(err error) error {
	if pe, ok := errors.AsType[*os.PathError](err); ok {
		return pe.Err
	}
	if le, ok := errors.AsType[*os.LinkError](err); ok {
		return le.Err
	}
	return err
}

// OpenKeyFile loads the key of mac from path ("" means KeyPath(mac)) and
// opens t with it, as Open does. When the display refuses the key and
// path+".new" holds the key of a rotation, it opens t with that key and
// moves it into path with PromoteKey; promoted is then true.
func OpenKeyFile(t Transport, path, mac string) (d *Device, promoted bool, err error) {
	key, err := LoadKey(path, mac)
	if err != nil {
		return nil, false, err
	}
	if path == "" {
		path = KeyPath(mac)
	}
	d, err = Open(t, key)
	se, ok := errors.AsType[*Sec2Error](err)
	if !ok || se.Code != 0x07 {
		return d, false, err
	}
	staged, lerr := LoadKey(path+".new", "")
	if lerr != nil {
		return nil, false, err
	}
	d, lerr = Open(t, staged)
	if errors.Is(lerr, ErrUnclaimed) {
		return nil, false, err
	}
	if lerr != nil {
		return nil, false, errors.Join(err, lerr)
	}
	return d, true, PromoteKey(path)
}

// PromoteKey makes the staged key path+".new" the key file and keeps the old
// key as path+".old". It writes both with SaveKey, so path always holds a whole
// key, and it refuses a staged file that holds no key.
func PromoteKey(path string) error {
	staged, err := LoadKey(path+".new", "")
	if err != nil {
		return errors.New("the staged key file holds no key")
	}
	old, err := LoadKey(path, "")
	switch {
	case err == nil:
		if SaveKey(path+".old", old) != nil {
			return errors.New("cannot keep the old key file")
		}
	case !errors.Is(err, os.ErrNotExist):
		return errors.New("cannot read the old key file")
	}
	if SaveKey(path, staged) != nil {
		return errors.New("cannot move the new key into the key file")
	}
	_ = os.Remove(path + ".new")
	return nil
}
