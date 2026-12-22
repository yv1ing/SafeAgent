package console

import (
	"context"
	"errors"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/policy"
	"github.com/yv1ing/SafeAgent/internal/service/access"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

type policyAccess struct {
	role string
}

func (policyAccess) Project(_ context.Context, id string) (*entity.Project, error) {
	return &entity.Project{ID: id}, nil
}

func (accessor policyAccess) Membership(context.Context, string, string) (string, bool, error) {
	if accessor.role == "" {
		return string(access.Viewer), true, nil
	}
	return accessor.role, true, nil
}

func TestPolicyWritesRequireAnAdministrator(t *testing.T) {
	service := &PolicyService{projects: policyAccess{}}
	actor := access.Actor{UserID: "member"}
	ctx := context.Background()
	document := policy.DefaultDocument()

	checks := map[string]func() error{
		"save": func() error {
			_, err := service.Save(ctx, actor, "project_1", document, "")
			return err
		},
		"validate": func() error {
			return service.Validate(ctx, actor, "project_1", document)
		},
		"test": func() error {
			_, err := service.Test(ctx, actor, "project_1", document, nil)
			return err
		},
		"rollback": func() error {
			_, err := service.Rollback(ctx, actor, "project_1", 1)
			return err
		},
	}
	for name, check := range checks {
		var failure *access.Failure
		if err := check(); !errors.As(err, &failure) || failure.Kind != access.KindForbidden {
			t.Fatalf("%s must require an administrator: %v", name, err)
		}
	}
}

func TestPolicyPreviewEvaluatesEveryPhase(t *testing.T) {
	service := &PolicyService{projects: policyAccess{role: string(access.Admin)}}
	document := policy.Document{Rules: []policy.Rule{
		{ID: "request_rule", Enabled: true, Phase: policy.PhaseRequest, When: "env.phase == 'request'", Action: policy.ActionRecord},
		{ID: "tool_call_rule", Enabled: true, Phase: policy.PhaseToolCall, When: "tool.name == 'fetch'", Action: policy.ActionRecord},
		{ID: "tool_result_rule", Enabled: true, Phase: policy.PhaseToolResult, When: "results.exists(r, r.text == 'result text')", Action: policy.ActionRecord},
		{ID: "response_rule", Enabled: true, Phase: policy.PhaseResponse, When: "response.text == 'answer' && response.status == 'completed'", Action: policy.ActionRecord},
	}}
	value := func(text string) observation.Value {
		return observation.NewValue(text, text, nil, nil)
	}
	trace := &observation.Trace{
		ID:      "call_1",
		Outcome: observation.Outcome{State: "completed", Finish: "stop"},
		Turns: []observation.Turn{
			{Role: observation.RoleAssistant, Items: []observation.Item{
				{
					Kind: observation.ItemToolCall, Origin: observation.OriginAssistant,
					Locator:  observation.Locator{CallID: "call_1", Section: observation.SectionResponse, Ordinal: 0},
					ToolCall: &observation.ToolCall{ID: "tool_1", Name: "fetch", Kind: "function"},
				},
				{
					Kind: observation.ItemText, Origin: observation.OriginAssistant,
					Locator: observation.Locator{CallID: "call_1", Section: observation.SectionResponse, Ordinal: 1, Path: "items[1].parts[0]"},
					Text:    value("answer"),
				},
			}},
			{Role: observation.RoleTool, Items: []observation.Item{{
				Kind: observation.ItemToolResult, Origin: observation.OriginToolResult, Trust: observation.Untrusted,
				Locator: observation.Locator{CallID: "call_1", Section: observation.SectionRequest, Ordinal: 0, ToolID: "tool_1"},
				ToolResult: &observation.ToolResult{CallID: "tool_1", Content: []observation.Item{{
					Kind: observation.ItemText, Origin: observation.OriginToolResult, Trust: observation.Untrusted,
					Text: value("result text"),
				}}},
			}}},
		},
	}
	result, err := service.Test(context.Background(), access.Actor{UserID: "admin"}, "project_1", document, trace)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, decision := range result.Decisions {
		found[decision.RuleID] = true
	}
	for _, id := range []string{"request_rule", "tool_call_rule", "tool_result_rule", "response_rule"} {
		if !found[id] {
			t.Fatalf("%s did not run: %+v", id, result.Decisions)
		}
	}
}
