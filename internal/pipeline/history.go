package pipeline

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/observation/adapter"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

type storedExchange struct {
	Request  *model.Request
	Response *model.Response
}

// conversation loads the calls of one conversation, oldest first, from the canonical request and
// response content references named by their instance events.
func (pipeline *Pipeline) conversation(ctx context.Context, callID string) ([]adapter.Ancestor, bool, error) {
	chain, err := pipeline.repository.CallChain(ctx, callID)
	if err != nil {
		return nil, false, err
	}
	if len(chain) == 0 {
		return nil, false, repository.ErrNotFound
	}
	if chain[0].ParentCallID != "" || len(chain) > adapter.MaximumHistoryDepth {
		return nil, true, nil
	}
	ids := make([]string, 0, 2*len(chain))
	for _, call := range chain {
		ids = append(ids, call.RequestContent)
		if call.ResponseContent != "" {
			ids = append(ids, call.ResponseContent)
		}
	}
	contents, err := pipeline.repository.ContentTexts(ctx, chain[0].ProjectID, ids)
	if err != nil {
		return nil, false, err
	}
	entries := make([]adapter.Ancestor, 0, len(chain))
	for _, call := range chain {
		entry := adapter.Ancestor{Found: true, CallID: call.ID}
		if json.Unmarshal(contents[call.RequestContent], &entry.Request) != nil {
			return nil, false, repository.ErrNotFound
		}
		if call.ResponseContent != "" {
			entry.Response = new(model.Response)
			if json.Unmarshal(contents[call.ResponseContent], entry.Response) != nil {
				return nil, false, repository.ErrNotFound
			}
		}
		entries = append(entries, entry)
	}
	entries, truncated := adapter.TrimAncestors(entries)
	return entries, truncated, nil
}

func (pipeline *Pipeline) attachHistory(ctx context.Context, agentKeyID string, request *model.Request) (*entity.Call, int, []observation.Locator, *model.Error) {
	parent, err := pipeline.repository.CallByResponseID(ctx, agentKeyID, request.PreviousResponseID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, 0, nil, failure("invalid_request", model.ClassInvalid, "previous_response_not_found", "The previous response is unknown or has expired.", 404)
		}
		return nil, 0, nil, internal("store_failure", "The previous response could not be loaded.")
	}
	entries, truncated, err := pipeline.conversation(ctx, parent.ID)
	if err != nil || truncated {
		if errors.Is(err, repository.ErrNotFound) || truncated {
			return nil, 0, nil, failure("invalid_request", model.ClassInvalid, "previous_response_not_found", "Part of the previous conversation is unavailable.", 404)
		}
		pipeline.logger.Error("previous response could not be read", "error", err)
		return nil, 0, nil, internal("store_failure", "The previous response could not be loaded.")
	}
	history, origins, missing := adapter.AncestorItems(entries)
	if missing || len(entries) == 0 {
		return nil, 0, nil, failure("invalid_request", model.ClassInvalid, "previous_response_not_found", "The previous conversation is incomplete.", 404)
	}
	offset := len(history)
	if !model.RepeatsPrefix(request.Items, history) {
		request.Items = append(history, request.Items...)
	}
	for index := range request.Items {
		request.Items[index].Ordinal = index
	}
	settings := entries[len(entries)-1].Request
	if len(request.Tools) == 0 {
		request.Tools = settings.Tools
	}
	if len(request.System) == 0 {
		request.System = settings.System
	}
	return parent, offset, origins, nil
}

const lineageWindow = 8

func (state *call) linkHistory() error {
	var toolIDs []string
	items := state.request.Items
	for index := len(items) - 1; index >= 0 && len(toolIDs) < 64; index-- {
		item := items[index]
		if item.Kind != model.ItemToolResult && item.Kind != model.ItemServerToolResult {
			break
		}
		if item.CallID != "" {
			toolIDs = append(toolIDs, item.CallID)
		}
	}
	matches, err := state.pipeline.repository.HistoryCandidates(state.ctx, state.identity.Project.ID, state.identity.AgentKey.ID, state.historyPrefix, toolIDs, state.started, lineageWindow)
	if err != nil {
		return err
	}
	state.historyMatches = matches
	if len(matches) != 1 {
		return nil
	}
	parent := &matches[0]
	entries, truncated, err := state.pipeline.conversation(state.ctx, parent.ID)
	if errors.Is(err, repository.ErrNotFound) || truncated {
		return nil
	}
	if err != nil {
		return err
	}
	history, origins, missing := adapter.AncestorItems(entries)
	if !missing && model.RepeatsPrefix(items, history) {
		state.parent, state.origins, state.offset = parent, origins, len(history)
	}
	return nil
}

func (pipeline *Pipeline) storedExchange(ctx context.Context, identity *Identity, call *entity.Call) (*storedExchange, error) {
	events, err := pipeline.repository.EventsOfCalls(ctx, identity.Project.ID, []string{call.ID})
	if err != nil {
		return nil, err
	}
	exchange := new(storedExchange)
	for index := range events {
		event := &events[index]
		switch event.Kind {
		case ledger.KindModelCallProposed:
			proposed, err := ledger.DecodePayload[ledger.ActionProposed](event)
			if err != nil || proposed.RequestContent == "" {
				continue
			}
			payload, _, err := pipeline.repository.ContentText(ctx, event.ProjectID, proposed.RequestContent)
			if err != nil {
				continue
			}
			exchange.Request = new(model.Request)
			if err := json.Unmarshal(payload, exchange.Request); err != nil {
				exchange.Request = nil
			}
		case ledger.KindModelCallExecuted:
			executed, err := ledger.DecodePayload[ledger.ActionExecuted](event)
			if err != nil || executed.ResponseContent == "" {
				continue
			}
			payload, _, err := pipeline.repository.ContentText(ctx, event.ProjectID, executed.ResponseContent)
			if err != nil {
				continue
			}
			exchange.Response = new(model.Response)
			if err := json.Unmarshal(payload, exchange.Response); err != nil {
				exchange.Response = nil
			}
		}
	}
	return exchange, nil
}
