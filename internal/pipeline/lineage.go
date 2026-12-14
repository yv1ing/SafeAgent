package pipeline

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/observation/adapter"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

const clientFamilyHeader = "X-SafeAgent-Client-Family"

// clientFamily names the client without requiring it to change. The value is a display and
// definition-input label, never an identity.
func clientFamily(header http.Header) string {
	userAgent := strings.ToLower(header.Get("User-Agent"))
	switch {
	case header.Get("X-Claude-Code-Session-Id") != "" || strings.Contains(userAgent, "claude-cli"):
		return "claude-code"
	case header.Get("X-Codex-Turn-Metadata") != "" || strings.Contains(userAgent, "codex"):
		return "codex"
	case strings.Contains(userAgent, "gemini") || strings.Contains(userAgent, "google-genai-sdk") || header.Get("X-Gemini-Cli-Session-Id") != "":
		return "gemini-cli"
	case strings.Contains(userAgent, "pi-cli") || header.Get("X-Pi-Session-Id") != "":
		return "pi"
	}
	if family := header.Get(clientFamilyHeader); family != "" {
		return truncateBytes(family, 64)
	}
	return "http"
}

// nativeHints reads identifiers a client already sends. A hint can raise confidence; the resolver
// never lets it decide an assignment on its own.
func nativeHints(header http.Header) lineage.NativeHints {
	hints := lineage.NativeHints{
		SessionID:     header.Get("X-Claude-Code-Session-Id"),
		AgentID:       header.Get("X-Claude-Code-Agent-Id"),
		ParentAgentID: header.Get("X-Claude-Code-Parent-Agent-Id"),
	}
	if hints.SessionID == "" {
		hints.SessionID = firstNonEmpty(
			header.Get("X-Gemini-Cli-Session-Id"), header.Get("X-Pi-Session-Id"),
			header.Get("session-id"), header.Get("session_id"), header.Get("x-session-id"),
		)
	}
	if hints.AgentID == "" {
		hints.AgentID = firstNonEmpty(header.Get("thread-id"), header.Get("thread_id"))
	}
	if hints.ParentAgentID == "" {
		hints.ParentAgentID = header.Get("X-Codex-Parent-Thread-Id")
	}
	if metadata := header.Get("X-Codex-Turn-Metadata"); metadata != "" {
		var value struct {
			SessionID      string `json:"session_id"`
			ThreadID       string `json:"thread_id"`
			ParentThreadID string `json:"parent_thread_id"`
		}
		if json.Unmarshal([]byte(metadata), &value) == nil {
			hints.SessionID = firstNonEmpty(hints.SessionID, value.SessionID)
			hints.AgentID = firstNonEmpty(hints.AgentID, value.ThreadID)
			hints.ParentAgentID = firstNonEmpty(hints.ParentAgentID, value.ParentThreadID)
		}
	}
	hints.SessionID = truncateBytes(hints.SessionID, 256)
	hints.AgentID = truncateBytes(hints.AgentID, 256)
	hints.ParentAgentID = truncateBytes(hints.ParentAgentID, 256)
	return hints
}

func requestItemFacts(items []model.Item) []lineage.ItemFact {
	result := make([]lineage.ItemFact, 0, len(items))
	for index := range items {
		item := &items[index]
		fact := lineage.ItemFact{Kind: string(item.Kind), Role: string(item.Role), Text: item.Text(), IsError: item.IsError}
		if item.ToolCall != nil {
			fact.ToolCallID, fact.ToolName, fact.Arguments = item.ToolCall.ID, item.ToolCall.Name, item.ToolCall.Arguments
		}
		if item.CallID != "" {
			fact.ToolCallID = item.CallID
		}
		result = append(result, fact)
	}
	return result
}

func toolFacts(tools []model.Tool) []lineage.ToolFact {
	result := make([]lineage.ToolFact, 0, len(tools))
	for _, tool := range tools {
		result = append(result, lineage.ToolFact{
			Name: tool.Name, Kind: string(tool.Kind), Description: tool.Description,
			Parameters: string(tool.Parameters),
		})
	}
	return result
}

func definitionFingerprint(secret []byte, request *model.Request, family string) string {
	return lineage.DefinitionFingerprint(secret, requestSystemText(request), toolFacts(request.Tools), family)
}

