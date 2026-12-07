package lineage

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	defaultMinScore      = 0.80
	defaultMinLead       = 0.15
	defaultMaxCandidates = 64
	candidateFloor       = 0.45
)

// Scorer resolves one call against the calls the gateway already observed. The thresholds are
// evidence gates, not probabilities: a candidate is accepted only when it wins clearly.
type Scorer struct {
	Secret        []byte
	MinScore      float64
	MinLead       float64
	MaxCandidates int
}

func NewScorer(secret []byte) Scorer {
	return Scorer{Secret: secret, MinScore: defaultMinScore, MinLead: defaultMinLead, MaxCandidates: defaultMaxCandidates}
}

// ResolveInput is everything the resolver needs. Candidates come from a bounded, project and key
// scoped index.
type ResolveInput struct {
	Call       CallRecord
	Candidates []CallRecord
}

// Resolve assigns the call to a task, turn and agent instance. It never invents a parent: when no
// candidate wins clearly, the call becomes an unresolved new task with its candidates retained.
func (scorer Scorer) Resolve(input ResolveInput) Resolution {
	scorer.applyDefaults()
	call := input.Call
	candidates := make([]Candidate, 0, len(input.Candidates))
	seen := map[string]bool{}
	for _, parent := range input.Candidates {
		if parent.CallID == "" || parent.CallID == call.CallID || seen[parent.CallID] {
			continue
		}
		seen[parent.CallID] = true
		score, delegation, spawnToolCallID, reasons := scorer.Score(parent, call)
		if score < candidateFloor && !delegation {
			continue
		}
		candidates = append(candidates, Candidate{
			Record: parent, Score: score, Delegation: delegation,
			SpawnToolCallID: spawnToolCallID, Reasons: reasons,
		})
	}
	sort.SliceStable(candidates, func(left, right int) bool { return candidates[left].Score > candidates[right].Score })
	if len(candidates) > scorer.MaxCandidates {
		candidates = candidates[:scorer.MaxCandidates]
	}
	for index := range candidates {
		next := 1.0
		if index+1 < len(candidates) {
			next = candidates[index+1].Score
		}
		candidates[index].Lead = candidates[index].Score - next
	}

	if len(candidates) == 0 || !scorer.accepts(candidates) {
		resolution := Resolution{
			CallID:  call.CallID,
			NewTask: true, NewTurn: true, NewInstance: true,
			Origin: OriginNone, Unresolved: len(candidates) > 0,
			Candidates: candidates, RuleVersion: RuleVersion,
		}
		if !resolution.Unresolved {
			resolution.Reasons = []Reason{{Code: "no_parent", Detail: "no candidate carried lineage evidence", Weight: 0}}
		}
		return resolution
	}

	top := candidates[0]
	parent := top.Record
	resolution := Resolution{
		CallID: call.CallID,
		TaskID: parent.TaskID, TurnID: parent.TurnID, InstanceID: parent.InstanceID,
		ParentInstanceID: parent.InstanceID, ParentCallID: parent.CallID,
		Score: top.Score, Candidates: candidates, Reasons: top.Reasons, RuleVersion: RuleVersion,
	}
	resolution.Origin = originOf(top)
	if top.Delegation {
		resolution.Delegation = true
		resolution.DelegationToolCallID = top.SpawnToolCallID
		resolution.NewInstance = true
		// A delegation is a new agent instance in the parent task and turn. Clearing the instance id
		// makes the assignment create it; keeping the parent id would attach the child events to the
		// parent chain and record the parent as its own child.
		resolution.InstanceID = ""
		resolution.ParentInstanceID = parent.InstanceID
		return resolution
	}
	if newUserMessage(scorer.Secret, parent, call) {
		if parent.TaskState == TaskEnded {
			if hasRejoinEvidence(top) {
				return rejoinParent(top, candidates)
			}
			return Resolution{
				CallID:  call.CallID,
				NewTask: true, NewTurn: true, NewInstance: true,
				Origin: OriginNone, Candidates: candidates,
				Reasons:     appendReason(top.Reasons, Reason{Code: "task_terminal", Detail: "the linked task ended and no content or explicit reference reconnects it", Weight: 0}),
				RuleVersion: RuleVersion,
			}
		}
		resolution.NewTurn = true
		resolution.TurnID = ""
		return resolution
	}
	if sameAttempt(scorer.Secret, parent, call) {
		resolution.Duplicate = true
		resolution.Reasons = appendReason(resolution.Reasons, Reason{Code: "duplicate_attempt", Detail: "the request repeats the parent call in the same turn", Weight: 0})
	}
	return resolution
}

