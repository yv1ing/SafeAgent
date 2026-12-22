package console

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/policy"
	"github.com/yv1ing/SafeAgent/internal/service/access"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
	"github.com/yv1ing/SafeAgent/internal/threat"
	_ "github.com/yv1ing/SafeAgent/internal/threat/builtin"
)

type PolicyService struct {
	store    *repository.Store
	projects access.ProjectAccess
}

func NewPolicyService(store *repository.Store) *PolicyService {
	return &PolicyService{store: store, projects: store}
}

type PolicyVersion struct {
	ID         string
	Version    int64
	Document   policy.Document
	Hash       string
	Note       string
	CreatedBy  string
	ApprovalID string
	State      string
	CreatedAt  time.Time
}

func (service *PolicyService) List(ctx context.Context, actor access.Actor, projectID string) ([]PolicyVersion, error) {
	if err := actor.RequireProject(ctx, service.projects, projectID); err != nil {
		return nil, err
	}
	rows, err := service.store.PolicyVersions(ctx, projectID)
	if err != nil {
		return nil, err
	}
	versions := make([]PolicyVersion, 0, len(rows))
	for index := range rows {
		version, err := decode(&rows[index])
		if err != nil {
			return nil, err
		}
		versions = append(versions, version)
	}
	return versions, nil
}

func (service *PolicyService) Active(ctx context.Context, actor access.Actor, projectID string) (PolicyVersion, error) {
	if err := actor.RequireProject(ctx, service.projects, projectID); err != nil {
		return PolicyVersion{}, err
	}
	row, err := service.store.ActivePolicy(ctx, projectID)
	if err != nil {
		return PolicyVersion{}, err
	}
	if row == nil {
		document := policy.DefaultDocument()
		return PolicyVersion{Version: 0, Document: document, Hash: document.Hash(), State: "active"}, nil
	}
	return decode(row)
}

// Save proposes a new policy version. An administrator submits it; an approver activates it from the
// project approval queue, and the submitter cannot decide their own request.
func (service *PolicyService) Save(ctx context.Context, actor access.Actor, projectID string, document policy.Document, note string) (PolicyVersion, error) {
	if err := actor.RequireProjectRole(ctx, service.projects, projectID, access.Admin); err != nil {
		return PolicyVersion{}, err
	}
	return service.propose(ctx, actor, projectID, document, note)
}

func (service *PolicyService) propose(ctx context.Context, actor access.Actor, projectID string, document policy.Document, note string) (PolicyVersion, error) {
	compiled, err := policy.Compile(document)
	if err != nil {
		return PolicyVersion{}, access.Invalid("invalid_policy")
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		return PolicyVersion{}, err
	}
	now := time.Now().UTC()
	approval := &entity.Approval{
		ID: "apr_" + secure.Random(12), ProjectID: projectID, InvocationHash: compiled.Hash(),
		State: "pending", RequestedBy: actor.UserID, CreatedAt: now, UpdatedAt: now,
	}
	row := &entity.PolicyVersion{
		ID: "pol_" + secure.Random(12), ProjectID: projectID, Document: encoded, Hash: compiled.Hash(),
		Note: note, CreatedBy: actor.UserID, ApprovalID: approval.ID, State: "pending", CreatedAt: now,
	}
	version, err := service.store.SavePendingPolicy(ctx, approval, row)
	if err != nil {
		return PolicyVersion{}, access.Translate(err)
	}
	row.Version = version
	return decode(row)
}

// Rollback proposes an older document as a new pending version. History is never rewritten.
func (service *PolicyService) Rollback(ctx context.Context, actor access.Actor, projectID string, version int64) (PolicyVersion, error) {
	if err := actor.RequireProjectRole(ctx, service.projects, projectID, access.Admin); err != nil {
		return PolicyVersion{}, err
	}
	row, err := service.store.PolicyVersion(ctx, projectID, version)
	if err != nil {
		return PolicyVersion{}, access.Translate(err)
	}
	previous, err := decode(row)
	if err != nil {
		return PolicyVersion{}, err
	}
	return service.propose(ctx, actor, projectID, previous.Document, fmt.Sprintf("restore version %d", version))
}

func (service *PolicyService) Validate(ctx context.Context, actor access.Actor, projectID string, document policy.Document) error {
	if err := actor.RequireProjectRole(ctx, service.projects, projectID, access.Admin); err != nil {
		return err
	}
	if _, err := policy.Compile(document); err != nil {
		return access.Invalid("invalid_policy")
	}
	return nil
}

