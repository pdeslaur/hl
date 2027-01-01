package wire

import (
	"strings"
	"time"

	"github.com/pdeslaur/hl/bundle"
)

// Snapshot is what `hl-agent snapshot` writes for hlet: each service the
// agent applied, as its managers and podman report it. Every field is chosen
// one by one: never environment variables, secrets, mounts, logs, a health
// check's output or a command line, any of which may hold a secret.
type Snapshot struct {
	// Taken is when the snapshot was taken.
	Taken time.Time `json:"taken"`
	// AgentSHA256 is the sha256 of the agent that applied last.
	AgentSHA256 string `json:"agentSHA256,omitempty"`
	// Services holds each service's snapshot, by scope.
	Services map[string]ServiceSnapshot `json:"services"`
}

// ServiceSnapshot is a service's units and containers.
type ServiceSnapshot struct {
	// Applied is when the service was last applied.
	Applied time.Time `json:"applied"`
	// User is the service's own user, named after it, when it has one. Its
	// user manager's cgroup holds the service. A service that only places
	// files for another service's user has none.
	User       string              `json:"user,omitempty"`
	Units      []UnitSnapshot      `json:"units,omitempty"`
	Containers []ContainerSnapshot `json:"containers,omitempty"`
	// Errors holds what couldn't be read, such as a manager not answering.
	Errors []string `json:"errors,omitempty"`
}

// UnitSnapshot is a unit's state as systemd reports it.
type UnitSnapshot struct {
	Name    string         `json:"name"`
	Manager bundle.Manager `json:"manager"`
	// Active and Sub are systemd's ActiveState and SubState.
	Active string `json:"active"`
	Sub    string `json:"sub,omitempty"`
	// Since is when the unit last changed state.
	Since time.Time `json:"since,omitzero"`
	// Restarts is how often systemd restarted it, NRestarts.
	Restarts int `json:"restarts"`
	// Job is the number of its queued or running systemd job, such as a
	// start waiting for another unit; 0 without one, or from an older agent.
	Job int `json:"job,omitempty"`
	// Result and ExitStatus are its last run's: systemd's Result, such as
	// "success" or "exit-code", and ExecMainStatus.
	Result     string `json:"result,omitempty"`
	ExitStatus int    `json:"exitStatus"`
	// Undeclared marks a failed unit the service doesn't declare, found in
	// its user manager, such as a container unit quadlet generated for a
	// container the spec no longer has.
	Undeclared bool `json:"undeclared,omitempty"`
}

// Starting reports whether a container's unit is starting it, or waits for
// another unit to. It doesn't count a retry after the container exited: a
// container that crashes at every start would otherwise never be a problem.
func (u UnitSnapshot) Starting() bool {
	switch u.Active {
	case "activating":
		// Between attempts, systemd reports auto-restart, or
		// auto-restart-queued; during one, only the restarts tell.
		return u.Restarts == 0 && !strings.HasPrefix(u.Sub, "auto-restart")
	case "inactive":
		return u.Job != 0
	default:
		return false
	}
}

// ContainerSnapshot is a container as podman inspect reports it.
type ContainerSnapshot struct {
	Name string `json:"name"`
	// Unit is the systemd unit running it, quadlet's.
	Unit       string    `json:"unit,omitempty"`
	State      string    `json:"state"`
	StartedAt  time.Time `json:"startedAt,omitzero"`
	FinishedAt time.Time `json:"finishedAt,omitzero"`
	ExitCode   int       `json:"exitCode"`
	OOMKilled  bool      `json:"oomKilled,omitempty"`
	Restarts   int       `json:"restarts"`
	// Health is its health check's state, if it has one.
	Health *HealthSnapshot `json:"health,omitempty"`
	// Image is the image as configured; ImageID and Digest the one it runs.
	Image   string `json:"image"`
	ImageID string `json:"imageID"`
	Digest  string `json:"digest,omitempty"`
	// Labels holds the image's OCI labels hlet shows: its version,
	// revision, source and creation time.
	Labels map[string]string `json:"labels,omitempty"`
	// CgroupPath is its cgroup, under /sys/fs/cgroup, which hlet samples.
	// It's what the service's user reports, who can forge it.
	CgroupPath string `json:"cgroupPath,omitempty"`
	// User, CapAdd, CapDrop and ReadOnly confirm what the spec asked for.
	// podman reports capabilities against its default set: DropCapability=ALL
	// is each default capability in CapDrop, and a default one added back is
	// missing from CapDrop rather than in CapAdd.
	User     string   `json:"user,omitempty"`
	CapAdd   []string `json:"capAdd,omitempty"`
	CapDrop  []string `json:"capDrop,omitempty"`
	ReadOnly bool     `json:"readOnly,omitempty"`
}

// HealthSnapshot is a container's health check state: never its output.
type HealthSnapshot struct {
	Status        string `json:"status"`
	FailingStreak int    `json:"failingStreak"`
	// LastExitCode is the last check's exit code, if one ran.
	LastExitCode *int `json:"lastExitCode,omitempty"`
}
