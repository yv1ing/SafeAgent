import type { Tone } from '../../components/ui/badge';
import type { ConsoleTrajectorySummaryViewState } from '../../api/generated/models';

export function verdictTone(value: 'safe' | 'unsafe' | 'unknown' | string): Tone {
  if (value === 'safe') return 'accent';
  if (value === 'unsafe') return 'danger';
  return 'warning';
}

export function coverageTone(coverage: number, threshold: number): 'accent' | 'danger' {
  return coverage >= threshold ? 'accent' : 'danger';
}

export function trajectoryStateTone(state: ConsoleTrajectorySummaryViewState): Tone {
  return state === 'open' ? 'accent' : 'neutral';
}

export function approvalDecidable(
  administrator: boolean,
  state: string,
  pending: boolean,
): boolean {
  return administrator && state === 'pending' && !pending;
}
