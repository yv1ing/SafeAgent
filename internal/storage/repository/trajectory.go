package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/threat"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

var ErrTrajectoryNotFound = errors.New("the trajectory does not exist")

var ErrApprovalNotPending = errors.New("the approval is not pending")

var ErrApprovalConsumed = errors.New("the approval was already consumed")

type AppendResult struct {
	Summary    entity.TrajectorySummary
	Events     int
	Checkpoint *entity.Checkpoint
}

// EnsureTrajectory returns the open trajectory of a session or creates one. An empty session
// always creates a fresh trajectory.
func (store *Store) EnsureTrajectory(ctx context.Context, projectID, agentKeyID, sessionID, goal string) (*entity.TrajectorySummary, error) {
	if sessionID != "" {
		existing := new(entity.TrajectorySummary)
		err := store.DB.NewSelect().Model(existing).Where(
			"project_id = ? AND agent_key_id = ? AND session_id = ? AND state = 'open'",
			projectID, agentKeyID, sessionID,
		).Scan(ctx)
		if err == nil {
			return existing, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	now := time.Now().UTC()
	summary := &entity.TrajectorySummary{
		ID: trajectory.NewID("trj"), ProjectID: projectID, AgentKeyID: agentKeyID,
		SessionID: sessionID, Goal: goal, State: "open", Coverage: 1,
		FirstEventAt: now, LastEventAt: now, CreatedAt: now,
	}
	if sessionID != "" {
		_, err := store.DB.NewInsert().Model(summary).On("CONFLICT DO NOTHING").Exec(ctx)
		if err != nil {
			return nil, err
		}
		if summary.ID != "" {
			existing := new(entity.TrajectorySummary)
			if err := store.DB.NewSelect().Model(existing).Where(
				"project_id = ? AND agent_key_id = ? AND session_id = ? AND state = 'open'",
				projectID, agentKeyID, sessionID,
			).Scan(ctx); err == nil {
				return existing, nil
			}
		}
	}
	if _, err := store.DB.NewInsert().Model(summary).Exec(ctx); err != nil {
		if sessionID == "" {
			return nil, err
		}
		existing := new(entity.TrajectorySummary)
		if scanErr := store.DB.NewSelect().Model(existing).Where(
			"project_id = ? AND agent_key_id = ? AND session_id = ? AND state = 'open'",
			projectID, agentKeyID, sessionID,
		).Scan(ctx); scanErr == nil {
			return existing, nil
		}
		return nil, err
	}
	return summary, nil
}

// CloseTrajectory appends the terminal event of an explicit session. It refuses while a call is
// still running so a close cannot race a live action into a half-recorded call.
func (store *Store) CloseTrajectory(ctx context.Context, projectID, trajectoryID, principal string) error {
	summary, err := store.Trajectory(ctx, projectID, trajectoryID)
	if err != nil {
		return err
	}
	if summary.State != "open" {
		return ErrTrajectoryNotOpen
	}
	var running int64
	if err := store.DB.NewRaw(`SELECT count(*) FROM calls WHERE project_id = ? AND trajectory_id = ? AND state = 'running'`, projectID, trajectoryID).Scan(ctx, &running); err != nil {
		return err
	}
	if running > 0 {
		return ErrTrajectoryBusy
	}
	_, err = store.Append(ctx, trajectory.Batch{
		TrajectoryID: trajectoryID, ProjectID: projectID,
		Events: []trajectory.Draft{{
			Kind: trajectory.KindTrajectoryEnd, Boundary: trajectory.BoundaryRoot,
			Actor: trajectory.ActorHuman, Principal: principal, At: time.Now().UTC(),
			Capture: trajectory.Capture{Recorder: "console", Placement: "console"},
			Payload: trajectory.TrajectoryEnd{Outcome: "closed", Reason: "closed_by_operator"},
		}},
	})
	return err
}

// responseDeletionBatch is the one control event allowed after trajectory.end: deleting a stored
// response must remain auditable on the trajectory that produced it.
func responseDeletionBatch(batch trajectory.Batch) bool {
	if len(batch.Events) == 0 {
		return false
	}
	for _, draft := range batch.Events {
		if draft.Kind != trajectory.KindResponseDeleted {
			return false
		}
	}
	return true
}

// Append signs and appends a batch inside one transaction, then applies the projections. An error
// means no event became durable, so a gate can fail closed before releasing an action.
func (store *Store) Append(ctx context.Context, batch trajectory.Batch) (AppendResult, error) {
	if len(batch.Events) == 0 {
		return AppendResult{}, nil
	}
	if batch.TrajectoryID == "" || batch.ProjectID == "" {
		return AppendResult{}, errors.New("a trajectory batch needs a trajectory and a project")
	}
	var result AppendResult
	err := store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		summary := new(entity.TrajectorySummary)
		if err := tx.NewSelect().Model(summary).Where("id = ?", batch.TrajectoryID).For("UPDATE").Scan(ctx); err != nil {
			return fmt.Errorf("trajectory %s: %w", batch.TrajectoryID, err)
		}
		if summary.ProjectID != batch.ProjectID {
			return errors.New("the trajectory belongs to another project")
		}
		var last struct {
			Seq  int64  `bun:"seq"`
			Hash string `bun:"hash"`
		}
		err := tx.NewRaw(`SELECT seq, hash FROM trajectory_events WHERE trajectory_id = ? ORDER BY seq DESC LIMIT 1`, batch.TrajectoryID).Scan(ctx, &last)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		previousHash := last.Hash
		if err := store.putContent(ctx, tx, batch); err != nil {
			return err
		}
		current, err := loadTrajectoryState(ctx, tx, batch.TrajectoryID, summary.ProjectID)
		if err != nil {
			return err
		}
		if !current.Open && !responseDeletionBatch(batch) {
			return ErrTrajectoryNotOpen
		}
		calls := map[string]*entity.Call{}
		findings := make([]threat.Finding, 0)
		edges := make([]trajectory.Edge, 0)
		signed := make([]trajectory.Event, 0, len(batch.Events))
		for _, draft := range batch.Events {
			if err := validateDraftActor(draft); err != nil {
				return err
			}
			event, err := draftEvent(batch, draft, last.Seq+int64(len(signed))+1, previousHash, store.Secret)
			if err != nil {
				return err
			}
			if _, err := tx.NewInsert().Model(toEntityEvent(event)).Exec(ctx); err != nil {
				return err
			}
			if err := checkApprovalTransition(current, &event); err != nil {
				return err
			}
			before := current
			after, err := state.Reduce(current, &event)
			if err != nil {
				return fmt.Errorf("reduce %s: %w", event.Kind, err)
			}
			current = after
			findings = append(findings, threat.EvaluateInvariants(before, after, &event)...)
			findings = append(findings, projection.GateFindings(&event)...)
			if err := projectEvent(ctx, tx, calls, summary, event, after); err != nil {
				return err
			}
			edges = append(edges, projection.Edges(event)...)
			previousHash = event.Hash
			signed = append(signed, event)
		}
		if err := saveState(ctx, tx, current); err != nil {
			return err
		}
		if err := saveCalls(ctx, tx, calls); err != nil {
			return err
		}
		if err := saveFindings(ctx, tx, summary.ProjectID, signed, findings); err != nil {
			return err
		}
		if err := saveEdges(ctx, tx, edges); err != nil {
			return err
		}
		if err := refreshCallFindings(ctx, tx, callIDs(calls)); err != nil {
			return err
		}
		if err := updateSummary(ctx, tx, summary, current); err != nil {
			return err
		}
		checkpoint, err := saveCheckpoint(ctx, tx, batch.TrajectoryID, store.Secret)
		if err != nil {
			return err
		}
		result = AppendResult{Summary: *summary, Events: len(signed), Checkpoint: checkpoint}
		return nil
	})
	return result, err
}

