package opendisplay

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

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

// LoadKey reads a 16-byte key stored as 32 hex characters. An empty path
// means KeyPath(mac), and a missing default file means no key (nil, nil). A
// missing explicit path is an error. Errors do not name the file, because the
// default path holds the device MAC.
func LoadKey(path, mac string) ([]byte, error) {
	explicit := path != ""
	if !explicit {
		if path = KeyPath(mac); path == "" {
			return nil, nil
		}
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return nil, nil
	}
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, fmt.Errorf("cannot read the key file: %w", err)
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != 16 {
		return nil, errors.New("the key file must hold 32 hex characters")
	}
	return key, nil
}
