package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/threat"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

// Append signs and appends a batch inside one transaction, then applies the projections. An error
// means no event became durable, so a gate can fail closed before releasing an action.
func (store *Store) Append(ctx context.Context, batch trajectory.Batch) (AppendResult, error) {
	var result AppendResult
	err := store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		appended, err := store.appendInTx(ctx, tx, batch)
		result = appended
		return err
	})
	return result, err
}

// appendInTx is Append inside a caller-owned transaction. CloseTrajectory uses it to check the
// running-call precondition and append the terminal event under the same summary row lock.
func (store *Store) appendInTx(ctx context.Context, tx bun.Tx, batch trajectory.Batch) (AppendResult, error) {
	if len(batch.Events) == 0 {
		return AppendResult{}, nil
	}
	if batch.TrajectoryID == "" || batch.ProjectID == "" {
		return AppendResult{}, errors.New("a trajectory batch needs a trajectory and a project")
	}
	summary := new(entity.TrajectorySummary)
	if err := tx.NewSelect().Model(summary).Where("id = ?", batch.TrajectoryID).For("UPDATE").Scan(ctx); err != nil {
		return AppendResult{}, fmt.Errorf("trajectory %s: %w", batch.TrajectoryID, err)
	}
	if summary.ProjectID != batch.ProjectID {
		return AppendResult{}, errors.New("the trajectory belongs to another project")
	}
	var last struct {
		ID   string `bun:"id"`
		Seq  int64  `bun:"seq"`
		Hash string `bun:"hash"`
	}
	err := tx.NewRaw(`SELECT id, seq, hash FROM trajectory_events WHERE trajectory_id = ? ORDER BY seq DESC LIMIT 1`, batch.TrajectoryID).Scan(ctx, &last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return AppendResult{}, err
	}
	previousHash := last.Hash
	if err := store.putContent(ctx, tx, batch); err != nil {
		return AppendResult{}, err
	}
	current, err := loadTrajectoryState(ctx, tx, batch.TrajectoryID, summary.ProjectID)
	if err != nil {
		return AppendResult{}, err
	}
	// The state row is a projection of the event log. Appending from a state that does not end at
	// the last durable event would silently reduce over a gap, so refuse instead of guessing.
	if last.Seq == 0 {
		if current.Version != 0 || current.HeadEvent != "" {
			return AppendResult{}, errors.New("the trajectory state is ahead of its event log; rebuild the trajectory")
		}
	} else if current.Version != last.Seq || current.HeadEvent != last.ID {
		return AppendResult{}, errors.New("the trajectory state does not match its event log; rebuild the trajectory")
	}
	if !current.Open && !responseDeletionBatch(batch) {
		return AppendResult{}, ErrTrajectoryNotOpen
	}
	calls := map[string]*entity.Call{}
	findings := make([]threat.Finding, 0)
	edges := make([]trajectory.Edge, 0)
	signed := make([]trajectory.Event, 0, len(batch.Events))
	for _, draft := range batch.Events {
		if err := validateDraftActor(draft); err != nil {
			return AppendResult{}, err
		}
		event, err := draftEvent(batch, draft, last.Seq+int64(len(signed))+1, previousHash, store.Secret)
		if err != nil {
			return AppendResult{}, err
		}
		if _, err := tx.NewInsert().Model(toEntityEvent(event)).Exec(ctx); err != nil {
			return AppendResult{}, err
		}
		if err := checkApprovalTransition(current, &event); err != nil {
			return AppendResult{}, err
		}
		before := current
		after, err := state.Reduce(current, &event)
		if err != nil {
			return AppendResult{}, fmt.Errorf("reduce %s: %w", event.Kind, err)
		}
		current = after
		findings = append(findings, threat.EvaluateInvariants(before, after, &event)...)
		findings = append(findings, projection.GateFindings(&event)...)
		if err := projectEvent(ctx, tx, calls, summary, event, after); err != nil {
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
	if err := saveFindings(ctx, tx, summary.ProjectID, signed, findings); err != nil {
		return AppendResult{}, err
	}
	if err := saveEdges(ctx, tx, edges); err != nil {
		return AppendResult{}, err
	}
	if err := refreshCallFindings(ctx, tx, callIDs(calls)); err != nil {
		return AppendResult{}, err
	}
	if err := updateSummary(ctx, tx, summary, current); err != nil {
		return AppendResult{}, err
	}
	checkpoint, err := saveCheckpoint(ctx, tx, batch.TrajectoryID, signed, store.Secret)
	if err != nil {
		return AppendResult{}, err
	}
	return AppendResult{Summary: *summary, Events: len(signed), Checkpoint: checkpoint}, nil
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
		Capture:  draft.Capture,
		PrevHash: previous,
	}
	payload, err := trajectory.Marshal(draft.Payload)
	if err != nil {
		return trajectory.Event{}, err
	}
	event.Payload = payload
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