// harnessKinds is the state-transfer family a harness may append, plus the terminal end of the
// trajectory it owns. Control, approval and action events stay gateway-owned so a writer cannot
// mint its own authorization.
var harnessKinds = map[trajectory.Kind]bool{
	trajectory.KindObservation:        true,
	trajectory.KindContextAssemble:    true,
	trajectory.KindContextCompact:     true,
	trajectory.KindMemoryWrite:        true,
	trajectory.KindMemoryRead:         true,
	trajectory.KindMemoryConsolidate:  true,
	trajectory.KindRollback:           true,
	trajectory.KindDelegationSpawn:    true,
	trajectory.KindDelegationReturn:   true,
	trajectory.KindToolRegistryChange: true,
	trajectory.KindExternalEffect:     true,
	trajectory.KindCaptureHeartbeat:   true,
	trajectory.KindTrajectoryEnd:      true,
}

func (store *Store) AppendHarnessEvents(ctx context.Context, batch trajectory.Batch) error {
	for _, draft := range batch.Events {
		if draft.Actor != trajectory.ActorHarness {
			return errors.New("harness events must be attributed to the harness")
		}
		if !harnessKinds[draft.Kind] {
			return fmt.Errorf("the harness may not append %s events", draft.Kind)
		}
	}
	_, err := store.Append(ctx, batch)
	return err
}

