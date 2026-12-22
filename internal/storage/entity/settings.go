package entity

import (
	"encoding/json"
	"time"

	"github.com/uptrace/bun"
)

// DecisionModelConfig is the optional semantic veto configuration of one project.
type DecisionModelConfig struct {
	bun.BaseModel    `bun:"table:decision_model_configs,alias:dmc"`
	ProjectID        string    `bun:",pk" json:"project_id"`
	Enabled          bool      `json:"enabled"`
	Kind             string    `json:"kind"`
	Endpoint         string    `json:"endpoint"`
	Model            string    `json:"model"`
	APIKey           string    `bun:"-" json:"-"`
	TimeoutSeconds   int       `json:"timeout_seconds"`
	AllowPrivate     bool      `json:"allow_private"`
	DailyTokenBudget int64     `json:"daily_token_budget"`
	AuthorizeBelow   float64   `json:"authorize_below"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// PolicyVersion is one immutable policy document of a project.
type PolicyVersion struct {
	bun.BaseModel `bun:"table:policy_versions,alias:pv"`
	ID            string          `bun:",pk" json:"id" required:"true"`
	ProjectID     string          `json:"project_id"`
	Version       int64           `json:"version"`
	Document      json.RawMessage `bun:"type:jsonb" json:"document"`
	Hash          string          `json:"hash"`
	Note          string          `json:"note"`
	CreatedBy     string          `json:"created_by"`
	ApprovalID    string          `json:"approval_id"`
	State         string          `json:"state"`
	CreatedAt     time.Time       `json:"created_at"`
}

// PolicyStateActive is the only state the request path reads. A pending version waits for an
// approver; a rejected one is kept so the submitter can see why it did not take effect; approving
// a newer version supersedes the previously active one.
const (
	PolicyStatePending    = "pending"
	PolicyStateActive     = "active"
	PolicyStateRejected   = "rejected"
	PolicyStateSuperseded = "superseded"
)

// Secret is one sealed value in the shared secret store. The AAD binds it to its kind and owner;
// callers never store plaintext here.
type Secret struct {
	bun.BaseModel `bun:"table:secrets,alias:sec"`
	ID            string    `bun:",pk" json:"id"`
	ProjectID     string    `json:"project_id"`
	Kind          string    `json:"kind"`
	OwnerID       string    `json:"owner_id"`
	Sealed        string    `json:"-"`
	Version       int64     `json:"version"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}
