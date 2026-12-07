package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

func loadInstanceState(ctx context.Context, tx bun.Tx, instanceID, taskID, projectID string) (*state.State, error) {
	row := new(entity.InstanceStateRow)
	err := tx.NewSelect().Model(row).Where("instance_id = ?", instanceID).Scan(ctx)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return state.New(instanceID, taskID, projectID), nil
	}
	current := state.New(instanceID, taskID, projectID)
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

func verifyStoredState(row *entity.InstanceStateRow, current *state.State) error {
	if row.StateHash == "" {
		return errors.New("the stored instance state has no hash")
	}
	storedHash, err := state.Hash(current)
	if err != nil {
		return err
	}
	if storedHash != row.StateHash {
		return errors.New("the stored instance state does not match its hash")
	}
	if row.HeadEvent != "" && current.HeadEvent != row.HeadEvent {
		return errors.New("the stored instance state does not match its head event")
	}
	return nil
}

// ValidateApprovalTransition exposes the append-time approval rule to the in-memory test store so
// unit tests reject the same replays production rejects.
func ValidateApprovalTransition(current *state.State, event *ledger.Event) error {
	if current == nil {
		switch event.Kind {
		case ledger.KindApprovalGranted, ledger.KindApprovalDenied, ledger.KindApprovalConsumed:
			return ErrApprovalNotPending
		}
		return nil
	}
	return checkApprovalTransition(current, event)
}

