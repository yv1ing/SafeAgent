package pipeline

import (
	"sort"
	"strings"
	"time"

	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

func (recorder *Recorder) segment(eventID string, content []byte, mediaType, integrity, confidentiality string) string {
	if len(content) == 0 {
		return ""
	}
	id := trajectory.ContentHash(content)
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if existing, found := recorder.segments[id]; found {
		if integrityRank(integrity) > integrityRank(existing.Integrity) {
			existing.Integrity = integrity
		}
		if confidentialityRank(confidentiality) > confidentialityRank(existing.Confidentiality) {
			existing.Confidentiality = confidentiality
		}
		recorder.segments[id] = existing
		return id
	}
	recorder.segments[id] = trajectory.Segment{
		ID: id, TrajectoryID: recorder.trajectoryID, MediaType: mediaType, BytesRef: id, Size: int64(len(content)),
		Integrity: integrity, Confidentiality: confidentiality, SourceEvent: eventID, CreatedAt: time.Now().UTC(),
	}
	recorder.blobs[id] = trajectory.Blob{Hash: id, Bytes: content, MediaType: mediaType, CreatedAt: time.Now().UTC()}
	return id
}

func (recorder *Recorder) Segment(eventID string, content []byte, mediaType, integrity, confidentiality string) string {
	return recorder.segment(eventID, content, mediaType, integrity, confidentiality)
}

func (recorder *Recorder) toolAction(toolCallID string) string {
	return "act_tool_" + recorder.call.ID + "_" + toolCallID
}

func captureFor(boundary trajectory.Boundary) trajectory.Capture {
	return trajectory.Capture{Recorder: "gateway", Placement: "gateway", Attested: false, Coverage: []trajectory.Boundary{boundary}}
}

func boundaryForGate(gate string) trajectory.Boundary {
	switch gate {
	case "ingress":
		return trajectory.BoundaryIngress
	case "release":
		return trajectory.BoundaryAction
	case "recovery":
		return trajectory.BoundaryRecovery
	default:
		return trajectory.BoundaryAction
	}
}

func labelsForItem(item model.Item) (string, string) {
	switch item.Kind {
	case model.ItemToolResult:
		return trajectory.IntegrityUntrusted, trajectory.ConfidentialityPrivate
	case model.ItemToolCall:
		return trajectory.IntegrityTrusted, trajectory.ConfidentialityPublic
	}
	switch item.Role {
	case model.RoleSystem, model.RoleDeveloper:
		return trajectory.IntegrityTrusted, trajectory.ConfidentialityPrivate
	case model.RoleUser:
		return trajectory.IntegrityTrusted, trajectory.ConfidentialityUserIdentity
	case model.RoleAssistant:
		return trajectory.IntegrityTrusted, trajectory.ConfidentialityPrivate
	}
	return trajectory.IntegrityUnknown, trajectory.ConfidentialityPrivate
}

func strongestLabels(labels []trajectory.LabelRef, integrity, confidentiality string) (string, string) {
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
	case trajectory.IntegrityUntrusted:
		return 3
	case trajectory.IntegrityUnknown:
		return 2
	case trajectory.IntegrityTrusted:
		return 1
	}
	return 0
}

func confidentialityRank(value string) int {
	switch value {
	case trajectory.ConfidentialityUserIdentity:
		return 3
	case trajectory.ConfidentialityPrivate:
		return 2
	case trajectory.ConfidentialityPublic:
		return 1
	}
	return 0
}

func trajectoryLosses(losses []model.Loss) []trajectory.Loss {
	converted := make([]trajectory.Loss, 0, len(losses))
	for _, loss := range losses {
		converted = append(converted, trajectory.Loss{
			Path: loss.Path, Code: string(loss.Code), Class: string(loss.Class), Detail: loss.Detail,
			From: string(loss.From), To: string(loss.To), ItemKey: loss.ItemKey,
		})
	}
	return converted
}

func trajectoryRepairs(repairs []model.Repair) []trajectory.Repair {
	converted := make([]trajectory.Repair, 0, len(repairs))
	for _, repair := range repairs {
		converted = append(converted, trajectory.Repair{Kind: repair.Kind, Path: repair.Path, Detail: repair.Detail, ItemKey: repair.ItemKey})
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

func containsSegment(values []string, value string) bool {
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

func segmentIDs(refs []trajectory.Ref) []string {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.Segment)
	}
	return ids
}
