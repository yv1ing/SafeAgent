import { Link } from '@tanstack/react-router';
import { ListTree } from 'lucide-react';
import { useState } from 'react';
import { useGetLineageHealth } from '../../api/generated/lineage/lineage';
import { useListTasks } from '../../api/generated/tasks/tasks';
import { useProjectId } from '../../app/context';
import { DataTable } from '../../components/data/DataTable';
import { Pager } from '../../components/data/Pager';
import { QueryState } from '../../components/feedback/QueryState';
import { Page } from '../../components/layout/Page';
import { PageHeader } from '../../components/layout/PageHeader';
import { Badge } from '../../components/ui/badge';
import { Card } from '../../components/ui/card';
import { Empty } from '../../components/ui/empty';
import { Select } from '../../components/ui/select';
import { Skeleton } from '../../components/ui/skeleton';
import { useLocale } from '../../i18n';
import { useCursorPages } from '../../lib/cursor';
import { formatDate, formatNumber, shortId } from '../../lib/format';
import { taskStateTone, verdictTone } from './view';

const states = ['open', 'ended', 'unresolved'] as const;
type TaskStateFilter = (typeof states)[number] | '';

export function TasksPage() {
  const { t, locale } = useLocale();
  const projectId = useProjectId();
  const [state, setState] = useState<TaskStateFilter>('');
  const pages = useCursorPages(JSON.stringify({ projectId, state }));
  const query = useListTasks(projectId, { state, ...pages.params });
  const health = useGetLineageHealth(projectId);
  return (
    <Page>
      <PageHeader
        title={t.nav.tasks}
        description={t.task.description}
        actions={
          <Select
            aria-label={t.task.state}
            value={state}
            onValueChange={(value) => setState(value as TaskStateFilter)}
            options={[
              { value: '', label: t.task.allStates },
              ...states.map((value) => ({ value, label: t.task.states[value] })),
            ]}
          />
        }
      />
      {(health.data?.unresolved ?? 0) > 0 && state !== 'unresolved' && (
        <Card>
          <button
            className="flex w-full flex-wrap items-center gap-3 p-4 text-left hover:bg-sunken"
            onClick={() => setState('unresolved')}
          >
            <Badge tone="warning">{t.task.unresolved}</Badge>
            <span className="text-sm">{formatNumber(health.data?.unresolved ?? 0)}</span>
            <span className="text-xs text-muted">{t.task.unresolvedHint}</span>
          </button>
        </Card>
      )}
      <Card>
        <QueryState query={query} loading={<Skeleton className="m-4 h-64" />}>
          {(page) =>
            page.items.length === 0 ? (
              <Empty icon={ListTree} title={t.task.emptyTitle} description={t.task.emptyHint} />
            ) : (
              <>
                <DataTable
                  rows={page.items}
                  rowKey={(row) => row.id}
                  columns={[
                    {
                      key: 'id',
                      header: t.task.columnTask,
                      cell: (row) => (
                        <Link
                          className="font-mono text-xs text-accent hover:underline"
                          to="/projects/$projectId/tasks/$taskId"
                          params={{ projectId, taskId: row.id }}
                        >
                          {shortId(row.id)}
                        </Link>
                      ),
                    },
                    {
                      key: 'goal',
                      header: t.task.goal,
                      cell: (row) => (
                        <span className="line-clamp-1 max-w-[28rem]">{row.goal || '—'}</span>
                      ),
                    },
                    {
                      key: 'state',
                      header: t.task.state,
                      cell: (row) => (
                        <span className="flex flex-wrap items-center gap-1">
                          <Badge tone={taskStateTone(row.state)}>{t.task.states[row.state]}</Badge>
                          {row.unresolved && (
                            <Badge tone="warning">{t.task.states.unresolved}</Badge>
                          )}
                          {row.corrected && <Badge tone="warning">{t.task.corrected}</Badge>}
                        </span>
                      ),
                    },
                    {
                      key: 'verdict',
                      header: t.task.verdict,
                      cell: (row) => (
                        <Badge tone={verdictTone(row.verdict)}>
                          {t.task.verdicts[row.verdict]}
                        </Badge>
                      ),
                    },
                    {
                      key: 'coverage',
                      header: t.task.columnCoverage,
                      align: 'right',
                      className: 'num',
                      cell: (row) => `${Math.round(row.coverage * 100)}%`,
                    },
                    {
                      key: 'risk',
                      header: t.task.columnRisk,
                      align: 'right',
                      className: 'num',
                      cell: (row) => row.risk.toFixed(2),
                    },
                    {
                      key: 'agents',
                      header: t.task.columnAgents,
                      align: 'right',
                      className: 'num',
                      cell: (row) => formatNumber(row.agent_count),
                    },
                    {
                      key: 'calls',
                      header: t.task.columnCalls,
                      align: 'right',
                      className: 'num',
                      cell: (row) => formatNumber(row.call_count),
                    },
                    {
                      key: 'tools',
                      header: t.task.columnTools,
                      align: 'right',
                      className: 'num',
                      cell: (row) => formatNumber(row.tool_call_count),
                    },
                    {
                      key: 'last',
                      header: t.task.columnLast,
                      align: 'right',
                      className: 'text-xs text-faint',
                      cell: (row) => formatDate(row.last_event_at, locale),
                    },
                  ]}
                />
                <Pager
                  page={pages.page}
                  hasPrevious={pages.hasPrevious}
                  hasNext={page.next !== undefined}
                  onPrevious={pages.previous}
                  onNext={() => page.next && pages.next(page.next)}
                />
              </>
            )
          }
        </QueryState>
      </Card>
    </Page>
  );
}
