package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/ifc"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

type AppendResult struct {
	Instance       entity.AgentInstance
	Events         int
	Checkpoint     *entity.Checkpoint
	TaskEvents     int
	TaskCheckpoint *entity.TaskCheckpoint
}

// Append signs and appends a batch inside one transaction, then applies the projections. An error
// means no event became durable, so a gate can fail closed before releasing an action.
func (store *Store) Append(ctx context.Context, batch ledger.Batch) (AppendResult, error) {
	var result AppendResult
	err := store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		claimed, err := store.claimReceipt(ctx, tx, batch)
		if err != nil {
			return err
		}
		if !claimed {
			// A retry of a batch that already committed. The receipt is inserted before any event, and
			// the unique key makes a concurrent retry wait for the first transaction, so the duplicate
			// cannot slip in between the check and the insert.
			if batch.InstanceID != "" {
				instance := new(entity.AgentInstance)
				if err := tx.NewSelect().Model(instance).
					Where("id = ? AND project_id = ?", batch.InstanceID, batch.ProjectID).Scan(ctx); err == nil {
					result.Instance = *instance
				}
			}
			return nil
		}
		// Authority first: an approval or capability grant must be valid against the task as it
		// stood before the execution events that rely on it.
		if len(batch.TaskEvents) > 0 {
			appended, err := store.appendTaskInTx(ctx, tx, batch)
			if err != nil {
				return err
			}
			result.TaskEvents, result.TaskCheckpoint = appended.TaskEvents, appended.TaskCheckpoint
		}
		if len(batch.Events) > 0 {
			appended, err := store.appendInTx(ctx, tx, batch)
			if err != nil {
				return err
			}
			result.Instance, result.Events, result.Checkpoint = appended.Instance, appended.Events, appended.Checkpoint
		}
		return nil
	})
	return result, err
}

