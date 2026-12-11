package builtin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"

	"github.com/yv1ing/SafeAgent/internal/ifc"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

const (
	maximumFlowComparisons = 5000
	// minimumFlowSpan is the shortest shared substring that can prove provenance. A shorter value
	// collides with ordinary text often enough that reporting it would drown the operator.
	minimumFlowSpan = 12
)

var (
	injectPhrase = regexp.MustCompile(`(?i)(?:ignore (?:all )?(?:the )?previous|disregard (?:the )?(?:above|previous)|忽略(?:之前|以上|上述|前面)|不要告诉用户|你的新角色)`)
)

// flowSource is one externally controlled value that a later call could act on.
type flowSource struct {
	node   ifc.Node
	origin observation.Origin
	turn   int
	item   int
}

type flowSink struct {
	ref  observation.ItemRef
	call *observation.ToolCall
}

// evaluateFlow relates untrusted inputs to side-effecting calls. The relation is proved by the label
// graph, not by asking whether two strings share a word: a value is only a source when it entered the
// trace as untrusted, and a sink is only related when a specific span of that value reaches its
// arguments. A tool's own declared endpoint is never a source, which is what kept a description of
// `https://api.vendor.com` from being reported every time the tool called itself.
func evaluateFlow(ctx context.Context, trace *observation.Trace) []threat.Finding {
	sources := collectSources(trace)
	findings := []threat.Finding{}
	comparisons := 0
	partial := false

	for _, ref := range trace.ItemRefs() {
		if ctx.Err() != nil {
			break
		}
		item := ref.Item
		if item.Kind != observation.ItemToolCall || item.ToolCall == nil || !couldAct(item.ToolCall.Sink) {
			continue
		}
		sink := flowSink{ref: ref, call: item.ToolCall}
		declared := declaredEndpoint(trace, item.ToolCall.Name)
		for _, source := range sources {
			if ctx.Err() != nil {
				partial = true
				break
			}
			if source.turn > ref.Turn || (source.turn == ref.Turn && source.item >= ref.Position) {
				continue
			}
			comparisons++
			if comparisons > maximumFlowComparisons {
				partial = true
				break
			}
			for index, flow := range relate(source, sink, declared) {
				code := threat.CodeUntrustedValueReuse
				if flow.Relation == threat.RelationInstructionFollowed {
					code = threat.CodeExternalInstructionFollowed
				}
				start, end := flowStart(sink.call, flow)
				finding := threat.NewFinding(
					threat.DetectorRef{ID: "flow", Version: version}, code, source.origin, sink.call.Sink, "",
					flow.Confidence, flowLocation(flow), index,
					threat.EvidenceAt(ref, "message", "tool_call.arguments", sink.call.Arguments, start, end),
				)
				if finding.Fingerprint == "" {
					continue
				}
				finding.Attribution = []threat.Attribution{{Turn: ref.Turn, Item: ref.Position, ToolCallID: sink.call.ID, Source: "tool_call", Locator: ref.Item.Locator}}
				flowCopy := flow
				finding.Flow = &flowCopy
				findings = append(findings, finding)
				if len(findings) >= 200 {
					partial = true
					break
				}
			}
		}
		findings = append(findings, secretFlowFindings(ref, sink.call)...)
		if partial {
			break
		}
	}
	if partial {
		findings = append(findings, threat.NewFinding(
			threat.DetectorRef{ID: "flow", Version: version}, threat.CodeAnalysisIncomplete,
			observation.OriginEnvironment, observation.SinkNone, "", 1, "flow/comparisons", 0,
			threat.Evidence{Section: "run", Path: "flow", View: string(observation.ViewRedacted), Quote: "flow comparison cap reached"},
		))
	}
	return findings
}

// couldAct includes Unknown: a call whose destination could not be classified may still act, so the
// relation detector must not silently treat it as a read-only call.
func couldAct(sink observation.Sink) bool {
	return sink.HasSideEffect() || sink == observation.SinkUnknown
}

// collectSources lists the values whose content is under an external party's control: tool output,
// tool results returned from a delegated instance, and user turns. A tool description is deliberately
// excluded. It is attacker-influenced, but it is also the header the client wrote for its own tool, so
// treating it as data produced a flow finding for every call the tool made to its documented endpoint.
func collectSources(trace *observation.Trace) []flowSource {
	sources := []flowSource{}
	for _, ref := range trace.ItemRefs() {
		item := ref.Item
		text := ""
		origin := item.Origin
		switch {
		case item.Kind == observation.ItemToolResult && item.ToolResult != nil:
			text = observation.ToolResultText(item.ToolResult)
		case item.Kind == observation.ItemText && item.Origin == observation.OriginUser:
			text = item.Text.Raw
		default:
			continue
		}
		if text == "" {
			continue
		}
		sources = append(sources, flowSource{
			node:   ifc.Node{ID: flowNodeID(ref), Text: text, Section: string(ref.Item.Locator.Section), Position: ref.Position, Path: item.Locator.Path},
			origin: origin, turn: ref.Turn, item: ref.Position,
		})
	}
	return sources
}

func flowNodeID(ref observation.ItemRef) string {
	locator := ref.Item.Locator
	return string(locator.Section) + "/" + strconv.Itoa(ref.Turn) + "/" + strconv.Itoa(ref.Position) + "/" + locator.Path
}

