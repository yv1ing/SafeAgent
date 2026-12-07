import type { Tone } from '../../components/ui/badge';
import type { ConsoleTaskSummaryViewState } from '../../api/generated/models';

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

export function approvalDecidable(
  administrator: boolean,
  state: string,
  pending: boolean,
): boolean {
  return administrator && state === 'pending' && !pending;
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
