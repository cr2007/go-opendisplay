package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func FuzzImageFileLimit(f *testing.F) {
	f.Add(uint32(0), []byte("\x89PNG\r\n\x1a\n"))
	f.Add(uint32(1<<20), []byte("GIF89a"))
	f.Fuzz(func(t *testing.T, excess uint32, head []byte) {
		dir := t.TempDir()
		big := filepath.Join(dir, "big")
		size := int64(maxImageBytes) + 1 + int64(excess%(64<<20))
		if err := os.WriteFile(big, head[:min(len(head), 4096)], 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(big, size); err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		_, _, err := decodeImage(t.Context(), big)
		took := time.Since(start)
		runtime.ReadMemStats(&after)
		limit := fmt.Sprintf("%d MiB limit", maxImageBytes>>20)
		if err == nil || !strings.Contains(err.Error(), limit) {
			t.Fatalf("a %d byte file: error %v, want one that names the %s", size, err, limit)
		}
		if grew := after.TotalAlloc - before.TotalAlloc; grew > 16<<20 {
			t.Fatalf("a %d byte file: %d MiB allocated before the refusal", size, grew>>20)
		}
		if took > 2*time.Second {
			t.Fatalf("a %d byte file: refused after %v", size, took)
		}
		small := filepath.Join(dir, "small.png")
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(small, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := decodeImage(t.Context(), small); err != nil {
			t.Fatalf("a small file after the refusal: %v", err)
		}
	})
}

func FuzzShellLineLimit(f *testing.F) {
	f.Add(uint8(1), uint16(0), byte('x'), uint8(1))
	f.Add(uint8(0), uint16(65535), byte('\n'), uint8(3))
	f.Fuzz(func(t *testing.T, before uint8, extra uint16, fill byte, after uint8) {
		if fill == '\n' {
			fill = 'x'
		}
		n := int(before % 4)
		in := strings.Repeat("buzz\n", n) + strings.Repeat(string(fill), 64<<10+int(extra)) + "\n" + strings.Repeat("buzz\n", int(after%4))
		s, fd, _, _, _ := fakeShell(t)
		done := make(chan error, 1)
		go func() { done <- s.run(strings.NewReader(in)) }()
		var err error
		select {
		case err = <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("run still reads the input after 5 s")
		}
		if err == nil || !strings.Contains(err.Error(), "too long") {
			t.Fatalf("a %d byte line: error %v, want one that says the line is too long", 64<<10+int(extra), err)
		}
		if fd.buzzes != n {
			t.Fatalf("%d buzzes, want %d (only the lines before the long one)", fd.buzzes, n)
		}
		if err := s.run(strings.NewReader("buzz\n")); err != nil || fd.buzzes != n+1 {
			t.Fatalf("the shell after the long line: error %v, %d buzzes, want %d", err, fd.buzzes, n+1)
		}
	})
}

func FuzzServeHalfRequest(f *testing.F) {
	f.Add("buzz", "-tone", uint16(9))
	f.Fuzz(func(t *testing.T, cmd, arg string, cut uint16) {
		wd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		half, err := json.Marshal(request{Args: []string{cmd, arg}, Cwd: wd})
		if err != nil {
			t.Fatal(err)
		}
		half = half[:int(cut)%len(half)]
		s, fd, _, _, _ := fakeShell(t)
		stuck, stuckPeer := net.Pipe()
		defer stuckPeer.Close()
		next, nextPeer := net.Pipe()
		defer nextPeer.Close()
		go func() { _, _ = stuckPeer.Write(half) }()
		go func() {
			s.handle(context.Background(), stuck)
			s.handle(context.Background(), next)
		}()
		reply := make(chan []byte, 1)
		go func() {
			full, _ := json.Marshal(request{Args: []string{"buzz"}, Cwd: wd})
			if _, err := nextPeer.Write(full); err != nil {
				reply <- nil
				return
			}
			b, _ := io.ReadAll(nextPeer)
			reply <- b
		}()
		var b []byte
		select {
		case b = <-reply:
		case <-time.After(8 * time.Second):
			t.Fatalf("a client that sent %q and stopped still holds serve after 8 s", half)
		}
		wrongNextClient := len(b) < 6 || !bytes.Equal(b[len(b)-6:], []byte{frameExit, 0, 0, 0, 1, 0}) || fd.buzzes != 1
		if wrongNextClient {
			t.Fatalf("the next client after %q: reply %q, %d buzzes, want exit 0 and 1 buzz", half, b, fd.buzzes)
		}
	})
}
