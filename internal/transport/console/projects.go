package console

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yv1ing/SafeAgent/internal/service/access"
	service "github.com/yv1ing/SafeAgent/internal/service/console"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

type ProjectView struct {
	ID                     string  `json:"id" required:"true"`
	Name                   string  `json:"name" required:"true"`
	RetentionDays          int     `json:"retention_days" required:"true"`
	AuxiliaryRetentionDays int     `json:"auxiliary_retention_days" required:"true" description:"Days auxiliary calls are kept; 0 keeps them as long as the project retention"`
	DefaultRouteID         string  `json:"default_route_id" description:"Route that serves side and auxiliary calls whose model has no route"`
	RequestsPerMinute      int     `json:"requests_per_minute" required:"true" description:"0 means unlimited"`
	Concurrency            int     `json:"concurrency" required:"true" description:"0 means unlimited"`
	DailyTokenQuota        int64   `json:"daily_token_quota" required:"true" description:"0 means unlimited"`
	DefaultMaxOutputTokens int     `json:"default_max_output_tokens" description:"Applied when an upstream requires an output limit and the client omits one"`
	StreamReviewBytes      int     `json:"stream_review_bytes" required:"true" description:"Leading streaming text bytes reviewed before the first byte; 0 disables review"`
	StreamReviewTimeoutMS  int     `json:"stream_review_timeout_ms" required:"true" description:"Delay before a partially filled review window is checked on the next frame"`
	CoverageThreshold      float64 `json:"coverage_threshold" required:"true" description:"Minimum observed-boundary coverage for a safe verdict"`
	Version                int64   `json:"version" required:"true"`
	CreatedAt              string  `json:"created_at" required:"true"`
	Role                   string  `json:"role" required:"true" enum:"admin,approver,viewer" description:"The requesting account's role in this project"`
	// Summary fields for project card display (24h window)
	Calls24h          int64  `json:"calls_24h"`
	Blocked24h        int64  `json:"blocked_24h"`
	FailureRate       string `json:"failure_rate"` // e.g., "0.4%"
	QuotaUsagePercent int    `json:"quota_usage_percent"`
	LastActivityAt    string `json:"last_activity_at"`
}

// ProjectCreate leaves a limit out to take its default; an explicit zero means unlimited.
type ProjectCreate struct {
	Name                   string   `json:"name" required:"true"`
	RetentionDays          *int     `json:"retention_days,omitempty"`
	AuxiliaryRetentionDays *int     `json:"auxiliary_retention_days,omitempty" description:"Days auxiliary calls are kept; 0 keeps them as long as the project retention"`
	DefaultRouteID         string   `json:"default_route_id,omitempty" description:"Route that serves side and auxiliary calls whose model has no route"`
	RequestsPerMinute      *int     `json:"requests_per_minute,omitempty"`
	Concurrency            *int     `json:"concurrency,omitempty"`
	DailyTokenQuota        *int64   `json:"daily_token_quota,omitempty"`
	DefaultMaxOutputTokens *int     `json:"default_max_output_tokens,omitempty" description:"Applied when an upstream requires an output limit and the client omits one"`
	StreamReviewBytes      *int     `json:"stream_review_bytes,omitempty" description:"Leading streaming text bytes reviewed before the first byte; 0 disables review"`
	StreamReviewTimeoutMS  *int     `json:"stream_review_timeout_ms,omitempty" description:"Delay before a partially filled review window is checked on the next frame"`
	CoverageThreshold      *float64 `json:"coverage_threshold,omitempty" description:"Minimum observed-boundary coverage for a safe verdict"`
}

