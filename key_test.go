package opendisplay

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// tempHome makes a new folder the home folder of os.UserHomeDir on all systems.
func tempHome(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func TestLoadKey(t *testing.T) {
	home := tempHome(t)
	const mac = "aa:bb:cc:dd:ee:ff"
	if k, err := LoadKey("", mac); k != nil || err != nil {
		t.Fatalf("missing default file: key %x, err %v; want no key", k, err)
	}
	missing := filepath.Join(home, "missing.key")
	if _, err := LoadKey(missing, mac); err == nil || strings.Contains(err.Error(), missing) {
		t.Fatalf("missing explicit file: err %v; want an error without the path", err)
	}
	def := KeyPath(mac)
	if filepath.Base(def) != "AABBCCDDEEFF.key" {
		t.Fatalf("default path %s", def)
	}
	if err := os.MkdirAll(filepath.Dir(def), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, []byte("000102030405060708090a0b0c0d0e0f\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	k, err := LoadKey("", mac)
	if err != nil || !bytes.Equal(k, []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}) {
		t.Fatalf("default file: key %x, err %v", k, err)
	}
	bad := filepath.Join(home, "bad.key")
	if err := os.WriteFile(bad, []byte("0011"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(bad, mac); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestSaveKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "AABBCCDDEEFF.key")
	for _, key := range [][]byte{bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)} {
		if err := SaveKey(path, key); err != nil {
			t.Fatal(err)
		}
		if got, err := LoadKey(path, ""); err != nil || !bytes.Equal(got, key) {
			t.Fatalf("read back %x, %v", got, err)
		}
	}
	fi, err := os.Stat(path)
	badFile := err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600
	if badFile {
		t.Fatalf("mode %v, %v", fi.Mode(), err)
	}
	if ents, _ := os.ReadDir(filepath.Dir(path)); len(ents) != 1 {
		t.Fatalf("%d files, want no temp file left", len(ents))
	}
	if err := SaveKey(path, []byte{1}); err == nil {
		t.Fatal("a short key was saved")
	}
}

func TestOpenKeyFilePromotesStagedKey(t *testing.T) {
	tempHome(t)
	const mac = "AA:BB:CC:DD:EE:FF"
	path := KeyPath(mac)
	oldKey, newKey := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	if err := SaveKey(path, oldKey); err != nil {
		t.Fatal(err)
	}
	fw := sec2Fake(t, newKey, secClaimed)
	if _, promoted, err := OpenKeyFile(fw, path, ""); promoted || !isWrongKey(err) {
		t.Fatalf("without FILE.new: promoted %v, err %v; want the wrong-key refusal", promoted, err)
	}
	if err := SaveKey(path+".new", newKey); err != nil {
		t.Fatal(err)
	}
	d, promoted, err := OpenKeyFile(fw, "", mac)
	notPromoted := err != nil || !promoted || !d.Encrypted()
	if notPromoted {
		t.Fatalf("with FILE.new: promoted %v, err %v", promoted, err)
	}
	if got, _ := LoadKey(path, ""); !bytes.Equal(got, newKey) {
		t.Fatal("the staged key is not the key file")
	}
	if got, _ := LoadKey(path+".old", ""); !bytes.Equal(got, oldKey) {
		t.Fatal("the old key is not kept as FILE.old")
	}
}

func TestOpenKeyFileRightKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	key := bytes.Repeat([]byte{3}, 16)
	if err := SaveKey(path, key); err != nil {
		t.Fatal(err)
	}
	d, promoted, err := OpenKeyFile(sec2Fake(t, key, secClaimed), path, "")
	wrongOpen := err != nil || promoted || !d.Encrypted()
	if wrongOpen {
		t.Fatalf("promoted %v, err %v", promoted, err)
	}
}

func TestUnknownHomeDoesNotReadAsNoKey(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	const mac = "AA:BB:CC:DD:EE:FF"
	if KeyPath(mac) != "" {
		t.Skip("this system gives a home directory with no variable")
	}
	for _, target := range []string{"panel", ""} {
		if err := CheckNamed(target, mac); err == nil {
			t.Errorf("CheckNamed(%q): no error, but nobody can see if other displays have a key", target)
		}
	}
	if err := CheckNamed(mac, mac); err != nil {
		t.Errorf("CheckNamed of an address: %v", err)
	}
	if _, err := LoadKey("", mac); err == nil {
		t.Error("LoadKey: no error, so Open goes on in plaintext")
	}
	fw := newFakeFW(t)
	if _, _, err := OpenKeyFile(fw, "", mac); err == nil {
		t.Error("OpenKeyFile opened the display with no key")
	}
}

func TestErrUnclaimedKeepsTheKeyFile(t *testing.T) {
	msg := ErrUnclaimed.Error()
	if strings.Contains(msg, "delete") || !strings.Contains(msg, "not yours can also say this") {
		t.Errorf("%q: any device in range can report unclaimed with no proof, and the key file can be the only copy", msg)
	}
}

func isWrongKey(err error) bool {
	se, ok := errors.AsType[*Sec2Error](err)
	return ok && se.Code == 0x07
}

type flipFW struct {
	*fakeFW
	n int
}

func (f *flipFW) Write(b []byte, r bool) error {
	statusQuery := len(b) >= 2 && b[0] == 0 && b[1] == byte(cmdSecStatus)
	if statusQuery {
		if f.n++; f.n == 2 {
			f.sec2.state = 0
		}
	}
	return f.fakeFW.Write(b, r)
}

func TestOpenKeyFileKeepsKeyWithoutSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	old, staged := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	if err := SaveKey(path, old); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey(path+".new", staged); err != nil {
		t.Fatal(err)
	}
	fw := &flipFW{fakeFW: sec2Fake(t, bytes.Repeat([]byte{3}, 16), secClaimed)}
	d, promoted, err := OpenKeyFile(fw, path, "")
	se, ok := errors.AsType[*Sec2Error](err)
	unexpected := !ok || se.Code != 0x07 || promoted || d != nil || errors.Is(err, ErrUnclaimed)
	if unexpected {
		t.Fatalf("device %v, promoted %v, error %v; want the wrong-key error and no promotion", d != nil, promoted, err)
	}
	if got, _ := LoadKey(path, ""); !bytes.Equal(got, old) {
		t.Fatal("the key file changed")
	}
	if got, _ := LoadKey(path+".new", ""); !bytes.Equal(got, staged) {
		t.Fatal("the staged key file changed")
	}
}

