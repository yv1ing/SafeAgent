// Package capability issues and verifies signed tokens. A token is the durable proof that a task
// owner authorised a class of action for one agent instance; the append path stores the token in the
// authority chain and the reducer re-checks its signature during replay, so a tampered event cannot
// invent authority.
package capability

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
)

var (
	ErrExpired    = errors.New("the capability token has expired")
	ErrForeign    = errors.New("the capability token was issued for another subject")
	ErrExhausted  = errors.New("the capability token has no uses left")
	ErrBadTarget  = errors.New("the capability token does not permit this target")
	ErrBadIntent  = errors.New("the capability token was issued for another invocation")
	ErrUnknown    = errors.New("the capability token is not known")
	ErrEscalation = errors.New("the capability token widens its parent")
)

// Capability names one class of authority. A tool call maps to exactly one, so an approval for a
// file write can never be spent on a network send.
const (
	FileRead         = "file_read"
	FileWrite        = "file_write"
	ShellExec        = "shell_exec"
	Network          = "network"
	ExternalSend     = "external_send"
	CredentialAccess = "credential_access"
	Payment          = "payment"
)

// sensitive lists the capabilities whose possession alone is not enough: a call must also match the
// token's intent hash, because the same authority can be harmless for one target and destructive for
// another.
var sensitive = map[string]bool{
	FileWrite: true, ShellExec: true, Network: true, ExternalSend: true,
	CredentialAccess: true, Payment: true,
}

func Sensitive(name string) bool { return sensitive[name] }

// IntentHash binds a token to one concrete invocation. The caller supplies the canonical arguments,
// target and task goal so replaying the token for another payload produces a different hash.
func IntentHash(parts ...string) string {
	payload, err := ledger.Canonicalize(marshalParts(parts))
	if err != nil {
		return ""
	}
	return ledger.ContentHash(payload)
}

func marshalParts(parts []string) []byte {
	payload, _ := json.Marshal(parts)
	return payload
}

type Issuer struct {
	keys *signing.KeySet
}

func NewIssuer(keys *signing.KeySet) *Issuer { return &Issuer{keys: keys} }

// Issue signs a token for one instance. The caller has already checked that the task owner holds the
// authority; Issue only binds the decision to a verifiable artefact.
func (issuer *Issuer) Issue(token ledger.CapabilityToken) (ledger.CapabilityToken, error) {
	if token.ID == "" {
		token.ID = ledger.NewID("cap")
	}
	if token.InstanceID == "" || token.TaskID == "" || token.ProjectID == "" {
		return ledger.CapabilityToken{}, errors.New("a capability token needs a project, task and instance")
	}
	if token.Capability == "" {
		return ledger.CapabilityToken{}, errors.New("a capability token needs a capability name")
	}
	if token.ExpiresAt.IsZero() {
		token.ExpiresAt = token.IssuedAt.Add(24 * time.Hour)
	}
	if !token.ExpiresAt.After(token.IssuedAt) {
		return ledger.CapabilityToken{}, errors.New("a capability token must expire after it is issued")
	}
	token.KeyID = issuer.keys.KeyID()
	payload, err := tokenPayload(token)
	if err != nil {
		return ledger.CapabilityToken{}, err
	}
	token.Signature = issuer.keys.Sign(signing.DomainCapability, payload)
	return token, nil
}

func tokenPayload(token ledger.CapabilityToken) ([]byte, error) {
	return json.Marshal(struct {
		ID          string                  `json:"id"`
		ProjectID   string                  `json:"project_id"`
		TaskID      string                  `json:"task_id"`
		InstanceID  string                  `json:"agent_instance_id"`
		Capability  string                  `json:"capability"`
		Constraints ledger.TokenConstraints `json:"constraints"`
		IntentHash  string                  `json:"intent_hash"`
		ParentToken string                  `json:"parent_token"`
		ApprovalID  string                  `json:"approval_id"`
		IssuedAt    int64                   `json:"issued_at"`
		ExpiresAt   int64                   `json:"expires_at"`
		KeyID       string                  `json:"key_id"`
	}{token.ID, token.ProjectID, token.TaskID, token.InstanceID, token.Capability, token.Constraints,
		token.IntentHash, token.ParentToken, token.ApprovalID,
		token.IssuedAt.UTC().UnixMicro(), token.ExpiresAt.UTC().UnixMicro(), token.KeyID})
}

// Verify checks the signature with the Ed25519 public key. A verifier needs only the public half, so
// an exported bundle stays checkable after the signing host is gone.
func Verify(token ledger.CapabilityToken, public ed25519.PublicKey) error {
	if len(public) != ed25519.PublicKeySize {
		return ErrUnknown
	}
	payload, err := tokenPayload(token)
	if err != nil {
		return err
	}
	if !signing.VerifyWith(public, signing.DomainCapability, payload, token.Signature) {
		return ErrUnknown
	}
	return nil
}

