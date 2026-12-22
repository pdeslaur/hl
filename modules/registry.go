package modules

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

// registered maps a module's id to its constructor.
var registered = map[string]func() any{}

// WorkloadKind describes a CLI subsurface for workloads rendered by a
// registered module, such as `hl agent <plan|apply|remove|status>`.
type WorkloadKind struct {
	// Command is the subcommand name under hl, e.g. "agent".
	Command string
	// Module is the registered module id of workloads this command manages,
	// e.g. "agents.agent".
	Module string
	// Short is the one-line description shown in `hl --help`.
	Short string
	// Commands returns the subcommands the module adds to plan, apply, remove
	// and status, such as `hl agent run`. It is optional, and is called once
	// for each hl command tree.
	Commands func() []*cobra.Command
}

var workloadKinds = map[string]WorkloadKind{}

// reservedCommands are top-level hl subcommands that a workload kind may not
// shadow.
var reservedCommands = map[string]bool{
	"apply":   true,
	"backup":  true,
	"check":   true,
	"exec":    true,
	"host":    true,
	"logs":    true,
	"move":    true,
	"plan":    true,
	"remove":  true,
	"restart": true,
	"restore": true,
	"status":  true,
	"stop":    true,
}

// RegisterWorkload registers a CLI subsurface for workloads of k.Module.
func RegisterWorkload(k WorkloadKind) {
	if k.Command == "" {
		panic("workload kind command must not be empty")
	}
	if k.Module == "" {
		panic(fmt.Sprintf("workload kind %s module must not be empty", k.Command))
	}
	if reservedCommands[k.Command] {
		panic(fmt.Sprintf("workload kind %q conflicts with a built-in hl command", k.Command))
	}
	if _, dup := workloadKinds[k.Command]; dup {
		panic(fmt.Sprintf("workload kind %s is registered twice", k.Command))
	}
	workloadKinds[k.Command] = k
}

// WorkloadKinds returns the registered workload subsurfaces, sorted by command.
func WorkloadKinds() []WorkloadKind {
	cmds := make([]string, 0, len(workloadKinds))
	for c := range workloadKinds {
		cmds = append(cmds, c)
	}
	slices.Sort(cmds)
	out := make([]WorkloadKind, len(cmds))
	for i, c := range cmds {
		out[i] = workloadKinds[c]
	}
	return out
}

// ModuleID returns the module id from a raw JSON module or workload object.
func ModuleID(raw json.RawMessage) (string, error) {
	var m struct {
		Module string `json:"module"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	if m.Module == "" {
		return "", fmt.Errorf("no module id")
	}
	return m.Module, nil
}

// Register registers a module under id, from a package's init. A host
// module's id is what an instance names in its `module` field, such as
// time.chrony; a facet's is service.<field>, the service field setting it;
// an implementation of a concept's is <field>.<key>, the key naming it in
// that field.
func Register(id string, new func() any) {
	if _, dup := registered[id]; dup {
		panic(fmt.Sprintf("module %s is registered twice", id))
	}
	if field, ok := strings.CutPrefix(id, "service."); ok {
		if _, ok := new().(Facet); !ok || field == "" {
			panic(fmt.Sprintf("module %s is not a facet", id))
		}
	}
	registered[id] = new
}

// Modules returns the ids of the registered host modules, sorted: what an
// instance names in its `module` field.
func Modules() []string {
	var ids []string
	for id := range registered {
		if _, ok := NewModule(id); ok {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// NewModule returns the host module registered under id, if any.
func NewModule(id string) (Module, bool) {
	new, ok := registered[id]
	if !ok {
		return nil, false
	}
	m, ok := new().(Module)
	return m, ok
}

// Decode returns the host module an instance names, with its options set.
func Decode(raw json.RawMessage) (Module, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	var id string
	if err := json.Unmarshal(fields["module"], &id); err != nil {
		return nil, fmt.Errorf("no module id: %w", err)
	}
	m, ok := NewModule(id)
	if !ok {
		return nil, fmt.Errorf("unknown module %q (known: %v)", id, Modules())
	}
	delete(fields, "module")
	opts, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}

	if err := Strict(opts, m); err != nil {
		return nil, fmt.Errorf("module %s: %w", id, err)
	}
	return m, nil
}
