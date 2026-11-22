//go:build hardware

// End-to-end tests against a real display. Run with:
//
//	OPENDISPLAY_DEVICE=AA:BB:CC:DD:EE:FF go test -tags hardware -run Hardware -v .
//
// The key comes from OPENDISPLAY_KEY_FILE or the default key path. These
// tests draw on the panel.
package opendisplay_test

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"testing"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

func hwKey(t *testing.T, mac string) []byte {
	k, err := opendisplay.LoadKey(os.Getenv("OPENDISPLAY_KEY_FILE"), mac)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func hwOpen(t *testing.T) (*opendisplay.Device, *config.Config) {
	target := os.Getenv("OPENDISPLAY_DEVICE")
	if target == "" {
		t.Skip("set OPENDISPLAY_DEVICE")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	f, err := ble.Find(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := ble.Connect(f)
	if err != nil {
		t.Fatal(err)
	}
	d, err := opendisplay.Open(conn, hwKey(t, f.Address))
	if err != nil {
		conn.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	raw, err := d.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	// Serialize may reorder packets, so compare the parsed configs, not bytes.
	back, err := config.Serialize(c)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := config.Parse(back, true)
	if err != nil {
		t.Fatal(err)
	}
	j1, _ := config.ExportJSON(c)
	j2, _ := config.ExportJSON(c2)
	stamp := regexp.MustCompile(`"exported_at": "[^"]*"`)
	if !bytes.Equal(stamp.ReplaceAll(j1, nil), stamp.ReplaceAll(j2, nil)) {
		t.Fatalf("config changed in a parse/serialize round trip (%d raw bytes, %d serialized)", len(raw), len(back))
	}
	return d, c
}

// pattern draws 8 vertical bands that alternate black and white, with a
// checkerboard in the top quarter, as 1bpp MSB-first rows.
func pattern(w, h int) []byte {
	stride := (w + 7) / 8
	b := make([]byte, stride*h)
	for y := range h {
		for x := range w {
			black := (x*8/w)%2 == 0
			if y < h/4 {
				black = (x/16+y/16)%2 == 0
			}
			if !black {
				b[y*stride+x/8] |= 0x80 >> (x % 8)
			}
		}
	}
	return b
}

func TestHardwareUploadPipeCompressed(t *testing.T) {
	d, c := hwOpen(t)
	caps, err := c.Capabilities()
	if err != nil {
		t.Fatal(err)
	}
	if caps.ColorScheme != 0 {
		t.Skipf("pattern is 1bpp; device scheme is %v", caps.ColorScheme)
	}
	disp := c.Displays[0]
	data := pattern(int(caps.Width), int(caps.Height))
	start := time.Now()
	err = d.Send(opendisplay.Frame{Data: data, Compressed: imaging.Compress(data), Refresh: protocol.RefreshFull},
		opendisplay.UploadOptions{Pipe: disp.SupportsPipeWrite(), StreamingDecompress: disp.SupportsStreamingDecompression()})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("uploaded %d bytes (%d compressed) and refreshed in %s", len(data), len(imaging.Compress(data)), time.Since(start).Round(time.Millisecond))
}
