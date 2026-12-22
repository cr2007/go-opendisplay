package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"strings"
	"testing"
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

func TestServeRefusesHugeRequest(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	go func() {
		_, _ = client.Write([]byte(`{"Args":["` + strings.Repeat("a", maxFrame) + `"]}`))
	}()
	done := make(chan struct{})
	go func() {
		(&shell{}).handle(context.Background(), server)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handle still reads a request over the limit")
	}
}
