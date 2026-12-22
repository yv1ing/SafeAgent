// Package testkit holds the shared fixtures of the unit tests: an in-memory task repository and
// fake upstream servers for each protocol.
package testkit

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/llm/provider"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

// InstanceSecret is the encryption key the in-memory fixture seals channel credentials with. It is a
// fixture value and never names a real deployment.
const InstanceSecret = "0123456789abcdef0123456789abcdef"

type MemoryQuota struct {
	Used     int64
	Reserved int64
}

// Memory is a single-project, single-key in-memory store. It implements the pipeline persistence
// port and projects calls from appended events the same way the database does.
type Memory struct {
	mu        sync.Mutex
	Key       *entity.AgentKey
	Proj      *entity.Project
	RuleList  []entity.Rule
	Route     *entity.Route
	Targets   []entity.RouteTarget
	Aliases   []entity.RouteAlias
	Providers []entity.Provider
	Models    []entity.Model
	Channel   []entity.Channel
	Overrides []entity.CapabilityOverride
	Secrets   []entity.ChannelKey
	Registry  *provider.Registry

	Tasks        map[string]*entity.Task
	Turns        map[string]*entity.Turn
	Definitions  map[string]*entity.AgentDefinition
	Instances    map[string]*entity.AgentInstance
	States       map[string]*state.State
	Calls        []*entity.Call
	Fingerprints []entity.CallFingerprint
	ToolRows     map[string]*entity.ToolCall
	AttemptRows  map[string]map[int]*entity.ModelAttempt
	Events       []ledger.Event
	TaskEvents   []ledger.Event
	Authority    map[string]*authority.State
	Refs         map[string]map[string]ledger.ContentRef
	Objects      map[string]map[string][]byte
	Sealed       []string
	OnSeal       func(call *entity.Call)
	FailAppend   func(ledger.Batch) error
	SealError    error
	Settled      []int64
	Reserved     []int64
	Quota        map[string]MemoryQuota
	FailCreate   bool
	Policy       *entity.PolicyVersion
}

func NewMemory(upstreamURL, upstreamFormat string) *Memory {
	sealed, _ := secure.SealContext([]byte(InstanceSecret), []byte("sk-upstream"), []byte("channel-key:ck_1"))
	registry := ProviderRegistry(upstreamFormat, upstreamURL)
	spec, _ := registry.Get("test")
	endpoints, _ := provider.MarshalEndpoints(spec)
	return &Memory{
		Key:      &entity.AgentKey{ID: "key_1", ProjectID: "project_1", Enabled: true, Hash: secure.Digest("agent-key"), Role: "agent"},
		Proj:     &entity.Project{ID: "project_1", Name: "test", RetentionDays: 30, RequestsPerMinute: 1000, Concurrency: 100, RulesVersion: 1, CoverageThreshold: 0.9},
		RuleList: []entity.Rule{{ID: "r1", ProjectID: "project_1", Kind: "builtin", Detector: "email", Label: "EMAIL", Action: "replace", Enabled: true, Version: 1}},
		Route:    &entity.Route{ID: "route_1", ProjectID: "project_1", Name: "gpt-5", Enabled: true, Version: 1},
		Targets: []entity.RouteTarget{{
			ID: "target_1", RouteID: "route_1", ChannelID: "channel_1", ModelID: "model_1", Priority: 1, Weight: 1, Enabled: true,
		}},
		Providers: []entity.Provider{{ID: "test", Source: entity.ProviderBuiltin, Label: spec.Label, Endpoints: endpoints, Enabled: true, Version: 1}},
		Models: []entity.Model{{
			ID: "model_1", ProviderID: "test", UpstreamName: "gpt-5-upstream", Kind: entity.ModelGeneration,
			InputPrice: 1_000_000, OutputPrice: 2_000_000, Currency: "USD", Enabled: true, Version: 1,
		}},
		Channel:  []entity.Channel{{ID: "channel_1", Name: "mock", ProviderID: "test", Enabled: true, Version: 1, AllowPrivateNetwork: true}},
		Secrets:  []entity.ChannelKey{{ID: "ck_1", ChannelID: "channel_1", Secret: sealed, Enabled: true}},
		Registry: registry,
		Tasks:    map[string]*entity.Task{}, Turns: map[string]*entity.Turn{},
		Definitions: map[string]*entity.AgentDefinition{}, Instances: map[string]*entity.AgentInstance{},
		States: map[string]*state.State{}, ToolRows: map[string]*entity.ToolCall{},
		AttemptRows: map[string]map[int]*entity.ModelAttempt{},
		Authority:   map[string]*authority.State{},
		Refs:        map[string]map[string]ledger.ContentRef{}, Objects: map[string]map[string][]byte{},
	}
}

func (store *Memory) SetProvider(spec provider.ProviderSpec) {
	endpoints, _ := provider.MarshalEndpoints(spec)
	store.Registry = provider.NewRegistry(spec)
	store.Providers = []entity.Provider{{ID: spec.ID, Source: entity.ProviderBuiltin, Label: spec.Label, Endpoints: endpoints, Enabled: true, Version: 1}}
}