func checkApprovalTransition(current *state.State, event *ledger.Event) error {
	switch event.Kind {
	case ledger.KindApprovalGranted:
		payload, err := ledger.DecodePayload[ledger.ApprovalGranted](event)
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
	case ledger.KindApprovalDenied:
		payload, err := ledger.DecodePayload[ledger.ApprovalDenied](event)
		if err != nil {
			return err
		}
		approval, found := current.Approvals[payload.ApprovalID]
		if !found || approval.State != "pending" {
			return ErrApprovalNotPending
		}
	case ledger.KindApprovalConsumed:
		payload, err := ledger.DecodePayload[ledger.ApprovalConsumed](event)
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
	row := &entity.InstanceStateRow{
		InstanceID: current.InstanceID, ProjectID: current.ProjectID, TaskID: current.TaskID,
		Version: current.Version, StateHash: hash, HeadEvent: current.HeadEvent,
		State: payload, UpdatedAt: current.UpdatedAt,
	}
	_, err = tx.NewInsert().Model(row).On("CONFLICT (instance_id) DO UPDATE").
		Set("version = EXCLUDED.version").Set("state_hash = EXCLUDED.state_hash").
		Set("head_event = EXCLUDED.head_event").Set("project_id = EXCLUDED.project_id").
		Set("task_id = EXCLUDED.task_id").Set("state = EXCLUDED.state").
		Set("updated_at = EXCLUDED.updated_at").Exec(ctx)
	return err
}

func projectEvent(ctx context.Context, tx bun.Tx, calls map[string]*entity.Call, event *ledger.Event, current *state.State) error {
	id := projection.CallID(*event)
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
	updated, changed, err := projection.ApplyCall(call, *event, current)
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
			Set("task_id = EXCLUDED.task_id").Set("turn_id = EXCLUDED.turn_id").
			Set("agent_instance_id = EXCLUDED.agent_instance_id").Set("call_seq = EXCLUDED.call_seq").
			Set("client_family = EXCLUDED.client_family").Set("client_session_id = EXCLUDED.client_session_id").
			Set("client_agent_id = EXCLUDED.client_agent_id").Set("client_parent_agent_id = EXCLUDED.client_parent_agent_id").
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
			Set("conversation_hash = EXCLUDED.conversation_hash").Set("history_prefix = EXCLUDED.history_prefix").
			Set("response_segment = EXCLUDED.response_segment").
			Set("definition_fingerprint = EXCLUDED.definition_fingerprint").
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
	query := tx.NewRaw(`UPDATE model_calls c SET
			finding_count = COALESCE((SELECT count(*) FROM findings f WHERE f.call_id = c.id), 0),
			max_severity = COALESCE((SELECT CASE max(CASE f.severity WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'info' THEN 1 ELSE 0 END)
				WHEN 3 THEN 'high' WHEN 2 THEN 'medium' WHEN 1 THEN 'info' ELSE '' END
				FROM findings f WHERE f.call_id = c.id), '')
		WHERE c.id IN (?)`, bun.In(callIDs))
	_, err := query.Exec(ctx)
	return err
}

func saveFindings(ctx context.Context, tx bun.Tx, projectID string, events []ledger.Event, findings []threat.Finding) error {
	if len(findings) == 0 {
		return nil
	}
	known := make(map[string]ledger.Event, len(events))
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
			ID: ledger.NewID("fnd"), ProjectID: projectID, TaskID: event.TaskID, InstanceID: event.InstanceID,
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

func saveEdges(ctx context.Context, tx bun.Tx, edges []ledger.Edge) error {
	for _, edge := range edges {
		row := &entity.Edge{
			ProjectID: edge.ProjectID, TaskID: edge.TaskID, From: edge.From, To: edge.To,
			Relation: edge.Relation, Origin: edge.Origin, EventID: edge.EventID,
			Confidence: edge.Confidence, RuleVersion: edge.RuleVersion, CreatedAt: edge.CreatedAt,
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func updateInstance(ctx context.Context, tx bun.Tx, instance *entity.AgentInstance, current *state.State) error {
	counts := struct {
		Events   int64     `bun:"events"`
		First    time.Time `bun:"first"`
		Last     time.Time `bun:"last"`
		Calls    int64     `bun:"calls"`
		Findings int64     `bun:"findings"`
		Severity string    `bun:"severity"`
	}{}
	if err := tx.NewRaw(`SELECT
			(SELECT count(*) FROM agent_events WHERE instance_id = ?) AS events,
			(SELECT min(occurred_at) FROM agent_events WHERE instance_id = ?) AS first,
			(SELECT max(occurred_at) FROM agent_events WHERE instance_id = ?) AS last,
			(SELECT count(*) FROM model_calls WHERE agent_instance_id = ?) AS calls,
			(SELECT count(*) FROM findings WHERE instance_id = ?) AS findings,
			COALESCE((SELECT CASE max(CASE severity WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'info' THEN 1 ELSE 0 END)
				WHEN 3 THEN 'high' WHEN 2 THEN 'medium' WHEN 1 THEN 'info' ELSE '' END
				FROM findings WHERE instance_id = ?), '') AS severity`,
		instance.ID, instance.ID, instance.ID, instance.ID, instance.ID, instance.ID).Scan(ctx, &counts); err != nil {
		return err
	}
	instance.EventCount, instance.Coverage, instance.Risk = counts.Events, current.Coverage, current.Risk.Score
	instance.ExpectedBoundaries, instance.ObservedBoundaries, instance.CaptureGaps = current.Expected, current.Observed, current.Gaps
	instance.MaxSeverity = threat.StrongerSeverity(counts.Severity, current.Risk.MaxSeverity)
	instance.ChainHead = current.HeadEvent
	instance.FirstEventAt, instance.LastEventAt = counts.First, counts.Last
	instance.Verdict = verdictFor(counts.Severity, current.Coverage, current.CoverageThreshold)
	instance.State = "open"
	if !current.Open {
		instance.State = "ended"
		if current.Interrupted {
			instance.State = "interrupted"
		}
		ended := counts.Last
		instance.EndedAt = &ended
	}
	_, err := tx.NewUpdate().Model(instance).WherePK().
		Set("state = ?", instance.State).Set("coverage = ?", instance.Coverage).Set("risk = ?", instance.Risk).
		Set("verdict = ?", instance.Verdict).Set("max_severity = ?", instance.MaxSeverity).
		Set("chain_head = ?", instance.ChainHead).Set("event_count = ?", instance.EventCount).
		Set("expected_boundaries = ?", instance.ExpectedBoundaries).
		Set("observed_boundaries = ?", instance.ObservedBoundaries).
		Set("capture_gaps = ?", instance.CaptureGaps).
		Set("first_event_at = ?", instance.FirstEventAt).Set("last_event_at = ?", instance.LastEventAt).
		Set("ended_at = ?", instance.EndedAt).Exec(ctx)
	return err
}

func updateTurn(ctx context.Context, tx bun.Tx, taskID, turnID string, current *state.State) error {
	if turnID == "" {
		return nil
	}
	var open int64
	if err := tx.NewRaw(`SELECT count(*) FROM agent_instances WHERE turn_id = ? AND state = 'open'`, turnID).Scan(ctx, &open); err != nil {
		return err
	}
	stateValue := "open"
	if open == 0 {
		stateValue = "ended"
	}
	if _, err := tx.NewUpdate().Model((*entity.Turn)(nil)).Where("id = ?", turnID).
		Set("state = ?", stateValue).Exec(ctx); err != nil {
		return err
	}
	return nil
}

func updateTask(ctx context.Context, tx bun.Tx, taskID string) error {
	if taskID == "" {
		return nil
	}
	summary := struct {
		Instances int64     `bun:"instances"`
		Expected  int64     `bun:"expected"`
		Observed  int64     `bun:"observed"`
		Gaps      int64     `bun:"gaps"`
		Risk      float64   `bun:"risk"`
		Severity  string    `bun:"severity"`
		First     time.Time `bun:"first"`
		Last      time.Time `bun:"last"`
		Open      int64     `bun:"open"`
	}{}
	if err := tx.NewRaw(`SELECT
			count(*) AS instances,
			COALESCE(sum((ais.state->>'expected_boundaries')::bigint), 0) AS expected,
			COALESCE(sum((ais.state->>'observed_boundaries')::bigint), 0) AS observed,
			COALESCE(sum((ais.state->>'capture_gaps')::bigint), 0) AS gaps,
			COALESCE(sum(risk), 0) AS risk,
			COALESCE(CASE max(CASE max_severity WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'info' THEN 1 ELSE 0 END)
				WHEN 3 THEN 'high' WHEN 2 THEN 'medium' WHEN 1 THEN 'info' ELSE '' END, '') AS severity,
			min(first_event_at) AS first, max(last_event_at) AS last,
			count(*) FILTER (WHERE ai.state = 'open') AS open
		FROM agent_instances ai LEFT JOIN agent_instance_states ais ON ais.instance_id = ai.id
		WHERE ai.task_id = ?`, taskID).Scan(ctx, &summary); err != nil {
		return err
	}
	coverage := 1.0
	if total := summary.Expected + summary.Gaps; total > 0 {
		coverage = float64(summary.Observed) / float64(total)
		if coverage > 1 {
			coverage = 1
		}
	}
	task := new(entity.Task)
	if err := tx.NewSelect().Model(task).Where("id = ?", taskID).Scan(ctx); err != nil {
		return err
	}
	task.Coverage, task.Risk, task.MaxSeverity = coverage, summary.Risk, summary.Severity
	threshold := task.CoverageThreshold
	if threshold <= 0 {
		threshold = 0.9
	}
	task.Verdict = verdictFor(summary.Severity, coverage, threshold)
	task.FirstEventAt, task.LastEventAt = summary.First, summary.Last
	if summary.Open == 0 {
		task.State = "ended"
		ended := summary.Last
		task.EndedAt = &ended
	} else {
		task.State = "open"
		task.EndedAt = nil
	}
	_, err := tx.NewUpdate().Model(task).WherePK().
		Set("state = ?", task.State).Set("coverage = ?", task.Coverage).Set("risk = ?", task.Risk).
		Set("verdict = ?", task.Verdict).Set("max_severity = ?", task.MaxSeverity).
		Set("first_event_at = ?", task.FirstEventAt).Set("last_event_at = ?", task.LastEventAt).
		Set("ended_at = ?", task.EndedAt).Exec(ctx)
	return err
}

func verdictFor(severity string, coverage, threshold float64) string {
	if severity == "high" {
		return "unsafe"
	}
	if coverage+1e-9 < threshold {
		return "unknown"
	}
	return "safe"
}
