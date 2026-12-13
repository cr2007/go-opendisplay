package config

import (
	"bytes"
	"strings"
	"testing"
)

func importKey(t *testing.T, key string) (*Config, error) {
	t.Helper()
	data := readGolden(t, "builder_lenient.import.json")
	data = bytes.Replace(data, []byte(`"encryption_key": ""`), []byte(`"encryption_key": `+key), 1)
	if !bytes.Contains(data, []byte(`"encryption_key": `+key)) {
		t.Fatal("fixture has no empty encryption_key")
	}
	return ImportJSON(data)
}

func TestImportJSONRefusesBadKey(t *testing.T) {
	for _, key := range []string{`"00"`, `"000102"`, `"000102030405060708090a0b0c0d0e"`, `"000102030405060708090a0b0c0d0e0f10"`, `"zz"`, `"0g0102030405060708090a0b0c0d0e0f"`, `"0"`} {
		if _, err := importKey(t, key); err == nil || !strings.Contains(err.Error(), "encryption_key") {
			t.Errorf("key %s: got error %v, want an encryption_key error", key, err)
		}
	}
}

func TestImportJSONKeepsGoodKey(t *testing.T) {
	c, err := importKey(t, `"000102030405060708090A0B0C0D0E0F"`)
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range c.Security.EncryptionKey {
		if int(b) != i {
			t.Fatalf("key %x", c.Security.EncryptionKey)
		}
	}
	for _, key := range []string{`""`, `null`, `false`, `0`} {
		c, err := importKey(t, key)
		if err != nil || c.Security.EncryptionKey != [16]byte{} {
			t.Errorf("key %s: got %x, %v, want the zero key", key, c.Security.EncryptionKey, err)
		}
	}
}

func TestImportJSONRefusesBadServerPort(t *testing.T) {
	data := readGolden(t, "builder_lenient.import.json")
	for _, port := range []string{"65536", "70000", "-1"} {
		bad := bytes.Replace(data, []byte(`"server_port": 80`), []byte(`"server_port": `+port), 1)
		if bytes.Equal(bad, data) {
			t.Fatal("fixture has no server_port 80")
		}
		if _, err := ImportJSON(bad); err == nil || !strings.Contains(err.Error(), "server_port") {
			t.Errorf("server_port %s: error %v, want a server_port error", port, err)
		}
	}
}
