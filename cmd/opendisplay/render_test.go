package main

import (
	"bytes"
	"go/parser"
	"go/token"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/screen"
)

// encodePNG gives img as a PNG file.
func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestRenderDemo(t *testing.T) {
	for name, args := range map[string][]string{"light": nil, "dark": {"-dark"}} {
		t.Run(name, func(t *testing.T) {
			want := encodePNG(t, screen.Demo(name == "dark").Paletted)
			if os.Getenv("UPDATE_GOLDEN") != "" {
				if err := os.WriteFile(filepath.Join("demo", name+".png"), want, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			file := filepath.Join(t.TempDir(), "demo.png")
			if code, _, errOut := runCLI(t, append(append([]string{"render-demo"}, args...), file)...); code != 0 {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			f, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			img, err := png.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(encodePNG(t, img), want) {
				t.Fatal("the picture is not screen.Demo; write it again with UPDATE_GOLDEN=1")
			}
			if err := opendisplay.CheckExact(img, opendisplay.Target{Width: 800, Height: 480}, 0); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestCLIHasNoFonts keeps package screen and its 2.2 MB of fonts out of the program.
func TestCLIHasNoFonts(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no source files", err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range f.Imports {
			if i.Path.Value == `"github.com/cr2007/go-opendisplay/screen"` {
				t.Errorf("%s imports package screen", name)
			}
		}
	}
}
