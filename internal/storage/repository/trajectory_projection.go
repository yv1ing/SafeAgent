package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/threat"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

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
		return errors.New("the stored trajectory state has no hash")
	}
	storedHash, err := state.Hash(current)
	if err != nil {
		return err
	}
	if storedHash != row.StateHash {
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
		if payload.InvocationHash != approval.InvocationHash {
			return ErrApprovalNotPending
		}
		if !approval.ExpiresAt.IsZero() && payload.ExpiresAt.After(approval.ExpiresAt) {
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
		if payload.InvocationHash != approval.InvocationHash {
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
	payload, err := json.Marshal(current)
	if err != nil {
		return err
	}
	hash, err := state.Hash(current)
	if err != nil {
		return err
	}
	row := &entity.TrajectoryStateRow{
		TrajectoryID: current.TrajectoryID, Version: current.Version, StateHash: hash,
		HeadEvent: current.HeadEvent, ProjectID: current.ProjectID,
		State: payload, UpdatedAt: current.UpdatedAt,
	}
	_, err = tx.NewInsert().Model(row).On("CONFLICT (trajectory_id) DO UPDATE").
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