// sameAttempt reports whether the added items are the same attempt the parent already made. A
// tool-result continuation adds an item, so it is never a duplicate.
func sameAttempt(secret []byte, parent, child CallRecord) bool {
	offset := child.RequestOffset
	if offset < 0 || offset > len(child.RequestItems) {
		return false
	}
	added := child.RequestItems[offset:]
	if len(added) != len(parent.RequestItems) {
		return false
	}
	for index := range added {
		if ItemFingerprint(secret, added[index]) != ItemFingerprint(secret, parent.RequestItems[index]) {
			return false
		}
	}
	return len(added) > 0
}

func (scorer Scorer) accepts(candidates []Candidate) bool {
	if len(candidates) == 0 {
		return false
	}
	top := candidates[0]
	if top.Score >= 1-1e-9 {
		if len(candidates) > 1 && math.Abs(candidates[1].Score-top.Score) < 1e-9 {
			return false
		}
		return true
	}
	if top.Score < scorer.MinScore {
		if top.Score >= 0.55 && hasReason(top, "native_session_continuation") && (len(candidates) == 1 || top.Lead >= scorer.MinLead) {
			return true
		}
		return false
	}
	if len(candidates) > 1 && top.Lead < scorer.MinLead {
		return false
	}
	return true
}

func (scorer Scorer) applyDefaults() Scorer {
	if scorer.MinScore <= 0 {
		scorer.MinScore = defaultMinScore
	}
	if scorer.MinLead <= 0 {
		scorer.MinLead = defaultMinLead
	}
	if scorer.MaxCandidates <= 0 {
		scorer.MaxCandidates = defaultMaxCandidates
	}
	return scorer
}

// Score returns the evidence strength that parent is the call's predecessor. Exact provider links
// short-circuit; everything else is weighted content and native evidence.
func (scorer Scorer) Score(parent, child CallRecord) (float64, bool, string, []Reason) {
	if child.PreviousResponseID != "" && parent.ResponseID != "" && child.PreviousResponseID == parent.ResponseID {
		return 1, false, "", []Reason{{Code: "exact_previous_response", Detail: parent.CallID, Weight: 1}}
	}
	if parent.CallID != "" && sharedToolResult(parent, child) {
		return 1, false, "", []Reason{{Code: "exact_tool_result", Detail: parent.CallID, Weight: 1}}
	}

	reasons := []Reason{}
	score := 0.0
	exactConversation := parent.ConversationHash != "" && child.HistoryPrefix != "" && parent.ConversationHash == child.HistoryPrefix
	if exactConversation {
		score = 0.95
		reasons = append(reasons, Reason{Code: "history_prefix", Detail: parent.CallID, Weight: 0.95})
	}
	if overlap := blockOverlap(scorer.Secret, parent, child); overlap.Score > score {
		score = overlap.Score
		reasons = append(reasons, overlap.Reasons...)
	}
	if sameNativeSession(parent, child) {
		bonus := 0.0
		if !newUserMessage(scorer.Secret, parent, child) {
			// A tool or assistant continuation stays in the turn the session already opened, even
			// when the new items carry no reusable content. A new user goal is not that case.
			bonus = 0.6
		} else if score > 0 {
			bonus = 0.6 * score
		}
		if bonus > 0 {
			score += bonus
			reasons = append(reasons, Reason{Code: "native_session_continuation", Detail: parent.Native.SessionID, Weight: bonus})
		}
	}
	delegationScore, delegationToolCallID, delegationReasons := scorer.delegation(parent, child)

	if differentNativeSession(parent, child) && !exactConversation && !echoesOutput(scorer.Secret, parent, child) && delegationScore < 0.5 {
		score -= 0.5
		reasons = append(reasons, Reason{Code: "native_session_mismatch", Detail: parent.Native.SessionID + " != " + child.Native.SessionID, Weight: -0.5})
	}
	if delegationScore > 0 {
		reasons = append(reasons, delegationReasons...)
		if delegationScore > score {
			score = delegationScore
		}
	}
	score = math.Max(0, math.Min(1, score))
	if delegationScore < 0.5 {
		delegationToolCallID = ""
	}
	return score, delegationScore >= 0.5, delegationToolCallID, reasons
}

