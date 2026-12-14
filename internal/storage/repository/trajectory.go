package repository

import (
	"context"
	"database/sql"
	"sort"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

// Trajectory walks recorded ownership in both directions. A layer is a set of
// tasks, not a claim that all actions in those tasks influenced each other.
func (store *Store) Trajectory(ctx context.Context, projectID, taskID string) ([]entity.TrajectoryLink, bool, error) {
	const maxLinks, maxHops = 128, 12
	links := []entity.TrajectoryLink{}
	truncated := false
	err := store.DB.RunInTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, func(ctx context.Context, tx bun.Tx) error {
		var keyID string
		if err := tx.NewRaw("SELECT agent_key_id FROM tasks WHERE project_id=? AND id=?", projectID, taskID).Scan(ctx, &keyID); err != nil {
			return missing(err)
		}
		frontier := []string{taskID}
		seen := map[string]bool{taskID: true}
		visited := []string{}
		for hop := 0; len(frontier) > 0; hop++ {
			var rows []entity.TrajectoryLink
			err := tx.NewRaw(`SELECT e.source_task_id,e.task_id,e.source_event_id,e.event_id,e.created_at,
				e.relation,e.origin,COALESCE(r.matched_tool_call_id,e.from_node) AS source_id,e.to_node AS target_id,
				COALESCE(src.name,'') AS source_tool,COALESCE(dst.name,'') AS target_tool,
				COALESCE(dst.lifecycle,'') AS lifecycle
				FROM lineage_edges e
				JOIN tasks a ON a.project_id=e.project_id AND a.id=e.source_task_id AND a.agent_key_id=?
				JOIN tasks b ON b.project_id=e.project_id AND b.id=e.task_id AND b.agent_key_id=?
				LEFT JOIN tool_results r ON r.project_id=e.project_id AND r.task_id=a.id AND r.id=e.source_event_id
				LEFT JOIN tool_calls src ON src.project_id=e.project_id AND src.task_id=a.id AND src.id=r.matched_tool_call_id
				LEFT JOIN tool_calls dst ON dst.project_id=e.project_id AND dst.task_id=b.id AND dst.id=e.to_node
				WHERE e.project_id=? AND e.source_task_id<>''
				  AND (e.task_id IN (?) OR e.source_task_id IN (?))
				  AND e.task_id <> ALL(?::text[]) AND e.source_task_id <> ALL(?::text[])
				  AND (e.source_task_id<>e.task_id OR e.relation='prior_result_match')
				ORDER BY e.created_at,e.event_id,e.from_node,e.to_node LIMIT ?`,
				keyID, keyID, projectID, bun.In(frontier), bun.In(frontier), pgdialect.Array(visited), pgdialect.Array(visited), maxLinks+1-len(links)).Scan(ctx, &rows)
			if err != nil {
				return err
			}
			visited = append(visited, frontier...)
			frontier = nil
			for _, link := range rows {
				if len(links) == maxLinks || hop == maxHops {
					truncated = true
					return nil
				}
				links = append(links, link)
				for _, id := range []string{link.SourceTaskID, link.TaskID} {
					if !seen[id] {
						seen[id] = true
						frontier = append(frontier, id)
					}
				}
			}
		}
		return nil
	})
	sort.Slice(links, func(i, j int) bool {
		a, b := links[i], links[j]
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		if a.EventID != b.EventID {
			return a.EventID < b.EventID
		}
		return a.SourceID < b.SourceID
	})
	return links, truncated, err
}
