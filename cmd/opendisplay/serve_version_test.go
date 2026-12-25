package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

// scriptedCall runs buzz through a serve that answers with the frames of stream.
func scriptedCall(t *testing.T, stream []byte) (code int, ok bool, out, errOut string, err error) {
	t.Helper()
	sv := fakeServe(t)
	go func() {
		c := <-sv.conns
		defer c.Close()
		_ = json.NewDecoder(c).Decode(&request{})
		_, _ = c.Write(stream)
	}()
	var o, e bytes.Buffer
	code, ok, err = forward(context.Background(), buzzCmd, nil, &o, &e, false)
	return code, ok, o.String(), e.String(), err
}

func TestForwardNamesAServeOfAnotherBuild(t *testing.T) {
	usage := "error: flag provided but not defined: -new\nhint: run \"opendisplay help buzz\"\n"
	for _, tc := range []struct {
		name, version string
		code          byte
		want          string
	}{
		{"older build", "", 2, "hint: serve runs an older build, not " + clientVersion() + ": restart serve\n"},
		{"other version", "v0.1.0", 2, "hint: serve runs v0.1.0, not " + clientVersion() + ": restart serve\n"},
		{"same version", clientVersion(), 2, ""},
		{"no usage error", "v0.1.0", 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			if tc.version != "" {
				_ = writeFrame(&b, frameVersion, []byte(tc.version))
			}
			_ = writeFrame(&b, frameErr, []byte(usage))
			_ = writeFrame(&b, frameExit, []byte{tc.code})
			code, ok, _, errOut, err := scriptedCall(t, b.Bytes())
			wrongReply := !ok || err != nil || code != int(tc.code) || errOut != usage+tc.want
			if wrongReply {
				t.Fatalf("code %d, ok %v, err %v, stderr %q; want code %d and stderr %q", code, ok, err, errOut, tc.code, usage+tc.want)
			}
		})
	}
}

func TestForwardSkipsAnUnknownFrame(t *testing.T) {
	var b bytes.Buffer
	_ = writeFrame(&b, 'z', []byte("a frame of a later build"))
	_ = writeFrame(&b, frameOut, []byte("out\n"))
	_ = writeFrame(&b, frameExit, []byte{0})
	code, ok, out, errOut, err := scriptedCall(t, b.Bytes())
	wrongReply := !ok || err != nil || code != 0 || out != "out\n" || errOut != ""
	if wrongReply {
		t.Fatalf("code %d, ok %v, err %v, stdout %q, stderr %q; want exit 0 and only the stdout frame", code, ok, err, out, errOut)
	}
}
