package repository

import (
	"context"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

// ProjectAnnotations returns the administrator corrections of one project in creation order. The
// cap keeps a read bounded; the console reports truncation through the returned slice length.
func (store *Store) ProjectAnnotations(ctx context.Context, projectID string, limit int) ([]entity.Annotation, error) {
	if limit <= 0 || limit > 5000 {
		limit = 5000
	}
	rows := []entity.Annotation{}
	if err := store.DB.NewSelect().Model(&rows).
		Where("project_id = ?", projectID).
		Order("created_at ASC", "id ASC").Limit(limit + 1).Scan(ctx); err != nil {
		return nil, err
	}
	if len(rows) > limit {
		return nil, ErrAnnotationLimit
	}
	return rows, nil
}

func (store *Store) CreateAnnotation(ctx context.Context, row *entity.Annotation) error {
	_, err := store.DB.NewInsert().Model(row).Exec(ctx)
	return err
}

// SubjectTask resolves the task a manual correction currently points at. A missing subject is an
// error so an annotation cannot silently attach to nothing.
func (store *Store) SubjectTask(ctx context.Context, projectID, subjectType, subjectID string) (string, error) {
	switch subjectType {
	case "task":
		task := new(entity.Task)
		if err := store.DB.NewSelect().Model(task).Where("id = ? AND project_id = ?", subjectID, projectID).Scan(ctx); err != nil {
			return "", missing(err)
		}
		return task.ID, nil
	case "turn":
		turn := new(entity.Turn)
		if err := store.DB.NewSelect().Model(turn).Where("id = ? AND project_id = ?", subjectID, projectID).Scan(ctx); err != nil {
			return "", missing(err)
		}
		return turn.TaskID, nil
	case "call":
		call := new(entity.Call)
		if err := store.DB.NewSelect().Model(call).Where("id = ? AND project_id = ?", subjectID, projectID).Scan(ctx); err != nil {
			return "", missing(err)
		}
		return call.TaskID, nil
	case "agent_instance":
		instance := new(entity.AgentInstance)
		if err := store.DB.NewSelect().Model(instance).Where("id = ? AND project_id = ?", subjectID, projectID).Scan(ctx); err != nil {
			return "", missing(err)
		}
		return instance.TaskID, nil
	}
	return "", ErrNotFound
}

// EventsOfInstances returns the signed events of every instance in one query, in chain order.
func (store *Store) EventsOfInstances(ctx context.Context, projectID string, instanceIDs []string) ([]ledger.Event, error) {
	if len(instanceIDs) == 0 {
		return []ledger.Event{}, nil
	}
	rows := []entity.AgentEvent{}
	if err := store.DB.NewSelect().Model(&rows).
		Where("project_id = ? AND instance_id IN (?)", projectID, bun.In(instanceIDs)).
		Order("instance_id ASC", "seq ASC").Scan(ctx); err != nil {
		return nil, err
	}
	events := make([]ledger.Event, 0, len(rows))
	for index := range rows {
		event, err := fromEntityEvent(&rows[index])
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}