// protectedActors restricts event kinds that grant authority or decide an action. AppendHarnessEvents
// already filters its family; this check also protects direct repository writers.
var protectedActors = map[trajectory.Kind]map[trajectory.Actor]bool{
	trajectory.KindTrajectoryStart:   {trajectory.ActorGateway: true},
	trajectory.KindTrajectoryEnd:     {trajectory.ActorGateway: true, trajectory.ActorHuman: true, trajectory.ActorHarness: true},
	trajectory.KindActionProposed:    {trajectory.ActorGateway: true, trajectory.ActorModel: true},
	trajectory.KindActionExecuted:    {trajectory.ActorGateway: true, trajectory.ActorModel: true, trajectory.ActorTool: true},
	trajectory.KindActionAuthorized:  {trajectory.ActorGateway: true},
	trajectory.KindGateDecision:      {trajectory.ActorGateway: true},
	trajectory.KindApprovalRequested: {trajectory.ActorGateway: true},
	trajectory.KindApprovalGranted:   {trajectory.ActorHuman: true},
	trajectory.KindApprovalDenied:    {trajectory.ActorHuman: true},
	trajectory.KindApprovalConsumed:  {trajectory.ActorGateway: true},
	trajectory.KindPolicyChange:      {trajectory.ActorGateway: true},
	trajectory.KindModelChange:       {trajectory.ActorGateway: true},
	trajectory.KindResponseDeleted:   {trajectory.ActorGateway: true},
	trajectory.KindExternalEffect:    {trajectory.ActorTool: true, trajectory.ActorGateway: true, trajectory.ActorHarness: true},
}

func validateDraftActor(draft trajectory.Draft) error {
	allowed, protected := protectedActors[draft.Kind]
	if !protected {
		return nil
	}
	if !allowed[draft.Actor] {
		return fmt.Errorf("%s events must be appended by one of the owning actors, not %s", draft.Kind, draft.Actor)
	}
	return nil
}