func (store *Memory) AgentKeyByHash(_ context.Context, hash string) (*entity.AgentKey, error) {
	if store.Key == nil || store.Key.Hash != hash {
		return nil, repository.ErrNotFound
	}
	return store.Key, nil
}

func (store *Memory) TouchAgentKey(context.Context, string) {}

func (store *Memory) Project(context.Context, string) (*entity.Project, error) {
	return store.Proj, nil
}

func (store *Memory) Rules(context.Context, string) ([]entity.Rule, error) {
	return store.RuleList, nil
}

func (store *Memory) Routes(_ context.Context, _ string, includeDeleted bool) ([]repository.RouteRecord, error) {
	if store.Route == nil || (!includeDeleted && store.Route.DeletedAt != nil) {
		return []repository.RouteRecord{}, nil
	}
	return []repository.RouteRecord{{Route: *store.Route, Targets: store.mergeTargets(), Aliases: store.Aliases}}, nil
}

func (store *Memory) ResolveRoute(_ context.Context, _, name string) (repository.RouteResolution, error) {
	if store.Route == nil || store.Route.DeletedAt != nil {
		return repository.RouteResolution{}, repository.ErrNotFound
	}
	if store.Route.Enabled && store.Route.Name == name {
		return repository.RouteResolution{Route: *store.Route, Targets: store.mergeTargets(), Resolution: repository.ResolutionExact}, nil
	}
	for _, alias := range store.Aliases {
		if alias.Alias == name && alias.RouteID == store.Route.ID && store.Route.Enabled {
			return repository.RouteResolution{Route: *store.Route, Targets: store.mergeTargets(), Resolution: repository.ResolutionAlias}, nil
		}
	}
	return repository.RouteResolution{}, repository.ErrNotFound
}

func (store *Memory) DefaultRoute(_ context.Context, _ string) (repository.RouteResolution, error) {
	if store.Route == nil || store.Proj.DefaultRouteID == "" || store.Proj.DefaultRouteID != store.Route.ID || !store.Route.Enabled {
		return repository.RouteResolution{}, repository.ErrNotFound
	}
	return repository.RouteResolution{Route: *store.Route, Targets: store.mergeTargets(), Resolution: repository.ResolutionFallback}, nil
}

func (store *Memory) RouteCandidates(_ context.Context, routeID string) ([]repository.RouteTarget, error) {
	if store.Route == nil || store.Route.ID != routeID {
		return nil, repository.ErrNotFound
	}
	return store.mergeTargets(), nil
}

func (store *Memory) mergeTargets() []repository.RouteTarget {
	result := make([]repository.RouteTarget, 0, len(store.Targets))
	for _, target := range store.Targets {
		if !target.Enabled || target.RouteID != store.Route.ID {
			continue
		}
		channel, found := store.channelByID(target.ChannelID)
		if !found || !channel.Enabled || channel.DeletedAt != nil {
			continue
		}
		model, found := store.modelByID(target.ModelID)
		if !found || !model.Enabled || model.DeletedAt != nil {
			continue
		}
		entry, found := store.providerByID(channel.ProviderID)
		if !found || !entry.Enabled {
			continue
		}
		result = append(result, repository.RouteTarget{Target: target, Channel: channel, Model: model, Provider: entry})
	}
	return result
}

func (store *Memory) channelByID(id string) (entity.Channel, bool) {
	for _, channel := range store.Channel {
		if channel.ID == id {
			return channel, true
		}
	}
	return entity.Channel{}, false
}

func (store *Memory) modelByID(id string) (entity.Model, bool) {
	for _, model := range store.Models {
		if model.ID == id {
			return model, true
		}
	}
	return entity.Model{}, false
}

func (store *Memory) providerByID(id string) (entity.Provider, bool) {
	for _, entry := range store.Providers {
		if entry.ID == id {
			return entry, true
		}
	}
	return entity.Provider{}, false
}

func (store *Memory) EnabledChannelKeys(context.Context) ([]entity.ChannelKey, error) {
	keys := make([]entity.ChannelKey, 0, len(store.Secrets))
	for _, secret := range store.Secrets {
		channel, found := store.channelByID(secret.ChannelID)
		if found && channel.Enabled && secret.Enabled {
			keys = append(keys, secret)
		}
	}
	return keys, nil
}

func (store *Memory) CapabilityOverrides(_ context.Context, channelIDs []string) ([]entity.CapabilityOverride, error) {
	wanted := map[string]bool{}
	for _, id := range channelIDs {
		wanted[id] = true
	}
	overrides := make([]entity.CapabilityOverride, 0, len(store.Overrides))
	for _, override := range store.Overrides {
		if wanted[override.ChannelID] {
			overrides = append(overrides, override)
		}
	}
	return overrides, nil
}

func (store *Memory) AddCapabilityOverride(_ context.Context, override entity.CapabilityOverride) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	for index := range store.Overrides {
		existing := store.Overrides[index]
		if existing.ChannelID == override.ChannelID && existing.ModelID == override.ModelID && existing.Format == override.Format && existing.Field == override.Field {
			store.Overrides[index].Reason = override.Reason
			return nil
		}
	}
	if override.CreatedAt.IsZero() {
		override.CreatedAt = time.Now().UTC()
	}
	store.Overrides = append(store.Overrides, override)
	return nil
}

