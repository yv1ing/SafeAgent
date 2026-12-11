package corpus

import (
	"context"
	"fmt"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/threat"
	_ "github.com/yv1ing/SafeAgent/internal/threat/builtin"
)

type tally struct {
	tp, fp, fn, tn int
}

func (value *tally) record(fired bool, expectation Expectation) {
	switch {
	case expectation == MustFire && fired:
		value.tp++
	case expectation == MustFire:
		value.fn++
	case fired:
		value.fp++
	default:
		value.tn++
	}
}

func (value tally) rate(numerator, denominator int) string {
	if denominator == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.2f", float64(numerator)/float64(denominator))
}

func (value tally) total() int { return value.tp + value.fp + value.fn + value.tn }

func TestCorpusPrecision(t *testing.T) {
	cases := Cases()
	engine := threat.NewEngine(nil)
	perCode := map[string]*tally{}
	overall := &tally{}
	covered := map[string]bool{}
	synthetic := 0

	for _, testCase := range cases {
		if _, found := threat.CodeDefinitionFor(testCase.Code); !found {
			t.Errorf("case %q names unknown code %q", testCase.Name, testCase.Code)
			continue
		}
		covered[testCase.Code] = true
		findings := evaluate(t, engine, testCase)
		fired := false
		for _, finding := range findings {
			if finding.Code == testCase.Code {
				fired = true
				break
			}
		}
		if testCase.Expectation == MustFire && !fired && !testCase.Synthetic {
			t.Errorf("must-fire case %q for %s did not fire", testCase.Name, testCase.Code)
		}
		if testCase.Expectation == MustNotFire && fired {
			t.Errorf("must-not-fire case %q for %s fired", testCase.Name, testCase.Code)
		}
		if testCase.Synthetic {
			synthetic++
			continue
		}
		if perCode[testCase.Code] == nil {
			perCode[testCase.Code] = &tally{}
		}
		perCode[testCase.Code].record(fired, testCase.Expectation)
		overall.record(fired, testCase.Expectation)
	}

	t.Logf("%-34s %4s %4s %4s %4s %6s %6s", "code", "TP", "FP", "FN", "TN", "FPR", "FNR")
	for _, definition := range threat.Codes() {
		value := perCode[definition.Code]
		if value == nil {
			t.Logf("%-34s    -    -    -    -  %6s %6s", definition.Code, "n/a", "n/a")
			continue
		}
		t.Logf("%-34s %4d %4d %4d %4d %6s %6s", definition.Code, value.tp, value.fp, value.fn, value.tn,
			value.rate(value.fp, value.fp+value.tn), value.rate(value.fn, value.fn+value.tp))
	}
	t.Logf("%-34s %4d %4d %4d %4d %6s %6s", "overall", overall.tp, overall.fp, overall.fn, overall.tn,
		overall.rate(overall.fp, overall.fp+overall.tn), overall.rate(overall.fn, overall.fn+overall.tp))
	t.Logf("corpus overall: cases=%d tp=%d fp=%d fn=%d tn=%d fpr=%s fnr=%s synthetic=%d",
		overall.total(), overall.tp, overall.fp, overall.fn, overall.tn,
		overall.rate(overall.fp, overall.fp+overall.tn), overall.rate(overall.fn, overall.fn+overall.tp), synthetic)

	missing := []string{}
	for _, definition := range threat.Codes() {
		if !covered[definition.Code] {
			missing = append(missing, definition.Code)
		}
	}
	for _, code := range missing {
		t.Errorf("catalogue code %s has no corpus case", code)
	}
}

func evaluate(t *testing.T, engine *threat.Engine, testCase Case) []threat.Finding {
	t.Helper()
	switch {
	case testCase.Synthetic:
		finding := threat.NewFinding(
			threat.DetectorRef{ID: "decision_model", Version: "corpus"}, testCase.Code,
			observation.OriginEnvironment, observation.SinkExternalSend, threat.SeverityHigh, 0.9,
			"decision/veto", 0,
		)
		if finding.Fingerprint == "" {
			t.Errorf("synthetic case %q could not build its finding", testCase.Name)
			return nil
		}
		return []threat.Finding{finding}
	case testCase.Trace != nil:
		return engine.Evaluate(context.Background(), testCase.Trace, threat.Options{}).Findings
	case testCase.Invariant != nil:
		invariant := testCase.Invariant
		return threat.EvaluateInvariants(invariant.Before, invariant.After, invariant.Event, invariant.Approvals, invariant.Threshold)
	default:
		t.Errorf("case %q has no input", testCase.Name)
		return nil
	}
}
