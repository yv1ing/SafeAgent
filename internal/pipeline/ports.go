package pipeline

import (
	"context"
	"time"

	"github.com/yv1ing/SafeAgent/internal/decision"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

// Repository is the persistence the pipeline needs. The only write model is the ledger;
// calls and tasks are projections created by the repository.
type Repository interface {
	EnsureAssignment(ctx context.Context, projectID, agentKeyID string, resolution lineage.Resolution, definition entity.AgentDefinition, goal string) (*repository.Assignment, error)
	Append(ctx context.Context, batch ledger.Batch) (repository.AppendResult, error)
	FailCall(ctx context.Context, callID, code string) error
	ContentText(ctx context.Context, projectID, contentID string) ([]byte, string, error)
	ContentTexts(ctx context.Context, projectID string, contentIDs []string) (map[string][]byte, error)
	InstanceState(ctx context.Context, projectID, instanceID string) (*state.State, error)
	CandidateCalls(ctx context.Context, projectID, agentKeyID string, fingerprints []string, before time.Time, limit int) ([]entity.Call, error)
	Task(ctx context.Context, projectID, taskID string) (*entity.Task, error)
	ApprovalsOfTask(ctx context.Context, projectID, taskID string) ([]entity.Approval, error)
	CapabilitiesOfInstance(ctx context.Context, projectID, taskID, instanceID string) ([]string, error)
	PriorToolResults(ctx context.Context, projectID, agentKeyID, callID string, keys []string, before time.Time, limit int) ([]ledger.ResultMatch, error)
	OpenToolCallByToolCall(ctx context.Context, projectID, taskID, toolCallID string) (*entity.ToolCall, error)

	AgentKeyByHash(ctx context.Context, hash string) (*entity.AgentKey, error)
	TouchAgentKey(ctx context.Context, id string)
	Project(ctx context.Context, id string) (*entity.Project, error)
	Rules(ctx context.Context, projectID string) ([]entity.Rule, error)
	ActivePolicy(ctx context.Context, projectID string) (*entity.PolicyVersion, error)
	ResolveRoute(ctx context.Context, projectID, name string) (repository.RouteResolution, error)
	DefaultRoute(ctx context.Context, projectID string) (repository.RouteResolution, error)
	Routes(ctx context.Context, projectID string, includeDeleted bool) ([]repository.RouteRecord, error)
	EnabledChannelKeys(ctx context.Context) ([]entity.ChannelKey, error)
	CapabilityOverrides(ctx context.Context, channelIDs []string) ([]entity.CapabilityOverride, error)
	AddCapabilityOverride(ctx context.Context, override entity.CapabilityOverride) error
	DeleteResponse(ctx context.Context, agentKeyID, responseID string) error
	ReserveTokens(ctx context.Context, projectID string, estimate, limit int64) (bool, time.Time, error)
	SettleTokens(ctx context.Context, projectID string, day time.Time, estimate, actual int64) error
	CallByResponseID(ctx context.Context, agentKeyID, responseID string) (*entity.Call, error)
	HistoryCandidates(ctx context.Context, projectID, agentKeyID, prefix string, toolIDs []string, before time.Time, limit int) ([]entity.Call, error)
	CallChain(ctx context.Context, callID string) ([]entity.Call, error)
	EventsOfCalls(ctx context.Context, projectID string, callIDs []string) ([]ledger.Event, error)
}

// Issuer signs the capability that binds one action to one invocation. It is supplied separately from
// the repository, so a deployment that never issues tokens still works and the signature stays with
// the process identity rather than the storage layer.
type Issuer interface {
	Issue(token ledger.CapabilityToken) (ledger.CapabilityToken, error)
}

type Identity struct {
	Project  *entity.Project
	AgentKey *entity.AgentKey
}

type Settings struct {
	MaxRequestBytes  int64
	MaxResponseBytes int64
	MaxStreamBytes   int64
	StreamIdle       time.Duration
	Keepalive        time.Duration
	ToolHoldBytes    int
	MaxAttempts      int
	AutoApproveTools bool
}

// Veto is the optional decision-model opinion on a side-effecting tool call. It can only add a
// block: the deterministic policy has already allowed the call by the time it is asked.
type Veto interface {
	Authorize(ctx context.Context, trace *observation.Trace, tool observation.ToolCall) (decision.Answer, error)
	Threshold(ctx context.Context, projectID string) float64
}
