package pipeline

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ifc"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func (recorder *Recorder) recordContent(eventID, role string, content []byte, mediaType, integrity, confidentiality string) string {
	return recorder.recordLabelled(eventID, role, content, mediaType,
		contentLabel(role, recorder.call.ID, recorder.instanceID, integrity, confidentiality))
}

// recordLabelled stores one content reference with its full information-flow label. Provenance records
// where the value came from and taint records what it must never become: both travel with the
// reference so a later gate reads the same label the ingress wrote.
func (recorder *Recorder) recordLabelled(eventID, role string, content []byte, mediaType string, label ifc.Label) string {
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
	provenance, _ := json.Marshal(label.Provenance)
	taint, _ := json.Marshal(label.Taint)
	recorder.refs[id] = ledger.ContentRef{
		ID: id, ProjectID: recorder.call.ProjectID, ObjectHash: hash,
		TaskID: recorder.taskID, InstanceID: recorder.instanceID, EventID: eventID, Role: role,
		MediaType: mediaType, Size: int64(len(content)),
		Integrity: string(label.Integrity), Confidentiality: string(label.Confidentiality),
		Provenance: provenance, Taint: taint,
		Assurance: "observed", RetentionClass: "task", CreatedAt: now,
	}
	recorder.labels[id] = label
	return id
}

// LabelFor builds the label of one observed item. A tool result is data, not instructions, whatever it
// says; a user turn carries identity; the assistant's own text inherits the private label of the
// conversation. Provenance names the event and instance, which is what a graph reader needs to prove a
// value reached a sink.
func (recorder *Recorder) LabelFor(item model.Item, origin string) ifc.Label {
	integrity, confidentiality := labelsForItem(item)
	return contentLabel(origin, recorder.call.ID, recorder.instanceID, integrity, confidentiality)
}

func contentLabel(origin, callID, instanceID, integrity, confidentiality string) ifc.Label {
	label := ifc.Label{
		Integrity: ifc.Integrity(integrity), Confidentiality: ifc.Confidentiality(confidentiality),
		Provenance: ifc.Provenance{Origin: origin, CallID: callID, InstanceID: instanceID},
	}
	if label.Integrity == ifc.Untrusted {
		label.Taint = []ifc.Taint{ifc.TaintInstruction}
	}
	if label.Confidentiality != ifc.Public {
		label.Taint = ifc.MergeTaints(label.Taint, []ifc.Taint{ifc.TaintPersonal})
	}
	return label
}

func taintStrings(taint []ifc.Taint) []string {
	if len(taint) == 0 {
		return nil
	}
	result := make([]string, 0, len(taint))
	for _, value := range taint {
		result = append(result, string(value))
	}
	return result
}

func strongestTaints(labels []ledger.LabelRef) []string {
	var merged []ifc.Taint
	for _, label := range labels {
		for _, value := range label.Taint {
			merged = ifc.MergeTaints(merged, []ifc.Taint{ifc.Taint(value)})
		}
	}
	return taintStrings(merged)
}

func (recorder *Recorder) ContentRef(eventID, role string, content []byte, mediaType, integrity, confidentiality string) string {
	return recorder.recordContent(eventID, role, content, mediaType, integrity, confidentiality)
}

// OpaqueRef records content the gateway cannot extract as text, such as an image or a provider-native
// object. It has no object bytes but still carries the boundary, origin and labels.
func (recorder *Recorder) OpaqueRef(eventID, role, mediaType string, label ifc.Label) string {
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	id := ledger.NewID("cnt")
	now := time.Now().UTC()
	provenance, _ := json.Marshal(label.Provenance)
	taint, _ := json.Marshal(label.Taint)
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.refs[id] = ledger.ContentRef{
		ID: id, ProjectID: recorder.call.ProjectID, TaskID: recorder.taskID,
		InstanceID: recorder.instanceID, EventID: eventID, Role: role, MediaType: mediaType,
		Integrity: string(label.Integrity), Confidentiality: string(label.Confidentiality),
		Provenance: provenance, Taint: taint,
		Assurance: "opaque", RetentionClass: "task", CreatedAt: now,
	}
	recorder.labels[id] = label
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
	return ifc.IntegrityRank(ifc.Integrity(value))
}

func confidentialityRank(value string) int {
	return ifc.ConfidentialityRank(ifc.Confidentiality(value))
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

func contentIDs(refs []ledger.Ref) []string {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.Content)
	}
	return ids
}

// Label returns the label for this occurrence. Equal bytes can have different sources.
func (recorder *Recorder) Label(segment string) (ifc.Label, bool) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	label, found := recorder.labels[segment]
	return label, found
}