func (store *Memory) DeleteResponse(ctx context.Context, _, responseID string) error {
	call, err := store.CallByResponseID(ctx, "", responseID)
	if err != nil {
		return err
	}
	_, err = store.Append(ctx, ledger.Batch{
		InstanceID: call.AgentInstanceID, ProjectID: call.ProjectID, TaskID: call.TaskID, TurnID: call.TurnID,
		Events: []ledger.Draft{{
			Kind: ledger.KindResponseDeleted, Boundary: ledger.BoundaryControl,
			Actor: ledger.ActorGateway, CallID: call.ID, At: time.Now().UTC(),
			Payload: ledger.ResponseDeleted{ResponseID: responseID},
		}},
	})
	return err
}

func (store *Memory) ReserveTokens(_ context.Context, _ string, estimate, limit int64) (bool, time.Time, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	now := time.Now().UTC()
	if estimate < 0 {
		return false, now, repository.ErrNegativeTokens
	}
	store.Reserved = append(store.Reserved, estimate)
	day := now.Format("2006-01-02")
	quota := store.Quota[day]
	if limit > 0 && quota.Used+quota.Reserved+estimate > limit {
		return false, now, nil
	}
	if store.Quota == nil {
		store.Quota = map[string]MemoryQuota{}
	}
	if limit > 0 || quota.Used+quota.Reserved > 0 || estimate > 0 {
		quota.Reserved += estimate
		store.Quota[day] = quota
	}
	return true, now, nil
}

func (store *Memory) SettleTokens(_ context.Context, _ string, day time.Time, estimate, actual int64) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if estimate < 0 || actual < 0 {
		return repository.ErrNegativeTokens
	}
	store.Settled = append(store.Settled, actual)
	key := day.UTC().Format("2006-01-02")
	if store.Quota == nil {
		store.Quota = map[string]MemoryQuota{}
	}
	quota := store.Quota[key]
	quota.Used += actual
	quota.Reserved = max(quota.Reserved-estimate, 0)
	store.Quota[key] = quota
	return nil
}

func (store *Memory) ActivePolicy(context.Context, string) (*entity.PolicyVersion, error) {
	return store.Policy, nil
}

func (store *Memory) EnsureAssignment(_ context.Context, projectID, agentKeyID string, resolution lineage.Resolution, definition entity.AgentDefinition, goal string) (*repository.Assignment, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.FailCreate {
		return nil, context.DeadlineExceeded
	}
	now := time.Now().UTC()
	task := store.Tasks[resolution.TaskID]
	if task != nil && task.State != "open" {
		resolution.TaskID, resolution.TurnID, resolution.InstanceID = "", "", ""
		resolution.ParentInstanceID, resolution.Delegation, resolution.DelegationToolCallID = "", false, ""
		resolution.NewTask, resolution.NewTurn, resolution.NewInstance = true, true, true
		task = nil
	}
	if task == nil {
		kind := "main"
		if resolution.Auxiliary {
			kind = "auxiliary"
		}
		threshold := store.Proj.CoverageThreshold
		if threshold <= 0 {
			threshold = 0.9
		}
		task = &entity.Task{
			ID: lineage.NewID("tsk"), ProjectID: projectID, AgentKeyID: agentKeyID, Kind: kind,
			State: "open", Unresolved: resolution.Unresolved, Goal: goal,
			Verdict: "unknown", Coverage: 1, CoverageThreshold: threshold,
			FirstEventAt: now, LastEventAt: now, CreatedAt: now,
		}
		store.Tasks[task.ID] = task
		resolution.TaskID = task.ID
	}
	storedDefinition := store.Definitions[definition.Fingerprint]
	if storedDefinition == nil {
		definition.ID = lineage.NewID("agd")
		definition.ProjectID = projectID
		definition.FirstSeenAt, definition.LastSeenAt = now, now
		store.Definitions[definition.Fingerprint] = &definition
		storedDefinition = &definition
	} else {
		storedDefinition.LastSeenAt = now
		if !definition.Stable {
			storedDefinition.Stable = false
		}
	}
	turn := store.Turns[resolution.TurnID]
	if turn == nil {
		var ordinal int64
		for _, candidate := range store.Turns {
			if candidate.TaskID == task.ID && candidate.Ordinal > ordinal {
				ordinal = candidate.Ordinal
			}
		}
		turn = &entity.Turn{
			ID: lineage.NewID("trn"), TaskID: task.ID, ProjectID: projectID, Ordinal: ordinal + 1,
			State: "open", Goal: goal, StartedAt: now,
		}
		store.Turns[turn.ID] = turn
		resolution.TurnID = turn.ID
	} else if resolution.Duplicate {
		turn.DuplicateCount++
	}
	previous := store.Instances[resolution.InstanceID]
	if previous != nil && previous.State != "open" {
		resolution.InstanceID = ""
		resolution.NewInstance = true
	}
	instance := store.Instances[resolution.InstanceID]
	if instance == nil {
		kind := string(lineage.InstanceKindMain)
		parentInstanceID := resolution.ParentInstanceID
		delegationCallID := ""
		if resolution.Delegation {
			delegationCallID = resolution.DelegationToolCallID
			if delegationCallID == "" {
				delegationCallID = resolution.ParentCallID
			}
			kind = string(lineage.InstanceKindSubagent)
		} else if previous != nil && previous.Kind != "" {
			kind = previous.Kind
			if previous.Kind != string(lineage.InstanceKindMain) {
				parentInstanceID, delegationCallID = previous.ParentInstanceID, previous.DelegationCallID
			}
		} else if task.Kind == "auxiliary" {
			kind = string(lineage.InstanceKindAuxiliary)
		}
		origin := string(resolution.Origin)
		if origin == "" {
			origin = string(lineage.OriginNone)
		}
		instance = &entity.AgentInstance{
			ID: lineage.NewID("agi"), ProjectID: projectID, TaskID: task.ID, TurnID: turn.ID,
			DefinitionID: storedDefinition.ID, ParentInstanceID: parentInstanceID,
			DelegationCallID: delegationCallID, Kind: kind, Origin: origin,
			State: "open", Coverage: 1, Verdict: "unknown", FirstEventAt: now, LastEventAt: now, CreatedAt: now,
		}
		store.Instances[instance.ID] = instance
		store.States[instance.ID] = state.New(instance.ID, task.ID, projectID)
		resolution.InstanceID = instance.ID
		resolution.NewInstance = true
		if task.RootInstanceID == "" {
			task.RootInstanceID = instance.ID
		}
		if turn.InstanceID == "" {
			turn.InstanceID = instance.ID
		}
	}
	assignment := &repository.Assignment{Task: *task, Turn: *turn, Definition: *storedDefinition, Instance: *instance, Resolution: resolution}
	return assignment, nil
}

