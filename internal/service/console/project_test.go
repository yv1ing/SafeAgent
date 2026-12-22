package console

import (
	"testing"

	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func TestProjectCreateDefaultsStreamReviewOff(t *testing.T) {
	resolved, err := (ProjectCreateInput{Name: "p"}).resolve().normalize()
	if err != nil {
		t.Fatal(err)
	}
	if resolved.StreamReviewBytes != DefaultStreamReviewBytes || resolved.StreamReviewTimeoutMS != DefaultStreamReviewTimeoutMS {
		t.Fatalf("stream review defaults = %+v", resolved)
	}
}

func TestProjectStreamReviewDefaultsAndBounds(t *testing.T) {
	input := ProjectInput{Name: "p", RetentionDays: 30, StreamReviewBytes: 1024}
	normalized, err := input.normalize()
	if err != nil {
		t.Fatal(err)
	}
	if normalized.StreamReviewTimeoutMS != DefaultStreamReviewTimeoutMS {
		t.Fatalf("timeout = %d", normalized.StreamReviewTimeoutMS)
	}
	for _, invalid := range []ProjectInput{
		{Name: "p", RetentionDays: 30, RequestsPerMinute: 1, Concurrency: 1, StreamReviewBytes: MaximumStreamReviewBytes + 1},
		{Name: "p", RetentionDays: 30, RequestsPerMinute: 1, Concurrency: 1, StreamReviewBytes: 1, StreamReviewTimeoutMS: MaximumStreamReviewTimeoutMS + 1},
	} {
		if _, err := invalid.normalize(); err == nil {
			t.Fatalf("accepted invalid stream review settings: %+v", invalid)
		}
	}
}

func TestOmittedStreamReviewTimeoutKeepsTheDefault(t *testing.T) {
	normalized, err := (ProjectInput{Name: "p", RetentionDays: 30, RequestsPerMinute: 1, Concurrency: 1}).normalize()
	if err != nil {
		t.Fatal(err)
	}
	if normalized.StreamReviewTimeoutMS != DefaultStreamReviewTimeoutMS {
		t.Fatalf("timeout = %d", normalized.StreamReviewTimeoutMS)
	}
}

func TestProjectUpdateKeepsOmittedOptionalFields(t *testing.T) {
	existing := &entity.Project{
		Name: "old", RetentionDays: 30, AuxiliaryRetentionDays: 7, DefaultRouteID: "route_1",
		RequestsPerMinute: 100, Concurrency: 4, DailyTokenQuota: 1000,
		DefaultMaxOutputTokens: 512, StreamReviewBytes: 4096, StreamReviewTimeoutMS: 250, CoverageThreshold: 0.8,
	}
	resolved := (ProjectUpdateInput{
		Name: "new", RetentionDays: 14, RequestsPerMinute: 50, Concurrency: 2, DailyTokenQuota: 500, Version: 3,
	}).resolve(existing)
	if resolved.DefaultMaxOutputTokens != 512 || resolved.StreamReviewBytes != 4096 ||
		resolved.StreamReviewTimeoutMS != 250 || resolved.CoverageThreshold != 0.8 ||
		*resolved.AuxiliaryRetentionDays != 7 || *resolved.DefaultRouteID != "route_1" {
		t.Fatalf("omitted fields were not inherited: %+v", resolved)
	}
	zero := 0
	disabled := ""
	resolved = (ProjectUpdateInput{
		Name: "new", RetentionDays: 14, RequestsPerMinute: 50, Concurrency: 2, DailyTokenQuota: 500, Version: 3,
		StreamReviewBytes: &zero, DefaultRouteID: &disabled,
	}).resolve(existing)
	if resolved.StreamReviewBytes != 0 || *resolved.DefaultRouteID != "" {
		t.Fatalf("explicit zero values were not applied: %+v", resolved)
	}
}
