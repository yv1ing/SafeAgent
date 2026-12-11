import { cn } from '../../lib/cn';

export function InlineMetric({
  label,
  value,
  size = 'sm',
}: {
  label: string;
  value: string;
  size?: 'sm' | 'xs';
}) {
  return (
    <div className="flex flex-col gap-0.5 rounded bg-sunken px-2 py-1.5">
      <span className="text-[10px] uppercase tracking-wide text-faint">{label}</span>
      <span className={cn('font-mono', size === 'xs' ? 'text-xs' : 'text-sm')}>{value}</span>
    </div>
  );
}