type ProjectUpdate struct {
	Name                   string   `json:"name" required:"true"`
	RetentionDays          int      `json:"retention_days" required:"true"`
	AuxiliaryRetentionDays *int     `json:"auxiliary_retention_days,omitempty" description:"Days auxiliary calls are kept; 0 keeps them as long as the project retention; omitted keeps the stored value"`
	DefaultRouteID         *string  `json:"default_route_id,omitempty" description:"Route that serves side and auxiliary calls whose model has no route; empty clears it; omitted keeps the stored value"`
	RequestsPerMinute      int      `json:"requests_per_minute" required:"true"`
	Concurrency            int      `json:"concurrency" required:"true"`
	DailyTokenQuota        int64    `json:"daily_token_quota" required:"true"`
	DefaultMaxOutputTokens *int     `json:"default_max_output_tokens,omitempty" description:"Applied when an upstream requires an output limit and the client omits one; omitted keeps the stored value"`
	StreamReviewBytes      *int     `json:"stream_review_bytes,omitempty" description:"Leading streaming text bytes reviewed before the first byte; 0 disables review; omitted keeps the stored value"`
	StreamReviewTimeoutMS  *int     `json:"stream_review_timeout_ms,omitempty" description:"Delay before a partially filled review window is checked on the next frame; omitted keeps the stored value"`
	CoverageThreshold      *float64 `json:"coverage_threshold,omitempty" description:"Minimum observed-boundary coverage for a safe verdict; omitted keeps the stored value"`
	Version                int64    `json:"version" required:"true"`
}

type updateProjectInput struct {
	projectPath
	ProjectUpdate
}

func projectView(value *entity.Project) ProjectView {
	return ProjectView{
		ID:                     value.ID,
		Name:                   value.Name,
		RetentionDays:          value.RetentionDays,
		AuxiliaryRetentionDays: value.AuxiliaryRetentionDays,
		DefaultRouteID:         value.DefaultRouteID,
		RequestsPerMinute:      value.RequestsPerMinute,
		Concurrency:            value.Concurrency,
		DailyTokenQuota:        value.DailyTokenQuota,
		DefaultMaxOutputTokens: value.DefaultMaxOutputTokens,
		StreamReviewBytes:      value.StreamReviewBytes,
		StreamReviewTimeoutMS:  value.StreamReviewTimeoutMS,
		CoverageThreshold:      value.CoverageThreshold,
		Version:                value.Version,
		CreatedAt:              stamp(value.CreatedAt),
	}
}

func projectViewWithSummary(value *entity.Project, summary *entity.ProjectSummary) ProjectView {
	view := projectView(value)
	if summary != nil {
		view.Calls24h = summary.Calls24h
		view.Blocked24h = summary.Blocked24h
		failureRate := 0.0
		if summary.Calls24h > 0 {
			failureRate = float64(summary.Failed24h) / float64(summary.Calls24h) * 100
		}
		view.FailureRate = fmt.Sprintf("%.1f%%", failureRate)

		quotaPercent := 0
		if value.DailyTokenQuota > 0 {
			quotaPercent = int((summary.InputTokens24h + summary.OutputTokens24h) * 100 / value.DailyTokenQuota)
			if quotaPercent > 100 {
				quotaPercent = 100
			}
		}
		view.QuotaUsagePercent = quotaPercent

		if summary.LastActivityAt > 0 {
			view.LastActivityAt = stamp(time.UnixMilli(summary.LastActivityAt).UTC())
		}
	}
	return view
}

// projectSummaryView adds the 24-hour summary to a single project, so a read after an update
// returns the same counters as the project list.
func (console *Console) projectSummaryView(ctx context.Context, value *entity.Project) ProjectView {
	summaries, err := console.Stats.ProjectSummaries(ctx, []string{value.ID})
	if err != nil {
		slog.Warn("project summary unavailable", "project", value.ID, "error", err)
		return projectView(value)
	}
	if summary, found := summaries[value.ID]; found {
		return projectViewWithSummary(value, &summary)
	}
	return projectView(value)
}