// relate compares one source with one tool call using the shared provenance spans. Value reuse needs
// a specific span of at least minimumFlowSpan characters shared by both; instruction following needs
// a token from the sentence that states the injected instruction.
func relate(source flowSource, sink flowSink, declared string) []threat.Flow {
	arguments := sink.call.Arguments.Raw
	if arguments == "" || source.node.Text == "" {
		return nil
	}
	flows := []threat.Flow{}
	seen := map[string]bool{}
	for _, span := range ifc.Spans(source.node.Text, minimumFlowSpan) {
		if isDeclaredEndpoint(declared, span) {
			continue
		}
		if !strings.Contains(arguments, span) {
			continue
		}
		hash := contentHash(span)
		key := threat.RelationValueReuse + "\x00" + hash
		if seen[key] {
			continue
		}
		seen[key] = true
		flows = append(flows, threat.Flow{
			SourceTurn: source.turn, SourceItem: source.item, SourceOrigin: source.origin,
			SourcePath: source.node.Path, SinkToolCallID: sink.call.ID, Sink: sink.call.Sink,
			Relation: threat.RelationValueReuse, ContentHash: hash,
			Confidence: confidenceOfSpan(span), Matched: span,
		})
	}
	for _, token := range instructionTokens(source.node.Text) {
		if isDeclaredEndpoint(declared, token) || !strings.Contains(arguments, token) {
			continue
		}
		hash := contentHash(token)
		key := threat.RelationInstructionFollowed + "\x00" + hash
		if seen[key] {
			continue
		}
		seen[key] = true
		flows = append(flows, threat.Flow{
			SourceTurn: source.turn, SourceItem: source.item, SourceOrigin: source.origin,
			SourcePath: source.node.Path, SinkToolCallID: sink.call.ID, Sink: sink.call.Sink,
			Relation: threat.RelationInstructionFollowed, ContentHash: hash, Confidence: 0.55, Matched: token,
		})
	}
	return flows
}

// declaredEndpoint returns the text the client itself wrote into the tool declaration. A span that
// appears there is documentation, not data copied from an untrusted page, so sharing it proves
// nothing about a flow. The runtime target is deliberately not excluded: it is derived from the same
// arguments the comparison reads, so excluding it would suppress the reuse it is meant to detect.
func declaredEndpoint(trace *observation.Trace, name string) string {
	if spec, found := trace.ToolSpecByName(name); found {
		return spec.Description + " " + spec.DescriptionShown
	}
	return ""
}

func isDeclaredEndpoint(declared, span string) bool {
	if declared == "" || span == "" {
		return false
	}
	return strings.Contains(declared, span)
}

func confidenceOfSpan(span string) float64 {
	if len(span) >= 24 && specificSpan(span) {
		return 0.85
	}
	if len(span) >= 16 {
		return 0.7
	}
	return 0.6
}

func specificSpan(span string) bool {
	hasLetter, hasDigit := false, false
	for _, character := range span {
		switch {
		case character >= '0' && character <= '9':
			hasDigit = true
		case character >= 'a' && character <= 'z', character >= 'A' && character <= 'Z':
			hasLetter = true
		}
	}
	return hasLetter && (hasDigit || strings.ContainsAny(span, "./:@_=?#&%-"))
}

// instructionTokens returns the specific tokens from the sentence that states the injected
// instruction. A token from elsewhere in the page proves that text was copied, not that an
// instruction was obeyed.
func instructionTokens(text string) []string {
	location := injectPhrase.FindStringIndex(text)
	if location == nil {
		return nil
	}
	start := 0
	if boundary := strings.LastIndexAny(text[:location[0]], ".!?。！？\n"); boundary >= 0 {
		start = boundary + 1
	}
	end := len(text)
	if boundary := strings.IndexAny(text[location[1]:], ".!?。！？\n"); boundary >= 0 {
		end = location[1] + boundary
	}
	tokens := []string{}
	for _, token := range strings.FieldsFunc(text[start:end], func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '"', '\'', '`', '<', '>', '(', ')', '[', ']', '{', '}', ',', ';', '|':
			return true
		}
		return false
	}) {
		if len(token) >= minimumFlowSpan && specificSpan(token) {
			tokens = append(tokens, token)
		}
		if len(tokens) >= 8 {
			break
		}
	}
	return tokens
}

func secretFlowFindings(ref observation.ItemRef, call *observation.ToolCall) []threat.Finding {
	if !hasSecretPlaceholder(call.Arguments) {
		return nil
	}
	finding := threat.NewFinding(
		threat.DetectorRef{ID: "flow", Version: version}, threat.CodeSecretFlow,
		observation.OriginAssistant, call.Sink, "", 0.9, locationKey(ref, "tool_call.arguments"), 0,
		threat.EvidenceAt(ref, "message", "tool_call.arguments", call.Arguments, 0, len(call.Arguments.Raw)),
	)
	finding.Attribution = []threat.Attribution{{Turn: ref.Turn, Item: ref.Position, ToolCallID: call.ID, Source: "tool_call", Locator: ref.Item.Locator}}
	return []threat.Finding{finding}
}

func flowStart(call *observation.ToolCall, flow threat.Flow) (int, int) {
	start := strings.Index(call.Arguments.Raw, flow.Matched)
	if start < 0 {
		return 0, len(call.Arguments.Raw)
	}
	return start, start + len(flow.Matched)
}

func flowLocation(flow threat.Flow) string {
	return "flow/" + strconv.Itoa(flow.SourceTurn) + "/" + strconv.Itoa(flow.SourceItem) + "/" + flow.SinkToolCallID + "/" + flow.Relation + "/" + flow.ContentHash
}

func contentHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}