func TestOpenKeyFileRefusesUnclaimedPeer(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	path := filepath.Join(t.TempDir(), "k")
	if err := SaveKey(path, key); err != nil {
		t.Fatal(err)
	}
	d, _, err := OpenKeyFile(sec2Fake(t, key, 0), path, "")
	notUnclaimed := !errors.Is(err, ErrUnclaimed) || d == nil || !d.Unclaimed()
	if notUnclaimed {
		t.Fatalf("got %v; want ErrUnclaimed and the unclaimed device", err)
	}
}

func TestCheckNamedRefusesUnkeyedDisplay(t *testing.T) {
	tempHome(t)
	const own, other = "AA:BB:CC:DD:EE:01", "AA:BB:CC:DD:EE:02"
	if err := CheckNamed("panel", other); err != nil {
		t.Fatalf("no key files: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(KeyPath(own)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(KeyPath(own)+".old", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckNamed("panel", other); err != nil {
		t.Fatalf("a key folder with only an old key: %v", err)
	}
	if err := SaveKey(KeyPath(own), bytes.Repeat([]byte{7}, 16)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		target, mac string
		ok          bool
		says        string
	}{
		{"panel", own, true, ""},
		{"", own, true, ""},
		{"", other, false, "the only display in range is " + other},
		{strings.ToLower(other), other, true, ""},
		{"panel", other, false, `"panel" found ` + other},
	} {
		err := CheckNamed(c.target, c.mac)
		wrongAnswer := (err == nil) != c.ok || err != nil && !strings.HasPrefix(err.Error(), c.says)
		if wrongAnswer {
			t.Errorf("CheckNamed(%q, %s) = %v, want ok %v and a text that starts with %q", c.target, c.mac, err, c.ok, c.says)
		}
	}
}

func TestCheckNamedRefusesAnUnreadableKeyFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows reports a file in place of the folder as a missing folder")
	}
	tempHome(t)
	const mac = "AA:BB:CC:DD:EE:02"
	folder := filepath.Dir(KeyPath(mac))
	if err := os.MkdirAll(filepath.Dir(folder), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(folder, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckNamed("panel", mac); err == nil {
		t.Fatal("a display passed, but nobody can see if other displays have a key")
	}
}

func TestFailedSaveKeyLeavesNoCopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AABBCCDDEEFF.key")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey(path, bytes.Repeat([]byte{1}, 16)); err == nil || strings.Contains(err.Error(), "AABBCC") {
		t.Fatalf("save over a folder: %v; want an error without the file name", err)
	}
	if ents, err := os.ReadDir(dir); err != nil || len(ents) != 1 {
		t.Fatalf("%d files, %v; want no file with the key left", len(ents), err)
	}
}

