//go:build unix

package main

import (
	"fmt"
	"io/fs"
	"maps"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
)

const (
	dirMissing = iota
	dirFolder
	dirFile
	dirLink
)

const (
	sockNone = iota
	sockStale
	sockLive
	sockFile
	sockForeign
)

const (
	opServe = iota
	opDial
	opState
	opStateOld
	opStateBlocked
)

const systemBus = "/run/dbus/system_bus_socket"

// FuzzLocalFilesArePrivate checks for any umask and start state of the socket folder that serve,
// a dial and the state writer make only private files, use no folder or socket that is not private,
// and that a dial changes no file.
func FuzzLocalFilesArePrivate(f *testing.F) {
	f.Add(uint16(0o022), true, uint8(dirFolder), uint16(0o700), uint8(sockNone), uint8(opServe))
	f.Add(uint16(0o022), false, uint8(dirMissing), uint16(0o700), uint8(sockNone), uint8(opServe))
	f.Add(uint16(0o000), true, uint8(dirFolder), uint16(0o777), uint8(sockStale), uint8(opServe))
	f.Add(uint16(0o022), false, uint8(dirLink), uint16(0o700), uint8(sockNone), uint8(opServe))
	f.Add(uint16(0o022), false, uint8(dirFile), uint16(0o700), uint8(sockNone), uint8(opServe))
	f.Add(uint16(0o022), true, uint8(dirFolder), uint16(0o700), uint8(sockFile), uint8(opServe))
	f.Add(uint16(0o022), false, uint8(dirFolder), uint16(0o700), uint8(sockLive), uint8(opServe))
	f.Add(uint16(0o022), false, uint8(dirMissing), uint16(0o700), uint8(sockNone), uint8(opDial))
	f.Add(uint16(0o022), true, uint8(dirFolder), uint16(0o755), uint8(sockLive), uint8(opDial))
	f.Add(uint16(0o022), true, uint8(dirLink), uint16(0o700), uint8(sockLive), uint8(opDial))
	f.Add(uint16(0o022), true, uint8(dirFolder), uint16(0o700), uint8(sockForeign), uint8(opDial))
	f.Add(uint16(0o022), false, uint8(dirMissing), uint16(0o700), uint8(sockNone), uint8(opState))
	f.Add(uint16(0o077), false, uint8(dirMissing), uint16(0o666), uint8(sockNone), uint8(opStateOld))
	f.Add(uint16(0o077), false, uint8(dirMissing), uint16(0o700), uint8(sockNone), uint8(opStateBlocked))
	f.Fuzz(func(t *testing.T, umask uint16, xdg bool, dir uint8, mode uint16, sock uint8, op uint8) {
		dir, sock, op, perm := dir%4, sock%5, op%5, fs.FileMode(mode)&0o777
		check := func(err error) {
			if err != nil {
				t.Fatal(err)
			}
		}
		// Step 1: Make the temp folder, and the socket folder and its entry in the start state.
		root, err := os.MkdirTemp("", "od")
		check(err)
		t.Cleanup(func() { os.RemoveAll(root) })
		tmp, d := filepath.Join(root, "tmp"), filepath.Join(root, "run")
		t.Setenv("TMPDIR", tmp)
		t.Setenv("XDG_RUNTIME_DIR", d)
		if !xdg {
			d = filepath.Join(tmp, fmt.Sprintf("opendisplay-%d", os.Getuid()))
			t.Setenv("XDG_RUNTIME_DIR", "")
		}
		in := d
		check(os.Mkdir(tmp, 0o700))
		switch dir {
		case dirFolder:
			check(os.Mkdir(d, 0o700))
		case dirFile:
			check(os.WriteFile(d, nil, 0o600))
		case dirLink:
			in = filepath.Join(root, "real")
			check(os.Mkdir(in, 0o700))
			check(os.Symlink(in, d))
		}
		if dir == dirFolder || dir == dirLink {
			switch sock {
			case sockStale, sockLive:
				ln, err := net.Listen("unix", filepath.Join(in, "opendisplay.sock"))
				check(err)
				ln.(*net.UnixListener).SetUnlinkOnClose(sock == sockLive)
				t.Cleanup(func() { ln.Close() })
				if sock == sockStale {
					ln.Close()
				}
				check(os.Chmod(filepath.Join(in, "opendisplay.sock"), 0o600))
			case sockFile:
				check(os.WriteFile(filepath.Join(in, "opendisplay.sock"), nil, 0o600))
			}
		}
		check(os.Chmod(tmp, os.ModeSticky|0o777))
		if dir == dirFolder {
			check(os.Chmod(d, perm))
			t.Cleanup(func() { os.Chmod(d, 0o700) })
		}
		state := filepath.Join(root, "state.bin")
		switch op {
		case opStateOld:
			check(os.WriteFile(state, nil, 0o600))
			check(os.Chmod(state, perm))
		case opStateBlocked:
			check(os.Mkdir(state+".tmp", 0o700))
		}
		usable := dir == dirFolder && perm == 0o700
		freshOrStale := sock == sockNone || sock == sockStale
		before := tree(root)
		defer syscall.Umask(syscall.Umask(int(umask) & 0o777))
		// Step 2: Run the operation and check its rule.
		switch op {
		case opServe:
			path, err := socketPath(true)
			if err == nil {
				stop := watchSocket(path)
				ln, lerr := listenSocket(path)
				if bad := stop(); bad != 0 {
					t.Errorf("the serve socket existed with mode %v", bad)
				}
				err = lerr
				if err == nil {
					defer ln.Close()
					if !privateFolder(filepath.Dir(path)) {
						t.Errorf("serve listens in %s, a folder that is not private", filepath.Dir(path))
					}
					if m := tree(path)[path]; m != fs.ModeSocket|0o600 {
						t.Errorf("serve made the socket %s with mode %v", path, m)
					}
				}
			}
			ownerCanWrite := umask&0o700 == 0
			mayStart := usable || dir == dirMissing && !xdg
			wrongRefusal := err != nil && ownerCanWrite && mayStart && freshOrStale
			if wrongRefusal {
				t.Errorf("serve did not start in a private folder: %v", err)
			}
		case opDial:
			up := serving()
			if up && !privateFolder(d) {
				t.Errorf("a dial reached serve in %s, a folder that is not private", d)
			}
			missedServe := !up && xdg && usable && sock == sockLive
			if missedServe {
				t.Error("a dial did not reach serve in a private folder")
			}
			fi, err := os.Lstat(systemBus)
			foreign := err == nil && fi.Mode().Type() == fs.ModeSocket && fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid())
			if sock == sockForeign && foreign {
				if c, err := dialSocket(systemBus); err == nil {
					c.Close()
					t.Errorf("a dial reached %s, a socket of another user", systemBus)
				}
			}
			if after := tree(root); !maps.Equal(before, after) {
				t.Errorf("a dial changed the files:\n%v\nto\n%v", before, after)
			}
		default:
			if err := saveState(state, imaging.PartialState{}); err != nil {
				t.Errorf("the state writer failed: %v", err)
			}
			now := tree(root)
			if m, ok := now[state]; !ok || m.Perm()&0o077 != 0 {
				t.Errorf("the state file has mode %v (written: %t), want a private mode", m, ok)
			}
			for p, m := range now {
				if p != state && before[p] != m {
					t.Errorf("the state writer left %s with mode %v", p, m)
				}
			}
		}
		// Step 3: Check that no file went away and that each new or changed file is private.
		after := tree(root)
		for p := range before {
			if _, ok := after[p]; !ok {
				t.Errorf("%s went away", p)
			}
		}
		for p, m := range after {
			if before[p] != m && m.Perm()&0o077 != 0 {
				t.Errorf("%s was made with mode %v, want a private mode", p, m)
			}
		}
	})
}

