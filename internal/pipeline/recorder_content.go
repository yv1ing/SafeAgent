package pipeline

import (
	"sort"
	"strings"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func (recorder *Recorder) recordContent(eventID, role string, content []byte, mediaType, integrity, confidentiality string) string {
	if len(content) == 0 {
		return ""
	}
	hash := ledger.ContentHash(content)
	id := ledger.NewID("cnt")
	now := time.Now().UTC()
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if _, found := recorder.objects[hash]; !found {
		recorder.objects[hash] = ledger.ContentObject{
			ProjectID: recorder.call.ProjectID, Hash: hash, Bytes: content,
			MediaType: mediaType, Size: int64(len(content)), CreatedAt: now,
		}
	}
	recorder.refs[id] = ledger.ContentRef{
		ID: id, ProjectID: recorder.call.ProjectID, ObjectHash: hash,
		TaskID: recorder.taskID, InstanceID: recorder.instanceID, EventID: eventID, Role: role,
		MediaType: mediaType, Size: int64(len(content)),
		Integrity: integrity, Confidentiality: confidentiality,
		Assurance: "observed", RetentionClass: "task", CreatedAt: now,
	}
	return id
}

func (recorder *Recorder) ContentRef(eventID, role string, content []byte, mediaType, integrity, confidentiality string) string {
	return recorder.recordContent(eventID, role, content, mediaType, integrity, confidentiality)
}

// OpaqueRef records content the gateway cannot extract as text, such as an image or a provider-native
// object. It has no object bytes but still carries the boundary, origin and labels.
func (recorder *Recorder) OpaqueRef(eventID, role, mediaType, integrity, confidentiality string) string {
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	id := ledger.NewID("cnt")
	now := time.Now().UTC()
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.refs[id] = ledger.ContentRef{
		ID: id, ProjectID: recorder.call.ProjectID, TaskID: recorder.taskID,
		InstanceID: recorder.instanceID, EventID: eventID, Role: role, MediaType: mediaType,
		Integrity: integrity, Confidentiality: confidentiality,
		Assurance: "opaque", RetentionClass: "task", CreatedAt: now,
	}
	return id
}

func (recorder *Recorder) toolAction(toolCallID string) string {
	return "act_tool_" + recorder.call.ID + "_" + toolCallID
}

func captureFor(boundary ledger.Boundary) ledger.Capture {
	return ledger.Capture{Recorder: "gateway", Placement: "gateway", Coverage: []ledger.Boundary{boundary}}
}

func boundaryForGate(gate string) ledger.Boundary {
	switch gate {
	case "ingress":
		return ledger.BoundaryIngress
	case "release":
		return ledger.BoundaryAction
	case "recovery":
		return ledger.BoundaryRecovery
	case "lineage":
		return ledger.BoundaryLineage
	case "lifecycle":
		return ledger.BoundaryLifecycle
	default:
		return ledger.BoundaryAction
	}
}

func labelsForItem(item model.Item) (string, string) {
	switch item.Kind {
	case model.ItemToolResult, model.ItemServerToolResult:
		return ledger.IntegrityUntrusted, ledger.ConfidentialityPrivate
	case model.ItemToolCall, model.ItemServerToolCall:
		return ledger.IntegrityTrusted, ledger.ConfidentialityPublic
	}
	switch item.Role {
	case model.RoleSystem, model.RoleDeveloper:
		return ledger.IntegrityTrusted, ledger.ConfidentialityPrivate
	case model.RoleUser:
		return ledger.IntegrityTrusted, ledger.ConfidentialityUserIdentity
	case model.RoleAssistant:
		return ledger.IntegrityTrusted, ledger.ConfidentialityPrivate
	}
	return ledger.IntegrityUnknown, ledger.ConfidentialityPrivate
}

func strongestLabels(labels []ledger.LabelRef, integrity, confidentiality string) (string, string) {
	for _, label := range labels {
		if integrityRank(label.Integrity) > integrityRank(integrity) {
			integrity = label.Integrity
		}
		if confidentialityRank(label.Confidentiality) > confidentialityRank(confidentiality) {
			confidentiality = label.Confidentiality
		}
	}
	return integrity, confidentiality
}

func integrityRank(value string) int {
	switch value {
	case ledger.IntegrityUntrusted:
		return 3
	case ledger.IntegrityUnknown:
		return 2
	case ledger.IntegrityTrusted:
		return 1
	}
	return 0
}

func confidentialityRank(value string) int {
	switch value {
	case ledger.ConfidentialityUserIdentity:
		return 3
	case ledger.ConfidentialityPrivate:
		return 2
	case ledger.ConfidentialityPublic:
		return 1
	}
	return 0
}

func ledgerLosses(losses []model.Loss) []ledger.Loss {
	converted := make([]ledger.Loss, 0, len(losses))
	for _, loss := range losses {
		converted = append(converted, ledger.Loss{
			Path: loss.Path, Code: string(loss.Code), Class: string(loss.Class), Detail: loss.Detail,
			From: string(loss.From), To: string(loss.To), ItemKey: loss.ItemKey,
		})
	}
	return converted
}

func ledgerRepairs(repairs []model.Repair) []ledger.Repair {
	converted := make([]ledger.Repair, 0, len(repairs))
	for _, repair := range repairs {
		converted = append(converted, ledger.Repair{Kind: repair.Kind, Path: repair.Path, Detail: repair.Detail, ItemKey: repair.ItemKey})
	}
	return converted
}

// usedSegments matches the observed content that appears in the tool arguments or target. It is the
// lineage a gate may act on: a system prompt or an unrelated later message is not used just because
// it is in the request.
func (recorder *Recorder) usedSegments(arguments, target string) []string {
	used := []string{}
	for id, text := range recorder.observedText {
		if len(text) < 8 {
			continue
		}
		if strings.Contains(arguments, text) || strings.Contains(target, text) {
			used = append(used, id)
		}
	}
	sort.Strings(used)
	return used
}

func containsContent(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func (recorder *Recorder) markToolResult(segment string) {
	for _, existing := range recorder.toolResults {
		if existing == segment {
			return
		}
	}
	recorder.toolResults = append(recorder.toolResults, segment)
}

func (recorder *Recorder) markObserved(segment string) {
	for _, existing := range recorder.observed {
		if existing == segment {
			return
		}
	}
	recorder.observed = append(recorder.observed, segment)
}

func contentIDs(refs []ledger.Ref) []string {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.Content)
	}
	return ids
}