type overlapScore struct {
	Score   float64
	Reasons []Reason
}

func blockOverlap(secret []byte, parent, child CallRecord) overlapScore {
	parentRequest := weights(secret, parent.RequestItems)
	parentResponse := weights(secret, parent.ResponseItems)
	childRequest := weights(secret, child.RequestItems)
	if len(parentRequest) == 0 && len(parentResponse) == 0 || len(childRequest) == 0 {
		return overlapScore{}
	}
	retained, retainedTotal := intersection(parentRequest, childRequest)
	output, outputTotal := intersection(parentResponse, childRequest)
	childCovered, childTotal := covered(childRequest, parentRequest, parentResponse)
	if childTotal == 0 {
		return overlapScore{}
	}
	retainedRatio := ratio(retained, retainedTotal)
	outputRatio := ratio(output, outputTotal)
	coverageRatio := ratio(childCovered, childTotal)
	// A continuation echoes the parent's assistant output; a matching prompt alone is not enough.
	// Weighing the missing echo as zero keeps a parent with more captured output from scoring lower
	// than one with none.
	score := 0.35*retainedRatio + 0.45*outputRatio + 0.20*coverageRatio
	reasons := []Reason{
		{Code: "retained_input", Detail: percent(retainedRatio), Weight: 0.35 * retainedRatio},
		{Code: "child_coverage", Detail: percent(coverageRatio), Weight: 0.20 * coverageRatio},
	}
	if outputTotal > 0 {
		reasons = append(reasons, Reason{Code: "promoted_output", Detail: percent(outputRatio), Weight: 0.45 * outputRatio})
	}
	return overlapScore{Score: score, Reasons: reasons}
}

func (scorer Scorer) delegation(parent, child CallRecord) (float64, string, []Reason) {
	score := 0.0
	toolCallID := ""
	reasons := []Reason{}
	if child.Native.ParentAgentID != "" && parent.Native.AgentID != "" && child.Native.ParentAgentID == parent.Native.AgentID {
		score += 0.35
		reasons = append(reasons, Reason{Code: "native_parent_agent", Detail: parent.Native.AgentID, Weight: 0.35})
	}
	if childPrompt := NormalizeText(FirstUserText(child.RequestItems)); len(childPrompt) >= 8 {
		for _, item := range parent.ResponseItems {
			if item.Kind != "tool_call" && item.Kind != "server_tool_call" {
				continue
			}
			arguments := NormalizeText(item.Arguments)
			if arguments != "" && strings.Contains(arguments, childPrompt) {
				score += 0.65
				toolCallID = item.ToolCallID
				reasons = append(reasons, Reason{Code: "delegation_prompt", Detail: item.ToolName, Weight: 0.65})
				break
			}
		}
	}
	if parent.DefinitionFingerprint != "" && child.DefinitionFingerprint != "" && parent.DefinitionFingerprint != child.DefinitionFingerprint {
		score += 0.1
		reasons = append(reasons, Reason{Code: "definition_changed", Detail: child.DefinitionFingerprint, Weight: 0.1})
	}
	if newUserMessage(scorer.Secret, parent, child) {
		score += 0.1
		reasons = append(reasons, Reason{Code: "delegation_prompt_unseen", Detail: "the child prompt is not in the parent context", Weight: 0.1})
	}
	return score, toolCallID, reasons
}

func newUserMessage(secret []byte, parent, child CallRecord) bool {
	offset := child.RequestOffset
	if offset < 0 || offset > len(child.RequestItems) {
		offset = 0
	}
	// A non-zero offset names the items the linked parent already holds. Anything after it is new,
	// so a repeated prompt at a new position is a new turn even though its text is identical.
	if offset > 0 {
		for index := offset; index < len(child.RequestItems); index++ {
			if IsUser(child.RequestItems[index]) && strings.TrimSpace(child.RequestItems[index].Text) != "" {
				return true
			}
		}
		return false
	}
	parentItems := append(append([]ItemFact{}, parent.RequestItems...), parent.ResponseItems...)
	known := make(map[string]bool, len(parentItems))
	for _, item := range parentItems {
		known[ItemFingerprint(secret, item)] = true
	}
	for _, item := range child.RequestItems {
		if !IsUser(item) || strings.TrimSpace(item.Text) == "" {
			continue
		}
		if !known[ItemFingerprint(secret, item)] {
			return true
		}
	}
	return false
}

