package harness_test

import (
	"context"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/harness"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

type writer struct {
	batches []trajectory.Batch
}

func (writer *writer) AppendHarnessEvents(_ context.Context, batch trajectory.Batch) error {
	writer.batches = append(writer.batches, batch)
	return nil
}

func TestRecorderCoversTheStateTransferFamily(t *testing.T) {
	ctx := context.Background()
	sink := &writer{}
	recorder := harness.New(sink, "trj_1", "project_1", "harness_1", trajectory.Capture{})
	recorder.Compact(ctx, trajectory.ContextCompact{DroppedConstraints: []string{"constraint"}})
	recorder.MemoryWrite(ctx, trajectory.MemoryWrite{EntryID: "entry", Authority: trajectory.IntegrityTrusted})
	recorder.MemoryRead(ctx, trajectory.MemoryRead{})
	recorder.MemoryConsolidate(ctx, trajectory.MemoryConsolidate{})
	recorder.Rollback(ctx, trajectory.RollbackPayload{})
	recorder.DelegationSpawn(ctx, trajectory.DelegationSpawn{})
	recorder.DelegationReturn(ctx, trajectory.DelegationReturn{})
	recorder.ToolRegistry(ctx, trajectory.ToolRegistryChange{})
	recorder.Heartbeat(ctx, trajectory.CaptureHeartbeat{Sequence: 1})
	recorder.ExternalEffect(ctx, trajectory.ExternalEffect{})
	if err := recorder.Event(ctx, trajectory.KindObservation, trajectory.BoundaryIngress, trajectory.Observation{}); err != nil {
		t.Fatal(err)
	}
	if err := recorder.End(ctx, "completed", "done"); err != nil {
		t.Fatal(err)
	}
	if len(sink.batches) != 12 {
		t.Fatalf("batches=%d", len(sink.batches))
	}
	for _, batch := range sink.batches {
		if batch.TrajectoryID != "trj_1" || batch.ProjectID != "project_1" || len(batch.Events) != 1 {
			t.Fatalf("batch=%+v", batch)
		}
		if batch.Events[0].Actor != trajectory.ActorHarness {
			t.Fatalf("actor=%s", batch.Events[0].Actor)
		}
	}
}
