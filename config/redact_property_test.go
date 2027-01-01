package config

import (
	"fmt"
	"strings"
	"testing"
)

func FuzzSecretsRedacted(f *testing.F) {
	f.Add("hunter22secret", []byte("0123456789abcdef"))
	f.Add("Zq8!xT3#pL0@wE7$", []byte{0xde, 0xad, 0xbe, 0xef, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	f.Fuzz(func(t *testing.T, pw string, key []byte) {
		outOfDomain := len(pw) < 10 || len(pw) > 32 || strings.ContainsFunc(pw, func(r rune) bool { return r < '!' || r > '~' }) || len(key) != 16
		if outOfDomain {
			return
		}
		c, err := Parse(readGolden(t, "full.input.bin"), true)
		if err != nil {
			t.Fatal(err)
		}
		copy(c.Wifi.Password[:], pw)
		copy(c.Security.EncryptionKey[:], key)
		before := printAll(c)
		copy(c.Wifi.Password[:], flip([]byte(pw), 0x01))
		copy(c.Security.EncryptionKey[:], flip(key, 0x55))
		for label, out := range printAll(c) {
			if before[label] != out {
				t.Fatalf("%s depends on a secret", label)
			}
		}
	})
}

func TestTwoVerbsShowSecrets(t *testing.T) {
	for _, verb := range []string{"%p", "%w"} {
		if fmt.Sprintf(verb, EncryptionKey{1}) == fmt.Sprintf(verb, EncryptionKey{2}) {
			t.Errorf("%s hides the key now: correct ADR 5 item 4", verb)
		}
	}
}

// printAll formats the secrets and every value that holds them with each print
// verb but %p and %w, and with the letter y, which is no verb. The key of the
// result names the verb and the type.
func printAll(c *Config) map[string]string {
	out := map[string]string{}
	verbs := []string{"%+v", "%#v"}
	for _, r := range "vTtbcdoOqxXUeEfFgGsy" {
		verbs = append(verbs, "%"+string(r))
	}
	for _, verb := range verbs {
		for _, v := range []any{c.Wifi.Password, *c.Wifi, c.Wifi, c.Security.EncryptionKey, *c.Security, c.Security, *c, c} {
			out[fmt.Sprintf("%s of %T", verb, v)] = fmt.Sprintf(verb, v)
		}
	}
	return out
}

func flip(b []byte, x byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[i] ^ x
	}
	return out
}