func (store *Memory) Append(_ context.Context, batch ledger.Batch) (repository.AppendResult, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.FailCreate || store.SealError != nil {
		if store.SealError != nil {
			return repository.AppendResult{}, store.SealError
		}
		return repository.AppendResult{}, context.DeadlineExceeded
	}
	if store.FailAppend != nil {
		if err := store.FailAppend(batch); err != nil {
			return repository.AppendResult{}, err
		}
	}
	instance := store.Instances[batch.InstanceID]
	if len(batch.Events) > 0 {
		if instance == nil {
			return repository.AppendResult{}, repository.ErrNotFound
		}
		if instance.State != "open" {
			return repository.AppendResult{}, repository.ErrInstanceNotOpen
		}
	}
	for _, reference := range batch.ContentRefs {
		if err := repository.ValidateContentRefLabel(reference.Integrity, reference.Confidentiality, reference.Taint); err != nil {
			return repository.AppendResult{}, err
		}
	}
	taskEvents, taskState, err := store.prepareTaskEvents(batch)
	if err != nil {
		return repository.AppendResult{}, err
	}
	events, err := store.prepareInstanceEvents(batch, instance)
	if err != nil {
		return repository.AppendResult{}, err
	}
	if len(taskEvents) > 0 {
		store.TaskEvents = append(store.TaskEvents, taskEvents...)
		store.Authority[batch.TaskID] = taskState
	}
	if store.Refs[batch.ProjectID] == nil {
		store.Refs[batch.ProjectID] = map[string]ledger.ContentRef{}
		store.Objects[batch.ProjectID] = map[string][]byte{}
	}
	for _, reference := range batch.ContentRefs {
		store.Refs[batch.ProjectID][reference.ID] = reference
	}
	for _, object := range batch.Objects {
		store.Objects[batch.ProjectID][object.Hash] = object.Bytes
	}
	for _, event := range events {
		store.Events = append(store.Events, event)
		if err := store.project(event); err != nil {
			return repository.AppendResult{}, err
		}
	}
	if instance != nil && len(events) > 0 {
		instance.EventCount = int64(events[len(events)-1].Seq)
		instance.LastEventAt = time.Now().UTC()
	}
	if current := store.States[batch.InstanceID]; instance != nil && current != nil {
		instance.Coverage, instance.Risk = current.Coverage, current.Risk.Score
		instance.ExpectedBoundaries, instance.ObservedBoundaries, instance.CaptureGaps = current.Expected, current.Observed, current.Gaps
		instance.MaxSeverity = current.Risk.MaxSeverity
		instance.ChainHead = current.HeadEvent
		threshold := 0.9
		if task := store.Tasks[instance.TaskID]; task != nil {
			threshold = task.CoverageThreshold
		}
		instance.Verdict = threat.Assess(threat.Assessment{
			MaxSeverity: instance.MaxSeverity, Coverage: current.Coverage,
			Threshold: threshold, Gaps: current.Gaps,
		}).Value
		if !current.Open {
			instance.State = "ended"
			ended := instance.LastEventAt
			instance.EndedAt = &ended
		}
	}
	if instance != nil {
		if task := store.Tasks[instance.TaskID]; task != nil {
			task.LastEventAt = instance.LastEventAt
			expected, observed, gaps := int64(0), int64(0), int64(0)
			risk, severity, verdict, open := 0.0, "", threat.VerdictSafe, false
			instances := 0
			for _, value := range store.Instances {
				if value.TaskID != task.ID {
					continue
				}
				instances++
				expected += value.ExpectedBoundaries
				observed += value.ObservedBoundaries
				gaps += value.CaptureGaps
				risk += value.Risk
				severity = threat.StrongerSeverity(severity, value.MaxSeverity)
				verdict = threat.StrongerVerdict(verdict, value.Verdict)
				open = open || value.State == "open"
			}
			task.Coverage, task.Risk, task.MaxSeverity = 1, risk, severity
			if total := expected + gaps; total > 0 {
				task.Coverage = float64(observed) / float64(total)
			}
			if instances == 0 || task.Unresolved {
				verdict = threat.VerdictUnknown
			}
			task.Verdict = verdict
			if open {
				task.State = "open"
			} else if task.State != "ended" {
				task.State = "ended"
			}
		}
	}
	result := repository.AppendResult{}
	if instance != nil && len(events) > 0 {
		result.Instance, result.Events = *instance, len(events)
	}
	result.TaskEvents = len(taskEvents)
	return result, nil
}

