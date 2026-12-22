package console

import (
	"context"

	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/service/access"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

const (
	keyPrefix                   = "sk-sa-"
	MaximumKeyRequestsPerMinute = 100_000
	MaximumKeyConcurrency       = 10_000
)

type KeyService struct {
	store *repository.Store
}

func NewKeyService(store *repository.Store) *KeyService { return &KeyService{store: store} }

type KeyInput struct {
	Label             string
	RequestsPerMinute int
	Concurrency       int
	TrustLevel        int
	Role              string
	Enabled           bool
}

type KeyUpdateInput struct {
	Label             string
	RequestsPerMinute int
	Concurrency       int
	TrustLevel        int
	Role              string
	Enabled           *bool
}

func normalizeKeyFields(label string, requestsPerMinute, concurrency, trustLevel int, role string) (KeyInput, error) {
	name, err := access.RequireName(label, "invalid_label")
	if err != nil {
		return KeyInput{}, err
	}
	if requestsPerMinute < 0 || requestsPerMinute > MaximumKeyRequestsPerMinute || concurrency < 0 || concurrency > MaximumKeyConcurrency {
		return KeyInput{}, access.Invalid("invalid_limit")
	}
	if role == "" {
		role = "agent"
	}
	if role != "agent" && role != "user" && role != "service" {
		return KeyInput{}, access.Invalid("invalid_role")
	}
	if trustLevel < 0 || trustLevel > 100 {
		return KeyInput{}, access.Invalid("invalid_limit")
	}
	return KeyInput{Label: name, RequestsPerMinute: requestsPerMinute, Concurrency: concurrency, TrustLevel: trustLevel, Role: role}, nil
}

func (input KeyInput) normalize() (KeyInput, error) {
	normalized, err := normalizeKeyFields(input.Label, input.RequestsPerMinute, input.Concurrency, input.TrustLevel, input.Role)
	normalized.Enabled = input.Enabled
	return normalized, err
}

func (input KeyUpdateInput) normalize(existing *entity.AgentKey) (KeyInput, error) {
	normalized, err := normalizeKeyFields(input.Label, input.RequestsPerMinute, input.Concurrency, input.TrustLevel, input.Role)
	if err != nil {
		return KeyInput{}, err
	}
	normalized.Enabled = existing.Enabled
	if input.Enabled != nil {
		normalized.Enabled = *input.Enabled
	}
	return normalized, nil
}

type KeyResult struct {
	Key    *entity.AgentKey
	Secret string
}

func (service *KeyService) Keys(ctx context.Context, actor access.Actor, projectID string) ([]entity.AgentKey, error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return nil, err
	}
	return service.store.AgentKeys(ctx, projectID)
}

func (service *KeyService) CreateKey(ctx context.Context, actor access.Actor, projectID string, input KeyInput) (*KeyResult, error) {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Admin); err != nil {
		return nil, err
	}
	normalized, err := input.normalize()
	if err != nil {
		return nil, err
	}
	if !actor.Administrator && (normalized.TrustLevel != 0 || normalized.Role != "agent") {
		return nil, access.Forbidden()
	}
	secret := keyPrefix + secure.Random(24)
	key, err := service.store.CreateAgentKey(ctx, projectID, normalized.Label, secret, normalized.RequestsPerMinute, normalized.Concurrency, normalized.TrustLevel, normalized.Role, normalized.Enabled)
	if err != nil {
		return nil, access.Translate(err)
	}
	return &KeyResult{Key: key, Secret: secret}, nil
}

func (service *KeyService) UpdateKey(ctx context.Context, actor access.Actor, projectID, keyID string, input KeyUpdateInput) (*entity.AgentKey, error) {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Admin); err != nil {
		return nil, err
	}
	existing, err := service.store.AgentKey(ctx, projectID, keyID)
	if err != nil {
		return nil, access.Translate(err)
	}
	normalized, err := input.normalize(existing)
	if err != nil {
		return nil, err
	}
	if !actor.Administrator && (existing.TrustLevel != normalized.TrustLevel || existing.Role != normalized.Role) {
		return nil, access.Forbidden()
	}
	updated, err := service.store.UpdateAgentKey(ctx, projectID, keyID, normalized.Label, normalized.RequestsPerMinute, normalized.Concurrency, normalized.TrustLevel, normalized.Role, normalized.Enabled)
	if err != nil {
		return nil, access.Translate(err)
	}
	return updated, nil
}

func (service *KeyService) RevokeKey(ctx context.Context, actor access.Actor, projectID, keyID string) (*entity.AgentKey, error) {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Admin); err != nil {
		return nil, err
	}
	if err := service.store.RevokeAgentKey(ctx, projectID, keyID); err != nil {
		return nil, access.Translate(err)
	}
	key, err := service.store.AgentKey(ctx, projectID, keyID)
	return key, access.Translate(err)
}
