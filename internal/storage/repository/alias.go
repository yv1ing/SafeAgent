package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func (store *Store) RouteAliases(ctx context.Context, routeID string) ([]entity.RouteAlias, error) {
	aliases := []entity.RouteAlias{}
	if err := store.DB.NewSelect().Model(&aliases).Where("route_id = ?", routeID).
		Order("source", "alias").Scan(ctx); err != nil {
		return nil, err
	}
	return aliases, nil
}

// routeByAliasInTransaction resolves an additional model name. Only an enabled, non-deleted route answers.
func (store *Store) routeByAliasInTransaction(ctx context.Context, db bun.IDB, projectID, alias string, enabledOnly bool) (*entity.Route, error) {
	query := `SELECT r.* FROM route_aliases ra JOIN model_routes r ON r.id = ra.route_id AND r.deleted_at IS NULL
		WHERE ra.project_id = ? AND ra.alias = ?`
	arguments := []any{projectID, alias}
	if enabledOnly {
		query += ` AND r.enabled`
	}
	route := new(entity.Route)
	if err := db.NewRaw(query, arguments...).Scan(ctx, route); err != nil {
		return nil, missing(err)
	}
	return route, nil
}

// lockModelNames serializes route and alias writes within one project so the two name
// namespaces cannot race across tables.
func lockModelNames(ctx context.Context, db bun.IDB, projectID string) error {
	_, err := db.NewRaw(`SELECT pg_advisory_xact_lock(hashtext(?))`, "model-names:"+projectID).Exec(ctx)
	return err
}

// ensureModelNameFree checks both namespaces a client model name can resolve through: a live route
// name and any alias of a live route. excludeRouteID lets a route update its own aliases and name.
func ensureModelNameFree(ctx context.Context, db bun.IDB, projectID, name, excludeRouteID string, excludeOwnAliases bool) error {
	if name == "" {
		return nil
	}
	var routeID string
	query := `SELECT id FROM model_routes WHERE project_id = ? AND name = ? AND deleted_at IS NULL`
	arguments := []any{projectID, name}
	if excludeRouteID != "" {
		query += ` AND id <> ?`
		arguments = append(arguments, excludeRouteID)
	}
	query += ` LIMIT 1`
	err := db.NewRaw(query, arguments...).Scan(ctx, &routeID)
	if err == nil {
		return &RouteNameConflictError{Name: name}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	query = `SELECT ra.alias FROM route_aliases ra JOIN model_routes r ON r.id = ra.route_id AND r.deleted_at IS NULL
		WHERE ra.project_id = ? AND ra.alias = ?`
	arguments = []any{projectID, name}
	if excludeOwnAliases && excludeRouteID != "" {
		query += ` AND ra.route_id <> ?`
		arguments = append(arguments, excludeRouteID)
	}
	query += ` LIMIT 1`
	err = db.NewRaw(query, arguments...).Scan(ctx, &routeID)
	if err == nil {
		return &RouteNameConflictError{Name: name}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

// replaceManualAliases rewrites the operator-owned aliases of a route. Renamed aliases are history
// and are left in place.
func replaceManualAliases(ctx context.Context, db bun.IDB, projectID, routeID string, aliases []string) error {
	if _, err := db.NewDelete().Model((*entity.RouteAlias)(nil)).
		Where("route_id = ? AND source = ?", routeID, entity.AliasManual).Exec(ctx); err != nil {
		return err
	}
	for _, alias := range aliases {
		if err := ensureModelNameFree(ctx, db, projectID, alias, routeID, false); err != nil {
			return err
		}
		row := &entity.RouteAlias{
			ProjectID: projectID, Alias: alias, RouteID: routeID,
			Source: entity.AliasManual, CreatedAt: time.Now().UTC(),
		}
		if _, err := db.NewInsert().Model(row).Exec(ctx); err != nil {
			if IsUniqueViolation(err) {
				return &RouteNameConflictError{Name: alias}
			}
			return err
		}
	}
	return nil
}

// recordRenamedAlias keeps a renamed route reachable under its old name.
func recordRenamedAlias(ctx context.Context, db bun.IDB, projectID, routeID, previousName string) error {
	if previousName == "" {
		return nil
	}
	if err := ensureModelNameFree(ctx, db, projectID, previousName, routeID, false); err != nil {
		return err
	}
	row := &entity.RouteAlias{
		ProjectID: projectID, Alias: previousName, RouteID: routeID,
		Source: entity.AliasRenamed, CreatedAt: time.Now().UTC(),
	}
	if _, err := db.NewInsert().Model(row).Exec(ctx); err != nil {
		if IsUniqueViolation(err) {
			return &RouteNameConflictError{Name: previousName}
		}
		return err
	}
	return nil
}