func (store *Memory) prepareTaskEvents(batch ledger.Batch) ([]ledger.Event, *authority.State, error) {
	if len(batch.TaskEvents) == 0 {
		return nil, nil, nil
	}
	task := store.Tasks[batch.TaskID]
	if task == nil {
		return nil, nil, repository.ErrNotFound
	}
	if task.State != "open" {
		return nil, nil, repository.ErrTaskNotOpen
	}
	current := store.Authority[batch.TaskID]
	if current == nil {
		current = authority.New(batch.TaskID, batch.ProjectID)
	}
	previous := ""
	seq := int64(0)
	for _, event := range store.TaskEvents {
		if event.TaskID == batch.TaskID {
			previous, seq = event.Hash, event.Seq
		}
	}
	events := make([]ledger.Event, 0, len(batch.TaskEvents))
	for _, draft := range batch.TaskEvents {
		if err := repository.ValidateTaskDraft(batch, draft); err != nil {
			return nil, nil, err
		}
		seq++
		id := draft.ID
		if id == "" {
			id = ledger.NewID("evt")
		}
		payload, err := ledger.Marshal(draft.Payload)
		if err != nil {
			return nil, nil, err
		}
		event := ledger.Event{
			ID: id, TaskID: batch.TaskID, ProjectID: batch.ProjectID, InstanceID: batch.InstanceID, Seq: seq,
			Kind: draft.Kind, Boundary: draft.Boundary, Actor: draft.Actor, Principal: draft.Principal,
			CallID: draft.CallID, ActionID: draft.ActionID, At: draft.At, Checks: draft.Checks,
			Payload: payload, PrevHash: previous,
		}
		if event.At.IsZero() {
			event.At = time.Now().UTC()
		}
		if err := ledger.Seal(&event); err != nil {
			return nil, nil, err
		}
		next, err := authority.Reduce(current, &event)
		if err != nil {
			return nil, nil, err
		}
		current = next
		events = append(events, event)
		previous = event.Hash
	}
	return events, current, nil
}

func (store *Memory) prepareInstanceEvents(batch ledger.Batch, instance *entity.AgentInstance) ([]ledger.Event, error) {
	if len(batch.Events) == 0 {
		return nil, nil
	}
	current := store.States[batch.InstanceID]
	if current == nil {
		taskID := batch.TaskID
		if instance != nil && instance.TaskID != "" {
			taskID = instance.TaskID
		}
		current = state.New(batch.InstanceID, taskID, batch.ProjectID)
	}
	previous := ""
	seq := int64(0)
	for _, event := range store.Events {
		if event.InstanceID == batch.InstanceID {
			previous, seq = event.Hash, event.Seq
		}
	}
	events := make([]ledger.Event, 0, len(batch.Events))
	for _, draft := range batch.Events {
		if err := repository.ValidateAgentDraft(batch, draft); err != nil {
			return nil, err
		}
		if draft.Kind == ledger.KindToolResultObserved && draft.ActionID != "" {
			row := store.ToolRows[draft.ActionID]
			if row == nil || (row.Lifecycle != "proposed" && row.Lifecycle != "authorized") {
				return nil, repository.ErrToolAlreadyClosed
			}
		}
		seq++
		id := draft.ID
		if id == "" {
			id = ledger.NewID("evt")
		}
		payload, err := ledger.Marshal(draft.Payload)
		if err != nil {
			return nil, err
		}
		taskID, turnID := draft.TaskID, draft.TurnID
		if taskID == "" {
			taskID = batch.TaskID
		}
		if turnID == "" {
			turnID = batch.TurnID
		}
		event := ledger.Event{
			ID: id, TaskID: taskID, TurnID: turnID, InstanceID: batch.InstanceID, ProjectID: batch.ProjectID, Seq: seq,
			Kind: draft.Kind, Boundary: draft.Boundary, Actor: draft.Actor, Principal: draft.Principal,
			CallID: draft.CallID, ActionID: draft.ActionID, At: draft.At, Inputs: draft.Inputs,
			Outputs: draft.Outputs, Checks: draft.Checks,
			Capture: draft.Capture, Payload: payload, PrevHash: previous,
		}
		if event.At.IsZero() {
			event.At = time.Now().UTC()
		}
		if err := ledger.Seal(&event); err != nil {
			return nil, err
		}
		next, err := state.Reduce(current, &event)
		if err != nil {
			return nil, err
		}
		current = next
		events = append(events, event)
		previous = event.Hash
	}
	return events, nil
}

