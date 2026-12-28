package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/cr2007/go-opendisplay/internal/safefile"
)

// ownPath reports whether only this process can use path: "-", a path in /dev
// or /proc, or a file that is not regular. serve would open its own file.
func ownPath(path string) bool {
	if path == "-" {
		return true
	}
	if abs, err := filepath.Abs(path); err == nil {
		p := filepath.ToSlash(abs)
		device := strings.HasPrefix(p, "/dev/") && !strings.HasPrefix(p, "/dev/shm/")
		if device || strings.HasPrefix(p, "/proc/") {
			return true
		}
	}
	fi, err := os.Stat(path)
	return err == nil && !fi.Mode().IsRegular() && !fi.IsDir()
}

// ownOutput reports whether only the caller can write the -preview file path.
// It is false for "" and for "-", which upload refuses.
func ownOutput(path string) bool { return path != "" && path != "-" && ownPath(path) }

// checkPaths refuses an upload image that is a pipe or a device, because it
// blocks the shell or serve. In serve it refuses such a -preview path too.
func (s *shell) checkPaths(name string, args []string) error {
	if name != uploadCmd.name {
		return nil
	}
	image, preview, ok := uploadPaths(args)
	pipePreview := s.served && ownOutput(preview)
	switch {
	case ok && ownPath(image):
		return usagef("upload cannot read the image from stdin or a pipe in the shell or through serve; pass a file")
	case pipePreview:
		return usagef("serve cannot write the -preview file to a pipe or a device; pass a file")
	}
	return nil
}

// withLocalFiles runs run with the upload args, with a temporary file in place
// of an image or -preview path that serve cannot use. It then writes the preview.
func withLocalFiles(ctx context.Context, args []string, run func([]string) error) error {
	// Step 1: find the two paths
	image, preview, ok := uploadPaths(args)
	ownImage, ownPreview := ok && ownPath(image), ownOutput(preview)
	if !ownImage && !ownPreview {
		return run(args)
	}
	// Step 2: make a temporary folder next to the socket
	sock, err := socketPath(false)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(sock), "opendisplay-upload-*")
	if err != nil {
		return err
	}
	temp := func(name string) string { return filepath.Join(dir, name) }
	defer func() {
		_ = os.Remove(temp("image"))
		_ = os.Remove(temp("preview.png"))
		_ = os.Remove(dir)
	}()
	defer func(w io.Writer) { stderr = w }(stderr)
	names := strings.NewReplacer(temp("image"), sourceName(image), temp("preview.png"), preview)
	stderr = renamed{stderr, names}
	out := slices.Clone(args[:len(args)-1])
	if n := len(out); n > 0 && out[n-1] == "--" {
		out = out[:n-1]
	}
	// Step 3: copy the image and point -preview at the folder
	if ownImage {
		if err := unlessDone(ctx, func() error { return writeLimited(temp("image"), image) }); err != nil {
			return err
		}
		image = temp("image")
	}
	if ownPreview {
		out = append(out, "-preview="+temp("preview.png"))
	}
	if err = run(append(out, "--", image)); err != nil {
		err = renamedError{err, names.Replace(err.Error())}
	}
	// Step 4: write the preview
	if ownPreview {
		return cmp.Or(unlessDone(ctx, func() error { return copyPreview(preview, temp("preview.png")) }), err)
	}
	return err
}

type renamedError struct {
	error
	text string
}

// Error gives the text with the names of the caller.
func (e renamedError) Error() string { return e.text }

// Unwrap gives the error with the temporary names.
func (e renamedError) Unwrap() error { return e.error }

type renamed struct {
	w     io.Writer
	names *strings.Replacer
}

// Write sends p to w, with the names of the caller in place of the temporary ones.
func (r renamed) Write(p []byte) (int, error) {
	_, err := r.names.WriteString(r.w, string(p))
	return len(p), err
}

// uploadPaths gives the image and the -preview path of the upload args. ok is
// false for a command line that upload refuses.
func uploadPaths(args []string) (image, preview string, ok bool) {
	fs := flag.NewFlagSet(uploadCmd.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	deviceFlags(fs)
	uploadFlags(fs)
	if fs.Parse(args) != nil || fs.NArg() != 1 {
		return "", "", false
	}
	return fs.Arg(0), fs.Lookup("preview").Value.String(), true
}

// copyPreview writes the preview that serve made in the file from to the path
// to. It does nothing when serve made none.
func copyPreview(to, from string) error {
	b, err := os.ReadFile(from)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return writeOutput(to, b)
}

// writeOutput writes the picture file path. A failed write keeps the old picture,
// except where a rename is not possible: a folder that takes no new file, or a
// mounted file. A closed pipe, such as /dev/stdout, gives pipeClosed, as for a print.
func writeOutput(path string, b []byte) error {
	old, err := filepath.EvalSymlinks(path)
	if err == nil && !ownPath(path) {
		err = safefile.Replace(old, b)
		noRename := errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EBUSY) || errors.Is(err, syscall.EROFS)
		if !noRename {
			return err
		}
	}
	err = os.WriteFile(path, b, 0o644)
	if isClosedPipe(err) {
		return pipeClosed
	}
	return err
}

// unlessDone gives the error of f, or the error of ctx when ctx ends first. An
// open or a read of a pipe can wait with no end: f then goes on alone.
func unlessDone(ctx context.Context, f func() error) error {
	res := make(chan error, 1)
	go func() { res <- f() }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-res:
		return err
	}
}

// writeLimited copies the image of path, or of stdin for "-", to the file to,
// at most one byte over maxImageBytes.
func writeLimited(to, path string) (err error) {
	in := os.Stdin
	if path != "-" {
		if in, err = os.Open(path); err != nil {
			return err
		}
		defer in.Close()
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(in, maxImageBytes+1))
	return errors.Join(err, out.Close())
}
