package guiro

import "encoding/json"

// Rect is a rectangle in screen or window coordinates (contracts.md §1).
type Rect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// Node is one element of the GUI tree (contracts.md §1). Fields the OS did
// not give are empty.
type Node struct {
	Role         string   `json:"role"`
	NativeRole   string   `json:"native_role,omitempty"`
	Source       string   `json:"source,omitempty"`
	Confidence   float64  `json:"confidence,omitempty"`
	Name         string   `json:"name,omitempty"`
	Description  string   `json:"description,omitempty"`
	Value        string   `json:"value,omitempty"`
	NativeID     string   `json:"native_id,omitempty"`
	Class        string   `json:"class,omitempty"`
	App          string   `json:"app,omitempty"`
	PID          int      `json:"pid,omitempty"`
	Bounds       *Rect    `json:"bounds,omitempty"`
	WindowBounds *Rect    `json:"window_bounds,omitempty"`
	States       []string `json:"states,omitempty"`
	Actions      []string `json:"actions,omitempty"`
	ChildCount   int      `json:"child_count"`
	Children     []Node   `json:"children,omitempty"`
	// Sources lists where an application's elements come from (GET /v1/apps).
	Sources []string `json:"sources,omitempty"`

	// HasValue tells an empty value ("value": "") from no value at all.
	HasValue bool `json:"-"`
}

// UnmarshalJSON records whether "value" was present.
func (n *Node) UnmarshalJSON(data []byte) error {
	type plain Node
	var aux struct {
		plain
		Value *string `json:"value"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*n = Node(aux.plain)
	if aux.Value != nil {
		n.Value, n.HasValue = *aux.Value, true
	}
	return nil
}

// Has reports whether the node has the state (e.g. "enabled", "checked").
func (n *Node) Has(state string) bool {
	for _, s := range n.States {
		if s == state {
			return true
		}
	}
	return false
}

// Text is the node's value if it has one, otherwise its name (§11.3).
func (n *Node) Text() string {
	if n.HasValue {
		return n.Value
	}
	return n.Name
}

// ActionResult is the result of an action (contracts.md §4). Target is nil
// for input sent to the focus without a selector.
type ActionResult struct {
	OK     bool   `json:"ok"`
	Action string `json:"action"`
	Via    string `json:"via"`
	Target *Node  `json:"target,omitempty"`
}

// Health is the answer of GET /v1/health.
type Health struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
	PID      int    `json:"pid"`
	Fixture  bool   `json:"fixture"`
	// Features the server offers beyond protocol 1: "marks", "record".
	Features []string `json:"features"`
}

// SelectorReport is the answer of SelectorFor and friends.
type SelectorReport struct {
	Selector     string   `json:"selector"`
	Unique       bool     `json:"unique"`
	Alternatives []string `json:"alternatives"`
}

// DoctorReport is the answer of GET /v1/doctor.
type DoctorReport struct {
	Checks []DoctorCheck `json:"checks"`
}

// DoctorCheck is one check of `guiro doctor`.
type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}