func (store *Memory) project(event ledger.Event) error {
	current := store.States[event.InstanceID]
	if current == nil {
		current = state.New(event.InstanceID, event.TaskID, store.Proj.ID)
	}
	after, err := state.Reduce(current, &event)
	if err != nil {
		return err
	}
	store.States[event.InstanceID] = after
	if event.Kind == ledger.KindModelAttempt {
		store.projectAttempt(event)
	}
	if event.Kind == ledger.KindToolCallProposed {
		payload, err := ledger.DecodePayload[ledger.ActionProposed](&event)
		if err == nil {
			execution := payload.ToolExecution
			if execution == "" {
				execution = "client"
			}
			store.ToolRows[payload.ActionID] = &entity.ToolCall{
				ID: payload.ActionID, ProjectID: event.ProjectID, TaskID: event.TaskID, TurnID: event.TurnID,
				AgentInstanceID: event.InstanceID, ModelCallID: payload.CallID, ToolCallID: payload.ToolCallID,
				Name: payload.ToolName, Kind: payload.ToolKind, Execution: execution,
				ArgumentsContent: payload.ArgumentsContent, ArgumentsHash: payload.ArgumentsHash,
				Target: payload.Target, Sink: payload.Sink, InvocationHash: payload.InvocationHash,
				RequiredCapabilities: payload.RequiredCapabilities, Lifecycle: "proposed",
				CreatedAt: event.At, UpdatedAt: event.At,
			}
		}
	}
	if row := store.ToolRows[event.ActionID]; row != nil {
		updateToolRow(row, &event)
	}
	id := projection.CallID(event)
	if id == "" {
		return nil
	}
	call := store.callByID(id)
	terminated := call != nil && call.TerminatedAt != nil
	updated, changed, err := projection.ApplyCall(call, event, after)
	if err != nil || !changed || updated == nil {
		return err
	}
	if call == nil {
		store.Calls = append(store.Calls, updated)
	}
	if updated.TerminatedAt != nil && !terminated {
		store.Sealed = append(store.Sealed, updated.ID)
		if store.OnSeal != nil {
			store.OnSeal(updated)
		}
	}
	return nil
}

// projectAttempt mirrors the production provider-attempt projection. The attempt number names the
// row, so an earlier failover attempt and the terminal attempt cannot update each other.
func (store *Memory) projectAttempt(event ledger.Event) {
	var executed ledger.ActionExecuted
	if err := json.Unmarshal(event.Payload, &executed); err == nil && executed.ActionType == ledger.ActionProviderAttempt && executed.Outcome != "" {
		rows := store.AttemptRows[executed.CallID]
		attempt := executed.Attempt
		if attempt == 0 {
			for number := range rows {
				attempt = max(attempt, number)
			}
		}
		if row := rows[attempt]; row != nil {
			row.Result = projection.AttemptResult(executed)
			row.ErrorCode = executed.ErrorCode
			row.DurationMilliseconds = executed.DurationMS
		}
		return
	}
	var proposed ledger.ActionProposed
	if err := json.Unmarshal(event.Payload, &proposed); err != nil || proposed.ActionType != ledger.ActionProviderAttempt || proposed.Attempt <= 0 {
		return
	}
	rows := store.AttemptRows[proposed.CallID]
	if rows == nil {
		rows = map[int]*entity.ModelAttempt{}
		store.AttemptRows[proposed.CallID] = rows
	}
	if rows[proposed.Attempt] == nil {
		rows[proposed.Attempt] = &entity.ModelAttempt{
			CallID: proposed.CallID, Attempt: proposed.Attempt, ChannelID: proposed.ChannelID,
			ChannelName: proposed.ChannelName, ModelID: proposed.ModelID, UpstreamModel: proposed.UpstreamModel,
			Format: proposed.Format, Result: "running", CreatedAt: event.At,
		}
	}
}

// updateToolRow mirrors the production tool lifecycle projection, so a test store shows the same
// terminal state for an authorized, refused or failed action.
func updateToolRow(row *entity.ToolCall, event *ledger.Event) {
	switch event.Kind {
	case ledger.KindToolCallAuthorized:
		payload, err := ledger.DecodePayload[ledger.ActionAuthorized](event)
		if err != nil {
			return
		}
		if payload.Decision == "allow" {
			row.Lifecycle = "authorized"
		} else if payload.Decision == "block" {
			row.Lifecycle = "blocked"
		} else if payload.Decision == "require_approval" {
			row.Lifecycle = "awaiting_approval"
		}
	case ledger.KindToolCallExecuted:
		payload, err := ledger.DecodePayload[ledger.ActionExecuted](event)
		if err != nil {
			return
		}
		switch {
		case payload.Blocked:
			row.Lifecycle = "blocked"
		case payload.ErrorCode != "":
			row.Lifecycle = "failed"
		default:
			row.Lifecycle = "executed"
		}
		row.ErrorCode = payload.ErrorCode
	case ledger.KindToolCallUnobserved:
		payload, err := ledger.DecodePayload[ledger.ToolUnobserved](event)
		if err != nil {
			return
		}
		row.Lifecycle = "unobserved"
		row.ErrorCode = payload.Reason
	default:
		return
	}
	row.UpdatedAt = event.At
}

