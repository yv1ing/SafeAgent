import type { ConsoleRuleInput, ConsoleRuleView } from '../../api/generated/models';

export function ruleInput(rule: ConsoleRuleView): ConsoleRuleInput {
  return {
    kind: rule.kind,
    detector: rule.detector,
    pattern: rule.pattern,
    capture: rule.capture,
    action: rule.action,
    label: rule.label,
    enabled: rule.enabled,
    version: rule.version,
  };
}

export function rulePayload(draft: ConsoleRuleInput): ConsoleRuleInput {
  return draft.kind === 'builtin'
    ? { ...draft, pattern: undefined, capture: undefined }
    : { ...draft, detector: undefined };
}
