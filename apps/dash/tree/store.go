package tree

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type Plan struct {
	Goals []Goal `json:"goals"`
}

type Goal struct {
	Name   string  `json:"name"`
	Topics []Topic `json:"topics"`
}

type Topic struct {
	Name string `json:"name"`
	Done bool   `json:"done"`
	Link string `json:"link,omitempty"`
}

func (g Goal) NumDone() int {
	n := 0
	for _, t := range g.Topics {
		if t.Done {
			n++
		}
	}
	return n
}

// errStale means the file changed since the page was rendered: the topic isn't where the page said.
var errStale = errors.New("tree.json changed, reload the page")

// Store reads the plan file on every call, so hand edits show up without a restart.
// The mutex only orders this process's writes; edits made outside it are overwritten by the next toggle.
type Store struct {
	path string
	mu   sync.Mutex
}

func NewStore(path string) *Store {
	return &Store{path: path}
}

func (s *Store) Load() (Plan, error) {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return Plan{}, err
	}
	var p Plan
	if err := json.Unmarshal(b, &p); err != nil {
		return Plan{}, fmt.Errorf("parse %s: %w", s.path, err)
	}
	if p.Goals == nil {
		p.Goals = []Goal{}
	}
	for i := range p.Goals {
		if p.Goals[i].Topics == nil {
			p.Goals[i].Topics = []Topic{}
		}
	}
	return p, nil
}

// Toggle flips topic t of goal g. name must be the topic's current name, so a stale page
// can't flip the wrong topic after the file was edited.
func (s *Store) Toggle(g, t int, name string) (Goal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Load()
	if err != nil {
		return Goal{}, err
	}
	if g < 0 || g >= len(p.Goals) || t < 0 || t >= len(p.Goals[g].Topics) || p.Goals[g].Topics[t].Name != name {
		return Goal{}, errStale
	}
	topic := &p.Goals[g].Topics[t]
	topic.Done = !topic.Done
	if err := s.save(p); err != nil {
		return Goal{}, err
	}
	return p.Goals[g], nil
}

// save writes a temp file next to the plan and renames it over, so readers never see half a file.
// The file keeps its mode, so its owner can still edit it in place.
func (s *Store) save(p Plan) error {
	b, err := encode(p)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(s.path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".tree-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

// encode pretty-prints with two spaces and keeps & and < as is, so git diffs stay readable.
func encode(p Plan) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
