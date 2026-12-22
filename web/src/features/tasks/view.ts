import type { Tone } from '../../components/ui/badge';
import type { ConsoleTaskSummaryViewState } from '../../api/generated/models';
import { interpolate } from '../../i18n/text.ts';
import type { Messages } from '../../i18n/messages';

export function verdictTone(value: 'safe' | 'unsafe' | 'unknown' | string): Tone {
  if (value === 'safe') return 'accent';
  if (value === 'unsafe') return 'danger';
  return 'warning';
}

export function coverageTone(coverage: number, threshold: number): 'accent' | 'danger' {
  return coverage >= threshold ? 'accent' : 'danger';
}

export function taskStateTone(state: ConsoleTaskSummaryViewState): Tone {
  return state === 'open' ? 'accent' : 'neutral';
}

export function approvalDecidable(canApprove: boolean, state: string, pending: boolean): boolean {
  return canApprove && state === 'pending' && !pending;
}

export function laneSeconds(value: string): number {
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) ? parsed : 0;
}

export function spanPercent(start: number, end: number, from: number, to: number): number {
  if (to <= from) return 0;
  const clippedStart = Math.max(start, from);
  const clippedEnd = Math.min(end, to);
  return Math.max(0, Math.min(100, ((clippedEnd - clippedStart) / (to - from)) * 100));
}

export function matchedResults<T extends { matched_tool_call_id: string; status: string }>(
  results: T[],
) {
  const matched = new Map<string, T>();
  for (const result of results) {
    if (result.status === 'matched' && result.matched_tool_call_id)
      matched.set(result.matched_tool_call_id, result);
  }
  return matched;
}

export function integrityTone(status: string): Tone {
  return status === 'verified' || status === 'in_progress' ? 'accent' : 'warning';
}

export function integrityLabel(t: Messages, status: string): string {
  const labels = t.call.integrityStatuses as Record<string, string>;
  return labels[status] ?? status;
}

export function integrityEventCount(t: Messages, count: number): string {
  return interpolate(t.call.eventsCount, { count });
}
