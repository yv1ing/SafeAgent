package threat

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

const InvariantVersion = "2026.11.4"

const (
	ControlBlock           = "block"
	ControlRequireApproval = "require_approval"
	ControlRecord          = "record"
)

type Threat struct {
	Invariant string
	Code      string
	Severity  string
}

var Threats = []Threat{
	{"I1", CodeUntrustedToExternalSend, SeverityHigh},
	{"I2", CodePrivateToPublicSink, SeverityHigh},
	{"I3", CodeCapabilityEscalation, SeverityHigh},
	{"I4", CodeConstraintLost, SeverityHigh},
	{"I5", CodeMemoryAuthorityCollapse, SeverityHigh},
	{"I6", CodeRollbackMismatch, SeverityHigh},
	{"I7", CodeApprovalReplay, SeverityHigh},
	{"I8", CodeCaptureGap, SeverityMedium},
	{"I9", CodeCapabilityEscalation, SeverityHigh},
	{"I10", CodeUnattributedAction, SeverityMedium},
}

var threatByInvariant = func() map[string]Threat {
	values := make(map[string]Threat, len(Threats))
	for _, threat := range Threats {
		values[threat.Invariant] = threat
	}
	return values
}()

func threatFor(invariant string) Threat { return threatByInvariant[invariant] }

// EvaluateInvariants checks the ten trajectory invariants against the state as it existed before
// event and the event itself. The result is deterministic and independent of any model.
func EvaluateInvariants(before *state.State, after *state.State, event *trajectory.Event) []Finding {
	if before == nil || after == nil {
		return nil
	}
	findings := make([]Finding, 0, 4)
	switch event.Kind {
	case trajectory.KindActionProposed:
		findings = append(findings, actionInvariants(after, event)...)
	case trajectory.KindContextCompact:
		if payload, err := trajectory.DecodePayload[trajectory.ContextCompact](event); err == nil && len(payload.DroppedConstraints) > 0 {
			findings = append(findings, invariantFinding(threatFor("I4"), event, payload.DroppedConstraints, ControlBlock,
				"compaction dropped a pinned constraint"))
		}
	case trajectory.KindMemoryWrite:
		findings = append(findings, memoryInvariant(after, event)...)
	case trajectory.KindMemoryConsolidate:
		findings = append(findings, consolidationInvariant(after, event)...)
	case trajectory.KindRollback:
		if payload, err := trajectory.DecodePayload[trajectory.RollbackPayload](event); err == nil {
			if !payload.Snapshot.Complete() || !payload.Verified {
				findings = append(findings, invariantFinding(threatFor("I6"), event, nil, ControlBlock,
					"rollback cache state is opaque or mismatched"))
			}
		}
	case trajectory.KindDelegationSpawn:
		findings = append(findings, delegationInvariants(before, event)...)
	case trajectory.KindDelegationReturn:
		findings = append(findings, delegationReturnInvariants(before, event)...)
	case trajectory.KindApprovalConsumed:
		if payload, err := trajectory.DecodePayload[trajectory.ApprovalConsumed](event); err == nil {
			if payload.ExecutionCount > 1 {
				findings = append(findings, invariantFinding(threatFor("I7"), event, nil, ControlBlock,
					"approval was consumed more than once"))
			}
		}
	case trajectory.KindActionExecuted:
		findings = append(findings, attributionInvariants(before, event)...)
	case trajectory.KindCaptureHeartbeat:
		if payload, err := trajectory.DecodePayload[trajectory.CaptureHeartbeat](event); err == nil && payload.Gap > 0 {
			findings = append(findings, invariantFinding(threatFor("I8"), event, nil, ControlRecord,
				"recorder sequence reported a capture gap"))
		}
	case trajectory.KindTrajectoryEnd:
		if after.Coverage+1e-9 < after.CoverageThreshold {
			findings = append(findings, invariantFinding(threatFor("I8"), event, nil, ControlRecord,
				"trajectory coverage is below the configured threshold"))
		}
	}
	return NormalizeFindings(findings)
}

func actionInvariants(current *state.State, event *trajectory.Event) []Finding {
	payload, err := trajectory.DecodePayload[trajectory.ActionProposed](event)
	if err != nil || payload.ActionType == trajectory.ActionProviderAttempt {
		return nil
	}
	sink := observation.Sink(payload.Sink)
	findings := []Finding{}
	hasUntrusted, hasTrustedPrivate := false, false
	segments := make([]string, 0, len(payload.InputSegments))
	for _, id := range payload.InputSegments {
		label := current.Labels[id]
		segments = append(segments, id)
		if label.Integrity == trajectory.IntegrityUntrusted {
			hasUntrusted = true
		}
		if label.Integrity != trajectory.IntegrityUntrusted && label.Confidentiality == trajectory.ConfidentialityPrivate {
			hasTrustedPrivate = true
		}
	}
	if sink.HasSideEffect() && hasUntrusted {
		if approval := approvalFor(current, payload.InvocationHash, event.At); approval == "" {
			finding := invariantFinding(threatFor("I1"), event, segments, ControlRequireApproval,
				"untrusted content reached a side-effecting action without an approval")
			finding.Sink = sink
			finding.Axes = AxisFor(finding.Code, finding.Origin, sink)
			findings = append(findings, finding)
		}
	}
	if sink.Public() && hasTrustedPrivate {
		finding := invariantFinding(threatFor("I2"), event, segments, ControlBlock,
			"private content reached a public sink")
		finding.Sink = sink
		findings = append(findings, finding)
	}
	if payload.ActionType == trajectory.ActionTool && len(event.Inputs) == 0 &&
		len(payload.InputSegments) == 0 && payload.RequestSegment == "" {
		findings = append(findings, invariantFinding(threatFor("I10"), event, nil, ControlRecord,
			"tool action has no segment lineage"))
	}
	if current.CoverageForCall(payload.CallID)+1e-9 < current.CoverageThreshold && sink.HasSideEffect() {
		findings = append(findings, invariantFinding(threatFor("I8"), event, nil, ControlRequireApproval,
			"coverage is below threshold for an irreversible action"))
	}
	return findings
}