// requestSystemText joins every system/developer item. All four codecs normalise their native
// system prompt into Request.System before this point.
func requestSystemText(request *model.Request) string {
	parts := make([]string, 0, len(request.System))
	for _, item := range request.System {
		if text := item.Text(); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

func declaredToolCapabilities(tools []model.Tool) []string {
	capabilities := make([]string, 0, len(tools))
	seen := map[string]bool{}
	for _, tool := range tools {
		if tool.Name == "" {
			continue
		}
		for _, capability := range adapter.DeclaredEffects(tool.Name, tool.Description) {
			if seen[capability] {
				continue
			}
			seen[capability] = true
			capabilities = append(capabilities, capability)
		}
	}
	sort.Strings(capabilities)
	return capabilities
}

func definitionRow(projectID, fingerprint, family string, stable bool) entity.AgentDefinition {
	return entity.AgentDefinition{ProjectID: projectID, Fingerprint: fingerprint, ClientFamily: family, Stable: stable}
}

// lineageRecord converts a stored call into the resolver's view. The stored request segment holds
// only the items this call added; the response segment holds the assistant output.
func (pipeline *Pipeline) lineageRecord(call entity.Call, taskState string, contents map[string][]byte) lineage.CallRecord {
	record := lineage.CallRecord{
		CallID: call.ID, ProjectID: call.ProjectID, AgentKeyID: call.AgentKeyID,
		TaskID: call.TaskID, TurnID: call.TurnID, InstanceID: call.AgentInstanceID,
		TaskState:             lineage.TaskState(taskState),
		DefinitionFingerprint: call.DefinitionFingerprint, ClientFamily: call.ClientFamily,
		PreviousResponseID: call.PreviousResponseID, ResponseID: call.ResponseID,
		HistoryPrefix: call.HistoryPrefix, ConversationHash: call.ConversationHash,
		Native: lineage.NativeHints{
			SessionID: call.ClientSessionID, AgentID: call.ClientAgentID, ParentAgentID: call.ClientParentAgentID,
		},
	}
	if payload, found := contents[call.RequestContent]; found {
		request := new(model.Request)
		if json.Unmarshal(payload, request) == nil {
			record.RequestItems = requestItemFacts(request.Items)
		}
	}
	if payload, found := contents[call.ResponseContent]; found {
		response := new(model.Response)
		if json.Unmarshal(payload, response) == nil {
			record.ResponseItems = requestItemFacts(response.Items)
		}
	}
	return record
}

func (state *call) lineageCandidates(child lineage.CallRecord) ([]lineage.CallRecord, error) {
	pipeline, ctx, parent := state.pipeline, state.ctx, state.parent
	projectID, agentKeyID := child.ProjectID, child.AgentKeyID
	// A verified conversation has already been reconstructed. Its predecessor
	// must survive unrelated traffic and must not compete with replayed IDs.
	if parent != nil {
		status := parent.TaskState
		if status == "" {
			task, err := pipeline.repository.Task(ctx, projectID, parent.TaskID)
			if err != nil {
				return nil, err
			}
			status = task.State
		}
		return []lineage.CallRecord{pipeline.lineageRecord(*parent, status, nil)}, nil
	}
	calls := state.historyMatches
	if len(calls) == 0 {
		fingerprints := make([]string, 0, 64)
		for index := len(child.RequestItems) - 1; index >= 0 && len(fingerprints) < 64; index-- {
			item := child.RequestItems[index]
			if lineage.BlockWeight(item) > 0 || item.ToolCallID != "" {
				fingerprints = append(fingerprints, lineage.ItemFingerprint(pipeline.secret, item))
			}
		}
		var err error
		calls, err = pipeline.repository.CandidateCalls(ctx, projectID, agentKeyID, fingerprints, state.started, lineageWindow)
		if err != nil {
			return nil, err
		}
	}
	contentIDs := make([]string, 0, len(calls)*2)
	for _, call := range calls {
		for _, id := range []string{call.RequestContent, call.ResponseContent} {
			if id != "" {
				contentIDs = append(contentIDs, id)
			}
		}
	}
	contents, err := pipeline.repository.ContentTexts(ctx, projectID, contentIDs)
	if err != nil {
		return nil, err
	}
	records := make([]lineage.CallRecord, 0, len(calls))
	for _, call := range calls {
		records = append(records, pipeline.lineageRecord(call, call.TaskState, contents))
	}
	return records, nil
}

// requestFingerprints returns the bounded request-side content index. The history prefix and the
// newest items are the only request values a later call can reuse as a continuation signal.
func requestFingerprints(secret []byte, prefix string, items []model.Item) []string {
	facts := requestItemFacts(items)
	fingerprints := make([]string, 0, 65)
	if prefix != "" {
		fingerprints = append(fingerprints, prefix)
	}
	start := 0
	if len(facts) > 64 {
		start = len(facts) - 64
	}
	for _, fact := range facts[start:] {
		if lineage.BlockWeight(fact) == 0 && fact.ToolCallID == "" {
			continue
		}
		fingerprints = append(fingerprints, lineage.ItemFingerprint(secret, fact))
	}
	return fingerprints
}

func responseFingerprints(secret []byte, items []model.Item) []string {
	fingerprints := lineage.FingerprintItems(secret, requestItemFacts(items))
	if len(fingerprints) > 64 {
		fingerprints = fingerprints[len(fingerprints)-64:]
	}
	return fingerprints
}
