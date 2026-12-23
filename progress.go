package main

import (
	"errors"
	"maps"
	"strconv"
	"strings"
)

// A copy's status. Every set starts as unknown.
const (
	statusUnknown    = "unknown"
	statusIncomplete = "incomplete"
	statusComplete   = "complete"
)

// CopyState is what the user has checked for one copy of a set. Found maps a
// piece key to how many were found and is kept when the status changes, so
// switching back to incomplete continues where the user left off.
type CopyState struct {
	Status string         `json:"status"`
	Found  map[string]int `json:"found,omitempty"`
}

// pieceKey identifies a piece by part number and colour, which stay the same
// when the catalogue is updated. Minifigure pieces are checked per figure.
func (c *Catalog) pieceKey(ci int32, fig string) string {
	cb := c.Combos[ci]
	k := c.Parts[cb.Part].Num + "|" + strconv.Itoa(c.Colors[cb.Color].ID)
	if fig != "" {
		k = fig + "|" + k
	}
	return k
}

// required lists every piece one complete copy needs. Spares are extras.
func (c *Catalog) required(num string) map[string]int {
	need := map[string]int{}
	ct := c.contents(num)
	for ci, q := range ct.Loose {
		if q.N > 0 {
			need[c.pieceKey(ci, "")] = q.N
		}
	}
	for fig, n := range ct.Figs {
		for ci, q := range c.figParts(fig) {
			if q.N > 0 {
				need[c.pieceKey(ci, fig)] = q.N * n
			}
		}
	}
	return need
}

func foundCount(found, need map[string]int) (have, total int) {
	for k, n := range need {
		have += min(found[k], n)
		total += n
	}
	return
}

// normalize gives every owned copy a state. Collections saved before statuses
// existed have none, so their sets start as unknown.
func normalize(sets []OwnedSet) {
	for i := range sets {
		s := &sets[i]
		s.Qty = max(s.Qty, 1)
		for len(s.Copies) < s.Qty {
			s.Copies = append(s.Copies, CopyState{Status: statusUnknown})
		}
		s.Copies = s.Copies[:s.Qty]
		for j := range s.Copies {
			switch s.Copies[j].Status {
			case statusIncomplete, statusComplete:
			default:
				s.Copies[j].Status = statusUnknown
			}
		}
	}
}

// editCopy applies fn to a private copy of one state and saves the result.
func (c *Collection) editCopy(num string, idx int, fn func(*CopyState) error) (CopyState, error) {
	i := c.index(num)
	if i < 0 || idx < 0 || idx >= len(c.Sets[i].Copies) {
		return CopyState{}, errors.New("that set is not in your collection")
	}
	sets := c.clone()
	st := &sets[i].Copies[idx]
	st.Found = maps.Clone(st.Found)
	if err := fn(st); err != nil {
		return CopyState{}, err
	}
	return *st, c.commit(sets)
}

func (c *Collection) setStatus(num string, idx int, status string) (CopyState, error) {
	return c.editCopy(num, idx, func(s *CopyState) error {
		switch status {
		case statusUnknown, statusIncomplete, statusComplete:
			s.Status = status
			return nil
		}
		return errors.New("unknown status")
	})
}

// markFound records how many of each piece were found. The copy becomes
// complete by itself once nothing is missing.
func (c *Collection) markFound(num string, idx int, items, need map[string]int) (CopyState, error) {
	return c.editCopy(num, idx, func(s *CopyState) error {
		if s.Status != statusIncomplete {
			return errors.New("set the status to Incomplete before marking pieces as found")
		}
		if s.Found == nil {
			s.Found = map[string]int{}
		}
		for k, n := range items {
			most, ok := need[k]
			if !ok {
				return errors.New("this set does not contain that piece")
			}
			if n = min(n, most); n > 0 {
				s.Found[k] = n
			} else {
				delete(s.Found, k)
			}
		}
		if have, total := foundCount(s.Found, need); total > 0 && have == total {
			s.Status = statusComplete
		}
		return nil
	})
}

// resetFound starts the search over: nothing found, status incomplete.
func (c *Collection) resetFound(num string, idx int) (CopyState, error) {
	return c.editCopy(num, idx, func(s *CopyState) error {
		*s = CopyState{Status: statusIncomplete}
		return nil
	})
}

// removeCopy drops one particular copy, or the whole set with the last one.
func (c *Collection) removeCopy(num string, idx int) error {
	i := c.index(num)
	if i < 0 || idx < 0 || idx >= len(c.Sets[i].Copies) {
		return errors.New("that set is not in your collection")
	}
	if c.Sets[i].Qty == 1 {
		return c.setQty(num, 0)
	}
	sets := c.clone()
	sets[i].Copies = append(sets[i].Copies[:idx], sets[i].Copies[idx+1:]...)
	sets[i].Qty--
	return c.commit(sets)
}

func statusLabel(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