// tree gives the mode of each path under root that this user can list.
func tree(root string) map[string]fs.FileMode {
	m := map[string]fs.FileMode{}
	filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if fi, err := e.Info(); err == nil {
			m[p] = fi.Mode()
		}
		return nil
	})
	return m
}

// privateFolder reports whether d is a folder, not a link, of this user that
// no other user can open.
func privateFolder(d string) bool {
	fi, err := os.Lstat(d)
	return err == nil && fi.IsDir() && fi.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid()) && fi.Mode().Perm()&0o077 == 0
}

// watchSocket polls the mode of the socket at path until the returned function
// is called. That function gives the first socket mode other than 0600 it saw, or 0.
func watchSocket(path string) func() fs.FileMode {
	stop, seen, ready := make(chan struct{}), make(chan fs.FileMode, 1), make(chan struct{})
	go func() {
		var bad fs.FileMode
		close(ready)
		for {
			select {
			case <-stop:
				seen <- bad
				return
			default:
			}
			fi, err := os.Lstat(path)
			wrongMode := err == nil && bad == 0 && fi.Mode().Type() == fs.ModeSocket && fi.Mode().Perm() != 0o600
			if wrongMode {
				bad = fi.Mode()
			}
		}
	}()
	<-ready
	return func() fs.FileMode {
		close(stop)
		return <-seen
	}
}
