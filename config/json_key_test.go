package config

import (
	"bytes"
	"encoding/json"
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

func TestImportJSONRefusesOutOfRangeValues(t *testing.T) {
	data := readGolden(t, "builder_lenient.import.json")
	for _, c := range []struct {
		field, good string
		bad         []string
	}{
		{"server_port", "80", []string{"65536", "70000", "-1"}},
		{"battery_capacity_mah", `"0x4b0"`, []string{`"0x1000000"`, "-1"}},
	} {
		for _, v := range c.bad {
			bad := bytes.Replace(data, []byte(`"`+c.field+`": `+c.good), []byte(`"`+c.field+`": `+v), 1)
			if bytes.Equal(bad, data) {
				t.Fatalf("fixture has no %s %s", c.field, c.good)
			}
			if _, err := ImportJSON(bad); err == nil || !strings.Contains(err.Error(), c.field) {
				t.Errorf("%s %s: error %v, want a %s error", c.field, v, err, c.field)
			}
		}
	}
}

func TestImportJSONSkipsNullRawKeys(t *testing.T) {
	var top map[string]any
	if err := json.Unmarshal(readGolden(t, "builder_lenient.import.json"), &top); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"findmy_config_raw", "length_prefixed_packets", "unparsed_tail"} {
		if top[key] == nil {
			t.Fatalf("fixture has no %s", key)
		}
		top[key] = nil
	}
	data, err := json.Marshal(top)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ImportJSON(data)
	rawNotSkipped := err != nil || c.FindMyRaw != nil || c.LengthPrefixed != nil || c.UnparsedTail != nil
	if rawNotSkipped {
		t.Fatalf("null raw keys: %+v, %v; want them skipped", c, err)
	}
}

func TestImportJSONNeedsAPacketID(t *testing.T) {
	if _, err := ImportJSON([]byte(`{"packets": [{"fields": {}}]}`)); err == nil || !strings.Contains(err.Error(), "packet has no id") {
		t.Fatalf("got %v, want \"packet has no id\"", err)
	}
}

// TestImportJSONRefusesLongStrings checks that a string longer than its field fails.
func TestImportJSONRefusesLongStrings(t *testing.T) {
	for _, c := range []struct {
		id, field string
		size      int
	}{
		{"38", "ssid", 32}, {"38", "password", 32}, {"38", "server_url", 64},
		{"44", "friendly_name", len(DataExtended{}.FriendlyName)},
	} {
		doc := func(n int) []byte {
			var top map[string]any
			if err := json.Unmarshal(readGolden(t, "builder_lenient.import.json"), &top); err != nil {
				t.Fatal(err)
			}
			top["packets"] = append(top["packets"].([]any), map[string]any{"id": c.id, "fields": map[string]any{c.field: strings.Repeat("s", n)}})
			b, err := json.Marshal(top)
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		if _, err := ImportJSON(doc(c.size)); err != nil {
			t.Errorf("%s of %d bytes: %v", c.field, c.size, err)
		}
		_, err := ImportJSON(doc(c.size + 1))
		badError := err == nil || !strings.Contains(err.Error(), c.field) || strings.Contains(err.Error(), "sss")
		if badError {
			t.Errorf("%s of %d bytes: error %v, want a %s error without the value", c.field, c.size+1, err, c.field)
		}
	}
}