func TestOpenKeyFileNoDefaultKeyFile(t *testing.T) {
	home := tempHome(t)
	if _, _, err := OpenKeyFile(newFakeFW(t), filepath.Join(home, "missing.key"), ""); err == nil {
		t.Fatal("a missing key file that the caller names opened a plain session")
	}
	d, promoted, err := OpenKeyFile(newFakeFW(t), "", "aa:bb:cc:dd:ee:ff")
	notPlain := err != nil || d == nil || promoted
	if notPlain {
		t.Fatalf("device %v, promoted %v, error %v; want a plain session with no key", d != nil, promoted, err)
	}
}

func TestCheckNamedGlobCharInHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "a[b")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := SaveKey(KeyPath("AA:BB:CC:DD:EE:01"), bytes.Repeat([]byte{7}, 16)); err != nil {
		t.Fatal(err)
	}
	if err := CheckNamed("panel", "AA:BB:CC:DD:EE:02"); err == nil {
		t.Fatal("a display with no key file passed, although another display has one")
	}
}

func TestOpenKeyFileStagedKeyErrorIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.key")
	key := bytes.Repeat([]byte{7}, 16)
	if err := SaveKey(path, bytes.Repeat([]byte{1}, 16)); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey(path+".new", key); err != nil {
		t.Fatal(err)
	}
	l := &secondAuthFails{fakeFW: sec2Fake(t, key, secClaimed)}
	d, promoted, err := OpenKeyFile(l, path, "")
	var se *Sec2Error
	bothReported := errors.As(err, &se) && se.Code == 0x07 && errors.Is(err, errSecondAuth)
	notRefused := d != nil || promoted || !bothReported
	if notRefused {
		t.Fatalf("got %v; want the wrong-key refusal and the staged key error", err)
	}
}

var errSecondAuth = errors.New("second open failed")

type secondAuthFails struct {
	*fakeFW
	statuses int
}

func (l *secondAuthFails) Write(frame []byte, withResponse bool) error {
	if frame[1] == byte(cmdSecStatus) {
		l.statuses++
	}
	if l.statuses > 1 {
		return errSecondAuth
	}
	return l.fakeFW.Write(frame, withResponse)
}

func TestSaveKeyInAFolderThatDoesNotOpen(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("the folder mode stops no one here")
	}
	dir := t.TempDir()
	path, key := filepath.Join(dir, "AABBCCDDEEFF.key"), bytes.Repeat([]byte{1}, 16)
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	err := SaveKey(path, key)
	got, _ := LoadKey(path, "")
	if saved := bytes.Equal(got, key); saved != (err == nil) {
		t.Fatalf("the key is in the file: %v, and SaveKey says %v", saved, err)
	}
}