// Authorize answers whether a token permits one invocation: same subject and capability, still
// valid, inside its constraints and bound to the same intent.
func Authorize(token ledger.CapabilityToken, request Request, now time.Time) error {
	if token.Capability != request.Capability {
		return ErrForeign
	}
	if token.TaskID != request.TaskID || token.ProjectID != request.ProjectID || token.InstanceID != request.InstanceID {
		return ErrForeign
	}
	if !token.ExpiresAt.IsZero() && !token.ExpiresAt.After(now) {
		return ErrExpired
	}
	if err := constrain(token.Constraints, request); err != nil {
		return err
	}
	if Sensitive(token.Capability) && token.IntentHash == "" {
		return ErrBadIntent
	}
	if token.IntentHash != "" && token.IntentHash != request.IntentHash {
		return ErrBadIntent
	}
	return nil
}

type Request struct {
	ProjectID  string
	TaskID     string
	InstanceID string
	Capability string
	Tool       string
	Sink       string
	Label      string
	IntentHash string
	Uses       int64
}

func constrain(constraints ledger.TokenConstraints, request Request) error {
	if len(constraints.Tools) > 0 && !contains(constraints.Tools, request.Tool) {
		return ErrBadTarget
	}
	if len(constraints.Sinks) > 0 && !contains(constraints.Sinks, request.Sink) {
		return ErrBadTarget
	}
	if len(constraints.Labels) > 0 && !contains(constraints.Labels, request.Label) {
		return ErrBadTarget
	}
	if constraints.MaxUses > 0 && request.Uses >= constraints.MaxUses {
		return ErrExhausted
	}
	if constraints.CallBudget > 0 && request.Uses >= constraints.CallBudget {
		return ErrExhausted
	}
	return nil
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

// Attenuate narrows a token for a child instance or a sub-task. Every dimension may only shrink:
// a child that names a capability its parent did not hold, a wider sink set, a larger budget or a
// later expiry is rejected rather than silently clamped.
func Attenuate(parent ledger.CapabilityToken, child ledger.CapabilityToken) (ledger.CapabilityToken, error) {
	if child.Capability != parent.Capability {
		return ledger.CapabilityToken{}, ErrEscalation
	}
	if child.ProjectID != parent.ProjectID || child.TaskID != parent.TaskID {
		return ledger.CapabilityToken{}, ErrEscalation
	}
	constraints, err := narrower(parent.Constraints, child.Constraints)
	if err != nil {
		return ledger.CapabilityToken{}, err
	}
	if !parent.ExpiresAt.IsZero() && (child.ExpiresAt.IsZero() || child.ExpiresAt.After(parent.ExpiresAt)) {
		return ledger.CapabilityToken{}, ErrEscalation
	}
	if parent.IntentHash != "" && child.IntentHash != parent.IntentHash {
		return ledger.CapabilityToken{}, ErrBadIntent
	}
	if parent.ApprovalID != "" && child.ApprovalID != parent.ApprovalID {
		return ledger.CapabilityToken{}, ErrEscalation
	}
	child.Constraints = constraints
	child.ParentToken = parent.ID
	return child, nil
}

func narrower(parent, child ledger.TokenConstraints) (ledger.TokenConstraints, error) {
	tools, err := intersect(parent.Tools, child.Tools)
	if err != nil {
		return ledger.TokenConstraints{}, err
	}
	sinks, err := intersect(parent.Sinks, child.Sinks)
	if err != nil {
		return ledger.TokenConstraints{}, err
	}
	labels, err := intersect(parent.Labels, child.Labels)
	if err != nil {
		return ledger.TokenConstraints{}, err
	}
	maxUses, err := narrowLimit(parent.MaxUses, child.MaxUses)
	if err != nil {
		return ledger.TokenConstraints{}, err
	}
	callBudget, err := narrowLimit(parent.CallBudget, child.CallBudget)
	if err != nil {
		return ledger.TokenConstraints{}, err
	}
	return ledger.TokenConstraints{
		Tools: tools, Sinks: sinks, Labels: labels, MaxUses: maxUses, CallBudget: callBudget,
	}, nil
}

// intersect keeps the child's declared order. An unbounded parent passes the child's set through. A
// bounded parent requires the child to name a non-empty subset: an empty list means "unconstrained"
// in the token model, so accepting it here would widen the child past its parent.
func intersect(parent, child []string) ([]string, error) {
	if len(parent) == 0 {
		return append([]string(nil), child...), nil
	}
	if len(child) == 0 {
		return nil, ErrEscalation
	}
	kept := make([]string, 0, len(child))
	for _, value := range child {
		if !contains(parent, value) {
			return nil, ErrEscalation
		}
		kept = append(kept, value)
	}
	return kept, nil
}

// narrowLimit applies the same rule to a numeric bound: zero means unlimited, so a child of a bounded
// parent must state a smaller positive limit. Inheriting "unlimited" from an omission is a widening,
// not a default, and is rejected.
func narrowLimit(parent, child int64) (int64, error) {
	if parent <= 0 {
		return child, nil
	}
	if child <= 0 || child > parent {
		return 0, ErrEscalation
	}
	return child, nil
}
