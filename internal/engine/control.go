package engine

import (
	"commandmanager.local/core/internal/processcontrol"
	"errors"
)

// Graceful requests use a separate journal so old executors can never mistake
// a graceful request for their legacy force-only stop.json protocol.
func (c *Client) StopGracefully(id string) (string, error) {
	state, err := c.readState(id)
	if err != nil {
		return "", err
	}
	if terminalStatus(state.Run.Status) {
		return "", nil
	}
	if state.Run.Status == "unknown" {
		return "", errors.New("runNotOwned")
	}
	if state.ControlVersion != 1 {
		return "", errors.New("processGracefulUnsupported")
	}
	requestID := ID()
	err = atomicJSON(c.runPath(id, "graceful.json"), map[string]string{"id": requestID})
	return requestID, err
}

func (c *Client) GracefulError(id, requestID string) string {
	state, err := c.readState(id)
	if err != nil {
		return "runNotOwned"
	}
	if state.ControlRequestID == requestID {
		return state.ControlError
	}
	return ""
}

// ConfirmProcess requires executor-owned membership. Display attribution from
// command lines or ancestry alone is not sufficient for a stop operation.
func (c *Client) ConfirmProcess(id string, target processcontrol.Target) bool {
	state, err := c.readState(id)
	if err != nil || !activeStatus(state.Run.Status) || state.ControlVersion != 1 {
		return false
	}
	if processcontrol.Verify(target) != nil {
		return false
	}
	return groupContains(state, target)
}

// MatchesRunRoot checks display attribution against the executor's recorded
// process identity. The PID alone can belong to a newer, unrelated process.
// This does not confer control or change an unknown run's ownership.
func MatchesRunRoot(directory, id string, target processcontrol.Target) bool {
	if !validID.MatchString(id) || target.PID <= 0 || target.StartedAt == "" {
		return false
	}
	var state executionState
	c := Client{dir: directory}
	if readJSON(c.runPath(id, "state.json"), &state) != nil {
		return false
	}
	return state.Schema == ExecutionSchema && state.Run.ID == id &&
		state.Run.PID == target.PID && state.ProcessIdentity == target.StartedAt &&
		(activeStatus(state.Run.Status) || state.Run.Status == "unknown")
}

// Resource inspection must not create directories or change their ACLs.
func ConfirmRunProcess(directory, id string, target processcontrol.Target) bool {
	return (&Client{dir: directory}).ConfirmProcess(id, target)
}
