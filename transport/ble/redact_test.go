package ble

import (
	"errors"
	"io"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRedactAddress(t *testing.T) {
	f := Found{Address: "AA:BB:CC:DD:EE:FF"}
	for _, s := range []string{
		"connect AA:BB:CC:DD:EE:FF: le-connection-abort-by-local",
		"read /org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF/service0010: not connected",
		"device aa-bb-cc-dd-ee-ff lost",
		"read key aabbccddeeff.key: bad",
		"other 11:22:33:44:55:66 gone",
	} {
		got := Redact(errors.New(s), f).Error()
		notRedacted := strings.Contains(strings.ToLower(got), "aabb") || strings.Contains(strings.ToLower(got), "aa:bb") ||
			strings.Contains(got, "11:22") || !strings.Contains(got, "<display>")
		if notRedacted {
			t.Errorf("Redact(%q) = %q", s, got)
		}
	}
	const uuid = "1A2B3C4D-0000-4000-8000-00805F9B34FB"
	f = Found{Address: uuid, Name: "Board1A2B"}
	got := Redact(errors.New("write "+uuid+" (Board1A2B): "+strings.ToLower(uuid)+" gone"), f).Error()
	if strings.Contains(strings.ToUpper(got), uuid) || strings.Contains(got, "Board1A2B") {
		t.Errorf("uuid and name: %q", got)
	}
	if Redact(nil, f) != nil {
		t.Error("Redact(nil) is not nil")
	}
}

func TestRedactKeepsChain(t *testing.T) {
	err := Redact(errors.Join(errors.New("connect AA:BB:CC:DD:EE:FF"), io.EOF), Found{Address: "AA:BB:CC:DD:EE:FF"})
	if !errors.Is(err, io.EOF) {
		t.Fatalf("errors.Is(%v, io.EOF) = false", err)
	}
	if plain := Redact(io.EOF, Found{}); plain != io.EOF {
		t.Fatalf("an error with nothing to hide changed: %v", plain)
	}
}

func TestRedactName(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"Board", "write Board failed", "write <display> failed"},
		{"Board", "write board failed", "write <display> failed"},
		{"Board", "the Dashboard is gone", "the Dashboard is gone"},
		{"Board", "xBoard", "xBoard"},
		{"Board", "Board Board", "<display> <display>"},
		{"Disp+", "dev Disp+ gone", "dev <display> gone"},
		{"(Desk)", "dev (Desk) gone", "dev <display> gone"},
		{"Éco1", "Éco1 gone", "<display> gone"},
		{"Tag", "a Tag here", "a Tag here"},
	} {
		if got := Redact(errors.New(c.in), Found{Name: c.name}).Error(); got != c.want {
			t.Errorf("name %q: Redact(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestRedactInvalidUTF8Name(t *testing.T) {
	for _, c := range []struct{ name, in string }{
		{"\x83Board", "write \x83Board failed"},
		{"\xb5\xb5\xb5Desk", "dev \xf0\xb5\xb5\xb5Desk gone"},
	} {
		got := Redact(errors.New(c.in), Found{Name: c.name}).Error()
		notRedacted := strings.Contains(got, "Board") || strings.Contains(got, "Desk") || !strings.Contains(got, "<display>")
		if notRedacted {
			t.Errorf("name %q: Redact(%q) = %q", c.name, c.in, got)
		}
	}
}

func FuzzRedact(f *testing.F) {
	f.Add("AA:BB:CC:DD:EE:FF", "\xb5\xb5\xb5Desk", "dev \xf0\xb5\xb5\xb5Desk at aabbccddeeff gone")
	f.Fuzz(func(t *testing.T, addr, name, msg string) {
		if strings.Contains(addr+name, "\x00") {
			return
		}
		got := Redact(errors.New(msg), Found{Address: addr, Name: name})
		rest := strings.ReplaceAll(got.Error(), "<display>", "\x00")
		invalidNameLeaks := !utf8.ValidString(name) && utf8.RuneCountInString(name) >= 4 && strings.Contains(rest, name)
		if invalidNameLeaks {
			t.Fatalf("name %q still in %q", name, got.Error())
		}
		if addr != "" && strings.Contains(rest, addr) {
			t.Fatalf("address %q still in %q", addr, got.Error())
		}
	})
}
