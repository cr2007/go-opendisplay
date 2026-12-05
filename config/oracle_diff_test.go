//go:build oracle

package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/cr2007/go-opendisplay/internal/oracle"
)

func TestDiffConfigParseSerialize(t *testing.T) {
	files, err := filepath.Glob("testdata/*.input.bin")
	if err != nil || len(files) == 0 {
		t.Fatal("no config inputs", err)
	}
	var seeds [][]byte
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		seeds = append(seeds, b)
	}
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 3000)
	parsed := 0
	for i := range n {
		raw := bytes.Clone(seeds[r.IntN(len(seeds))])
		for range r.IntN(4) {
			switch k := r.IntN(len(raw) + 1); r.IntN(4) {
			case 0:
				raw = raw[:k]
			case 1:
				raw = append(raw[:k:k], append([]byte{byte(r.IntN(256))}, raw[k:]...)...)
			case 2:
				if k < len(raw) {
					raw = append(raw[:k:k], raw[k+1:]...)
				}
			default:
				if k < len(raw) {
					raw[k] = []byte{0, 0xFF, byte(r.IntN(256)), raw[k] ^ 1}[r.IntN(4)]
				}
			}
		}
		require := r.IntN(4) != 0
		var got []byte
		c, err := Parse(raw, require)
		if err == nil {
			got, err = Serialize(c)
		}
		var py struct {
			Out   []byte
			Error string
		}
		w.Call(t, map[string]any{"op": "config", "data": raw, "require_display": require}, &py)
		if err == nil {
			parsed++
		}
		if (err != nil) != (py.Error != "") || !bytes.Equal(got, py.Out) {
			t.Errorf("case %d require %v %x:\n Go %x err %v\n Py %x err %q", i, require, raw, got, err, py.Out, py.Error)
		}
	}
	t.Logf("%d of %d cases parsed", parsed, n)
}
