package tree

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const sample = `{
  "goals": [
    {
      "name": "go & <html>",
      "topics": [
        {
          "name": "tour of go",
          "done": true,
          "link": "https://go.dev/tour/"
        },
        {
          "name": "concurrency",
          "done": false
        }
      ]
    },
    {
      "name": "empty",
      "topics": []
    }
  ]
}
`

func newTestStore(t *testing.T, content string) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tree.json")
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	return NewStore(path)
}

func TestRepoPlanLoads(t *testing.T) {
	p, err := NewStore("tree.json").Load()
	if err != nil || len(p.Goals) == 0 {
		t.Fatalf("tree.json: %d goals, %v", len(p.Goals), err)
	}
	b, err := os.ReadFile("tree.json")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := encode(p); string(got) != string(b) {
		t.Error("tree.json isn't in the format save writes, so the first toggle would reformat it")
	}
}

func TestSaveRoundTrip(t *testing.T) {
	st := newTestStore(t, sample)
	p, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.save(p); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(st.path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != sample {
		t.Errorf("save changed the file:\n%s", b)
	}
	again, err := st.Load()
	if err != nil || !reflect.DeepEqual(again, p) {
		t.Errorf("reload = %+v, %v; want %+v", again, err, p)
	}
	if info, _ := os.Stat(st.path); info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want it kept at 0640", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(st.path))
	if len(entries) != 1 {
		t.Errorf("temp file left behind: %v", entries)
	}
}

func TestLoadFillsMissingLists(t *testing.T) {
	st := newTestStore(t, `{"goals": [{"name": "bare"}]}`)
	p, err := st.Load()
	if err != nil || p.Goals[0].Topics == nil {
		t.Fatalf("got %+v, %v", p, err)
	}
	if b, _ := encode(p); string(b) != "{\n  \"goals\": [\n    {\n      \"name\": \"bare\",\n      \"topics\": []\n    }\n  ]\n}\n" {
		t.Errorf("encoded:\n%s", b)
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := NewStore(filepath.Join(t.TempDir(), "missing.json")).Load(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	if _, err := newTestStore(t, `{"goals": [`).Load(); err == nil {
		t.Error("broken JSON should fail")
	}
}

func TestToggle(t *testing.T) {
	st := newTestStore(t, sample)
	g, err := st.Toggle(0, 1, "concurrency")
	if err != nil || !g.Topics[1].Done || g.NumDone() != 2 {
		t.Fatalf("toggle on: %+v, %v", g, err)
	}
	p, _ := st.Load()
	if !p.Goals[0].Topics[1].Done || !p.Goals[0].Topics[0].Done {
		t.Fatalf("not saved: %+v", p)
	}
	if g, err = st.Toggle(0, 1, "concurrency"); err != nil || g.Topics[1].Done {
		t.Fatalf("toggle off: %+v, %v", g, err)
	}
	b, _ := os.ReadFile(st.path)
	if string(b) != sample {
		t.Errorf("toggling twice should restore the file:\n%s", b)
	}

	for _, c := range []struct {
		g, t int
		name string
	}{{0, 1, "renamed"}, {0, 2, ""}, {2, 0, "x"}, {1, 0, "x"}, {-1, 0, "x"}} {
		if _, err := st.Toggle(c.g, c.t, c.name); !errors.Is(err, errStale) {
			t.Errorf("Toggle(%d, %d, %q) = %v, want errStale", c.g, c.t, c.name, err)
		}
	}
}
