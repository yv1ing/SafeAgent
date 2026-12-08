package entity

import (
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/classify"
)

// Call is the rebuildable projection of one logical model call. The pipeline never writes this row;
// the projector derives it from agent events.
type Call struct {
	bun.BaseModel          `bun:"table:model_calls,alias:c"`
	ID                     string                 `bun:",pk" json:"id" required:"true"`
	TaskID                 string                 `json:"task_id"`
	TurnID                 string                 `json:"turn_id"`
	AgentInstanceID        string                 `json:"agent_instance_id"`
	CallSeq                int64                  `json:"call_seq"`
	ProjectID              string                 `json:"project_id"`
	AgentKeyID             string                 `json:"agent_key_id"`
	ClientFormat           string                 `json:"client_format"`
	ClientFamily           string                 `json:"client_family"`
	ClientSessionID        string                 `json:"client_session_id"`
	ClientAgentID          string                 `json:"client_agent_id"`
	ClientParentAgentID    string                 `json:"client_parent_agent_id"`
	Operation              classify.Operation     `json:"operation"`
	Purpose                classify.Purpose       `json:"purpose"`
	PurposeSource          classify.PurposeSource `json:"purpose_source"`
	Lane                   classify.Lane          `json:"lane"`
	UpstreamFormat         string                 `json:"upstream_format"`
	PublicModel            string                 `json:"public_model"`
	ModelID                string                 `bun:"column:model_id" json:"model_id"`
	UpstreamModel          string                 `json:"upstream_model"`
	ChannelID              string                 `json:"channel_id"`
	RouteID                string                 `json:"route_id"`
	Resolution             string                 `json:"resolution"`
	State                  string                 `json:"state"`
	Outcome                classify.Outcome       `json:"outcome"`
	ErrorCode              string                 `json:"error_code"`
	Stream                 bool                   `json:"stream"`
	FirstTokenMilliseconds int                    `json:"first_token_ms"`
	DurationMilliseconds   int                    `json:"duration_ms"`
	InputTokens            int64                  `json:"input_tokens"`
	OutputTokens           int64                  `json:"output_tokens"`
	CacheReadTokens        int64                  `json:"cache_read_tokens"`
	CacheWriteTokens       int64                  `json:"cache_write_tokens"`
	ReasoningTokens        int64                  `json:"reasoning_tokens"`
	UsageKnown             bool                   `json:"usage_known"`
	CostMicros             *int64                 `json:"cost_micros"`
	Currency               string                 `json:"currency"`
	RedactionValues        int                    `json:"redaction_values"`
	RedactionLabels        []string               `bun:"type:jsonb" json:"redaction_labels"`
	RedactionValueIDs      []string               `bun:"redaction_value_ids,type:jsonb" json:"redaction_value_ids"`
	MaxSeverity            string                 `json:"max_severity"`
	Losses                 []Loss                 `bun:"type:jsonb" json:"losses"`
	Repairs                []Repair               `bun:"type:jsonb" json:"repairs"`
	Attempts               int                    `json:"attempts"`
	ResponseID             string                 `json:"response_id"`
	ResponseStore          bool                   `json:"response_store"`
	ResponseDeletedAt      *time.Time             `json:"response_deleted_at,omitempty"`
	ParentCallID           string                 `json:"parent_call_id"`
	ParentSource           string                 `json:"parent_source"`
	PreviousResponseID     string                 `json:"previous_response_id"`
	ConversationHash       string                 `json:"conversation_hash"`
	HistoryPrefix          string                 `json:"history_prefix"`
	DefinitionFingerprint  string                 `json:"definition_fingerprint"`
	RequestContent         string                 `json:"request_content"`
	ResponseContent        string                 `json:"response_content"`
	TaskState              string                 `bun:"task_state,scanonly" json:"-"`
	ToolCallIDs            []string               `bun:"tool_call_ids,type:jsonb" json:"tool_call_ids"`
	EventCount             int64                  `json:"event_count"`
	FindingCount           int                    `json:"finding_count"`
	CreatedAt              time.Time              `json:"created_at"`
	UpdatedAt              time.Time              `json:"updated_at"`
	TerminatedAt           *time.Time             `json:"terminated_at,omitempty"`
}

type Repair struct {
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Detail  string `json:"detail,omitempty"`
	ItemKey string `json:"item_key,omitempty"`
}

type Loss struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Class   string `json:"class,omitempty"`
	Detail  string `json:"detail,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	ItemKey string `json:"item_key,omitempty"`
}

type ModelAttempt struct {
	bun.BaseModel        `bun:"table:model_attempts,alias:ma"`
	CallID               string    `bun:",pk" json:"call_id"`
	Attempt              int       `bun:",pk" json:"attempt"`
	ChannelID            string    `json:"channel_id"`
	ChannelName          string    `json:"channel_name"`
	ModelID              string    `json:"model_id"`
	UpstreamModel        string    `json:"upstream_model"`
	Format               string    `json:"format"`
	Result               string    `json:"result"`
	ErrorCode            string    `json:"error_code"`
	DurationMilliseconds int       `json:"duration_ms"`
	CreatedAt            time.Time `json:"created_at"`
}