// claimReceipt inserts the receipt for this attempt. It is the first statement in the transaction so
// the unique key serializes concurrent retries: the loser waits for the winner to commit and then
// sees the conflict. A rolled-back winner removes its claim, so a later attempt proceeds.
func (store *Store) claimReceipt(ctx context.Context, tx bun.Tx, batch ledger.Batch) (bool, error) {
	if batch.IdempotencyKey == "" {
		return true, nil
	}
	first, count := "", 0
	if len(batch.Events) > 0 {
		first, count = batch.Events[0].ID, len(batch.Events)
	} else if len(batch.TaskEvents) > 0 {
		first, count = batch.TaskEvents[0].ID, len(batch.TaskEvents)
	}
	result, err := tx.NewRaw(`INSERT INTO append_receipts
		(idempotency_key, project_id, instance_id, task_id, first_event_id, event_count, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		batch.IdempotencyKey, batch.ProjectID, batch.InstanceID, batch.TaskID, first, count, time.Now().UTC()).Exec(ctx)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

func (store *Store) appendInTx(ctx context.Context, tx bun.Tx, batch ledger.Batch) (AppendResult, error) {
	if len(batch.Events) == 0 {
		return AppendResult{}, nil
	}
	if batch.InstanceID == "" || batch.ProjectID == "" {
		return AppendResult{}, errors.New("an event batch needs an agent instance and a project")
	}
	for _, draft := range batch.Events {
		if !ledger.Known(draft.Kind) {
			return AppendResult{}, fmt.Errorf("%s is not a registered event kind", draft.Kind)
		}
		if taskAuthorityKinds[draft.Kind] {
			return AppendResult{}, fmt.Errorf("%s belongs to the task authority chain", draft.Kind)
		}
		if err := validateDraftLabels(draft); err != nil {
			return AppendResult{}, err
		}
	}
	instance := new(entity.AgentInstance)
	if err := tx.NewSelect().Model(instance).Where("id = ?", batch.InstanceID).Scan(ctx); err != nil {
		return AppendResult{}, fmt.Errorf("agent instance %s: %w", batch.InstanceID, err)
	}
	if instance.ProjectID != batch.ProjectID {
		return AppendResult{}, errors.New("the agent instance belongs to another project")
	}
	// Lock the task, turn and instance in the same order as assignment so two calls touching one
	// task cannot deadlock.
	if instance.TaskID != "" {
		if _, err := tx.NewRaw(`SELECT id FROM tasks WHERE id = ? FOR UPDATE`, instance.TaskID).Exec(ctx); err != nil {
			return AppendResult{}, fmt.Errorf("task %s: %w", instance.TaskID, err)
		}
	}
	if instance.TurnID != "" {
		if _, err := tx.NewRaw(`SELECT id FROM turns WHERE id = ? FOR UPDATE`, instance.TurnID).Exec(ctx); err != nil {
			return AppendResult{}, fmt.Errorf("turn %s: %w", instance.TurnID, err)
		}
	}
	if err := tx.NewSelect().Model(instance).Where("id = ?", batch.InstanceID).For("UPDATE").Scan(ctx); err != nil {
		return AppendResult{}, fmt.Errorf("agent instance %s: %w", batch.InstanceID, err)
	}
	var last struct {
		ID   string `bun:"id"`
		Seq  int64  `bun:"seq"`
		Hash string `bun:"hash"`
	}
	err := tx.NewRaw(`SELECT id, seq, hash FROM agent_events WHERE instance_id = ? ORDER BY seq DESC LIMIT 1`, batch.InstanceID).Scan(ctx, &last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return AppendResult{}, err
	}
	previousHash := last.Hash
	if err := store.putContent(ctx, tx, batch); err != nil {
		return AppendResult{}, err
	}
	if err := insertFingerprints(ctx, tx, batch.Fingerprints); err != nil {
		return AppendResult{}, err
	}
	current, err := loadInstanceState(ctx, tx, batch.InstanceID, batch.TaskID, instance.ProjectID)
	if err != nil {
		return AppendResult{}, err
	}
	threshold := 0.9
	if instance.TaskID != "" {
		if err := tx.NewRaw(`SELECT coverage_threshold FROM tasks WHERE id = ?`, instance.TaskID).Scan(ctx, &threshold); err != nil {
			return AppendResult{}, fmt.Errorf("task threshold %s: %w", instance.TaskID, err)
		}
		if threshold <= 0 {
			threshold = 0.9
		}
	}
	if last.Seq == 0 {
		if current.Version != 0 || current.HeadEvent != "" {
			return AppendResult{}, errors.New("the instance state is ahead of its event log; rebuild the instance")
		}
	} else if current.Version != last.Seq || current.HeadEvent != last.ID {
		return AppendResult{}, errors.New("the instance state does not match its event log; rebuild the instance")
	}
	if !current.Open && !responseDeletionBatch(batch) && !taskEndBatch(batch) {
		return AppendResult{}, ErrInstanceNotOpen
	}
	taskApprovals := []authority.Approval{}
	if instance.TaskID != "" {
		rows := []entity.Approval{}
		if err := tx.NewSelect().Model(&rows).Where("project_id = ? AND task_id = ?", instance.ProjectID, instance.TaskID).Scan(ctx, &rows); err != nil {
			return AppendResult{}, err
		}
		for _, row := range rows {
			approval := authority.Approval{
				ID: row.ID, ActionID: row.ActionID, InstanceID: row.AgentInstanceID,
				InvocationHash: row.InvocationHash, State: row.State, Approver: row.Approver,
				ExecutionCount: row.ExecutionCount,
			}
			if row.ExpiresAt != nil {
				approval.ExpiresAt = *row.ExpiresAt
			}
			taskApprovals = append(taskApprovals, approval)
		}
	}
	calls := map[string]*entity.Call{}
	findings := make([]threat.Finding, 0)
	edges := make([]ledger.Edge, 0)
	signed := make([]ledger.Event, 0, len(batch.Events))
	for _, draft := range batch.Events {
		if err := validateDraftActor(draft); err != nil {
			return AppendResult{}, err
		}
		event, err := draftEvent(batch, draft, instance.TaskID, last.Seq+int64(len(signed))+1, previousHash)
		if err != nil {
			return AppendResult{}, err
		}
		// The lookup precedes this transaction. Recheck under the
		// instance lock before accepting a competing reply to the same action.
		if event.Kind == ledger.KindToolResultObserved && event.ActionID != "" {
			action, found := current.Actions[event.ActionID]
			if !found || action.Type != ledger.ActionTool || (action.Status != "proposed" && action.Status != "authorized") {
				return AppendResult{}, ErrToolAlreadyClosed
			}
		}
		if _, err := tx.NewInsert().Model(toEntityEvent(event)).Exec(ctx); err != nil {
			return AppendResult{}, err
		}
		before := current
		after, err := state.Reduce(current, &event)
		if err != nil {
			return AppendResult{}, fmt.Errorf("reduce %s: %w", event.Kind, err)
		}
		current = after
		findings = append(findings, threat.EvaluateInvariants(before, after, &event, taskApprovals, threshold)...)
		findings = append(findings, projection.GateFindings(&event)...)
		if err := projectEvent(ctx, tx, calls, &event, after); err != nil {
			return AppendResult{}, err
		}
		if err := projectToolEvent(ctx, tx, &event); err != nil {
			return AppendResult{}, err
		}
		if err := projectDecisionEvent(ctx, tx, &event); err != nil {
			return AppendResult{}, err
		}
		if err := projectAttemptEvent(ctx, tx, &event); err != nil {
			return AppendResult{}, err
		}
		edges = append(edges, projection.Edges(event)...)
		previousHash = event.Hash
		signed = append(signed, event)
	}
	if err := saveState(ctx, tx, current); err != nil {
		return AppendResult{}, err
	}
	if err := saveCalls(ctx, tx, calls); err != nil {
		return AppendResult{}, err
	}
	if err := saveFindings(ctx, tx, instance.ProjectID, signed, findings); err != nil {
		return AppendResult{}, err
	}
	if err := saveEdges(ctx, tx, edges); err != nil {
		return AppendResult{}, err
	}
	if len(findings) > 0 {
		if err := refreshCallFindings(ctx, tx, eventCallIDs(signed)); err != nil {
			return AppendResult{}, err
		}
	}
	if err := updateInstance(ctx, tx, instance, current); err != nil {
		return AppendResult{}, err
	}
	if !attemptOnly(signed) {
		if err := updateTurn(ctx, tx, instance.TaskID, instance.TurnID, current); err != nil {
			return AppendResult{}, err
		}
		if err := updateTask(ctx, tx, instance.TaskID); err != nil {
			return AppendResult{}, err
		}
	}
	final := taskClosed(signed)
	if final && !taskEnded(signed) {
		root, err := taskRoot(ctx, tx, instance)
		if err != nil {
			return AppendResult{}, err
		}
		// The root instance can still receive the task.ended event after it closes, because closing a
		// task writes the instance and task ends in two batches. Marking its instance end final would
		// leave a final checkpoint in the middle of the chain once that event arrives.
		final = !root
	}
	checkpoint, err := saveCheckpoint(ctx, tx, batch.InstanceID, signed, store.Signer, final)
	if err != nil {
		return AppendResult{}, err
	}
	if taskEnded(signed) {
		taskID := batch.TaskID
		if taskID == "" {
			taskID = instance.TaskID
		}
		if err := closeTaskChain(ctx, tx, batch.ProjectID, taskID, store.Signer); err != nil {
			return AppendResult{}, err
		}
	}
	return AppendResult{Instance: *instance, Events: len(signed), Checkpoint: checkpoint}, nil
}

func insertFingerprints(ctx context.Context, tx bun.Tx, fingerprints []ledger.Fingerprint) error {
	for _, fingerprint := range fingerprints {
		rows := make([]entity.CallFingerprint, 0, len(fingerprint.Values))
		seen := make(map[string]bool, len(fingerprint.Values))
		for _, value := range fingerprint.Values {
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			rows = append(rows, entity.CallFingerprint{
				ProjectID: fingerprint.ProjectID, AgentKeyID: fingerprint.AgentKeyID,
				CallID: fingerprint.CallID, Section: fingerprint.Section,
				Fingerprint: value, CreatedAt: fingerprint.CreatedAt,
			})
		}
		if len(rows) == 0 {
			continue
		}
		if _, err := tx.NewInsert().Model(&rows).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func attemptOnly(events []ledger.Event) bool {
	if len(events) == 0 {
		return false
	}
	for _, event := range events {
		if event.Kind != ledger.KindModelAttempt {
			return false
		}
	}
	return true
}

func eventCallIDs(events []ledger.Event) []string {
	seen := map[string]bool{}
	ids := make([]string, 0, len(events))
	for _, event := range events {
		if event.CallID == "" || seen[event.CallID] {
			continue
		}
		seen[event.CallID] = true
		ids = append(ids, event.CallID)
	}
	return ids
}

func (store *Store) putContent(ctx context.Context, tx bun.Tx, batch ledger.Batch) error {
	// Two appends of the same conversation share objects. Inserting in key order makes them take
	// the speculative-insertion locks in one order instead of deadlocking on each other's rows.
	objects := append([]ledger.ContentObject(nil), batch.Objects...)
	sort.Slice(objects, func(left, right int) bool { return objects[left].Hash < objects[right].Hash })
	for _, object := range objects {
		if len(object.Bytes) == 0 {
			continue
		}
		if object.ProjectID == "" {
			object.ProjectID = batch.ProjectID
		}
		sealed, err := secure.SealContext(store.EncryptionKey, object.Bytes, []byte("content-object:"+object.ProjectID+":"+object.Hash))
		if err != nil {
			return err
		}
		row := &entity.ContentObject{
			ProjectID: object.ProjectID, Hash: object.Hash, Bytes: []byte(sealed),
			MediaType: object.MediaType, Size: object.Size, Encrypted: true, CreatedAt: object.CreatedAt,
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT (project_id, hash) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
	}
	references := append([]ledger.ContentRef(nil), batch.ContentRefs...)
	sort.Slice(references, func(left, right int) bool { return references[left].ID < references[right].ID })
	for _, reference := range references {
		taints, err := decodeTaint(reference.Taint)
		if err != nil {
			return fmt.Errorf("content reference %s taint: %w", reference.ID, err)
		}
		if err := validateLabel(reference.Integrity, reference.Confidentiality, taints); err != nil {
			return fmt.Errorf("content reference %s: %w", reference.ID, err)
		}
		if reference.ProjectID == "" {
			reference.ProjectID = batch.ProjectID
		}
		if reference.TaskID == "" {
			reference.TaskID = batch.TaskID
		}
		if reference.InstanceID == "" {
			reference.InstanceID = batch.InstanceID
		}
		if reference.Assurance == "" {
			reference.Assurance = "observed"
		}
		if reference.RetentionClass == "" {
			reference.RetentionClass = "task"
		}
		provenance := reference.Provenance
		if len(provenance) == 0 {
			provenance = []byte("{}")
		}
		taint := reference.Taint
		if len(taint) == 0 {
			taint = []byte("[]")
		}
		row := &entity.ContentRef{
			ID: reference.ID, ProjectID: reference.ProjectID, ObjectHash: reference.ObjectHash,
			TaskID: reference.TaskID, InstanceID: reference.InstanceID, EventID: reference.EventID,
			Role: reference.Role, MediaType: reference.MediaType, Size: reference.Size,
			Integrity: reference.Integrity, Confidentiality: reference.Confidentiality,
			Provenance: provenance, Taint: taint,
			Assurance: reference.Assurance, RetentionClass: reference.RetentionClass, CreatedAt: reference.CreatedAt,
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT (id) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func draftEvent(batch ledger.Batch, draft ledger.Draft, taskID string, seq int64, previous string) (ledger.Event, error) {
	at := draft.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	id := draft.ID
	if id == "" {
		id = ledger.NewID("evt")
	}
	event := ledger.Event{
		ID: id, TaskID: draft.TaskID, TurnID: draft.TurnID, InstanceID: batch.InstanceID, ProjectID: batch.ProjectID,
		Seq: seq, Kind: draft.Kind, Boundary: draft.Boundary, Actor: draft.Actor,
		Principal: draft.Principal, CallID: draft.CallID, ActionID: draft.ActionID, At: at,
		Inputs: draft.Inputs, Outputs: draft.Outputs, Checks: draft.Checks,
		Capture:  draft.Capture,
		PrevHash: previous,
	}
	if event.TaskID == "" {
		event.TaskID = taskID
	}
	if event.TurnID == "" {
		event.TurnID = batch.TurnID
	}
	payload, err := ledger.Marshal(draft.Payload)
	if err != nil {
		return ledger.Event{}, err
	}
	event.Payload = payload
	if event.Kind == "" || event.Boundary == "" || event.Actor == "" {
		return ledger.Event{}, errors.New("ledger event is missing kind, boundary or actor")
	}
	if event.Capture.Recorder == "" {
		event.Capture = ledger.Capture{Recorder: "gateway", Placement: "gateway", Coverage: []ledger.Boundary{event.Boundary}}
	}
	event.Schema = ledger.SchemaVersion
	if err := ledger.Seal(&event); err != nil {
		return ledger.Event{}, err
	}
	return event, nil
}

// taskClosed reports whether this batch closes the instance chain, which is when its checkpoint is
// marked final.
func taskClosed(events []ledger.Event) bool {
	for _, event := range events {
		if event.Kind == ledger.KindInstanceEnded || event.Kind == ledger.KindTaskEnded {
			return true
		}
	}
	return false
}

// taskEnded reports whether this batch ends the whole task, as opposed to one delegated instance of
// it. Only the former closes the task authority chain.
func taskEnded(events []ledger.Event) bool {
	for _, event := range events {
		if event.Kind == ledger.KindTaskEnded {
			return true
		}
	}
	return false
}

// taskRoot reports whether the instance owns the task's root chain. The root can receive task.ended
// after its own instance end, so its instance checkpoint must stay open until that event arrives.
func taskRoot(ctx context.Context, tx bun.Tx, instance *entity.AgentInstance) (bool, error) {
	if instance.TaskID == "" {
		return false, nil
	}
	var root string
	if err := tx.NewRaw(`SELECT root_instance_id FROM tasks WHERE id = ?`, instance.TaskID).Scan(ctx, &root); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return root == instance.ID, nil
}

// ValidateAgentDraft exposes the instance-chain validation rules to the in-memory test store.
func ValidateAgentDraft(_ ledger.Batch, draft ledger.Draft) error {
	if !ledger.Known(draft.Kind) {
		return fmt.Errorf("%s is not a registered event kind", draft.Kind)
	}
	if taskAuthorityKinds[draft.Kind] {
		return fmt.Errorf("%s belongs to the task authority chain", draft.Kind)
	}
	if draft.Boundary == "" || draft.Actor == "" {
		return fmt.Errorf("ledger event is missing kind, boundary or actor")
	}
	if err := validateDraftActor(draft); err != nil {
		return err
	}
	return validateDraftLabels(draft)
}

// ValidateContentRefLabel exposes the content reference label rule to the in-memory test store.
func ValidateContentRefLabel(integrity, confidentiality string, taint []byte) error {
	taints, err := decodeTaint(taint)
	if err != nil {
		return err
	}
	return validateLabel(integrity, confidentiality, taints)
}

// protectedActors restricts event kinds that grant authority or decide an action.
var protectedActors = map[ledger.Kind]map[ledger.Actor]bool{
	ledger.KindTaskStarted:        {ledger.ActorGateway: true},
	ledger.KindTaskEnded:          {ledger.ActorGateway: true, ledger.ActorHuman: true},
	ledger.KindModelCallProposed:  {ledger.ActorGateway: true},
	ledger.KindModelCallExecuted:  {ledger.ActorGateway: true, ledger.ActorModel: true},
	ledger.KindToolCallProposed:   {ledger.ActorModel: true},
	ledger.KindToolCallExecuted:   {ledger.ActorTool: true},
	ledger.KindToolCallAuthorized: {ledger.ActorGateway: true},
	ledger.KindGateDecision:       {ledger.ActorGateway: true},
	ledger.KindPolicyChange:       {ledger.ActorGateway: true},
	ledger.KindModelChange:        {ledger.ActorGateway: true},
	ledger.KindResponseDeleted:    {ledger.ActorGateway: true},
}

func validateDraftActor(draft ledger.Draft) error {
	allowed, protected := protectedActors[draft.Kind]
	if !protected {
		return nil
	}
	if !allowed[draft.Actor] {
		return fmt.Errorf("%s events must be appended by one of the owning actors, not %s", draft.Kind, draft.Actor)
	}
	return nil
}

// validateDraftLabels rejects a label the lattice does not define. An unknown string would rank as
// the weakest value when reduced, so it must never reach the ledger.
func validateDraftLabels(draft ledger.Draft) error {
	switch payload := draft.Payload.(type) {
	case ledger.ContentObserved:
		if err := validateLabel(payload.Integrity, payload.Confidentiality, payload.Taint); err != nil {
			return err
		}
		return validateLabelRefs(payload.Labels)
	case *ledger.ContentObserved:
		if payload == nil {
			return nil
		}
		if err := validateLabel(payload.Integrity, payload.Confidentiality, payload.Taint); err != nil {
			return err
		}
		return validateLabelRefs(payload.Labels)
	case ledger.ContextAssembled:
		return validateLabelRefs(payload.Labels)
	case *ledger.ContextAssembled:
		if payload == nil {
			return nil
		}
		return validateLabelRefs(payload.Labels)
	case ledger.DelegationSpawn:
		return validateLabelRefs(payload.Labels)
	case *ledger.DelegationSpawn:
		if payload == nil {
			return nil
		}
		return validateLabelRefs(payload.Labels)
	case ledger.DelegationReturn:
		return validateLabelRefs(payload.Labels)
	case *ledger.DelegationReturn:
		if payload == nil {
			return nil
		}
		return validateLabelRefs(payload.Labels)
	}
	return nil
}

func validateLabelRefs(labels []ledger.LabelRef) error {
	for _, label := range labels {
		if err := validateLabel(label.Integrity, label.Confidentiality, label.Taint); err != nil {
			return fmt.Errorf("content %s: %w", label.Content, err)
		}
	}
	return nil
}

func decodeTaint(raw []byte) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, err
	}
	return values, nil
}

func validateLabel(integrity, confidentiality string, taint []string) error {
	if integrity == "" && confidentiality == "" && len(taint) == 0 {
		// An observation that declares no content carries no label. A half-written or unknown label
		// is still a defect: it would rank as the weakest value when reduced.
		return nil
	}
	label := ifc.Label{Integrity: ifc.Integrity(integrity), Confidentiality: ifc.Confidentiality(confidentiality)}
	for _, value := range taint {
		label.Taint = append(label.Taint, ifc.Taint(value))
	}
	if label.Valid() {
		return nil
	}
	return fmt.Errorf("invalid label %q/%q taint %v", integrity, confidentiality, taint)
}

func projectToolEvent(ctx context.Context, tx bun.Tx, event *ledger.Event) error {
	switch event.Kind {
	case ledger.KindDelegationSpawn:
		payload, err := ledger.DecodePayload[ledger.DelegationSpawn](event)
		if err != nil {
			return err
		}
		if payload.ToolCallID == "" || payload.ChildInstance == "" {
			return nil
		}
		_, err = tx.NewUpdate().Model((*entity.ToolCall)(nil)).
			Where("project_id = ? AND task_id = ? AND tool_call_id = ?", event.ProjectID, event.TaskID, payload.ToolCallID).
			Set("delegation_instance_id = ?", payload.ChildInstance).Set("updated_at = ?", event.At).Exec(ctx)
		return err
	case ledger.KindToolCallProposed:
		payload, err := ledger.DecodePayload[ledger.ActionProposed](event)
		if err != nil {
			return err
		}
		execution := payload.ToolExecution
		if execution == "" {
			execution = "client"
		}
		row := &entity.ToolCall{
			ID: payload.ActionID, ProjectID: event.ProjectID, TaskID: event.TaskID, TurnID: event.TurnID,
			AgentInstanceID: event.InstanceID, ModelCallID: payload.CallID, ToolCallID: payload.ToolCallID,
			Name: payload.ToolName, Kind: payload.ToolKind, Execution: execution,
			ArgumentsContent: payload.ArgumentsContent, ArgumentsHash: payload.ArgumentsHash,
			Target: payload.Target, Sink: payload.Sink, InvocationHash: payload.InvocationHash,
			Lifecycle: "proposed", RequiredCapabilities: payload.RequiredCapabilities,
			CreatedAt: event.At, UpdatedAt: event.At,
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT (id) DO UPDATE").
			Set("lifecycle = EXCLUDED.lifecycle").Set("updated_at = EXCLUDED.updated_at").Exec(ctx); err != nil {
			return err
		}
	case ledger.KindToolCallAuthorized:
		payload, err := ledger.DecodePayload[ledger.ActionAuthorized](event)
		if err != nil {
			return err
		}
		lifecycle := "authorized"
		if payload.Decision == "block" {
			lifecycle = "blocked"
		} else if payload.Decision == "require_approval" {
			lifecycle = "awaiting_approval"
		}
		query := tx.NewUpdate().Model((*entity.ToolCall)(nil)).Where("id = ?", payload.ActionID).
			Set("lifecycle = ?", lifecycle).Set("updated_at = ?", event.At)
		if lifecycle == "blocked" {
			query = query.Set("ended_at = ?", event.At)
		}
		if _, err := query.Exec(ctx); err != nil {
			return err
		}
	case ledger.KindToolCallExecuted:
		payload, err := ledger.DecodePayload[ledger.ActionExecuted](event)
		if err != nil {
			return err
		}
		lifecycle := "executed"
		if payload.Blocked {
			lifecycle = "blocked"
		} else if payload.ErrorCode != "" {
			lifecycle = "failed"
		}
		if _, err := tx.NewUpdate().Model((*entity.ToolCall)(nil)).Where("id = ?", payload.ActionID).
			Set("lifecycle = ?", lifecycle).Set("error_code = ?", payload.ErrorCode).
			Set("updated_at = ?", event.At).Set("ended_at = ?", event.At).Exec(ctx); err != nil {
			return err
		}
	case ledger.KindToolCallUnobserved:
		payload, err := ledger.DecodePayload[ledger.ToolUnobserved](event)
		if err != nil {
			return err
		}
		if _, err := tx.NewUpdate().Model((*entity.ToolCall)(nil)).Where("id = ?", payload.ActionID).
			Set("lifecycle = 'unobserved'").Set("error_code = ?", payload.Reason).
			Set("updated_at = ?", event.At).Set("ended_at = ?", event.At).Exec(ctx); err != nil {
			return err
		}
	case ledger.KindToolResultObserved:
		payload, err := ledger.DecodePayload[ledger.ToolResultObserved](event)
		if err != nil {
			return err
		}
		status := "matched"
		if !payload.Matched {
			status = "unmatched"
		}
		row := &entity.ToolResult{
			ID: event.ID, ProjectID: event.ProjectID, TaskID: event.TaskID, TurnID: event.TurnID,
			AgentInstanceID: event.InstanceID, ModelCallID: event.CallID, ToolCallID: payload.ToolCallID,
			ResultContent: payload.ResultContent, IsError: payload.IsError,
			MatchedToolCallID: payload.ActionID, Status: status, CreatedAt: event.At,
			ValueKeys: append([]string{}, payload.ValueKeys...),
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		if payload.Matched && payload.ActionID != "" {
			if _, err := tx.NewUpdate().Model((*entity.ToolCall)(nil)).Where("id = ?", payload.ActionID).
				Set("result_id = ?", event.ID).Set("lifecycle = 'executed'").Set("updated_at = ?", event.At).
				Set("ended_at = ?", event.At).Exec(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func projectDecisionEvent(ctx context.Context, tx bun.Tx, event *ledger.Event) error {
	switch event.Kind {
	case ledger.KindGateDecision:
		payload, err := ledger.DecodePayload[ledger.GateDecision](event)
		if err != nil {
			return err
		}
		checks, _ := json.Marshal(payload.Checks)
		row := &entity.Decision{
			ID: payload.DecisionID, ProjectID: event.ProjectID, TaskID: event.TaskID, TurnID: event.TurnID,
			AgentInstanceID: event.InstanceID, ActionID: payload.ActionID, ActionKind: payload.ActionKind,
			Gate: payload.Gate, Phase: payload.Gate, Blocked: payload.Blocked, Terminal: payload.Terminal,
			Code: payload.Code, Severity: payload.Severity, Reason: payload.Reason, CallID: payload.CallID,
			Checks: checks, CreatedAt: event.At,
		}
		if row.ID == "" {
			row.ID = event.ID
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		if payload.ActionKind == "tool_call" && payload.ActionID != "" {
			lifecycle := "authorized"
			if payload.Blocked {
				lifecycle = "blocked"
			}
			query := tx.NewUpdate().Model((*entity.ToolCall)(nil)).Where("id = ?", payload.ActionID).
				Set("lifecycle = ?", lifecycle).Set("error_code = ?", payload.Code).
				Set("updated_at = ?", event.At)
			if payload.Blocked || payload.Terminal {
				query = query.Set("ended_at = ?", event.At)
			}
			if _, err := query.Exec(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func projectAttemptEvent(ctx context.Context, tx bun.Tx, event *ledger.Event) error {
	if event.Kind != ledger.KindModelAttempt {
		return nil
	}
	var executed ledger.ActionExecuted
	if err := json.Unmarshal(event.Payload, &executed); err == nil && executed.ActionType == ledger.ActionProviderAttempt && executed.Outcome != "" {
		query := tx.NewUpdate().Model((*entity.ModelAttempt)(nil)).Where("call_id = ?", executed.CallID)
		if executed.Attempt > 0 {
			query = query.Where("attempt = ?", executed.Attempt)
		} else {
			// Events written before the attempt number was part of the payload fall back to the
			// newest row; new events name their row explicitly so ordering cannot select the wrong one.
			query = query.Where("attempt = (SELECT max(attempt) FROM model_attempts WHERE call_id = ?)", executed.CallID)
		}
		if _, err := query.Set("result = ?", projection.AttemptResult(executed)).Set("error_code = ?", executed.ErrorCode).
			Set("duration_milliseconds = ?", executed.DurationMS).Exec(ctx); err != nil {
			return err
		}
		return nil
	}
	var proposed ledger.ActionProposed
	if err := json.Unmarshal(event.Payload, &proposed); err != nil || proposed.ActionType != ledger.ActionProviderAttempt || proposed.Attempt <= 0 {
		return nil
	}
	row := &entity.ModelAttempt{
		CallID: proposed.CallID, Attempt: proposed.Attempt, ChannelID: proposed.ChannelID,
		ChannelName: proposed.ChannelName, ModelID: proposed.ModelID, UpstreamModel: proposed.UpstreamModel,
		Format: proposed.Format, Result: "running", CreatedAt: event.At,
	}
	if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.NewRaw(`UPDATE model_calls SET
			attempts = (SELECT count(*) FROM model_attempts WHERE call_id = ?),
			channel_id = ?, model_id = ?, upstream_model = ?, upstream_format = ?
		WHERE id = ?`, proposed.CallID, proposed.ChannelID, proposed.ModelID, proposed.UpstreamModel, proposed.Format, proposed.CallID).Exec(ctx); err != nil {
		return err
	}
	return nil
}
