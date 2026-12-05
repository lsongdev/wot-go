package directory

import (
	"encoding/json"
	"errors"

	"github.com/lsongdev/wot-go/td"
)

// ApplyBatch atomically updates a collection of identified TDs and removes
// specified IDs. The caller owns authorization and conflict policy.
func (s *Server) ApplyBatch(upserts []*td.Description, removes []string) error {
	incoming := make(map[string]json.RawMessage, len(upserts))
	for _, d := range upserts {
		var id string
		if d == nil || d.Get("id", &id) != nil || !validID(id) {
			return errors.New("directory: invalid batch ID")
		}
		if _, duplicate := incoming[id]; duplicate {
			return errors.New("directory: duplicate batch ID")
		}
		raw, err := encodeTD(d.Object, id)
		if err != nil {
			return err
		}
		incoming[id] = raw
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]json.RawMessage, len(s.entries))
	for id, raw := range s.entries {
		next[id] = raw
	}
	for _, id := range removes {
		delete(next, id)
	}
	for id, raw := range incoming {
		next[id] = raw
	}
	size := 0
	for _, raw := range next {
		size += len(raw)
	}
	if len(next) > maxEntries || size > maxCollection {
		return errors.New("directory: batch exceeds capacity")
	}
	s.entries, s.size = next, size
	return nil
}
