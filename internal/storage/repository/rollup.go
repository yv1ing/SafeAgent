package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
)

const rollupOrigin = `TIMESTAMPTZ '2001-01-01 00:00:00+00'`

// Rollup recomputes every closed bucket and advances its watermark. A bucket is closed once the
// clock has left it, and the watermark is the last closed boundary: the read model adds rollup rows
// strictly before the watermark and completes the open tail from model_calls, so no request is
// counted twice. Aggregation is idempotent, so a retry after a crash produces the same result.
func (store *Store) Rollup(ctx context.Context, now time.Time) error {
	windows := []struct {
		size     string
		interval string
		width    time.Duration
		lookback time.Duration
	}{
		{"1h", "1 hour", time.Hour, 90 * 24 * time.Hour},
		{"1d", "1 day", 24 * time.Hour, 31 * 24 * time.Hour},
	}
	for _, window := range windows {
		boundary := now.UTC().Truncate(window.width)
		// A clock that moved backwards must not reopen the range a previous run already closed: the
		// delete below removes buckets that still hold calls, and only the range before the boundary is
		// re-inserted, so a boundary behind the watermark would drop closed buckets without refilling
		// them. Holding the watermark keeps the two ranges contiguous.
		watermark, err := store.watermark(ctx, window.size)
		if err != nil {
			return err
		}
		if boundary.Before(watermark) {
			boundary = watermark
		}
		since := boundary.Add(-window.lookback)
		if err := store.rollupTraffic(ctx, window.size, window.interval, since, boundary); err != nil {
			return err
		}
	}
	return nil
}

func (store *Store) watermark(ctx context.Context, size string) (time.Time, error) {
	var value struct {
		At *time.Time `bun:"at"`
	}
	if err := store.DB.NewRaw(`SELECT watermark AS at FROM rollup_watermarks WHERE bucket_size = ?`, size).Scan(ctx, &value); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return time.Time{}, nil
		}
		return time.Time{}, err
	}
	if value.At == nil {
		return time.Time{}, nil
	}
	return value.At.UTC(), nil
}

func (store *Store) rollupTraffic(ctx context.Context, size, interval string, since, boundary time.Time) error {
	return store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// A call can move between channel/model keys after a failover. Replacing only the keys that
		// still exist would leave the old key behind and double count the call, so clear every
		// (bucket, project) that still has calls before inserting the fresh aggregation.
		if _, err := tx.NewRaw(`DELETE FROM traffic_rollups t USING (
				SELECT DISTINCT date_bin(?::interval, created_at, `+rollupOrigin+`) AS bucket_start, project_id
				FROM model_calls WHERE lane = 'main' AND created_at >= ?
			) active
			WHERE t.bucket_size = ? AND t.bucket_start = active.bucket_start AND t.project_id = active.project_id`,
			interval, since, size).Exec(ctx); err != nil {
			return err
		}
		_, err := tx.NewRaw(`INSERT INTO traffic_rollups
				(bucket_start, bucket_size, project_id, channel_id, model, calls, errors, blocked, input_tokens, output_tokens, duration_p95, redaction_values)
			SELECT date_bin(?::interval, created_at, `+rollupOrigin+`) AS bucket_start, ?, project_id,
				channel_id, public_model,
				count(*), count(*) FILTER (WHERE state = 'failed'), count(*) FILTER (WHERE outcome = 'blocked'),
				COALESCE(sum(input_tokens), 0), COALESCE(sum(output_tokens), 0),
				COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY duration_milliseconds) FILTER (WHERE duration_milliseconds > 0), 0)::bigint,
				COALESCE(sum(redaction_values), 0)
			FROM model_calls WHERE lane = 'main' AND created_at >= ? AND created_at < ? GROUP BY 1, 3, 4, 5
			ON CONFLICT (bucket_start, bucket_size, project_id, channel_id, model) DO UPDATE
			SET calls = EXCLUDED.calls, errors = EXCLUDED.errors, blocked = EXCLUDED.blocked,
				input_tokens = EXCLUDED.input_tokens, output_tokens = EXCLUDED.output_tokens,
				duration_p95 = EXCLUDED.duration_p95, redaction_values = EXCLUDED.redaction_values`,
			interval, size, since, boundary).Exec(ctx)
		if err != nil {
			return err
		}
		// The watermark only moves forward: a delayed run must not reopen a bucket that a later run
		// already closed, because the read model would then count the bucket twice.
		_, err = tx.NewRaw(`INSERT INTO rollup_watermarks (bucket_size, watermark, updated_at)
			VALUES (?, ?, ?) ON CONFLICT (bucket_size) DO UPDATE
			SET watermark = GREATEST(rollup_watermarks.watermark, EXCLUDED.watermark),
				updated_at = EXCLUDED.updated_at`, size, boundary, time.Now().UTC()).Exec(ctx)
		return err
	})
}