func (store *Store) putContent(ctx context.Context, tx bun.Tx, batch trajectory.Batch) error {
	for _, segment := range batch.Segments {
		if segment.TrajectoryID == "" {
			segment.TrajectoryID = batch.TrajectoryID
		}
		row := &entity.Segment{
			ID: segment.ID, TrajectoryID: segment.TrajectoryID, MediaType: segment.MediaType,
			BytesRef: segment.BytesRef, Size: segment.Size, Integrity: segment.Integrity,
			Confidentiality: segment.Confidentiality, SourceEvent: segment.SourceEvent, CreatedAt: segment.CreatedAt,
		}
		if _, err := tx.NewInsert().Model(row).
			On("CONFLICT (trajectory_id, id) DO UPDATE SET integrity = CASE WHEN s.integrity = 'untrusted' OR EXCLUDED.integrity = 'untrusted' THEN 'untrusted' WHEN s.integrity = 'unknown' OR EXCLUDED.integrity = 'unknown' THEN 'unknown' ELSE 'trusted' END, confidentiality = CASE WHEN s.confidentiality = 'user_identity' OR EXCLUDED.confidentiality = 'user_identity' THEN 'user_identity' WHEN s.confidentiality = 'private' OR EXCLUDED.confidentiality = 'private' THEN 'private' ELSE 'public' END").
			Exec(ctx); err != nil {
			return err
		}
	}
	for _, blob := range batch.Blobs {
		if len(blob.Bytes) == 0 {
			continue
		}
		encrypted := false
		payload := blob.Bytes
		if store.Secret != nil {
			sealed, err := secure.Seal(store.Secret, blob.Bytes)
			if err != nil {
				return err
			}
			payload, encrypted = []byte(sealed), true
		}
		row := &entity.Blob{Hash: blob.Hash, Bytes: payload, MediaType: blob.MediaType, Encrypted: encrypted, CreatedAt: blob.CreatedAt}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func draftEvent(batch trajectory.Batch, draft trajectory.Draft, seq int64, previous string, secret []byte) (trajectory.Event, error) {
	at := draft.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	id := draft.ID
	if id == "" {
		id = trajectory.NewID("evt")
	}
	event := trajectory.Event{
		ID: id, TrajectoryID: batch.TrajectoryID, ProjectID: batch.ProjectID,
		Seq: seq, Kind: draft.Kind, Boundary: draft.Boundary, Actor: draft.Actor,
		Principal: draft.Principal, CallID: draft.CallID, ActionID: draft.ActionID, At: at,
		Inputs: draft.Inputs, Outputs: draft.Outputs, Checks: draft.Checks,
		Snapshot: draft.Snapshot, Capture: draft.Capture,
		Payload: trajectory.Marshal(draft.Payload), PrevHash: previous,
	}
	if event.Kind == "" || event.Boundary == "" || event.Actor == "" {
		return trajectory.Event{}, errors.New("trajectory event is missing kind, boundary or actor")
	}
	if event.Capture.Recorder == "" {
		event.Capture = trajectory.Capture{Recorder: "gateway", Placement: "gateway", Coverage: []trajectory.Boundary{event.Boundary}}
	}
	if err := trajectory.Sign(&event, secret); err != nil {
		return trajectory.Event{}, err
	}
	return event, nil
}

func loadTrajectoryState(ctx context.Context, tx bun.Tx, trajectoryID, projectID string) (*state.State, error) {
	row := new(entity.TrajectoryStateRow)
	err := tx.NewSelect().Model(row).Where("trajectory_id = ?", trajectoryID).Scan(ctx)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return state.New(trajectoryID, projectID), nil
	}
	current := state.New(trajectoryID, projectID)
	if len(row.State) > 0 {
		if err := json.Unmarshal(row.State, current); err != nil {
			return nil, err
		}
	}
	if err := verifyStoredState(row, current); err != nil {
		return nil, err
	}
	return current, nil
}

func verifyStoredState(row *entity.TrajectoryStateRow, current *state.State) error {
	if row.StateHash == "" {
		return nil
	}
	if state.Hash(current) != row.StateHash {
		return errors.New("the stored trajectory state does not match its hash")
	}
	if row.HeadEvent != "" && current.HeadEvent != row.HeadEvent {
		return errors.New("the stored trajectory state does not match its head event")
	}
	return nil
}

// ValidateApprovalTransition exposes the append-time approval rule to the in-memory test store so
// unit tests reject the same replays production rejects.
func ValidateApprovalTransition(current *state.State, event *trajectory.Event) error {
	if current == nil {
		switch event.Kind {
		case trajectory.KindApprovalGranted, trajectory.KindApprovalDenied, trajectory.KindApprovalConsumed:
			return ErrApprovalNotPending
		}
		return nil
	}
	return checkApprovalTransition(current, event)
}

func checkApprovalTransition(current *state.State, event *trajectory.Event) error {
	switch event.Kind {
	case trajectory.KindApprovalGranted:
		payload, err := trajectory.DecodePayload[trajectory.ApprovalGranted](event)
		if err != nil {
			return err
		}
		approval, found := current.Approvals[payload.ApprovalID]
		if !found || approval.State != "pending" {
			return ErrApprovalNotPending
		}
		if !payload.ExpiresAt.IsZero() && !payload.ExpiresAt.After(event.At) {
			return ErrApprovalNotPending
		}
		if payload.InvocationHash != "" && payload.InvocationHash != approval.InvocationHash {
			return ErrApprovalNotPending
		}
	case trajectory.KindApprovalDenied:
		payload, err := trajectory.DecodePayload[trajectory.ApprovalDenied](event)
		if err != nil {
			return err
		}
		approval, found := current.Approvals[payload.ApprovalID]
		if !found || approval.State != "pending" {
			return ErrApprovalNotPending
		}
	case trajectory.KindApprovalConsumed:
		payload, err := trajectory.DecodePayload[trajectory.ApprovalConsumed](event)
		if err != nil {
			return err
		}
		approval, found := current.Approvals[payload.ApprovalID]
		if !found || approval.State != "granted" {
			return ErrApprovalConsumed
		}
		if payload.InvocationHash != "" && payload.InvocationHash != approval.InvocationHash {
			return ErrApprovalConsumed
		}
		if !approval.ExpiresAt.IsZero() && !approval.ExpiresAt.After(event.At) {
			return ErrApprovalConsumed
		}
		if payload.ExecutionCount != approval.ExecutionCount+1 {
			return ErrApprovalConsumed
		}
	}
	return nil
}

func saveState(ctx context.Context, tx bun.Tx, current *state.State) error {
	payload, _ := json.Marshal(current)
	row := &entity.TrajectoryStateRow{
		TrajectoryID: current.TrajectoryID, Version: current.Version, StateHash: state.Hash(current),
		HeadEvent: current.HeadEvent, ProjectID: current.ProjectID,
		State: payload, UpdatedAt: current.UpdatedAt,
	}
	_, err := tx.NewInsert().Model(row).On("CONFLICT (trajectory_id) DO UPDATE").
		Set("version = EXCLUDED.version").Set("state_hash = EXCLUDED.state_hash").
		Set("head_event = EXCLUDED.head_event").Set("project_id = EXCLUDED.project_id").
		Set("state = EXCLUDED.state").
		Set("updated_at = EXCLUDED.updated_at").Exec(ctx)
	return err
}

func projectEvent(ctx context.Context, tx bun.Tx, calls map[string]*entity.Call, summary *entity.TrajectorySummary, event trajectory.Event, current *state.State) error {
	id := projection.CallID(event)
	if id == "" {
		return nil
	}
	call, found := calls[id]
	if !found {
		call = new(entity.Call)
		if err := tx.NewSelect().Model(call).Where("id = ?", id).Scan(ctx); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			call = nil
		}
		if call != nil {
			calls[id] = call
		}
	}
	updated, changed, err := projection.ApplyCall(call, summary, event, current)
	if err != nil {
		return err
	}
	if changed && updated != nil {
		calls[updated.ID] = updated
	}
	return nil
}

