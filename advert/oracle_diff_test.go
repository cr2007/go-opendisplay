//go:build oracle

package advert

import (
	"reflect"
	"testing"

	"github.com/cr2007/go-opendisplay/internal/oracle"
)

func TestDiffAdvertParse(t *testing.T) {
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 5000)
	legacy := []byte{0x02, 0x36, 0x00, 0x6C, 0x00, 0xC3, 0x01}
	for i := range n {
		data := make([]byte, r.IntN(32))
		for j := range data {
			data[j] = byte(r.IntN(256))
			if r.IntN(3) == 0 {
				data[j] = []byte{0, 0xFF, 0x7C, 0x8B, 0x46, 0x24}[r.IntN(6)]
			}
		}
		if len(data) >= 2 && r.IntN(3) == 0 {
			data[0], data[1] = 0x46, 0x24
		}
		if off := r.IntN(3); r.IntN(4) == 0 && len(data) >= off+7 {
			copy(data[off:], legacy)
		}
		var py struct {
			Error  bool
			Result *goldenAdvert
		}
		w.Call(t, map[string]any{"op": "advert", "data": data}, &py)
		a, err := Parse(data)
		if (err != nil) != py.Error {
			t.Errorf("case %d %x: Go err %v, Python error %v", i, data, err, py.Error)
			continue
		}
		if err == nil {
			if got := toGolden(a); !reflect.DeepEqual(got, *py.Result) {
				t.Errorf("case %d %x:\n Go %+v\n Py %+v", i, data, got, *py.Result)
			}
		}
	}
}
