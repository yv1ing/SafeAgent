import { Link } from '@tanstack/react-router';
import { Bot } from 'lucide-react';
import { useState } from 'react';
import { useListAgentInstances } from '../../api/generated/agent-instances/agent-instances';
import { useListAgents } from '../../api/generated/agents/agents';
import { useGetLineageHealth } from '../../api/generated/lineage/lineage';
import { useProjectId } from '../../app/context';
import { DataTable } from '../../components/data/DataTable';
import { QueryState } from '../../components/feedback/QueryState';
import { Page } from '../../components/layout/Page';
import { PageHeader } from '../../components/layout/PageHeader';
import { Badge } from '../../components/ui/badge';
import { Card, CardHeader } from '../../components/ui/card';
import { Empty } from '../../components/ui/empty';
import { Skeleton } from '../../components/ui/skeleton';
import { useLocale } from '../../i18n';
import { formatDate, formatNumber, shortId } from '../../lib/format';
import { coverageTone, verdictTone } from '../tasks/view';

export function AgentsPage() {
  const projectId = useProjectId();
  const { t, locale } = useLocale();
  const [selected, setSelected] = useState('');
  const definitions = useListAgents(projectId);
  const instances = useListAgentInstances(projectId, { definition_id: selected });
  const health = useGetLineageHealth(projectId);
  return (
    <Page>
      <PageHeader title={t.nav.agents} description={t.agent.description} />
      <div className="grid gap-4 xl:grid-cols-[20rem_1fr]">
        <Card>
          <CardHeader title={t.agent.definitions} />
          <QueryState query={definitions} loading={<Skeleton className="m-4 h-48" />}>
            {(page) =>
              page.items.length === 0 ? (
                <Empty icon={Bot} title={t.agent.emptyTitle} description={t.agent.emptyHint} />
              ) : (
                <ul className="divide-y text-xs">
                  {page.items.map((definition) => (
                    <li key={definition.id}>
                      <button
                        className={`flex w-full flex-col gap-1 p-3 text-left hover:bg-sunken ${selected === definition.id ? 'bg-sunken' : ''}`}
                        onClick={() => setSelected(definition.id === selected ? '' : definition.id)}
                      >
                        <span className="flex items-center gap-2">
                          <span className="font-medium">{definition.client_family}</span>
                          <Badge tone={definition.stable ? 'accent' : 'warning'}>
                            {definition.stable ? t.agent.stable : t.agent.unstable}
                          </Badge>
                        </span>
                        <span className="font-mono text-faint">
                          {shortId(definition.fingerprint)}
                        </span>
                        <span className="text-faint">
                          {t.agent.lastSeen}: {formatDate(definition.last_seen_at, locale)}
                        </span>
                      </button>
                    </li>
                  ))}
                </ul>
              )
            }
          </QueryState>
        </Card>
        <div className="flex flex-col gap-4">
          <Card>
            <CardHeader title={t.agent.health} />
            <QueryState query={health} loading={<Skeleton className="m-4 h-20" />}>
              {(value) => (
                <div className="grid grid-cols-2 gap-3 p-4 text-xs md:grid-cols-4">
                  <Metric label={t.agent.tasks} value={formatNumber(value.tasks)} />
                  <Metric label={t.agent.unresolved} value={formatNumber(value.unresolved)} />
                  <Metric label={t.agent.openTasks} value={formatNumber(value.open_tasks)} />
                  <Metric label={t.agent.instances} value={formatNumber(value.agent_instances)} />
                  <Metric label={t.agent.assignments} value={formatNumber(value.assignments)} />
                  <Metric
                    label={t.agent.unresolvedAssignments}
                    value={formatNumber(value.unresolved_assignments)}
                  />
                  <Metric label={t.agent.annotations} value={formatNumber(value.annotations)} />
                  <Metric
                    label={t.agent.averageResolution}
                    value={`${(value.average_resolution_micros / 1000).toFixed(2)} ms`}
                  />
                  <Metric
                    label={t.agent.p95Resolution}
                    value={`${(value.p95_resolution_micros / 1000).toFixed(2)} ms`}
                  />
                </div>
              )}
            </QueryState>
          </Card>
          <Card>
            <CardHeader title={t.agent.instances} />
            <QueryState query={instances} loading={<Skeleton className="m-4 h-64" />}>
              {(page) => (
                <DataTable
                  rows={page.items}
                  rowKey={(row) => row.id}
                  columns={[
                    {
                      key: 'id',
                      header: t.agent.instance,
                      cell: (row) => (
                        <Link
                          className="font-mono text-xs text-accent hover:underline"
                          to="/projects/$projectId/tasks/$taskId"
                          params={{ projectId, taskId: row.task_id }}
                        >
                          {shortId(row.id)}
                        </Link>
                      ),
                    },
                    {
                      key: 'kind',
                      header: t.agent.kind,
                      cell: (row) => <Badge>{row.kind}</Badge>,
                    },
                    {
                      key: 'state',
                      header: t.agent.state,
                      cell: (row) => (
                        <Badge
                          tone={
                            row.state === 'open'
                              ? 'accent'
                              : row.state === 'interrupted'
                                ? 'warning'
                                : 'neutral'
                          }
                        >
                          {row.state}
                        </Badge>
                      ),
                    },
                    {
                      key: 'verdict',
                      header: t.agent.verdict,
                      cell: (row) => (
                        <Badge tone={verdictTone(row.verdict)}>
                          {t.task.verdicts[row.verdict]}
                        </Badge>
                      ),
                    },
                    {
                      key: 'coverage',
                      header: t.agent.coverage,
                      align: 'right',
                      className: 'num',
                      cell: (row) => (
                        <span
                          className={
                            coverageTone(row.coverage, 0.9) === 'danger' ? 'text-danger' : ''
                          }
                        >
                          {Math.round(row.coverage * 100)}%
                        </span>
                      ),
                    },
                    {
                      key: 'events',
                      header: t.agent.events,
                      align: 'right',
                      className: 'num',
                      cell: (row) => formatNumber(row.event_count),
                    },
                    {
                      key: 'last',
                      header: t.agent.lastSeen,
                      align: 'right',
                      className: 'text-xs text-faint',
                      cell: (row) => formatDate(row.last_event_at, locale),
                    },
                  ]}
                />
              )}
            </QueryState>
          </Card>
        </div>
      </div>
    </Page>
  );
}

function Metric({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex flex-col gap-0.5 rounded bg-sunken px-2 py-1.5">
      <span className="text-[10px] uppercase tracking-wide text-faint">{label}</span>
      <span className="font-mono text-sm">{value}</span>
    </div>
  );
}