// TrafficBucket is the monitor read model. DurationP95Max is the maximum of the pre-aggregated
// per-(project, channel, model) p95 values that fall in the bucket; a percentile cannot be merged
// from percentiles, so it is not the p95 of the whole bucket.
type TrafficBucket struct {
	Start           time.Time `bun:"start"`
	Requests        int64     `bun:"requests"`
	Errors          int64     `bun:"errors"`
	Blocked         int64     `bun:"blocked"`
	InputTokens     int64     `bun:"input_tokens"`
	OutputTokens    int64     `bun:"output_tokens"`
	DurationP95Max  int64     `bun:"duration_p95_max"`
	RedactionValues int64     `bun:"redaction_values"`
}

// TrafficSeries reads pre-aggregated buckets plus the open tail. The watermark is the only boundary:
// a bucket that starts before it is fully covered by rollup rows, a bucket at or after it contains
// calls that no rollup row has seen yet. Summing the two halves therefore counts each request once.
func (store *Store) TrafficSeries(ctx context.Context, projectIDs []string, bucketSize string, since, until time.Time, step time.Duration) ([]TrafficBucket, error) {
	if len(projectIDs) == 0 {
		return []TrafficBucket{}, nil
	}
	rows := []TrafficBucket{}
	err := store.DB.NewRaw(`WITH boundary AS (
			SELECT coalesce((SELECT watermark FROM rollup_watermarks WHERE bucket_size = ?), ?::timestamptz) AS at
		), grid AS (
			SELECT generate_series(date_bin(make_interval(secs => ?), ?::timestamptz, `+rollupOrigin+`),
				date_bin(make_interval(secs => ?), ?::timestamptz, `+rollupOrigin+`), make_interval(secs => ?)) AS start
		), rolled AS (
			SELECT date_bin(make_interval(secs => ?), bucket_start, `+rollupOrigin+`) AS start,
				sum(calls) AS requests, sum(errors) AS errors, sum(blocked) AS blocked,
				sum(input_tokens) AS input_tokens, sum(output_tokens) AS output_tokens,
				max(duration_p95) AS duration_p95_max, sum(redaction_values) AS redaction_values
			FROM traffic_rollups, boundary
			WHERE project_id IN (?) AND bucket_size = ? AND bucket_start < boundary.at
				AND bucket_start >= date_bin(make_interval(secs => ?), ?::timestamptz, `+rollupOrigin+`)
				AND bucket_start < date_bin(make_interval(secs => ?), ?::timestamptz, `+rollupOrigin+`)
			GROUP BY 1
		), tail AS (
			SELECT date_bin(make_interval(secs => ?), created_at, `+rollupOrigin+`) AS start,
				count(*) AS requests, count(*) FILTER (WHERE state = 'failed') AS errors,
				count(*) FILTER (WHERE outcome = 'blocked') AS blocked,
				COALESCE(sum(input_tokens), 0) AS input_tokens, COALESCE(sum(output_tokens), 0) AS output_tokens,
				COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY duration_milliseconds) FILTER (WHERE duration_milliseconds > 0), 0)::bigint AS duration_p95_max,
				COALESCE(sum(redaction_values), 0) AS redaction_values
			FROM model_calls, boundary
			WHERE project_id IN (?) AND lane = 'main'
				AND created_at >= GREATEST(?::timestamptz, boundary.at)
				AND created_at < ?
			GROUP BY 1
		), merged AS (
			SELECT start, requests, errors, blocked, input_tokens, output_tokens, duration_p95_max, redaction_values FROM rolled
			UNION ALL SELECT start, requests, errors, blocked, input_tokens, output_tokens, duration_p95_max, redaction_values FROM tail
		), summed AS (
			SELECT start, sum(requests) AS requests, sum(errors) AS errors, sum(blocked) AS blocked,
				sum(input_tokens) AS input_tokens, sum(output_tokens) AS output_tokens,
				max(duration_p95_max) AS duration_p95_max, sum(redaction_values) AS redaction_values
			FROM merged GROUP BY 1
		)
		SELECT grid.start, COALESCE(summed.requests, 0)::bigint AS requests, COALESCE(summed.errors, 0)::bigint AS errors,
			COALESCE(summed.blocked, 0)::bigint AS blocked, COALESCE(summed.input_tokens, 0)::bigint AS input_tokens,
			COALESCE(summed.output_tokens, 0)::bigint AS output_tokens, COALESCE(summed.duration_p95_max, 0)::bigint AS duration_p95_max,
			COALESCE(summed.redaction_values, 0)::bigint AS redaction_values
		FROM grid LEFT JOIN summed USING (start) ORDER BY grid.start`,
		bucketSize, since, step.Seconds(), since, step.Seconds(), until, step.Seconds(),
		step.Seconds(), bun.In(projectIDs), bucketSize, step.Seconds(), since, step.Seconds(), until,
		step.Seconds(), bun.In(projectIDs), since, until).Scan(ctx, &rows)
	return rows, err
}