func decode(row *entity.PolicyVersion) (PolicyVersion, error) {
	var document policy.Document
	if err := json.Unmarshal(row.Document, &document); err != nil {
		return PolicyVersion{}, err
	}
	return PolicyVersion{
		ID: row.ID, Version: row.Version, Document: document, Hash: row.Hash,
		Note: row.Note, CreatedBy: row.CreatedBy, ApprovalID: row.ApprovalID,
		State: row.State, CreatedAt: row.CreatedAt,
	}, nil
}

// PolicyTestResult previews one document: deterministic findings plus the decisions each rule produces.
type PolicyTestResult struct {
	Findings  []threat.Finding
	Verdict   threat.Verdict
	Coverage  threat.Coverage
	Decisions []policy.DecisionResult
}

// Test compiles a document, runs the deterministic detector set over the supplied observation and
// evaluates every rule against it. It stores nothing.
func (service *PolicyService) Test(ctx context.Context, actor access.Actor, projectID string, document policy.Document, trace *observation.Trace) (*PolicyTestResult, error) {
	if err := actor.RequireProjectRole(ctx, service.projects, projectID, access.Admin); err != nil {
		return nil, err
	}
	compiled, err := policy.Compile(document)
	if err != nil {
		return nil, access.Invalid("invalid_policy")
	}
	if trace == nil {
		return nil, access.Invalid("invalid_request")
	}
	engine := threat.NewEngine(threat.DefaultRegistry())
	result := engine.Evaluate(ctx, trace, threat.Options{})
	coverage := threat.BuildCoverage(result)
	decisions := []policy.DecisionResult{}
	seen := map[string]bool{}
	evaluate := func(phase string, tool observation.ToolCall, tags observation.ToolTags, results []policy.ToolResult, response policy.Response) error {
		outcome, err := compiled.Evaluate(ctx, policy.Input{
			Phase: phase, Principal: trace.Principal, Tool: tool, Tags: tags, Trace: trace, Findings: result.Findings,
			Results: results, Response: response,
		})
		if err != nil {
			return err
		}
		for _, decision := range outcome.Decisions {
			key := phase + "/" + decision.RuleID
			if seen[key] {
				continue
			}
			seen[key] = true
			decisions = append(decisions, decision)
		}
		return nil
	}
	if err := evaluate(policy.PhaseRequest, observation.ToolCall{}, observation.ToolTags{}, nil, policy.Response{}); err != nil {
		return nil, err
	}
	results, response := policyTraceInputs(trace)
	for _, ref := range trace.ItemRefs() {
		if ref.Item.ToolCall == nil {
			continue
		}
		tags := observation.ToolTags{}
		if spec, found := trace.ToolSpecByName(ref.Item.ToolCall.Name); found {
			tags = spec.Tags
		}
		if err := evaluate(policy.PhaseToolCall, *ref.Item.ToolCall, tags, nil, policy.Response{}); err != nil {
			return nil, err
		}
	}
	if len(results) > 0 {
		if err := evaluate(policy.PhaseToolResult, observation.ToolCall{}, observation.ToolTags{}, results, policy.Response{}); err != nil {
			return nil, err
		}
	}
	if err := evaluate(policy.PhaseResponse, observation.ToolCall{}, observation.ToolTags{}, nil, response); err != nil {
		return nil, err
	}
	return &PolicyTestResult{
		Findings: result.Findings, Coverage: coverage,
		Verdict:   threat.DeriveVerdict(result.Findings, coverage),
		Decisions: decisions,
	}, nil
}

func policyTraceInputs(trace *observation.Trace) ([]policy.ToolResult, policy.Response) {
	results := []policy.ToolResult{}
	response := policy.Response{
		Status: trace.Outcome.State, Finish: trace.Outcome.Finish,
	}
	seenItems := map[string]bool{}
	for _, ref := range trace.ItemRefs() {
		item := ref.Item
		if item.ToolResult != nil {
			results = append(results, policy.ToolResult{
				CallID: item.ToolResult.CallID, Name: item.ToolResult.Name,
				IsError: item.ToolResult.IsError, Text: observation.ToolResultText(item.ToolResult),
				Trust: string(item.Trust),
			})
		}
		if item.Locator.Section != observation.SectionResponse {
			continue
		}
		key := item.Locator.CallID + "\x00" + strconv.FormatInt(int64(item.Locator.Ordinal), 10)
		if !seenItems[key] {
			seenItems[key] = true
			response.ItemCount++
		}
		if item.Kind == observation.ItemToolCall {
			response.ToolCalls++
		}
		if item.Origin != observation.OriginToolResult && item.Text.Shown != "" {
			response.Text += item.Text.Shown
		}
	}
	return results, response
}
