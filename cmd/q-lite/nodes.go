package main

import (
	"errors"
	"qlite/internal/engine"
)

var errNode = errors.New("invalidNode")
var errDuplicate = errors.New("duplicate")

func (s State) node(id string) (engine.Node, bool) {
	for _, n := range s.Manual {
		if n.ID == id {
			return n, true
		}
	}
	for _, g := range s.Groups {
		for _, n := range g.Nodes {
			if n.ID == id {
				return n, false
			}
		}
	}
	if id != "" && id == s.Profile.Node.ID {
		return s.Profile.Node, false
	}
	return engine.Node{}, false
}

// A subscription may drop the active standby. Its runtime copy still supports
// inspection and testing, but cannot be selected for the next boot.
func (s State) inspectNode(id string) (engine.Node, bool) {
	n, manual := s.node(id)
	if n.ID == "" && id != "" && active() {
		if live := s.inUse().Node; live.ID == id {
			return live, false
		}
	}
	return n, manual
}

func (s State) liveNode(id string) bool {
	return active() && s.inUse().Node.ID == id
}

// all lists the nodes in the order of the page.
func (s State) all() (nodes []engine.Node) {
	for _, g := range s.Groups {
		nodes = append(nodes, g.Nodes...)
	}
	return append(nodes, s.Manual...)
}

func (s *State) addNodes(ns []engine.Node) (int, error) {
	count := 0
	for _, n := range ns {
		if old, _ := s.node(n.ID); old.ID != "" {
			continue
		}
		if s.total() >= maxNodes {
			return 0, errLimit
		}
		if len(s.Manual) >= 256 {
			return 0, engine.ErrSize
		}
		s.Manual = append(s.Manual, n)
		count++
	}
	if count == 0 {
		return 0, errDuplicate
	}
	return count, nil
}

// Editing an imported node makes a local override. Subscription refreshes
// never overwrite manual entries or an already running profile.
func (s *State) saveNode(id string, fields engine.Node) (string, error) {
	old, manual := s.inspectNode(id)
	if id != "" && old.ID == "" {
		return "", errNode
	}
	n, ok := engine.ManualNode(fields)
	if id != "" && !old.Classic() {
		// The page has no form for the other protocols, only for their name.
		n, ok = old.Renamed(fields.Name), true
	}
	if !ok {
		return "", errNode
	}
	if other, isManual := s.node(n.ID); other.ID != "" && isManual && other.ID != id {
		return "", errDuplicate
	}
	if !manual && id == "" {
		if other, _ := s.node(n.ID); other.ID != "" {
			return "", errDuplicate
		}
	}
	// Keep the applied credentials visible until the replacement is applied.
	// Saving a draft must never orphan the only node used at boot.
	if manual && (id == n.ID || (id != s.Profile.Node.ID && !s.liveNode(id))) {
		for i, item := range s.Manual {
			if item.ID == id {
				s.Manual[i] = n
				break
			}
		}
	} else {
		if s.total() >= maxNodes {
			return "", errLimit
		}
		if len(s.Manual) >= 256 {
			return "", engine.ErrSize
		}
		s.Manual = append(s.Manual, n)
	}
	if s.Profile.Node.ID == n.ID {
		s.Profile.Node.Name = n.Name
	}
	return n.ID, save(*s)
}
func (s *State) deleteNode(id string) error {
	if id == "" || s.liveNode(id) || (id == s.Profile.Node.ID && (active() || s.Profile.Settings.Boot)) {
		return errors.New("inUse")
	}
	for i, n := range s.Manual {
		if n.ID == id {
			s.Manual = append(s.Manual[:i], s.Manual[i+1:]...)
			if id == s.Profile.Node.ID {
				s.Profile.Node = engine.Node{}
				s.Profile.Settings.Selected = ""
			}
			return save(*s)
		}
	}
	return errNode
}
