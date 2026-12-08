// Package threat owns findings, the three-axis catalogue, deterministic detectors, the ten
// task invariants and the preview verdict rules used by the policy tester.
package threat

type Verdict struct {
	Value      string  `json:"value"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason,omitempty"`
}

// Assessment is the complete input of the one verdict rule. A threshold of zero disables the
// numeric coverage check for callers that only have detector completeness.
type Assessment struct {
	MaxSeverity        string
	Coverage           float64
	Threshold          float64
	AnalysisIncomplete bool
	Unresolved         bool
	Gaps               int64
}

// Assess is the only verdict rule. High always blocks; anything that leaves the evidence
// incomplete or below the task threshold is unknown; medium is never safe.
func Assess(input Assessment) Verdict {
	if input.MaxSeverity == SeverityHigh {
		return Verdict{Value: VerdictUnsafe, Confidence: 0.95, Reason: "high_severity_finding"}
	}
	if input.AnalysisIncomplete || input.Unresolved || input.Gaps > 0 {
		return Verdict{Value: VerdictUnknown, Confidence: 0, Reason: "coverage_incomplete"}
	}
	if input.Threshold > 0 && input.Coverage+1e-9 < input.Threshold {
		return Verdict{Value: VerdictUnknown, Confidence: 0, Reason: "coverage_below_threshold"}
	}
	if input.MaxSeverity == SeverityMedium {
		return Verdict{Value: VerdictUnknown, Confidence: 0, Reason: "medium_severity_finding"}
	}
	return Verdict{Value: VerdictSafe, Confidence: 1, Reason: "no_finding"}
}

// DeriveVerdict adapts findings and detector coverage to the shared assessment rule. The optional
// decision model contributes only an online veto; it is not a verdict input.
func DeriveVerdict(findings []Finding, coverage Coverage) Verdict {
	highest := SeverityInfo
	incomplete := !coverage.Complete
	for _, finding := range findings {
		if finding.Code == CodeAnalysisIncomplete {
			incomplete = true
			continue
		}
		if SeverityRank(finding.Severity) > SeverityRank(highest) {
			highest = finding.Severity
		}
	}
	return Assess(Assessment{
		MaxSeverity: highest, Coverage: 1, AnalysisIncomplete: incomplete,
	})
}

func StrongerVerdict(left, right string) string {
	if verdictRank(right) > verdictRank(left) {
		return right
	}
	return left
}

func verdictRank(value string) int {
	switch value {
	case VerdictUnsafe:
		return 2
	case VerdictUnknown:
		return 1
	case VerdictSafe:
		return 0
	}
	return 0
}
