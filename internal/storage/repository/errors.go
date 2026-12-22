package repository

import (
	"database/sql"
	"errors"
	"fmt"
)

var ErrVersionConflict = errors.New("record was modified by another session")

var ErrNotFound = errors.New("record not found")

var ErrToolAlreadyClosed = errors.New("the tool action already ended")

var ErrAmbiguousToolCall = errors.New("multiple open tool calls share this id")

var ErrInstanceNotOpen = errors.New("the agent instance is not open")

var ErrInstanceBusy = errors.New("the agent instance still has a running call")

var ErrApprovalNotPending = errors.New("the approval is not pending")

var ErrApprovalConsumed = errors.New("the approval was already consumed")

var ErrTaskNotFound = errors.New("the task does not exist")

var ErrTaskNotOpen = errors.New("the task is not open")

var ErrTaskBusy = errors.New("the task still has a running call")

var ErrRuleLimit = errors.New("the rule limit was reached")

var ErrBuiltinProvider = errors.New("built-in providers cannot be deleted")

var ErrNotBuiltinProvider = errors.New("only built-in providers can be reset")

var ErrAnnotationLimit = errors.New("the project has more corrections than one read can apply")

var ErrLastProjectAdmin = errors.New("the project must keep at least one active administrator")

// ModelNameConflictError says which upstream name the provider catalog already holds, so a batch
// import can report the offending row instead of the whole transaction.
type ModelNameConflictError struct {
	UpstreamName string
}

func (conflict *ModelNameConflictError) Error() string {
	return fmt.Sprintf("a model named %q already exists for the provider", conflict.UpstreamName)
}

// RouteNameConflictError covers both route names and route aliases: both are model names a client
// resolves in one project, so both report the same conflict.
type RouteNameConflictError struct {
	Name string
}

func (conflict *RouteNameConflictError) Error() string {
	return fmt.Sprintf("the model name %q is already taken in this project", conflict.Name)
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// serviceLineageHealth mirrors console.TaskService.Health without importing the service layer.
type serviceLineageHealth = struct {
	Tasks                 int64
	Unresolved            int64
	OpenTasks             int64
	AgentCount            int64
	Assignments           int64
	UnresolvedAssignments int64
	Annotations           int64
	AverageResolutionUS   float64
	P95ResolutionUS       float64
}