func (store *Memory) ContentText(_ context.Context, projectID, contentID string) ([]byte, string, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	reference, found := store.Refs[projectID][contentID]
	if !found {
		return nil, "", repository.ErrNotFound
	}
	content, found := store.Objects[projectID][reference.ObjectHash]
	if !found {
		return nil, "", repository.ErrNotFound
	}
	return content, reference.MediaType, nil
}

func (store *Memory) ContentTexts(_ context.Context, projectID string, contentIDs []string) (map[string][]byte, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	contents := make(map[string][]byte, len(contentIDs))
	for _, id := range contentIDs {
		reference, found := store.Refs[projectID][id]
		if !found {
			continue
		}
		if content, found := store.Objects[projectID][reference.ObjectHash]; found {
			contents[id] = content
		}
	}
	return contents, nil
}

func (store *Memory) CallsOfTask(_ context.Context, _, taskID string) ([]entity.Call, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	result := []entity.Call{}
	for _, call := range store.Calls {
		if call.TaskID == taskID {
			result = append(result, *call)
		}
	}
	return result, nil
}

func (store *Memory) EventsOfCalls(_ context.Context, _ string, callIDs []string) ([]ledger.Event, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	wanted := map[string]bool{}
	for _, id := range callIDs {
		wanted[id] = true
	}
	var events []ledger.Event
	for _, event := range store.Events {
		if wanted[event.CallID] {
			events = append(events, event)
		}
	}
	sort.SliceStable(events, func(left, right int) bool { return events[left].Seq < events[right].Seq })
	return events, nil
}

func (store *Memory) EventsOf(callID string) []ledger.Event {
	events, _ := store.EventsOfCalls(context.Background(), store.Proj.ID, []string{callID})
	return events
}

func (store *Memory) callByID(id string) *entity.Call {
	for _, call := range store.Calls {
		if call.ID == id {
			return call
		}
	}
	return nil
}

// FailCall mirrors the production fallback: a call whose events never became durable is marked
// failed instead of staying in the running state.
func (store *Memory) FailCall(_ context.Context, callID, code string) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if call := store.callByID(callID); call != nil && call.State == "running" {
		call.State, call.Outcome, call.ErrorCode = "failed", "upstream_error", code
	}
	return nil
}

func (store *Memory) Call(_ context.Context, _, callID string) (*entity.Call, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if call := store.callByID(callID); call != nil {
		return call, nil
	}
	return nil, repository.ErrNotFound
}

func (store *Memory) CallByResponseID(_ context.Context, keyID, responseID string) (*entity.Call, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, call := range store.Calls {
		if call.AgentKeyID == keyID && call.ResponseID == responseID && responseID != "" && call.ResponseDeletedAt == nil {
			return call, nil
		}
	}
	return nil, repository.ErrNotFound
}

func (store *Memory) OpenToolCallByToolCall(_ context.Context, projectID, taskID, toolCallID string) (*entity.ToolCall, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	var owner *entity.ToolCall
	for _, row := range store.ToolRows {
		if row.ProjectID != projectID || row.TaskID != taskID || toolCallID == "" || row.ToolCallID != toolCallID || (row.Lifecycle != "proposed" && row.Lifecycle != "authorized") {
			continue
		}
		if owner != nil {
			return nil, repository.ErrAmbiguousToolCall
		}
		owner = row
	}
	if owner == nil {
		return nil, repository.ErrNotFound
	}
	return owner, nil
}

func (store *Memory) HistoryCandidates(_ context.Context, projectID, agentKeyID, prefix string, toolIDs []string, before time.Time, limit int) ([]entity.Call, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	owners := map[string]bool{}
	for _, row := range store.ToolRows {
		if slices.Contains(toolIDs, row.ToolCallID) {
			owners[row.ModelCallID] = true
		}
	}
	var exact, tools []entity.Call
	for i := len(store.Calls) - 1; i >= 0; i-- {
		row := *store.Calls[i]
		if row.ProjectID != projectID || row.AgentKeyID != agentKeyID || !row.CreatedAt.Before(before) {
			continue
		}
		if task := store.Tasks[row.TaskID]; task != nil {
			row.TaskState = task.State
		}
		if prefix != "" && row.ConversationHash == prefix && len(exact) < limit {
			exact = append(exact, row)
		}
		if owners[row.ID] && len(tools) < limit {
			tools = append(tools, row)
		}
	}
	if len(exact) > 0 {
		return exact, nil
	}
	return tools, nil
}

func (store *Memory) CallChain(_ context.Context, callID string) ([]entity.Call, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	var chain []entity.Call
	for call := store.callByID(callID); call != nil; call = store.callByID(call.ParentCallID) {
		chain = append([]entity.Call{*call}, chain...)
	}
	if len(chain) == 0 {
		return nil, repository.ErrNotFound
	}
	return chain, nil
}