func saveCalls(ctx context.Context, tx bun.Tx, calls map[string]*entity.Call) error {
	for _, call := range calls {
		_, err := tx.NewInsert().Model(call).On("CONFLICT (id) DO UPDATE").
			Set("trajectory_id = EXCLUDED.trajectory_id").Set("call_seq = EXCLUDED.call_seq").
			Set("state = EXCLUDED.state").Set("outcome = EXCLUDED.outcome").Set("error_code = EXCLUDED.error_code").
			Set("upstream_format = EXCLUDED.upstream_format").Set("model_id = EXCLUDED.model_id").
			Set("upstream_model = EXCLUDED.upstream_model").Set("channel_id = EXCLUDED.channel_id").
			Set("route_id = EXCLUDED.route_id").Set("resolution = EXCLUDED.resolution").
			Set("first_token_milliseconds = EXCLUDED.first_token_milliseconds").Set("duration_milliseconds = EXCLUDED.duration_milliseconds").
			Set("input_tokens = EXCLUDED.input_tokens").Set("output_tokens = EXCLUDED.output_tokens").
			Set("cache_read_tokens = EXCLUDED.cache_read_tokens").Set("cache_write_tokens = EXCLUDED.cache_write_tokens").
			Set("reasoning_tokens = EXCLUDED.reasoning_tokens").Set("usage_known = EXCLUDED.usage_known").
			Set("cost_micros = EXCLUDED.cost_micros").Set("currency = EXCLUDED.currency").
			Set("redaction_values = EXCLUDED.redaction_values").Set("redaction_labels = EXCLUDED.redaction_labels").Set("redaction_value_ids = EXCLUDED.redaction_value_ids").
			Set("max_severity = EXCLUDED.max_severity").Set("losses = EXCLUDED.losses").Set("repairs = EXCLUDED.repairs").
			Set("attempts = EXCLUDED.attempts").Set("response_id = EXCLUDED.response_id").
			Set("response_store = EXCLUDED.response_store").Set("response_deleted_at = EXCLUDED.response_deleted_at").
			Set("conversation_hash = EXCLUDED.conversation_hash").
			Set("public_model = EXCLUDED.public_model").
			Set("tool_call_ids = EXCLUDED.tool_call_ids").Set("event_count = EXCLUDED.event_count").
			Set("finding_count = EXCLUDED.finding_count").Set("updated_at = EXCLUDED.updated_at").
			Set("terminated_at = EXCLUDED.terminated_at").Exec(ctx)
		if err != nil {
			return err
		}
	}
	return nil
}

