package console

import (
	"context"
	"slices"

	"encoding/json"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/service/access"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

var (
	CallStates     = []string{"running", "completed", "failed", "cancelled", "interrupted"}
	CallSeverities = []string{threat.SeverityInfo, threat.SeverityMedium, threat.SeverityHigh}
)

type CallService struct {
	store *repository.Store
}

func NewCallService(store *repository.Store) *CallService { return &CallService{store: store} }

type CallFilter struct {
	State            string
	MinSeverity      string
	Model            string
	AgentKeyID       string
	TaskID           string
	AgentInstanceID  string
	Lane             string
	Operation        string
	Purpose          string
	Outcome          string
	IncludeAuxiliary bool
}

func (filter CallFilter) validate() error {
	if filter.State != "" && !slices.Contains(CallStates, filter.State) {
		return access.Invalid("invalid_state")
	}
	if filter.MinSeverity != "" && !slices.Contains(CallSeverities, filter.MinSeverity) {
		return access.Invalid("invalid_severity")
	}
	if filter.Lane != "" && !classify.Lane(filter.Lane).Valid() {
		return access.Invalid("invalid_lane")
	}
	if filter.Operation != "" && !classify.Operation(filter.Operation).Valid() {
		return access.Invalid("invalid_operation")
	}
	if filter.Purpose != "" && !classify.Purpose(filter.Purpose).Valid() {
		return access.Invalid("invalid_purpose")
	}
	if filter.Outcome != "" && !classify.Outcome(filter.Outcome).Valid() {
		return access.Invalid("invalid_outcome")
	}
	return nil
}

func (filter CallFilter) repositoryFilter(cursor Cursor) repository.CallFilter {
	converted := repository.CallFilter{
		State: filter.State, TaskID: filter.TaskID, AgentInstanceID: filter.AgentInstanceID, AgentKeyID: filter.AgentKeyID, Model: filter.Model,
		Minimum: filter.MinSeverity, IncludeAuxiliary: filter.IncludeAuxiliary && filter.Lane == "",
		Before: cursor.Before, BeforeID: cursor.BeforeID, Limit: cursor.Fetch(),
	}
	if filter.Lane != "" {
		converted.Lanes = []classify.Lane{classify.Lane(filter.Lane)}
	}
	if filter.Operation != "" {
		converted.Operations = []classify.Operation{classify.Operation(filter.Operation)}
	}
	if filter.Purpose != "" {
		converted.Purposes = []classify.Purpose{classify.Purpose(filter.Purpose)}
	}
	if filter.Outcome != "" {
		converted.Outcomes = []classify.Outcome{classify.Outcome(filter.Outcome)}
	}
	return converted
}

func (service *CallService) List(ctx context.Context, actor access.Actor, projectID string, filter CallFilter, cursor Cursor) (Page[entity.Call], error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return Page[entity.Call]{}, err
	}
	if err := filter.validate(); err != nil {
		return Page[entity.Call]{}, err
	}
	rows, err := service.store.Calls(ctx, projectID, filter.repositoryFilter(cursor))
	if err != nil {
		return Page[entity.Call]{}, err
	}
	return Paginate(rows, cursor, func(call entity.Call) Position {
		return Position{At: call.CreatedAt, ID: call.ID}
	}), nil
}

type CallDetail struct {
	Call      *entity.Call
	Task      *entity.Task
	Instance  *entity.AgentInstance
	Events    []ledger.Event
	Findings  []entity.Finding
	Integrity ledger.ChainReport
}

func (service *CallService) Detail(ctx context.Context, actor access.Actor, projectID, callID string) (*CallDetail, error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return nil, err
	}
	call, err := service.store.Call(ctx, projectID, callID)
	if err != nil {
		return nil, access.Translate(err)
	}
	detail := &CallDetail{Call: call}
	if call.TaskID != "" {
		if task, err := service.store.Task(ctx, projectID, call.TaskID); err == nil {
			detail.Task = task
		}
	}
	if call.AgentInstanceID != "" {
		for _, instance := range mustInstances(ctx, service.store, projectID, call.TaskID) {
			if instance.ID == call.AgentInstanceID {
				detail.Instance = &instance
				break
			}
		}
		events, err := service.store.InstanceEvents(ctx, projectID, call.AgentInstanceID)
		if err != nil {
			return nil, err
		}
		detail.Events = make([]ledger.Event, 0, len(events))
		for _, event := range events {
			if event.CallID == callID {
				detail.Events = append(detail.Events, event)
			}
		}
		if detail.Integrity, err = service.store.VerifyInstance(ctx, projectID, call.AgentInstanceID); err != nil {
			return nil, err
		}
	}
	findings, err := service.store.FindingsOfCalls(ctx, projectID, []string{callID})
	if err != nil {
		return nil, err
	}
	detail.Findings = findings
	return detail, nil
}

type CallAttempt struct {
	Index            int
	ChannelID        string
	ChannelName      string
	ModelID          string
	UpstreamModel    string
	Format           string
	Result           string
	Code             string
	DurationMillis   int
	FirstTokenMillis int
}

func mustInstances(ctx context.Context, store *repository.Store, projectID, taskID string) []entity.AgentInstance {
	if taskID == "" {
		return nil
	}
	instances, err := store.InstancesOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil
	}
	return instances
}

func Attempts(events []ledger.Event) []CallAttempt {
	attempts := []CallAttempt{}
	current := map[string]int{}
	for _, event := range events {
		switch event.Kind {
		case ledger.KindModelAttempt:
			var proposed ledger.ActionProposed
			if err := json.Unmarshal(event.Payload, &proposed); err == nil && proposed.ActionID != "" && proposed.ActionType == ledger.ActionProviderAttempt {
				current[proposed.ActionID] = len(attempts)
				attempts = append(attempts, CallAttempt{
					Index: len(attempts), ChannelID: proposed.ChannelID, ChannelName: proposed.ChannelName,
					ModelID: proposed.ModelID, UpstreamModel: proposed.UpstreamModel, Format: proposed.Format, Result: "running",
				})
				continue
			}
			var executed ledger.ActionExecuted
			if err := json.Unmarshal(event.Payload, &executed); err == nil && executed.ActionID != "" {
				index, found := current[executed.ActionID]
				if !found {
					continue
				}
				attempts[index].Result = "succeeded"
				attempts[index].Code = executed.ErrorCode
				if executed.ErrorCode != "" {
					attempts[index].Result = "failed"
				}
				attempts[index].DurationMillis = executed.DurationMS
				attempts[index].FirstTokenMillis = executed.FirstTokenMS
			}
		}
	}
	return attempts
}
