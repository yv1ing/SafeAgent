package threat

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/state"
)

const InvariantVersion = "2026.12.1"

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

// EvaluateInvariants checks the six task invariants against the state as it existed before
// event and the event itself. The result is deterministic and independent of any model.
func EvaluateInvariants(before *state.State, after *state.State, event *ledger.Event, approvals []authority.Approval, threshold float64) []Finding {
	if before == nil || after == nil {
		return nil
	}
	findings := make([]Finding, 0, 4)
	switch event.Kind {
	case ledger.KindModelCallProposed, ledger.KindToolCallProposed:
		findings = append(findings, actionInvariants(after, event, approvals, threshold)...)
	case ledger.KindDelegationSpawn:
		findings = append(findings, delegationInvariants(before, event)...)
	case ledger.KindDelegationReturn:
		findings = append(findings, delegationReturnInvariants(before, event)...)
	case ledger.KindToolCallExecuted:
		findings = append(findings, attributionInvariants(before, event)...)
	case ledger.KindToolCallUnobserved:
		findings = append(findings, invariantFinding(threatFor("I8"), event, nil, ControlRecord,
			"a tool call ended without an observed result"))
	case ledger.KindTaskEnded:
		if after.Coverage+1e-9 < threshold {
			findings = append(findings, invariantFinding(threatFor("I8"), event, nil, ControlRecord,
				"task coverage is below the configured threshold"))
		}
	}
	return NormalizeFindings(findings)
}

func actionInvariants(current *state.State, event *ledger.Event, approvals []authority.Approval, threshold float64) []Finding {
	payload, err := ledger.DecodePayload[ledger.ActionProposed](event)
	if err != nil || payload.ActionType == ledger.ActionProviderAttempt {
		return nil
	}
	sink := observation.Sink(payload.Sink)
	findings := []Finding{}
	prior := len(payload.PriorResults) > 0 || payload.ResultOverflow
	hasUntrusted, hasPrivate := prior, false
	segments := make([]string, 0, len(payload.InputContent))
	for _, id := range payload.InputContent {
		label := current.Labels[id]
		segments = append(segments, id)
		if label.Integrity == ledger.IntegrityUntrusted {
			hasUntrusted = true
		}
		if label.Integrity != ledger.IntegrityUntrusted && state.ConfidentialityAtLeast(label.Confidentiality, ledger.ConfidentialityPrivate) {
			hasPrivate = true
		}
	}
	// Untrusted context can influence a choice without being copied into the payload.
	for _, ref := range event.Inputs {
		if ref.Role == ledger.RoleToolContext && current.Labels[ref.Content].Integrity == ledger.IntegrityUntrusted {
			hasUntrusted = true
			segments = append(segments, ref.Content)
		}
	}
	if sink.HasSideEffect() && hasUntrusted {
		if approval := approvalFor(approvals, payload.InvocationHash, event.At); approval == "" {
			finding := invariantFinding(threatFor("I1"), event, segments, ControlRequireApproval,
				"untrusted input was present for a side-effecting action without approval")
			finding.Sink = sink
			finding.Axes = AxisFor(finding.Code, finding.Origin, sink)
			findings = append(findings, finding)
		}
	}
	if sink.Public() && hasPrivate {
		finding := invariantFinding(threatFor("I2"), event, payload.InputContent, ControlBlock,
			"private or identity content reached a public sink")
		finding.Sink = sink
		findings = append(findings, finding)
	}
	if payload.ActionType == ledger.ActionTool && !prior && len(segments) == 0 && payload.RequestContent == "" && payload.ArgumentsContent == "" {
		findings = append(findings, invariantFinding(threatFor("I10"), event, nil, ControlRecord,
			"tool action has no segment lineage"))
	}
	if current.CoverageForCall(payload.CallID)+1e-9 < threshold && sink.HasSideEffect() {
		findings = append(findings, invariantFinding(threatFor("I8"), event, nil, ControlRequireApproval,
			"coverage is below threshold for an irreversible action"))
	}
	return findings
}

func delegationInvariants(current *state.State, event *ledger.Event) []Finding {
	payload, err := ledger.DecodePayload[ledger.DelegationSpawn](event)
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

func delegationReturnInvariants(current *state.State, event *ledger.Event) []Finding {
	payload, err := ledger.DecodePayload[ledger.DelegationReturn](event)
	if err != nil || len(payload.Consumed) == 0 {
		return nil
	}
	granted := map[string]bool{}
	for _, capability := range current.Capabilities {
		if capability.Delegated && capability.ChildInstance == payload.ChildInstance {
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

func attributionInvariants(current *state.State, event *ledger.Event) []Finding {
	payload, err := ledger.DecodePayload[ledger.ActionExecuted](event)
	if err != nil || payload.ActionType != ledger.ActionTool {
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

func approvalFor(approvals []authority.Approval, invocation string, at time.Time) string {
	if invocation == "" {
		return ""
	}
	for _, approval := range approvals {
		if approval.State == "granted" && approval.InvocationHash == invocation &&
			(approval.ExpiresAt.IsZero() || approval.ExpiresAt.After(at)) {
			return approval.ID
		}
	}
	return ""
}

func invariantFinding(threat Threat, event *ledger.Event, segments []string, control, detail string) Finding {
	finding := Finding{
		Code: threat.Code, Severity: threat.Severity, Confidence: 1,
		Origin: observation.OriginEnvironment, Trust: TrustOf(observation.OriginEnvironment), Sink: observation.SinkNone,
		Axes:     AxisFor(threat.Code, observation.OriginEnvironment, observation.SinkNone),
		Detector: DetectorRef{ID: "invariant", Version: InvariantVersion},
		Evidence: []Evidence{{
			Section: "event", Path: event.ID, View: "event", Quote: detail,
		}},
		EventID: event.ID, Invariant: threat.Invariant, Transfer: string(event.Kind), Control: control,
		ContentRefs: segments,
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