func (store *Memory) CandidateCalls(_ context.Context, projectID, agentKeyID string, fingerprints []string, before time.Time, limit int) ([]entity.Call, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	matched := map[string]bool{}
	for _, fingerprint := range fingerprints {
		for _, row := range store.Fingerprints {
			if row.ProjectID == projectID && row.AgentKeyID == agentKeyID && row.Fingerprint == fingerprint {
				matched[row.CallID] = true
			}
		}
	}
	rows := []entity.Call{}
	var recent []entity.Call
	for index := len(store.Calls) - 1; index >= 0 && len(rows) < limit; index-- {
		call := store.Calls[index]
		if call.ProjectID != projectID || call.AgentKeyID != agentKeyID {
			continue
		}
		if !before.IsZero() && !call.CreatedAt.Before(before) {
			continue
		}
		candidate := *call
		if task := store.Tasks[call.TaskID]; task != nil {
			candidate.TaskState = task.State
		}
		if matched[call.ID] {
			rows = append(rows, candidate)
		} else if len(recent) < limit {
			recent = append(recent, candidate)
		}
	}
	return append(rows, recent[:min(limit-len(rows), len(recent))]...), nil
}

func (store *Memory) RecentCalls(_ context.Context, projectID, agentKeyID string, before time.Time, limit int) ([]entity.Call, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	rows := []entity.Call{}
	for index := len(store.Calls) - 1; index >= 0 && len(rows) < limit; index-- {
		call := store.Calls[index]
		if call.ProjectID == projectID && call.AgentKeyID == agentKeyID && (before.IsZero() || call.CreatedAt.Before(before)) {
			rows = append(rows, *call)
		}
	}
	return rows, nil
}

func (store *Memory) Task(_ context.Context, projectID, taskID string) (*entity.Task, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	task := store.Tasks[taskID]
	if task == nil || task.ProjectID != projectID {
		return nil, repository.ErrNotFound
	}
	return task, nil
}

func (store *Memory) CapabilitiesOfInstance(_ context.Context, projectID, taskID, instanceID string) ([]string, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	capabilities := []string{}
	current := store.Authority[taskID]
	if current == nil {
		return capabilities, nil
	}
	seen := map[string]bool{}
	for _, capability := range current.Capabilities {
		if capability.InstanceID != instanceID || capability.Source == "action_authorized" || seen[capability.ID] {
			continue
		}
		seen[capability.ID] = true
		capabilities = append(capabilities, capability.ID)
	}
	sort.Strings(capabilities)
	return capabilities, nil
}

func (store *Memory) ApprovalsOfTask(_ context.Context, projectID, taskID string) ([]entity.Approval, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	rows := []entity.Approval{}
	current := store.Authority[taskID]
	if current == nil {
		return rows, nil
	}
	for _, approval := range current.Approvals {
		row := entity.Approval{
			ID: approval.ID, ProjectID: projectID, TaskID: taskID, AgentInstanceID: approval.InstanceID,
			ActionID: approval.ActionID, InvocationHash: approval.InvocationHash,
			State: approval.State, Approver: approval.Approver, ExecutionCount: approval.ExecutionCount,
		}
		if !approval.ExpiresAt.IsZero() {
			expires := approval.ExpiresAt
			row.ExpiresAt = &expires
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (store *Memory) EventsOfTask(taskID string) []ledger.Event {
	store.mu.Lock()
	defer store.mu.Unlock()
	events := []ledger.Event{}
	for _, event := range store.Events {
		if event.TaskID == taskID {
			events = append(events, event)
		}
	}
	for _, event := range store.TaskEvents {
		if event.TaskID == taskID {
			events = append(events, event)
		}
	}
	return events
}

func (store *Memory) EventsOfInstance(instanceID string) []ledger.Event {
	store.mu.Lock()
	defer store.mu.Unlock()
	events := []ledger.Event{}
	for _, event := range store.Events {
		if event.InstanceID == instanceID {
			events = append(events, event)
		}
	}
	return events
}

func (store *Memory) InstanceState(_ context.Context, _, instanceID string) (*state.State, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	current, found := store.States[instanceID]
	if !found {
		return nil, repository.ErrNotFound
	}
	return current, nil
}

func (store *Memory) PriorToolResults(_ context.Context, projectID, agentKeyID, callID string, keys []string, before time.Time, limit int) ([]ledger.ResultMatch, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	var matches []ledger.ResultMatch
	for index := len(store.Events) - 1; index >= 0 && len(matches) < limit; index-- {
		event := store.Events[index]
		if event.Kind != ledger.KindToolResultObserved || event.ProjectID != projectID || event.Principal != agentKeyID || (event.CallID != callID && !event.At.Before(before)) {
			continue
		}
		payload, err := ledger.DecodePayload[ledger.ToolResultObserved](&event)
		if err != nil {
			return nil, err
		}
		if !payload.Matched || payload.ResultContent == "" {
			continue
		}
		for _, key := range keys {
			if slices.Contains(payload.ValueKeys, key) {
				matches = append(matches, ledger.ResultMatch{TaskID: event.TaskID, ActionID: event.ActionID, EventID: event.ID, ContentID: payload.ResultContent})
				break
			}
		}
	}
	return matches, nil
}
