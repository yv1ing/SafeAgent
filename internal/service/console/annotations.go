package console

import (
	"context"
	"time"

	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/platform/metrics"
	"github.com/yv1ing/SafeAgent/internal/service/access"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

// AnnotationInput is one administrator correction. The target is always an existing task; a merge
// records a task-level relation, while reassign and split move the selected node for display.
type AnnotationInput struct {
	Kind        string
	SubjectType string
	SubjectID   string
	TargetID    string
	Reason      string
}

func (service *TaskService) Annotate(ctx context.Context, actor access.Actor, projectID, taskID string, input AnnotationInput) (*entity.Annotation, error) {
	if err := actor.RequireAdmin(); err != nil {
		return nil, err
	}
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return nil, err
	}
	if _, err := service.store.Task(ctx, projectID, taskID); err != nil {
		return nil, access.Translate(err)
	}
	switch input.Kind {
	case "merge", "split", "reassign":
	default:
		return nil, access.Invalid("annotation_kind_invalid")
	}
	switch input.SubjectType {
	case "task", "turn", "call", "agent_instance":
	default:
		return nil, access.Invalid("annotation_subject_invalid")
	}
	reason, err := access.RequireText(input.Reason, 500, "annotation_reason_invalid")
	if err != nil {
		return nil, err
	}
	source, err := service.store.SubjectTask(ctx, projectID, input.SubjectType, input.SubjectID)
	if err != nil {
		return nil, access.Translate(err)
	}
	target, err := service.store.Task(ctx, projectID, input.TargetID)
	if err != nil {
		return nil, access.Translate(err)
	}
	if source == target.ID {
		return nil, access.Conflict("annotation_same_task")
	}
	if input.Kind == "merge" {
		if input.SubjectType == "call" || input.SubjectType == "turn" || input.SubjectType == "agent_instance" {
			return nil, access.Invalid("annotation_merge_task_only")
		}
		if err := service.rejectMergeCycle(ctx, projectID, source, target.ID); err != nil {
			return nil, err
		}
	}
	row := &entity.Annotation{
		ID: lineage.NewID("ant"), ProjectID: projectID, TaskID: source,
		ActorUserID: actor.UserID, Kind: input.Kind, SubjectType: input.SubjectType,
		SubjectID: input.SubjectID, TargetID: target.ID,
		Reason: reason, CreatedAt: time.Now().UTC(),
	}
	if err := service.store.CreateAnnotation(ctx, row); err != nil {
		return nil, err
	}
	metrics.LineageCorrections.Inc()
	return row, nil
}

// rejectMergeCycle refuses a merge whose target already reaches the source through existing merges.
func (service *TaskService) rejectMergeCycle(ctx context.Context, projectID, source, target string) error {
	rows, err := service.store.ProjectAnnotations(ctx, projectID, 5000)
	if err != nil {
		return err
	}
	canonical := map[string]string{}
	for _, row := range rows {
		if row.Kind != "merge" || row.SubjectID == "" || row.TargetID == "" || row.SubjectID == row.TargetID {
			continue
		}
		canonical[row.SubjectID] = row.TargetID
	}
	seen := map[string]bool{}
	for current := target; current != ""; {
		if current == source || seen[current] {
			return access.Conflict("annotation_merge_cycle")
		}
		seen[current] = true
		current = canonical[current]
	}
	return nil
}

func (service *TaskService) Annotations(ctx context.Context, actor access.Actor, projectID, taskID string) ([]entity.Annotation, error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return nil, err
	}
	if _, err := service.store.Task(ctx, projectID, taskID); err != nil {
		return nil, access.Translate(err)
	}
	rows, err := service.store.ProjectAnnotations(ctx, projectID, 5000)
	if err != nil {
		return nil, err
	}
	return newCorrection(taskID, rows).annotationsForView(), nil
}