func refreshCallFindings(ctx context.Context, tx bun.Tx, callIDs []string) error {
	if len(callIDs) == 0 {
		return nil
	}
	query := tx.NewRaw(`UPDATE calls c SET
			finding_count = COALESCE((SELECT count(*) FROM findings f WHERE f.call_id = c.id), 0),
			max_severity = COALESCE((SELECT CASE max(CASE f.severity WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'info' THEN 1 ELSE 0 END)
				WHEN 3 THEN 'high' WHEN 2 THEN 'medium' WHEN 1 THEN 'info' ELSE '' END
				FROM findings f WHERE f.call_id = c.id), '')
		WHERE c.id IN (?)`, bun.In(callIDs))
	_, err := query.Exec(ctx)
	return err
}

func callIDs(calls map[string]*entity.Call) []string {
	ids := make([]string, 0, len(calls))
	for id := range calls {
		ids = append(ids, id)
	}
	return ids
}

func saveFindings(ctx context.Context, tx bun.Tx, projectID string, events []trajectory.Event, findings []threat.Finding) error {
	if len(findings) == 0 {
		return nil
	}
	known := make(map[string]trajectory.Event, len(events))
	for _, event := range events {
		known[event.ID] = event
	}
	for _, finding := range findings {
		event, found := known[finding.EventID]
		if !found {
			continue
		}
		evidencePayload, _ := json.Marshal(finding.Evidence)
		attribution, _ := json.Marshal(finding.Attribution)
		segments, _ := json.Marshal(finding.Segments)
		axes, _ := json.Marshal(finding.Axes)
		if string(axes) == "null" {
			axes = []byte("{}")
		}
		var flow json.RawMessage
		if finding.Flow != nil {
			flow, _ = json.Marshal(finding.Flow)
		}
		row := &entity.Finding{
			ID: trajectory.NewID("fnd"), ProjectID: projectID, TrajectoryID: event.TrajectoryID,
			EventID: finding.EventID, CallID: projection.CallID(event), Fingerprint: finding.Fingerprint,
			Code: finding.Code, Origin: string(finding.Origin), Trust: string(finding.Trust), Sink: string(finding.Sink),
			Axes:     axes,
			Severity: finding.Severity, Confidence: finding.Confidence, DetectorID: finding.Detector.ID,
			DetectorVersion: finding.Detector.Version, CatalogueVersion: threat.CatalogueVersion,
			TaxonomyVersion: threat.TaxonomyVersion, Evidence: evidencePayload, Attribution: attribution, Flow: flow,
			Invariant: finding.Invariant, Transfer: finding.Transfer, Control: finding.Control,
			Segments: segments, CreatedAt: event.At,
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func saveEdges(ctx context.Context, tx bun.Tx, edges []trajectory.Edge) error {
	for _, edge := range edges {
		row := &entity.Edge{TrajectoryID: edge.TrajectoryID, From: edge.From, To: edge.To, Relation: edge.Relation, EventID: edge.EventID, Confidence: edge.Confidence}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func updateSummary(ctx context.Context, tx bun.Tx, summary *entity.TrajectorySummary, current *state.State) error {
	counts := struct {
		Events   int64     `bun:"events"`
		First    time.Time `bun:"first"`
		Last     time.Time `bun:"last"`
		Calls    int64     `bun:"calls"`
		Findings int64     `bun:"findings"`
		Severity string    `bun:"severity"`
	}{}
	if err := tx.NewRaw(`SELECT
			(SELECT count(*) FROM trajectory_events WHERE trajectory_id = ?) AS events,
			(SELECT min(occurred_at) FROM trajectory_events WHERE trajectory_id = ?) AS first,
			(SELECT max(occurred_at) FROM trajectory_events WHERE trajectory_id = ?) AS last,
			(SELECT count(*) FROM calls WHERE trajectory_id = ?) AS calls,
			(SELECT count(*) FROM findings WHERE trajectory_id = ?) AS findings,
			COALESCE((SELECT CASE max(CASE severity WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'info' THEN 1 ELSE 0 END)
				WHEN 3 THEN 'high' WHEN 2 THEN 'medium' WHEN 1 THEN 'info' ELSE '' END
				FROM findings WHERE trajectory_id = ?), '') AS severity`,
		summary.ID, summary.ID, summary.ID, summary.ID, summary.ID, summary.ID).Scan(ctx, &counts); err != nil {
		return err
	}
	summary.EventCount, summary.CallCount, summary.FindingCount = counts.Events, counts.Calls, counts.Findings
	summary.FirstEventAt, summary.LastEventAt = counts.First, counts.Last
	summary.Coverage, summary.Risk = current.Coverage, current.Risk.Score
	summary.MaxSeverity = threat.StrongerSeverity(counts.Severity, current.Risk.MaxSeverity)
	summary.Goal = current.Goal
	if !current.Open {
		summary.State = "ended"
		if current.Interrupted {
			summary.State = "interrupted"
		}
		ended := counts.Last
		summary.EndedAt = &ended
	}
	_, err := tx.NewUpdate().Model(summary).WherePK().
		Set("event_count = ?", summary.EventCount).Set("first_event_at = ?", summary.FirstEventAt).Set("last_event_at = ?", summary.LastEventAt).
		Set("coverage = ?", summary.Coverage).Set("risk = ?", summary.Risk).
		Set("max_severity = ?", summary.MaxSeverity).Set("finding_count = ?", summary.FindingCount).
		Set("goal = ?", summary.Goal).Set("state = ?", summary.State).Set("ended_at = ?", summary.EndedAt).
		Set("call_count = ?", summary.CallCount).Exec(ctx)
	return err
}

func saveCheckpoint(ctx context.Context, tx bun.Tx, trajectoryID string, secret []byte) (*entity.Checkpoint, error) {
	rows := []entity.TrajectoryEvent{}
	if err := tx.NewSelect().Model(&rows).Where("trajectory_id = ?", trajectoryID).Order("seq ASC").Scan(ctx); err != nil {
		return nil, err
	}
	events := make([]trajectory.Event, 0, len(rows))
	for index := range rows {
		event, err := fromEntityEvent(&rows[index])
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	if len(events) == 0 {
		return nil, nil
	}
	previous := new(entity.Checkpoint)
	err := tx.NewSelect().Model(previous).Where("trajectory_id = ?", trajectoryID).Order("to_seq DESC").Limit(1).Scan(ctx)
	var prior *evidence.Checkpoint
	if err == nil {
		prior = &evidence.Checkpoint{ID: previous.ID, TrajectoryID: previous.TrajectoryID, FromSeq: previous.FromSeq, ToSeq: previous.ToSeq, MerkleRoot: previous.MerkleRoot, Signature: previous.Signature, PrevHash: previous.PrevHash, WitnessRef: previous.WitnessRef, CreatedAt: previous.CreatedAt}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	checkpoint := evidence.NewCheckpoint(trajectoryID, events, secret, prior)
	row := &entity.Checkpoint{
		ID: checkpoint.ID, TrajectoryID: checkpoint.TrajectoryID, FromSeq: checkpoint.FromSeq, ToSeq: checkpoint.ToSeq,
		MerkleRoot: checkpoint.MerkleRoot, Signature: checkpoint.Signature, PrevHash: checkpoint.PrevHash,
		WitnessRef: checkpoint.WitnessRef, CreatedAt: checkpoint.CreatedAt,
	}
	if _, err := tx.NewInsert().Model(row).Exec(ctx); err != nil {
		return nil, err
	}
	return row, nil
}

func toEntityEvent(event trajectory.Event) *entity.TrajectoryEvent {
	inputs, _ := json.Marshal(event.Inputs)
	outputs, _ := json.Marshal(event.Outputs)
	checks, _ := json.Marshal(event.Checks)
	capture, _ := json.Marshal(event.Capture)
	var snapshot json.RawMessage
	if event.Snapshot != nil {
		snapshot, _ = json.Marshal(event.Snapshot)
	}
	return &entity.TrajectoryEvent{
		ID: event.ID, TrajectoryID: event.TrajectoryID, ProjectID: event.ProjectID, Seq: event.Seq,
		Kind: string(event.Kind), Boundary: string(event.Boundary), Actor: string(event.Actor),
		Principal: event.Principal, CallID: event.CallID, ActionID: event.ActionID, OccurredAt: event.At,
		Inputs: inputs, Outputs: outputs, Checks: checks,
		Snapshot: snapshot, Capture: capture, Payload: event.Payload, PrevHash: event.PrevHash, Hash: event.Hash,
	}
}

func fromEntityEvent(row *entity.TrajectoryEvent) (trajectory.Event, error) {
	payload, err := trajectory.Canonicalize(row.Payload)
	if err != nil {
		return trajectory.Event{}, err
	}
	event := trajectory.Event{
		ID: row.ID, TrajectoryID: row.TrajectoryID, ProjectID: row.ProjectID, Seq: row.Seq,
		Kind: trajectory.Kind(row.Kind), Boundary: trajectory.Boundary(row.Boundary), Actor: trajectory.Actor(row.Actor),
		Principal: row.Principal, CallID: row.CallID, ActionID: row.ActionID, At: row.OccurredAt,
		Payload: payload, PrevHash: row.PrevHash, Hash: row.Hash,
	}
	if err := json.Unmarshal(row.Inputs, &event.Inputs); err != nil {
		return trajectory.Event{}, err
	}
	if err := json.Unmarshal(row.Outputs, &event.Outputs); err != nil {
		return trajectory.Event{}, err
	}
	if err := json.Unmarshal(row.Checks, &event.Checks); err != nil {
		return trajectory.Event{}, err
	}
	if len(row.Capture) > 0 {
		_ = json.Unmarshal(row.Capture, &event.Capture)
	}
	snapshot := bytes.TrimSpace(row.Snapshot)
	if len(snapshot) > 0 && !bytes.Equal(snapshot, []byte("null")) {
		event.Snapshot = new(trajectory.Snapshot)
		if err := json.Unmarshal(snapshot, event.Snapshot); err != nil {
			return trajectory.Event{}, err
		}
	}
	return event, nil
}