func (console *Console) registerProjects() {
	console.add("GET", "/projects", "listProjects", nil, []ProjectView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		projects, err := console.Project.List(ctx.Request.Context(), identity.actor())
		if err != nil {
			return nil, err
		}

		ids := make([]string, 0, len(projects))
		for _, project := range projects {
			ids = append(ids, project.ID)
		}
		summaries, err := console.Stats.ProjectSummaries(ctx.Request.Context(), ids)
		if err != nil {
			slog.Warn("project summaries unavailable", "error", err)
			summaries = nil
		}
		views := make([]ProjectView, 0, len(projects))
		for _, project := range projects {
			var summary *entity.ProjectSummary
			if value, found := summaries[project.ID]; found {
				summary = &value
			}
			view := projectViewWithSummary(&project, summary)
			role, err := console.Project.Role(ctx.Request.Context(), identity.actor(), project.ID)
			if err != nil {
				return nil, err
			}
			view.Role = string(role)
			views = append(views, view)
		}
		return views, nil
	})
	console.add("POST", "/projects", "createProject", ProjectCreate{}, ProjectView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		var input ProjectCreate
		if err := decode(ctx, &input); err != nil {
			return nil, err
		}
		created, err := console.Project.Create(ctx.Request.Context(), identity.actor(), service.ProjectCreateInput{
			Name: input.Name, RetentionDays: input.RetentionDays, AuxiliaryRetentionDays: input.AuxiliaryRetentionDays, DefaultRouteID: input.DefaultRouteID,
			RequestsPerMinute: input.RequestsPerMinute, Concurrency: input.Concurrency,
			DailyTokenQuota: input.DailyTokenQuota, DefaultMaxOutputTokens: input.DefaultMaxOutputTokens,
			StreamReviewBytes: input.StreamReviewBytes, StreamReviewTimeoutMS: input.StreamReviewTimeoutMS, CoverageThreshold: input.CoverageThreshold,
		})
		if err != nil {
			return nil, err
		}
		view := projectViewWithSummary(created, &entity.ProjectSummary{})
		view.Role = string(access.Admin)
		return view, nil
	})
	console.add("GET", "/projects/{project_id}", "getProject", projectPath{}, ProjectView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		found, err := console.Project.Get(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"))
		if err != nil {
			return nil, err
		}
		view := console.projectSummaryView(ctx.Request.Context(), found)
		role, err := console.Project.Role(ctx.Request.Context(), identity.actor(), found.ID)
		if err != nil {
			return nil, err
		}
		view.Role = string(role)
		return view, nil
	})
	console.add("PUT", "/projects/{project_id}", "updateProject", updateProjectInput{}, ProjectView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		var input ProjectUpdate
		if err := decodeRequired(ctx, &input, "name", "retention_days", "requests_per_minute", "concurrency", "daily_token_quota", "version"); err != nil {
			return nil, err
		}
		updated, err := console.Project.Update(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), service.ProjectUpdateInput{
			Name: input.Name, RetentionDays: input.RetentionDays, AuxiliaryRetentionDays: input.AuxiliaryRetentionDays, DefaultRouteID: input.DefaultRouteID,
			RequestsPerMinute: input.RequestsPerMinute, Concurrency: input.Concurrency,
			DailyTokenQuota: input.DailyTokenQuota, DefaultMaxOutputTokens: input.DefaultMaxOutputTokens,
			StreamReviewBytes: input.StreamReviewBytes, StreamReviewTimeoutMS: input.StreamReviewTimeoutMS, CoverageThreshold: input.CoverageThreshold, Version: input.Version,
		})
		if err != nil {
			return nil, err
		}
		view := console.projectSummaryView(ctx.Request.Context(), updated)
		view.Role = string(access.Admin)
		return view, nil
	})
	console.add("DELETE", "/projects/{project_id}", "deleteProject", projectPath{}, nil, func(ctx *gin.Context, identity *Identity) (any, error) {
		_, err := console.Project.Delete(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"))
		return nil, err
	})
}
