package config

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

// P5: no fmt verb prints a Wi-Fi password or an encryption key, whatever
// their bytes, through the field, its struct, a pointer or the whole config.
// Bug of this class: 5b46f51 (the Wi-Fi password showed in fmt output).
func FuzzSecretsRedacted(f *testing.F) {
	f.Add("hunter22secret", []byte("0123456789abcdef"))
	f.Add("Zq8!xT3#pL0@wE7$", []byte{0xde, 0xad, 0xbe, 0xef, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	f.Fuzz(func(t *testing.T, pw string, key []byte) {
		if len(pw) < 10 || len(pw) > 32 || strings.ContainsFunc(pw, func(r rune) bool { return r < '!' || r > '~' }) || len(key) != 16 {
			return
		}
		c, err := Parse(readGolden(t, "full.input.bin"), true)
		if err != nil {
			t.Fatal(err)
		}
		copy(c.Wifi.Password[:], pw)
		copy(c.Security.EncryptionKey[:], key)
		leaks := []string{pw, hex.EncodeToString([]byte(pw)), hex.EncodeToString(key),
			strings.Trim(fmt.Sprint([]byte(pw)), "[]"), strings.Trim(fmt.Sprint(key), "[]")}
		for _, verb := range []string{"%v", "%+v", "%#v", "%x", "%X", "%s", "%d", "%q"} {
			for _, v := range []any{c.Wifi.Password, *c.Wifi, c.Wifi, c.Security.EncryptionKey, *c.Security, c.Security, *c, c} {
				out := strings.ToLower(fmt.Sprintf(verb, v))
				for _, l := range leaks {
					if strings.Contains(out, strings.ToLower(l)) {
						t.Fatalf("%s of %T prints a secret", verb, v)
					}
				}
			}
		}
	})
}
