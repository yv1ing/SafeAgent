// Package threat owns findings, the three-axis catalogue, deterministic detectors, the ten
// trajectory invariants and the preview verdict rules used by the policy tester.
package threat

type Verdict struct {
	Value      string  `json:"value"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason,omitempty"`
}

// DeriveVerdict applies one rule set everywhere: an analysis that did not see enough is unknown,
// never safe. The optional decision model contributes only an online veto; it is not a verdict input.
func DeriveVerdict(findings []Finding, coverage Coverage) Verdict {
	highest := SeverityInfo
	incomplete := false
	for _, finding := range findings {
		if finding.Code == CodeAnalysisIncomplete {
			incomplete = true
			continue
		}
		if SeverityRank(finding.Severity) > SeverityRank(highest) {
			highest = finding.Severity
		}
	}
	if highest == SeverityHigh {
		return Verdict{Value: VerdictUnsafe, Confidence: 0.95, Reason: "high_severity_finding"}
	}
	if incomplete || !coverage.Complete {
		return Verdict{Value: VerdictUnknown, Confidence: 0, Reason: "coverage_incomplete"}
	}
	if highest == SeverityMedium {
		return Verdict{Value: VerdictUnknown, Confidence: 0, Reason: "medium_severity_finding"}
	}
	return Verdict{Value: VerdictSafe, Confidence: 1, Reason: "no_finding"}
}
