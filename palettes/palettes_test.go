package palettes

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

type codes struct {
	Panel *int   `json:"panel"`
	Codes [4]int `json:"codes"`
}

type golden struct {
	Panels4Gray []int   `json:"panels_4gray"`
	Gray4Codes  []codes `json:"gray4_codes"`
	BWRYCodes   []codes `json:"bwry_codes"`
	Lookups     []struct {
		Panel       *int   `json:"panel"`
		Scheme      int    `json:"scheme"`
		UseMeasured bool   `json:"use_measured"`
		File        string `json:"file"`
		Error       bool   `json:"error"`
	} `json:"lookups"`
	IdealFiles    map[string]string `json:"ideal_files"`
	MeasuredFiles []struct {
		Panel  int    `json:"panel"`
		Scheme int    `json:"scheme"`
		File   string `json:"file"`
	} `json:"measured_files"`
}

// panelOf maps Python None to -1.
func panelOf(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

func TestGolden(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatal(err)
	}

	var got4 []int
	for p := range 0x10000 {
		if Supports4Gray(p) {
			got4 = append(got4, p)
		}
	}
	if !slices.Equal(got4, g.Panels4Gray) {
		t.Errorf("4-gray panels %v, want %v", got4, g.Panels4Gray)
	}
	for _, c := range g.Gray4Codes {
		if got := Gray4Codes(panelOf(c.Panel)); got != c.Codes {
			t.Errorf("Gray4Codes(%d) = %v, want %v", panelOf(c.Panel), got, c.Codes)
		}
	}
	for _, c := range g.BWRYCodes {
		if got := BWRYCodes(panelOf(c.Panel)); got != c.Codes {
			t.Errorf("BWRYCodes(%d) = %v, want %v", panelOf(c.Panel), got, c.Codes)
		}
	}

	if len(g.IdealFiles) != len(idealFiles) {
		t.Errorf("%d ideal files, want %d", len(idealFiles), len(g.IdealFiles))
	}
	for k, v := range g.IdealFiles {
		s, _ := strconv.Atoi(k)
		if idealFiles[s] != v {
			t.Errorf("ideal file for scheme %d = %q, want %q", s, idealFiles[s], v)
		}
	}
	if len(g.MeasuredFiles) != len(measuredFiles) {
		t.Errorf("%d measured files, want %d", len(measuredFiles), len(g.MeasuredFiles))
	}
	for _, m := range g.MeasuredFiles {
		if f := measuredFiles[[2]int{m.Panel, m.Scheme}]; f != m.File {
			t.Errorf("measured file for %d/%d = %q, want %q", m.Panel, m.Scheme, f, m.File)
		}
	}

	pass := 0
	for _, l := range g.Lookups {
		p := panelOf(l.Panel)
		name, err := fileFor(p, l.Scheme, l.UseMeasured)
		_, perr := ForDisplay(p, l.Scheme, l.UseMeasured)
		switch {
		case l.Error && (err == nil || perr == nil):
			t.Errorf("panel %d scheme %d: want an error", p, l.Scheme)
		case !l.Error && (err != nil || perr != nil || name != l.File):
			t.Errorf("panel %d scheme %d measured %v: got %q (%v, %v), want %q", p, l.Scheme, l.UseMeasured, name, err, perr, l.File)
		default:
			pass++
		}
	}
	t.Logf("lookups: %d of %d match", pass, len(g.Lookups))
}

func TestEmbeddedFiles(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join("testdata", "files"))
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := files.ReadDir("files")
	if err != nil {
		t.Fatal(err)
	}
	if len(embedded) != len(entries) {
		t.Fatalf("%d embedded files, want %d", len(embedded), len(entries))
	}
	for _, e := range entries {
		want, err := os.ReadFile(filepath.Join("testdata", "files", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		got, err := files.ReadFile("files/" + e.Name())
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("embedded %s differs from testdata (%v)", e.Name(), err)
		}
		if _, err := Load(e.Name()); err != nil {
			t.Errorf("Load(%s): %v", e.Name(), err)
		}
	}
	if _, err := Load("nope.json"); err == nil {
		t.Error("Load accepted a missing file")
	}
}