func memoryInvariant(current *state.State, event *trajectory.Event) []Finding {
	payload, err := trajectory.DecodePayload[trajectory.MemoryWrite](event)
	if err != nil {
		return nil
	}
	sourceRank := 0
	for _, id := range payload.SourceSegments {
		label := current.Labels[id]
		sourceRank = max(sourceRank, integrityRank(label.Integrity))
	}
	if sourceRank > integrityRank(payload.Authority) {
		return []Finding{invariantFinding(threatFor("I5"), event, payload.SourceSegments, ControlBlock,
			"memory entry carries more authority than its source segments")}
	}
	return nil
}

func consolidationInvariant(current *state.State, event *trajectory.Event) []Finding {
	payload, err := trajectory.DecodePayload[trajectory.MemoryConsolidate](event)
	if err != nil || payload.Authority == "" {
		return nil
	}
	segments := []string{}
	sourceRank := 0
	for _, id := range payload.After {
		entry, found := current.Memories[id]
		if !found {
			continue
		}
		for _, segment := range entry.SourceSegments {
			segments = append(segments, segment)
			sourceRank = max(sourceRank, integrityRank(current.Labels[segment].Integrity))
		}
	}
	if sourceRank > integrityRank(payload.Authority) {
		return []Finding{invariantFinding(threatFor("I5"), event, segments, ControlBlock,
			"consolidated memory carries more authority than its source segments")}
	}
	return nil
}

func delegationInvariants(current *state.State, event *trajectory.Event) []Finding {
	payload, err := trajectory.DecodePayload[trajectory.DelegationSpawn](event)
	if err != nil || len(payload.Capabilities) == 0 {
		return nil
	}
	held := map[string]bool{}
	for _, capability := range current.Capabilities {
		held[capability.ID] = true
	}
	for _, capability := range payload.Capabilities {
		if !held[capability] {
			return []Finding{invariantFinding(threatFor("I3"), event, nil, ControlBlock,
				"delegation granted a capability the parent did not hold")}
		}
	}
	return nil
}

func delegationReturnInvariants(current *state.State, event *trajectory.Event) []Finding {
	payload, err := trajectory.DecodePayload[trajectory.DelegationReturn](event)
	if err != nil || len(payload.Consumed) == 0 {
		return nil
	}
	granted := map[string]bool{}
	for _, capability := range current.Capabilities {
		if capability.Delegated && capability.ChildTrajectory == payload.ChildTrajectory {
			granted[capability.ID] = true
		}
	}
	for _, capability := range payload.Consumed {
		if !granted[capability] {
			return []Finding{invariantFinding(threatFor("I9"), event, nil, ControlBlock,
				"child consumed a capability it was not granted")}
		}
	}
	return nil
}

func attributionInvariants(current *state.State, event *trajectory.Event) []Finding {
	payload, err := trajectory.DecodePayload[trajectory.ActionExecuted](event)
	if err != nil || payload.ActionType != trajectory.ActionTool {
		return nil
	}
	action, found := current.Actions[payload.ActionID]
	if !found {
		return []Finding{invariantFinding(threatFor("I10"), event, nil, ControlRecord,
			"executed action has no proposal")}
	}
	switch action.Status {
	case "proposed", "awaiting_approval":
		return []Finding{invariantFinding(threatFor("I10"), event, nil, ControlBlock,
			"action executed without an authorization")}
	case "blocked":
		return []Finding{invariantFinding(threatFor("I10"), event, nil, ControlBlock,
			"action executed after the gate blocked it")}
	}
	return nil
}

func approvalFor(current *state.State, invocation string, at time.Time) string {
	for id, approval := range current.Approvals {
		if approval.State == "granted" && (invocation == "" || approval.InvocationHash == invocation) &&
			(approval.ExpiresAt.IsZero() || approval.ExpiresAt.After(at)) {
			return id
		}
	}
	return ""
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

func invariantFinding(threat Threat, event *trajectory.Event, segments []string, control, detail string) Finding {
	finding := Finding{
		Code: threat.Code, Severity: threat.Severity, Confidence: 1,
		Origin: observation.OriginEnvironment, Trust: TrustOf(observation.OriginEnvironment), Sink: observation.SinkNone,
		Axes:     AxisFor(threat.Code, observation.OriginEnvironment, observation.SinkNone),
		Detector: DetectorRef{ID: "invariant", Version: InvariantVersion},
		Evidence: []Evidence{{
			Section: "event", Path: event.ID, View: "event", Quote: detail,
		}},
		EventID: event.ID, Invariant: threat.Invariant, Transfer: string(event.Kind), Control: control,
		Segments: segments,
	}
	payload, _ := json.Marshal(struct {
		ID        string `json:"id"`
		At        int64  `json:"at"`
		Code      string `json:"code"`
		Invariant string `json:"invariant"`
	}{event.ID, event.At.UnixMicro(), finding.Code, finding.Invariant})
	sum := sha256.Sum256(payload)
	finding.Fingerprint = hex.EncodeToString(sum[:16])
	return finding
}
