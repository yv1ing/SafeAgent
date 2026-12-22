package console

import (
	"context"
	"errors"
	"sort"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/service/access"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

// correction is the read-time view overlay built from administrator annotations. Annotations never
// modify the signed events or the stored task ownership; they decide which task view a node is
// shown in, and the view is recomputed on every read.
type correction struct {
	canonical      map[string]string
	movedCalls     map[string]string
	movedInstances map[string]string
	movedTurns     map[string]string
	annotations    []entity.Annotation
	requestedCanon string
	loadTasks      []string
}

func newCorrection(taskID string, annotations []entity.Annotation) *correction {
	view := &correction{
		canonical: map[string]string{}, movedCalls: map[string]string{},
		movedInstances: map[string]string{}, movedTurns: map[string]string{},
		annotations: annotations,
	}
	for _, annotation := range annotations {
		if annotation.Kind != "merge" {
			continue
		}
		source := annotation.SubjectID
		if annotation.SubjectType != "task" {
			source = annotation.TaskID
		}
		if source == "" || annotation.TargetID == "" || source == annotation.TargetID {
			continue
		}
		view.canonical[source] = annotation.TargetID
	}
	view.requestedCanon = view.canon(taskID)
	view.loadTasks = append(view.loadTasks, taskID)
	seenTask := map[string]bool{taskID: true}
	addTask := func(id string) {
		if id == "" || seenTask[id] {
			return
		}
		seenTask[id] = true
		view.loadTasks = append(view.loadTasks, id)
	}
	for source := range view.canonical {
		if view.canon(source) == view.requestedCanon {
			addTask(source)
		}
	}
	for _, annotation := range annotations {
		if !view.relevant(annotation) {
			continue
		}
		if view.canon(annotation.TaskID) == view.requestedCanon {
			addTask(annotation.TaskID)
		}
		if view.canon(annotation.TargetID) == view.requestedCanon {
			addTask(annotation.TargetID)
			addTask(annotation.TaskID)
		}
		if annotation.SubjectType == "task" && view.canon(annotation.SubjectID) == view.requestedCanon {
			addTask(annotation.SubjectID)
		}
	}
	return view
}

func (view *correction) canon(taskID string) string {
	seen := map[string]bool{}
	for count := 0; count < 16; count++ {
		next, found := view.canonical[taskID]
		if !found || next == "" || next == taskID || seen[next] {
			break
		}
		seen[taskID] = true
		taskID = next
	}
	return taskID
}

func (view *correction) relevant(annotation entity.Annotation) bool {
	switch annotation.Kind {
	case "merge":
		source := annotation.SubjectID
		if annotation.SubjectType != "task" {
			source = annotation.TaskID
		}
		return view.canon(source) == view.requestedCanon || view.canon(annotation.TargetID) == view.requestedCanon
	case "reassign", "split":
		return view.canon(annotation.TaskID) == view.requestedCanon || view.canon(annotation.TargetID) == view.requestedCanon
	}
	return false
}

func (view *correction) applyMoves(calls []entity.Call, instances []entity.AgentInstance) {
	callByInstance := map[string][]string{}
	for _, call := range calls {
		callByInstance[call.AgentInstanceID] = append(callByInstance[call.AgentInstanceID], call.ID)
	}
	children := map[string][]string{}
	for _, instance := range instances {
		if instance.ParentInstanceID != "" {
			children[instance.ParentInstanceID] = append(children[instance.ParentInstanceID], instance.ID)
		}
	}
	turnCalls := map[string][]string{}
	turnInstances := map[string][]string{}
	for _, call := range calls {
		if call.TurnID != "" {
			turnCalls[call.TurnID] = append(turnCalls[call.TurnID], call.ID)
		}
	}
	for _, instance := range instances {
		if instance.TurnID != "" {
			turnInstances[instance.TurnID] = append(turnInstances[instance.TurnID], instance.ID)
		}
	}
	for _, annotation := range view.annotations {
		if annotation.Kind != "reassign" && annotation.Kind != "split" {
			continue
		}
		if !view.relevant(annotation) {
			continue
		}
		target := annotation.TargetID
		switch annotation.SubjectType {
		case "call":
			view.movedCalls[annotation.SubjectID] = target
		case "agent_instance":
			view.moveInstance(annotation.SubjectID, target, children, callByInstance)
		case "turn":
			view.movedTurns[annotation.SubjectID] = target
			for _, callID := range turnCalls[annotation.SubjectID] {
				view.movedCalls[callID] = target
			}
			for _, instanceID := range turnInstances[annotation.SubjectID] {
				view.moveInstance(instanceID, target, children, callByInstance)
			}
		}
	}
}

func (view *correction) moveInstance(instanceID, target string, children map[string][]string, calls map[string][]string) {
	view.moveInstanceTree(instanceID, target, children, calls, map[string]bool{})
}

func (view *correction) moveInstanceTree(instanceID, target string, children map[string][]string, calls map[string][]string, seen map[string]bool) {
	if seen[instanceID] {
		return
	}
	seen[instanceID] = true
	view.movedInstances[instanceID] = target
	for _, callID := range calls[instanceID] {
		view.movedCalls[callID] = target
	}
	for _, child := range children[instanceID] {
		view.moveInstanceTree(child, target, children, calls, seen)
	}
}

func (view *correction) effectiveCall(call entity.Call) string {
	if target, found := view.movedCalls[call.ID]; found {
		return view.canon(target)
	}
	return view.canon(call.TaskID)
}

func (view *correction) effectiveInstance(instance entity.AgentInstance) string {
	if target, found := view.movedInstances[instance.ID]; found {
		return view.canon(target)
	}
	return view.canon(instance.TaskID)
}

func (view *correction) effectiveTurn(turn entity.Turn) string {
	if target, found := view.movedTurns[turn.ID]; found {
		return view.canon(target)
	}
	return view.canon(turn.TaskID)
}

func (view *correction) annotationsForView() []entity.Annotation {
	result := make([]entity.Annotation, 0, len(view.annotations))
	for _, annotation := range view.annotations {
		if view.relevant(annotation) {
			result = append(result, annotation)
		}
	}
	return result
}

type loadedTask struct {
	task        entity.Task
	turns       []entity.Turn
	instances   []entity.AgentInstance
	calls       []entity.Call
	toolCalls   []entity.ToolCall
	toolResults []entity.ToolResult
	decisions   []entity.Decision
	findings    []entity.Finding
	content     []entity.ContentRef
	approvals   []entity.Approval
	edges       []ledger.Edge
	events      []ledger.Event
}

func (service *TaskService) correctedDetail(ctx context.Context, projectID, taskID string, annotations []entity.Annotation, verify bool) (*TaskDetail, error) {
	task, err := service.store.Task(ctx, projectID, taskID)
	if err != nil {
		return nil, access.Translate(err)
	}
	view := newCorrection(taskID, annotations)
	loaded := make([]loadedTask, 0, len(view.loadTasks))
	for _, storedTaskID := range view.loadTasks {
		row, err := service.loadTask(ctx, projectID, storedTaskID)
		if errors.Is(err, repository.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		loaded = append(loaded, row)
	}
	allCalls, allInstances := []entity.Call{}, []entity.AgentInstance{}
	for _, row := range loaded {
		allCalls = append(allCalls, row.calls...)
		allInstances = append(allInstances, row.instances...)
	}
	view.applyMoves(allCalls, allInstances)

	turns := []entity.Turn{}
	instances := []entity.AgentInstance{}
	calls := []entity.Call{}
	seen := map[string]bool{}
	for _, row := range loaded {
		for _, turn := range row.turns {
			if view.effectiveTurn(turn) == view.requestedCanon && !seen["turn:"+turn.ID] {
				seen["turn:"+turn.ID] = true
				turns = append(turns, turn)
			}
		}
		for _, instance := range row.instances {
			if view.effectiveInstance(instance) == view.requestedCanon && !seen["instance:"+instance.ID] {
				seen["instance:"+instance.ID] = true
				instances = append(instances, instance)
			}
		}
		for _, call := range row.calls {
			if view.effectiveCall(call) == view.requestedCanon && !seen["call:"+call.ID] {
				seen["call:"+call.ID] = true
				calls = append(calls, call)
			}
		}
	}
	instanceSet := make(map[string]bool, len(instances))
	wholeInstanceSet := make(map[string]bool, len(instances))
	instanceByID := make(map[string]entity.AgentInstance, len(allInstances))
	for _, instance := range allInstances {
		instanceByID[instance.ID] = instance
	}
	for _, instance := range instances {
		instanceSet[instance.ID] = true
		wholeInstanceSet[instance.ID] = true
	}
	callSet := make(map[string]bool, len(calls))
	for _, call := range calls {
		callSet[call.ID] = true
	}
	actionSet := map[string]bool{}
	for _, row := range loaded {
		for _, tool := range row.toolCalls {
			if callSet[tool.ModelCallID] || wholeInstanceSet[tool.AgentInstanceID] {
				actionSet[tool.ID] = true
			}
		}
	}
	// A call moved without its instance still needs a lane and a security state. The owning
	// instance joins the view, but only the moved calls are displayed from it.
	for _, call := range calls {
		if call.AgentInstanceID == "" || instanceSet[call.AgentInstanceID] || seen["instance:"+call.AgentInstanceID] {
			continue
		}
		instance, found := instanceByID[call.AgentInstanceID]
		if !found {
			continue
		}
		seen["instance:"+call.AgentInstanceID] = true
		instanceSet[instance.ID] = true
		instances = append(instances, instance)
	}
	// A call moved on its own carries the content references its events and tools name, even
	// though those references still belong to the original instance.
	extraContent := map[string]bool{}
	for _, row := range loaded {
		for _, event := range row.events {
			if event.CallID == "" || !callSet[event.CallID] {
				continue
			}
			for _, ref := range event.Inputs {
				extraContent[ref.Content] = true
			}
			for _, ref := range event.Outputs {
				extraContent[ref.Content] = true
			}
		}
		for _, tool := range row.toolCalls {
			if callSet[tool.ModelCallID] {
				extraContent[tool.ArgumentsContent] = true
			}
		}
		for _, result := range row.toolResults {
			if callSet[result.ModelCallID] {
				extraContent[result.ResultContent] = true
			}
		}
	}

	toolCalls := []entity.ToolCall{}
	toolResults := []entity.ToolResult{}
	decisions := []entity.Decision{}
	findings := []entity.Finding{}
	content := []entity.ContentRef{}
	approvals := []entity.Approval{}
	edges := []ledger.Edge{}
	events := []ledger.Event{}
	seenEvent := map[string]bool{}
	seenEdge := map[string]bool{}
	for _, row := range loaded {
		for _, value := range row.toolCalls {
			if (wholeInstanceSet[value.AgentInstanceID] || callSet[value.ModelCallID]) && !seen["tool:"+value.ID] {
				seen["tool:"+value.ID] = true
				toolCalls = append(toolCalls, value)
			}
		}
		for _, value := range row.toolResults {
			if (wholeInstanceSet[value.AgentInstanceID] || callSet[value.ModelCallID]) && !seen["result:"+value.ID] {
				seen["result:"+value.ID] = true
				toolResults = append(toolResults, value)
			}
		}
		for _, value := range row.decisions {
			if (wholeInstanceSet[value.AgentInstanceID] || callSet[value.CallID]) && !seen["decision:"+value.ID] {
				seen["decision:"+value.ID] = true
				decisions = append(decisions, value)
			}
		}
		for _, value := range row.findings {
			include := wholeInstanceSet[value.InstanceID] || callSet[value.CallID]
			if value.InstanceID == "" && value.CallID == "" {
				include = view.canon(value.TaskID) == view.requestedCanon
			}
			if include && !seen["finding:"+value.ID] {
				seen["finding:"+value.ID] = true
				findings = append(findings, value)
			}
		}
		for _, value := range row.content {
			include := wholeInstanceSet[value.InstanceID] || extraContent[value.ID]
			if value.InstanceID == "" {
				include = view.canon(value.TaskID) == view.requestedCanon
			}
			if include && !seen["content:"+value.ID] {
				seen["content:"+value.ID] = true
				content = append(content, value)
			}
		}
	}
	missingContent := make([]string, 0)
	for id := range extraContent {
		if !seen["content:"+id] {
			missingContent = append(missingContent, id)
		}
	}
	if len(missingContent) > 0 {
		rows, err := service.store.ContentRefsByIDs(ctx, projectID, missingContent)
		if err != nil {
			return nil, err
		}
		for _, value := range rows {
			if !seen["content:"+value.ID] {
				seen["content:"+value.ID] = true
				content = append(content, value)
			}
		}
	}
	for _, row := range loaded {
		for _, value := range row.approvals {
			if (wholeInstanceSet[value.AgentInstanceID] || actionSet[value.ActionID] || view.canon(value.TaskID) == view.requestedCanon) && !seen["approval:"+value.ID] {
				seen["approval:"+value.ID] = true
				approvals = append(approvals, value)
			}
		}
		for _, value := range row.edges {
			key := value.From + "|" + value.To + "|" + value.Relation + "|" + value.EventID
			if seenEdge[key] {
				continue
			}
			if view.canon(value.TaskID) == view.requestedCanon || callSet[value.From] || callSet[value.To] ||
				actionSet[value.From] || actionSet[value.To] ||
				wholeInstanceSet[value.From] || wholeInstanceSet[value.To] || extraContent[value.From] || extraContent[value.To] {
				seenEdge[key] = true
				edges = append(edges, value)
			}
		}
		for _, event := range row.events {
			if seenEvent[event.ID] {
				continue
			}
			include := false
			switch {
			case event.CallID != "":
				include = callSet[event.CallID]
			case event.InstanceID != "":
				include = wholeInstanceSet[event.InstanceID]
			default:
				include = view.canon(event.TaskID) == view.requestedCanon
			}
			if include {
				seenEvent[event.ID] = true
				events = append(events, event)
			}
		}
	}
	sort.SliceStable(turns, func(left, right int) bool {
		if turns[left].Ordinal != turns[right].Ordinal {
			return turns[left].Ordinal < turns[right].Ordinal
		}
		return turns[left].StartedAt.Before(turns[right].StartedAt)
	})
	sort.SliceStable(instances, func(left, right int) bool {
		return instances[left].FirstEventAt.Before(instances[right].FirstEventAt)
	})
	sort.SliceStable(calls, func(left, right int) bool {
		if calls[left].CreatedAt.Equal(calls[right].CreatedAt) {
			return calls[left].ID < calls[right].ID
		}
		return calls[left].CreatedAt.Before(calls[right].CreatedAt)
	})
	sort.SliceStable(events, func(left, right int) bool {
		if events[left].At.Equal(events[right].At) {
			return events[left].ID < events[right].ID
		}
		return events[left].At.Before(events[right].At)
	})
	unresolved := false
	for _, row := range loaded {
		if view.canon(row.task.ID) == view.requestedCanon {
			unresolved = unresolved || row.task.Unresolved
		}
	}
	task = correctedSummary(task, instances, events, unresolved)
	callIDs := make([]string, 0, len(calls))
	for _, call := range calls {
		callIDs = append(callIDs, call.ID)
	}
	assignments, err := service.store.AssignmentsOfCalls(ctx, projectID, callIDs)
	if err != nil {
		return nil, err
	}
	detail := &TaskDetail{
		Task: task, Turns: turns, Instances: instances, Calls: calls, Events: events,
		Findings: findings, Content: content, Edges: edges, ToolCalls: toolCalls,
		ToolResults: toolResults, Decisions: decisions, Approvals: approvals,
		Assignments: assignments, Annotations: view.annotationsForView(), Corrected: true,
	}
	if verify {
		for _, instance := range instances {
			report, err := service.store.VerifyInstance(ctx, projectID, instance.ID)
			if err != nil {
				report = ledger.ChainReport{Status: ledger.StatusUnavailable, Error: err.Error()}
			}
			detail.Integrity = append(detail.Integrity, InstanceIntegrity{InstanceID: instance.ID, Report: report})
		}
		taskIDs := make([]string, 0, len(loaded)+1)
		taskIDs = append(taskIDs, taskID)
		for _, row := range loaded {
			taskIDs = append(taskIDs, row.task.ID)
		}
		detail.Authority = service.verifyAuthorities(ctx, projectID, taskIDs...)
	}
	return detail, nil
}

func (service *TaskService) loadTask(ctx context.Context, projectID, taskID string) (loadedTask, error) {
	result := loadedTask{}
	task, err := service.store.Task(ctx, projectID, taskID)
	if err != nil {
		return result, err
	}
	result.task = *task
	if result.turns, err = service.store.TurnsOfTask(ctx, projectID, taskID); err != nil {
		return result, err
	}
	if result.instances, err = service.store.InstancesOfTask(ctx, projectID, taskID); err != nil {
		return result, err
	}
	if result.calls, err = service.store.CallsOfTask(ctx, projectID, taskID); err != nil {
		return result, err
	}
	if result.toolCalls, err = service.store.ToolCallsOfTask(ctx, projectID, taskID); err != nil {
		return result, err
	}
	if result.toolResults, err = service.store.ToolResultsOfTask(ctx, projectID, taskID); err != nil {
		return result, err
	}
	if result.decisions, err = service.store.DecisionsOfTask(ctx, projectID, taskID); err != nil {
		return result, err
	}
	if result.findings, err = service.store.FindingsOfTask(ctx, projectID, taskID); err != nil {
		return result, err
	}
	if result.content, err = service.store.ContentRefsOfTask(ctx, projectID, taskID); err != nil {
		return result, err
	}
	if result.approvals, err = service.store.ApprovalsOfTask(ctx, projectID, taskID); err != nil {
		return result, err
	}
	if result.edges, err = service.store.LineageEdgesOfTask(ctx, projectID, taskID); err != nil {
		return result, err
	}
	instanceIDs := make([]string, 0, len(result.instances))
	for _, instance := range result.instances {
		instanceIDs = append(instanceIDs, instance.ID)
	}
	if result.events, err = service.store.EventsOfInstances(ctx, projectID, instanceIDs); err != nil {
		return result, err
	}
	return result, nil
}

func correctedSummary(task *entity.Task, instances []entity.AgentInstance, events []ledger.Event, unresolved bool) *entity.Task {
	copy := *task
	expected, observed, gaps := int64(0), int64(0), int64(0)
	open := false
	if len(instances) > 0 {
		copy.Verdict = threat.VerdictSafe
		copy.MaxSeverity = ""
		copy.Risk = 0
	}
	for _, instance := range instances {
		if instance.State == "open" {
			open = true
		}
		copy.Verdict = threat.StrongerVerdict(copy.Verdict, instance.Verdict)
		copy.MaxSeverity = threat.StrongerSeverity(copy.MaxSeverity, instance.MaxSeverity)
		copy.Risk += instance.Risk
		expected += instance.ExpectedBoundaries
		observed += instance.ObservedBoundaries
		gaps += instance.CaptureGaps
	}
	copy.Unresolved = unresolved
	copy.Coverage = 1
	if len(instances) == 0 {
		copy.Verdict, copy.MaxSeverity, copy.Coverage, copy.Risk = threat.VerdictUnknown, "", 0, 0
	} else {
		if total := expected + gaps; total > 0 {
			copy.Coverage = float64(observed) / float64(total)
			if copy.Coverage > 1 {
				copy.Coverage = 1
			}
		}
		if unresolved && copy.Verdict == threat.VerdictSafe {
			copy.Verdict = threat.VerdictUnknown
		}
	}
	if copy.Risk > 10 {
		copy.Risk = 10
	}
	switch {
	case open:
		copy.State, copy.EndedAt = "open", nil
	case len(instances) > 0:
		copy.State = "ended"
		if len(events) > 0 {
			ended := events[len(events)-1].At
			copy.EndedAt = &ended
		}
	}
	if len(events) > 0 {
		copy.FirstEventAt = events[0].At
		copy.LastEventAt = events[len(events)-1].At
	}
	return &copy
}
