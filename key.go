package opendisplay

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cr2007/go-opendisplay/internal/safefile"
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
		return fmt.Errorf("cannot read the key folder: %w", safefile.Bare(err))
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
	b, err := safefile.Read(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the key file: %w", safefile.Bare(err))
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != 16 {
		return nil, errors.New("the key file must hold 32 hex characters")
	}
	return key, nil
}

// SaveKey writes a 16-byte key as 32 hex characters, mode 0600. After a stop or
// a power loss the file holds the old key or the new key, never a part. Errors
// do not name the file.
func SaveKey(path string, key []byte) error {
	// Step 1: check the key and make the directory
	if len(key) != 16 {
		return fmt.Errorf("a key must be 16 bytes, got %d", len(key))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("cannot make the key directory: %w", safefile.Bare(err))
	}
	// Step 2: write the file
	if err := safefile.Write(path, []byte(hex.EncodeToString(key)+"\n")); err != nil {
		return fmt.Errorf("cannot write the key file: %w", safefile.Bare(err))
	}
	return nil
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
