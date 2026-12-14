package repository

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

// CandidateCalls returns the earlier calls that remain plausible parents for a new request. Calls
// sharing an item fingerprint rank first; the newest calls fill the remaining slots so a client
// without reusable content still has a candidate window.
func (store *Store) CandidateCalls(ctx context.Context, projectID, agentKeyID string, fingerprints []string, before time.Time, limit int) ([]entity.Call, error) {
	if limit <= 0 || limit > 64 {
		limit = 64
	}
	rows := []entity.Call{}
	seen := make(map[string]bool, limit)
	if len(fingerprints) > 0 {
		if len(fingerprints) > 256 {
			fingerprints = fingerprints[:256]
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(fingerprints)), ",")
		args := make([]any, 0, len(fingerprints)+4)
		args = append(args, projectID, agentKeyID, before)
		for _, fingerprint := range fingerprints {
			args = append(args, fingerprint)
		}
		args = append(args, limit)
		query := fmt.Sprintf(`SELECT c.*, COALESCE(t.state, '') AS task_state FROM model_calls c
			LEFT JOIN tasks t ON t.id = c.task_id
			JOIN (
				SELECT call_id, count(*) AS shared
				FROM call_fingerprints
				WHERE project_id = ? AND agent_key_id = ? AND created_at < ? AND fingerprint IN (%s)
				GROUP BY call_id
				ORDER BY shared DESC, max(created_at) DESC, call_id
				LIMIT ?
			) matched ON matched.call_id = c.id
			ORDER BY matched.shared DESC, c.created_at DESC, c.id`, placeholders)
		if err := store.DB.NewRaw(query, args...).Scan(ctx, &rows); err != nil {
			return nil, err
		}
		for index := range rows {
			seen[rows[index].ID] = true
		}
	}
	if len(rows) < limit {
		recent, err := store.RecentCalls(ctx, projectID, agentKeyID, before, limit)
		if err != nil {
			return nil, err
		}
		for index := range recent {
			if seen[recent[index].ID] {
				continue
			}
			seen[recent[index].ID] = true
			rows = append(rows, recent[index])
			if len(rows) == limit {
				break
			}
		}
	}
	return rows, nil
}
