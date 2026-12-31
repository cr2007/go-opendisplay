package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadFrameCap(t *testing.T) {
	for _, n := range []int{0, 1, maxFrame} {
		var b bytes.Buffer
		if err := writeFrame(&b, frameOut, make([]byte, n)); err != nil {
			t.Fatal(err)
		}
		typ, p, err := readFrame(bufio.NewReader(&b))
		wrongFrame := err != nil || typ != frameOut || len(p) != n
		if wrongFrame {
			t.Fatalf("frame of %d bytes: got %c, %d bytes, %v", n, typ, len(p), err)
		}
	}
	for _, n := range []uint32{maxFrame + 1, 1<<32 - 1} {
		h := binary.BigEndian.AppendUint32([]byte{frameOut}, n)
		if _, _, err := readFrame(bufio.NewReader(bytes.NewReader(h))); err == nil {
			t.Fatalf("header of %d bytes accepted", n)
		}
	}
}

func TestFrameWriterSplitsBigWrites(t *testing.T) {
	var b bytes.Buffer
	data := bytes.Repeat([]byte("ab"), maxFrame)
	if n, err := (frameWriter{&b, frameErr}).Write(data); err != nil || n != len(data) {
		t.Fatalf("wrote %d, %v", n, err)
	}
	r := bufio.NewReader(&b)
	var got []byte
	for b.Len() > 0 || r.Buffered() > 0 {
		typ, p, err := readFrame(r)
		if err != nil || typ != frameErr {
			t.Fatalf("got %c, %v", typ, err)
		}
		got = append(got, p...)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("got %d bytes back, want %d", len(got), len(data))
	}
}

func TestCallerThatDoesNotReadCostsOneTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, client := net.Pipe()
		defer client.Close()
		start := time.Now()
		for i := range 3 {
			if _, err := (timedConn{server}).Write([]byte("x")); err == nil {
				t.Errorf("write %d gave no error", i)
			}
		}
		if took := time.Since(start); took != writeTimeout {
			t.Errorf("3 writes took %v, want %v: serve waits again at each write", took, writeTimeout)
		}
	})
}

func TestServeRefusesHugeRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, client := net.Pipe()
		defer client.Close()
		go func() {
			_, _ = client.Write([]byte(`{"Args":["` + strings.Repeat("a", maxFrame) + `"]}`))
		}()
		start := time.Now()
		(&shell{}).handle(t.Context(), server)
		if took := time.Since(start); took != 0 {
			t.Errorf("handle read a request over the limit for %v, want an end at the limit", took)
		}
	})
}