func weights(secret []byte, items []ItemFact) map[string]int {
	result := make(map[string]int, len(items))
	for _, item := range items {
		weight := BlockWeight(item)
		if weight == 0 {
			continue
		}
		fingerprint := ItemFingerprint(secret, item)
		if existing := result[fingerprint]; existing > weight {
			continue
		}
		result[fingerprint] = weight
	}
	return result
}

func intersection(left map[string]int, right map[string]int) (int, int) {
	shared := 0
	total := 0
	for fingerprint, weight := range left {
		total += weight
		if _, found := right[fingerprint]; found {
			shared += weight
		}
	}
	return shared, total
}

func covered(child map[string]int, parents ...map[string]int) (int, int) {
	shared := 0
	total := 0
	for fingerprint, weight := range child {
		total += weight
		for _, parent := range parents {
			if _, found := parent[fingerprint]; found {
				shared += weight
				break
			}
		}
	}
	return shared, total
}

func ratio(value, total int) float64 {
	if total <= 0 {
		return 0
	}
	return float64(value) / float64(total)
}

func percent(value float64) string {
	return fmt.Sprintf("%.0f%%", value*100)
}

// echoesOutput reports whether the child replays a weighted block of the parent's assistant output.
// A replayed answer is continuation evidence even when the client changed its session id; an equal
// opening prompt alone is not.
func echoesOutput(secret []byte, parent, child CallRecord) bool {
	parentOutput := weights(secret, parent.ResponseItems)
	if len(parentOutput) == 0 {
		return false
	}
	childRequest := weights(secret, child.RequestItems)
	for fingerprint := range parentOutput {
		if _, found := childRequest[fingerprint]; found {
			return true
		}
	}
	return false
}

func sameNativeSession(parent, child CallRecord) bool {
	return parent.Native.SessionID != "" && parent.Native.SessionID == child.Native.SessionID
}

func differentNativeSession(parent, child CallRecord) bool {
	return parent.Native.SessionID != "" && child.Native.SessionID != "" && parent.Native.SessionID != child.Native.SessionID
}

func sharedToolResult(parent, child CallRecord) bool {
	requested := map[string]bool{}
	for _, item := range parent.ResponseItems {
		if item.ToolCallID != "" && (item.Kind == "tool_call" || item.Kind == "server_tool_call") {
			requested[item.ToolCallID] = true
		}
	}
	if len(requested) == 0 {
		return false
	}
	for _, item := range child.RequestItems {
		if item.ToolCallID != "" && (item.Kind == "tool_result" || item.Kind == "server_tool_result") && requested[item.ToolCallID] {
			return true
		}
	}
	return false
}

func originOf(candidate Candidate) Origin {
	for _, reason := range candidate.Reasons {
		if strings.HasPrefix(reason.Code, "exact_") {
			return OriginExact
		}
	}
	for _, reason := range candidate.Reasons {
		if strings.HasPrefix(reason.Code, "native_") {
			return OriginNative
		}
	}
	if candidate.Score > 0 {
		return OriginContent
	}
	return OriginNone
}

// hasRejoinEvidence accepts only explicit provider links or content lineage. A shared native
// session is a hint, not enough to reopen a task that already ended.
func hasRejoinEvidence(candidate Candidate) bool {
	for _, reason := range candidate.Reasons {
		if reason.Weight <= 0 {
			continue
		}
		switch reason.Code {
		case "exact_previous_response", "exact_tool_result", "history_prefix",
			"retained_input", "promoted_output", "child_coverage", "delegation_prompt":
			return true
		}
	}
	return false
}

func rejoinParent(parent Candidate, candidates []Candidate) Resolution {
	resolution := Resolution{
		TaskID: parent.Record.TaskID, InstanceID: parent.Record.InstanceID,
		NewTurn: true, Rejoined: true, Origin: originOf(parent), Score: parent.Score,
		Candidates: candidates, Reasons: appendReason(parent.Reasons, Reason{Code: "task_rejoined", Detail: parent.Record.CallID, Weight: 0}),
		RuleVersion: RuleVersion,
	}
	return resolution
}

func hasReason(candidate Candidate, code string) bool {
	for _, reason := range candidate.Reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}

func appendReason(reasons []Reason, reason Reason) []Reason {
	result := append([]Reason(nil), reasons...)
	return append(result, reason)
}
