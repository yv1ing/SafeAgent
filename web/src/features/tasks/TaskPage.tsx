import { Link, useParams } from '@tanstack/react-router';
import { GitBranch, X } from 'lucide-react';
import { useMemo, useState } from 'react';
import type {
  ConsoleAgentInstanceView,
  ConsoleAnnotationInput,
  ConsoleTaskDetailView,
} from '../../api/generated/models';
import {
  closeTask,
  createTaskAnnotation,
  denyApproval,
  getGetTaskQueryKey,
  getGetTaskTrajectoryQueryKey,
  getListTasksQueryKey,
  grantApproval,
  useGetTask,
  useGetTaskContent,
  useListTasks,
} from '../../api/generated/tasks/tasks';
import { useCurrentUser, useProjectId, useProjectPermissions } from '../../app/context';
import { ConfirmDialog } from '../../components/form/ConfirmDialog';
import { JsonView } from '../../components/feedback/JsonView';
import { SeverityBadge } from '../../components/feedback/Badges';
import { QueryState } from '../../components/feedback/QueryState';
import { GraphView } from '../../components/graph/GraphView';
import { Page } from '../../components/layout/Page';
import { PageHeader } from '../../components/layout/PageHeader';
import { Badge } from '../../components/ui/badge';
import { Button } from '../../components/ui/button';
import { Card, CardHeader } from '../../components/ui/card';
import { Input } from '../../components/ui/input';
import { Progress } from '../../components/ui/progress';
import { Select } from '../../components/ui/select';
import { Skeleton } from '../../components/ui/skeleton';
import { interpolate, useLocale } from '../../i18n';
import { cn } from '../../lib/cn';
import { formatDate, formatNumber, shortId } from '../../lib/format';
import { useConsoleMutation } from '../../lib/mutation';
import { TaskSlice, TaskTrajectory } from './TaskTrajectory';
import {
  approvalDecidable,
  coverageTone,
  integrityEventCount,
  integrityLabel,
  integrityTone,
  laneSeconds,
  matchedResults,
  spanPercent,
  taskStateTone,
  verdictTone,
} from './view';

type TaskDetail = ConsoleTaskDetailView;
type SelectionKind =
  | 'turn'
  | 'call'
  | 'agent'
  | 'tool'
  | 'event'
  | 'finding'
  | 'decision'
  | 'approval'
  | 'content';
type Selection = { kind: SelectionKind; id: string };
type AnnotationKind = 'merge' | 'split' | 'reassign';
type AnnotationMutation = {
  isPending: boolean;
  mutate: (input: ConsoleAnnotationInput) => void;
};

export function TaskPage() {
  const { taskId } = useParams({ from: '/app/projects/$projectId/tasks/$taskId' });
  const projectId = useProjectId();
  const user = useCurrentUser();
  const permissions = useProjectPermissions();
  const { t } = useLocale();
  const [selection, setSelection] = useState<Selection | null>(null);
  const [showPayload, setShowPayload] = useState(false);
  const [closing, setClosing] = useState(false);
  const query = useGetTask(projectId, taskId);
  const tasks = useListTasks(projectId, { limit: 100 });
  const grant = useConsoleMutation({
    mutationFn: ({ approvalId, taskId: approvalTaskId }: { approvalId: string; taskId: string }) =>
      grantApproval(projectId, approvalTaskId, approvalId),
    invalidates: [getGetTaskQueryKey(projectId, taskId)],
    success: t.common.saved,
  });
  const deny = useConsoleMutation({
    mutationFn: ({ approvalId, taskId: approvalTaskId }: { approvalId: string; taskId: string }) =>
      denyApproval(projectId, approvalTaskId, approvalId),
    invalidates: [getGetTaskQueryKey(projectId, taskId)],
    success: t.common.saved,
  });
  const close = useConsoleMutation({
    mutationFn: () => closeTask(projectId, taskId),
    invalidates: [
      getGetTaskQueryKey(projectId, taskId),
      getGetTaskTrajectoryQueryKey(projectId, taskId),
      getListTasksQueryKey(projectId),
    ],
    success: t.common.saved,
  });
  const annotate = useConsoleMutation({
    mutationFn: (input: ConsoleAnnotationInput) => createTaskAnnotation(projectId, taskId, input),
    invalidates: [
      getGetTaskQueryKey(projectId, taskId),
      getListTasksQueryKey(projectId),
      [`/console/api/projects/${projectId}/tasks/${taskId}/annotations`],
    ],
    success: t.common.saved,
  });
  return (
    <Page>
      <PageHeader
        title={interpolate(t.task.title, { id: shortId(taskId) })}
        description={query.data?.summary.goal || t.task.noGoal}
        actions={
          <div className="flex items-center gap-2">
            {permissions.canConfigure && query.data?.summary.state === 'open' && (
              <Button
                size="sm"
                variant="danger"
                loading={close.isPending}
                onClick={() => setClosing(true)}
              >
                {t.task.close}
              </Button>
            )}
            <Link
              className="text-xs text-accent hover:underline"
              to="/projects/$projectId/calls"
              params={{ projectId }}
              search={{ task_id: taskId }}
            >
              {t.task.viewCalls}
            </Link>
          </div>
        }
      />
      <QueryState query={query} loading={<Skeleton className="h-96" />}>
        {(detail) => (
          <TaskDetailView
            detail={detail}
            administrator={user.administrator}
            canConfigure={permissions.canConfigure}
            canApprove={permissions.canApprove}
            canReadContent={permissions.canReadContent}
            selection={selection}
            onSelect={setSelection}
            showPayload={showPayload}
            onTogglePayload={() => setShowPayload((value) => !value)}
            grant={grant}
            deny={deny}
            annotate={annotate}
            targets={(tasks.data?.items || []).filter((task) => task.id !== taskId)}
          />
        )}
      </QueryState>
      <ConfirmDialog
        open={closing}
        onOpenChange={setClosing}
        title={t.task.close}
        description={t.task.closeHint}
        confirmLabel={t.task.close}
        pending={close.isPending}
        onConfirm={() => {
          setClosing(false);
          close.mutate(undefined);
        }}
      />
    </Page>
  );
}

function TaskDetailView({
  detail,
  administrator,
  canConfigure,
  canApprove,
  canReadContent,
  selection,
  onSelect,
  showPayload,
  onTogglePayload,
  grant,
  deny,
  annotate,
  targets,
}: {
  detail: TaskDetail;
  administrator: boolean;
  canConfigure: boolean;
  canApprove: boolean;
  canReadContent: boolean;
  selection: Selection | null;
  onSelect: (selection: Selection | null) => void;
  showPayload: boolean;
  onTogglePayload: () => void;
  grant: {
    isPending: boolean;
    mutate: (variables: { approvalId: string; taskId: string }) => void;
  };
  deny: { isPending: boolean; mutate: (variables: { approvalId: string; taskId: string }) => void };
  annotate: AnnotationMutation;
  targets: { id: string; goal: string }[];
}) {
  const { t, locale } = useLocale();
  const summary = detail.summary;
  const bounds = useMemo(() => {
    const stamps: number[] = [];
    for (const event of detail.events) stamps.push(laneSeconds(event.occurred_at));
    for (const call of detail.calls) stamps.push(laneSeconds(call.created_at));
    for (const tool of detail.tool_calls) stamps.push(laneSeconds(tool.created_at));
    for (const turn of detail.turns) {
      stamps.push(laneSeconds(turn.started_at));
      if (turn.ended_at) stamps.push(laneSeconds(turn.ended_at));
    }
    const live = stamps.filter((value) => value > 0);
    const from = live.length > 0 ? Math.min(...live) : Date.now();
    const to = live.length > 0 ? Math.max(...live) : from + 1;
    return { from, to: to > from ? to : from + 1 };
  }, [detail]);
  const unresolved = detail.assignments.filter((assignment) => assignment.unresolved);
  const unmatchedResults = detail.tool_results.filter((result) => result.status !== 'matched');
  const toolResults = useMemo(() => matchedResults(detail.tool_results), [detail.tool_results]);
  const partial = detail.events.filter(
    (event) => event.value_index_partial || event.result_overflow,
  );
  return (
    <div className="flex flex-col gap-4">
      <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_25rem]">
        <div className="flex min-w-0 flex-col gap-4">
          <Card>
            <CardHeader
              title={t.task.overview}
              description={interpolate(t.task.boundaries, {
                turns: formatNumber(detail.turns.length),
                agents: formatNumber(detail.agents.length),
                calls: formatNumber(detail.calls.length),
              })}
              actions={
                <div className="flex items-center gap-2">
                  {summary.corrected && <Badge tone="warning">{t.task.corrected}</Badge>}
                  <Badge tone={taskStateTone(summary.state)}>{t.task.states[summary.state]}</Badge>
                  {summary.unresolved && <Badge tone="warning">{t.task.states.unresolved}</Badge>}
                  <Badge tone={verdictTone(summary.verdict)}>
                    {t.task.verdicts[summary.verdict]}
                  </Badge>
                  <Badge tone={coverageTone(summary.coverage, summary.coverage_threshold || 0.9)}>
                    {Math.round(summary.coverage * 100)}%
                  </Badge>
                </div>
              }
            />
            <div className="flex flex-col gap-2 p-4">
              <span className="text-[10px] uppercase tracking-wide text-faint">
                {t.task.coverage}
              </span>
              <Progress
                value={summary.coverage * 100}
                max={100}
                tone={coverageTone(summary.coverage, summary.coverage_threshold || 0.9)}
              />
              <div className="flex flex-wrap gap-4 text-xs text-muted">
                <span>
                  {t.task.risk}: {summary.risk.toFixed(2)}
                </span>
                <span>
                  {t.task.kind}: {summary.kind}
                </span>
                <span>
                  {t.task.last}: {formatDate(summary.last_event_at, locale)}
                </span>
              </div>
              {summary.corrected && <p className="text-xs text-muted">{t.task.correctedHint}</p>}
            </div>
          </Card>

          <Card>
            <CardHeader title={t.task.timeline} description={t.task.timelineHint} />
            <div className="scroll-thin overflow-x-auto p-4">
              <div className="min-w-[36rem]">
                <TurnTimeline
                  turns={detail.turns}
                  bounds={bounds}
                  selection={selection}
                  onSelect={onSelect}
                />
                <div className="mt-3 flex flex-col gap-2">
                  {detail.agents.map((agent) => (
                    <AgentLane
                      key={agent.id}
                      agent={agent}
                      detail={detail}
                      bounds={bounds}
                      selection={selection}
                      onSelect={onSelect}
                      toolResults={toolResults}
                    />
                  ))}
                </div>
              </div>
            </div>
          </Card>

          {partial.length > 0 && (
            <div role="status" className="p-2 text-xs text-warning">
              {t.task.indexLimit}
              {partial.map((event) => (
                <button
                  type="button"
                  key={event.id}
                  className="ml-2 font-mono underline"
                  onClick={() => onSelect({ kind: 'event', id: event.id })}
                >
                  {shortId(event.id)}
                </button>
              ))}
            </div>
          )}
          <TaskTrajectory
            projectId={summary.project_id}
            taskId={summary.id}
            onEvent={(id) => onSelect(id ? { kind: 'event', id } : null)}
          />

          <Card>
            <CardHeader
              title={t.task.agents}
              actions={
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => onSelect({ kind: 'agent', id: detail.agents[0]?.id || '' })}
                  disabled={detail.agents.length === 0}
                >
                  {t.task.detail}
                </Button>
              }
            />
            <ul className="divide-y text-xs">
              {detail.agents.length === 0 ? (
                <li className="p-3 text-muted">{t.task.noCalls}</li>
              ) : (
                detail.agents.map((agent) => (
                  <li key={agent.id} className="flex flex-wrap items-center gap-2 p-3">
                    <GitBranch className="size-3.5 text-accent" />
                    <button
                      className="font-medium hover:underline"
                      onClick={() => onSelect({ kind: 'agent', id: agent.id })}
                    >
                      {agent.kind}
                    </button>
                    <span className="font-mono text-faint">{shortId(agent.id)}</span>
                    <Badge>{agent.origin}</Badge>
                    <Badge tone={verdictTone(agent.verdict)}>
                      {t.task.verdicts[agent.verdict]}
                    </Badge>
                    <span className="text-muted">
                      {formatNumber(
                        detail.calls.filter((call) => call.agent_instance_id === agent.id).length,
                      )}{' '}
                      calls
                    </span>
                    {agent.parent_instance_id && (
                      <span className="text-faint">← {shortId(agent.parent_instance_id)}</span>
                    )}
                  </li>
                ))
              )}
            </ul>
          </Card>

          {(unresolved.length > 0 || unmatchedResults.length > 0) && (
            <Card>
              <CardHeader
                title={t.task.unresolvedLineage}
                description={t.task.unresolvedLineageHint}
                actions={
                  <Badge tone="warning">{unresolved.length + unmatchedResults.length}</Badge>
                }
              />
              <ul className="divide-y text-xs">
                {unresolved.map((assignment) => (
                  <li key={assignment.id} className="p-3">
                    <details>
                      <summary className="flex cursor-pointer flex-wrap items-center gap-2">
                        <Badge tone="warning">lineage</Badge>
                        <button
                          className="font-mono text-accent hover:underline"
                          onClick={() => onSelect({ kind: 'call', id: assignment.call_id })}
                        >
                          {shortId(assignment.call_id)}
                        </button>
                        <span className="text-muted">
                          {t.task.score}: {assignment.score.toFixed(2)}
                        </span>
                        <span className="text-faint">
                          {t.task.ruleVersion}: {assignment.rule_version}
                        </span>
                        <span className="ml-auto text-faint">
                          {formatDate(assignment.created_at, locale)}
                        </span>
                      </summary>
                      <div className="mt-2 flex flex-col gap-2 pl-4">
                        <AssignmentEvidence assignment={assignment} />
                      </div>
                    </details>
                  </li>
                ))}
                {unmatchedResults.map((result) => (
                  <li key={result.id} className="flex flex-wrap items-center gap-2 p-3">
                    <Badge tone="warning">tool result</Badge>
                    <span className="font-mono">{result.tool_call_id || '—'}</span>
                    <button
                      className="text-accent hover:underline"
                      type="button"
                      onClick={() => onSelect({ kind: 'event', id: result.id })}
                    >
                      {detail.events.find((event) => event.id === result.id)?.match_reason ||
                        result.status}
                    </button>
                    <span className="ml-auto text-faint">
                      {formatDate(result.created_at, locale)}
                    </span>
                  </li>
                ))}
              </ul>
            </Card>
          )}

          <Card>
            <CardHeader title={t.task.approvals} />
            <ul className="divide-y text-xs">
              {detail.approvals.length === 0 ? (
                <li className="p-3 text-muted">{t.task.noApprovals}</li>
              ) : (
                detail.approvals.map((approval) => (
                  <li key={approval.id}>
                    <button
                      className="flex w-full flex-wrap items-center gap-2 p-3 text-left hover:bg-sunken"
                      onClick={() => onSelect({ kind: 'approval', id: approval.id })}
                    >
                      <span className="font-mono">{shortId(approval.id)}</span>
                      <Badge>{approval.state}</Badge>
                      <span className="text-muted">{shortId(approval.invocation_hash)}</span>
                      <span className="ml-auto text-faint">
                        {formatDate(approval.created_at, locale)}
                      </span>
                    </button>
                  </li>
                ))
              )}
            </ul>
          </Card>

          <Card>
            <CardHeader title={t.task.findings} description={String(detail.findings.length)} />
            {detail.findings.length === 0 ? (
              <p className="p-4 text-sm text-muted">{t.task.noFindings}</p>
            ) : (
              <ul className="divide-y text-xs">
                {detail.findings.map((finding) => (
                  <li key={finding.id}>
                    <button
                      className="flex w-full flex-wrap items-center gap-2 p-3 text-left hover:bg-sunken"
                      onClick={() => onSelect({ kind: 'finding', id: finding.id })}
                    >
                      <SeverityBadge severity={finding.severity} />
                      <span className="font-mono">{finding.code}</span>
                      <span className="text-muted">
                        {finding.invariant} · {finding.transfer}
                      </span>
                      <span className="ml-auto text-faint">{finding.control}</span>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </Card>

          <Card>
            <CardHeader title={t.task.decisions} />
            <ul className="divide-y text-xs">
              {detail.decisions.map((decision) => (
                <li key={decision.id}>
                  <button
                    className="flex w-full flex-wrap items-center gap-2 p-3 text-left hover:bg-sunken"
                    onClick={() => onSelect({ kind: 'decision', id: decision.id })}
                  >
                    <SeverityBadge severity={decision.severity} />
                    <Badge tone={decision.blocked ? 'danger' : 'neutral'}>{decision.gate}</Badge>
                    <span className="font-mono">{decision.code || '—'}</span>
                    <span className="text-muted">{decision.reason}</span>
                    <span className="ml-auto text-faint">
                      {formatDate(decision.created_at, locale)}
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          </Card>

          <Card>
            <CardHeader
              title={t.task.events}
              actions={
                administrator ? (
                  <Button size="sm" variant="ghost" onClick={onTogglePayload}>
                    {showPayload ? t.task.shownView : t.task.rawView}
                  </Button>
                ) : undefined
              }
            />
            <ul className="divide-y text-xs">
              {detail.events.map((event) => (
                <li key={event.id}>
                  <button
                    className="flex w-full flex-col gap-1 p-2 text-left hover:bg-sunken"
                    onClick={() => onSelect({ kind: 'event', id: event.id })}
                  >
                    <span className="flex flex-wrap items-center gap-2">
                      <span className="num text-faint">#{event.seq}</span>
                      <Badge>{event.kind}</Badge>
                      <span className="text-muted">
                        {event.boundary} · {event.actor} · {shortId(event.agent_instance_id)}
                      </span>
                      <span className="ml-auto text-faint">
                        {formatDate(event.occurred_at, locale)}
                      </span>
                    </span>
                    {showPayload && event.payload ? (
                      <JsonView summary={event.kind} value={event.payload} />
                    ) : null}
                  </button>
                </li>
              ))}
            </ul>
          </Card>

          <Card>
            <CardHeader title={t.task.edges} description={t.task.edgesHint} />
            <div className="p-4">
              <GraphView
                nodes={Array.from(
                  new Set(detail.edges.flatMap((edge) => [edge.src, edge.dst])),
                ).map((id) => ({
                  id,
                  title: shortId(id),
                  subtitle: id.startsWith('act_')
                    ? t.task.action
                    : id.startsWith('agi_')
                      ? t.task.agent
                      : t.task.contentRef,
                }))}
                edges={detail.edges.map((edge, index) => ({
                  id: `edge-${index}`,
                  source: edge.src,
                  target: edge.dst,
                  label: edge.relation,
                }))}
                height={360}
              />
            </div>
          </Card>

          <Card>
            <CardHeader
              title={t.task.contentRefs}
              description={interpolate(t.task.contentRefsHint, {
                count: String(detail.content.length),
              })}
            />
            <ul className="grid gap-2 p-4 text-xs md:grid-cols-2">
              {detail.content.map((reference) => (
                <li key={reference.id}>
                  <button
                    className="flex w-full items-center gap-2 rounded bg-sunken px-2 py-1.5 text-left hover:bg-sunken/70"
                    onClick={() => onSelect({ kind: 'content', id: reference.id })}
                  >
                    <span className="font-mono text-[10px]">{shortId(reference.id)}</span>
                    <Badge>{reference.integrity}</Badge>
                    <Badge>{reference.confidentiality}</Badge>
                    <span className="ml-auto text-faint">{reference.size} B</span>
                  </button>
                </li>
              ))}
            </ul>
          </Card>
        </div>

        <aside className="xl:sticky xl:top-4 xl:self-start">
          <Card>
            <CardHeader
              title={t.task.detail}
              actions={
                selection ? (
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={t.common.close}
                    onClick={() => onSelect(null)}
                  >
                    <X aria-hidden className="size-4" />
                  </Button>
                ) : undefined
              }
            />
            <div className="flex flex-col gap-4 p-4 text-xs">
              {!selection ? (
                <p className="text-muted">{t.task.selectNode}</p>
              ) : (
                <NodeDetail
                  detail={detail}
                  selection={selection}
                  administrator={administrator}
                  canApprove={canApprove}
                  canReadContent={canReadContent}
                  grant={grant}
                  deny={deny}
                />
              )}
              {canConfigure && selection && ['turn', 'call', 'agent'].includes(selection.kind) && (
                <AnnotationForm
                  taskId={detail.summary.id}
                  selection={selection}
                  targets={targets}
                  annotate={annotate}
                />
              )}
              <div className="border-t pt-3">
                <h3 className="mb-2 text-[10px] uppercase tracking-wide text-faint">
                  {t.task.annotations}
                </h3>
                {detail.annotations.length === 0 ? (
                  <p className="text-muted">{t.task.annotationsEmpty}</p>
                ) : (
                  <ul className="flex flex-col gap-2">
                    {detail.annotations.map((annotation) => (
                      <li key={annotation.id} className="rounded bg-sunken px-2 py-1.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <Badge tone="warning">{t.task.annotationKinds[annotation.kind]}</Badge>
                          <span className="font-mono">{shortId(annotation.subject_id)}</span>
                          <span className="text-faint">→</span>
                          <span className="font-mono">{shortId(annotation.target_id)}</span>
                        </div>
                        <p className="mt-1 text-muted">{annotation.reason}</p>
                        <p className="mt-1 text-faint">
                          {annotation.actor_user_id} · {formatDate(annotation.created_at, locale)}
                        </p>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
              <div className="border-t pt-3">
                <h3 className="mb-2 text-[10px] uppercase tracking-wide text-faint">
                  {t.task.integrity}
                </h3>
                <ul className="flex flex-col gap-1.5">
                  <li className="flex items-center gap-2">
                    <Badge tone={integrityTone(detail.authority.status)}>
                      {integrityLabel(t, detail.authority.status)}
                    </Badge>
                    <span>{t.task.authority}</span>
                    <span className="ml-auto text-faint">
                      {integrityEventCount(t, detail.authority.events)}
                    </span>
                  </li>
                  {detail.integrity.map((entry) => (
                    <li key={entry.agent_instance_id} className="flex items-center gap-2">
                      <Badge tone={integrityTone(entry.status)}>
                        {integrityLabel(t, entry.status)}
                      </Badge>
                      <span className="font-mono">{shortId(entry.agent_instance_id)}</span>
                      <span className="ml-auto text-faint">
                        {integrityEventCount(t, entry.events)}
                      </span>
                    </li>
                  ))}
                </ul>
              </div>
            </div>
          </Card>
        </aside>
      </div>
    </div>
  );
}

function TurnTimeline({
  turns,
  bounds,
  selection,
  onSelect,
}: {
  turns: TaskDetail['turns'];
  bounds: { from: number; to: number };
  selection: Selection | null;
  onSelect: (selection: Selection) => void;
}) {
  const { t } = useLocale();
  if (turns.length === 0) return <p className="text-xs text-muted">{t.task.noCalls}</p>;
  return (
    <div>
      <div className="mb-1 flex items-center justify-between text-[10px] text-faint">
        <span>{t.task.timeline}</span>
        <span>
          #{turns[0].ordinal}–#{turns[turns.length - 1].ordinal}
        </span>
      </div>
      <div className="relative h-8 rounded bg-sunken">
        {turns.map((turn) => {
          const start = laneSeconds(turn.started_at);
          const end = turn.ended_at ? laneSeconds(turn.ended_at) : bounds.to;
          const left = leftPercent(start, bounds.from, bounds.to);
          const width = Math.max(0.5, spanPercent(start, end, bounds.from, bounds.to));
          const active = selection?.kind === 'turn' && selection.id === turn.id;
          return (
            <button
              key={turn.id}
              id={`turn-${turn.id}`}
              title={`#${turn.ordinal} ${turn.goal || ''}`}
              className={cn(
                'absolute top-1 bottom-1 overflow-hidden rounded border px-1 text-[10px] whitespace-nowrap',
                active
                  ? 'border-accent bg-accent/15 text-accent'
                  : 'border-line bg-surface text-muted hover:border-accent',
              )}
              style={{ left: `${left}%`, width: `${width}%` }}
              onClick={() => onSelect({ kind: 'turn', id: turn.id })}
            >
              #{turn.ordinal}
            </button>
          );
        })}
      </div>
    </div>
  );
}

function AgentLane({
  agent,
  detail,
  bounds,
  selection,
  onSelect,
  toolResults,
}: {
  agent: ConsoleAgentInstanceView;
  detail: TaskDetail;
  bounds: { from: number; to: number };
  selection: Selection | null;
  onSelect: (selection: Selection) => void;
  toolResults: Map<string, TaskDetail['tool_results'][number]>;
}) {
  const { t } = useLocale();
  const calls = detail.calls.filter((call) => call.agent_instance_id === agent.id);
  const tools = detail.tool_calls.filter((tool) => tool.agent_instance_id === agent.id);
  return (
    <div className="rounded-md border bg-surface">
      <button
        className="flex w-full flex-wrap items-center gap-2 border-b px-2 py-1.5 text-left text-[11px] hover:bg-sunken"
        onClick={() => onSelect({ kind: 'agent', id: agent.id })}
      >
        <GitBranch className="size-3 text-accent" />
        <span className="font-medium">{agent.kind}</span>
        <span className="font-mono text-faint">{shortId(agent.id)}</span>
        <Badge tone={verdictTone(agent.verdict)}>{t.task.verdicts[agent.verdict]}</Badge>
        <span className="ml-auto text-faint">
          {calls.length} calls · {tools.length} tools
        </span>
      </button>
      <div className="relative h-9">
        {calls.map((call) => {
          const start = laneSeconds(call.created_at);
          const end = start + Math.max(call.duration_ms, 1);
          const left = leftPercent(start, bounds.from, bounds.to);
          const width = Math.max(0.4, spanPercent(start, end, bounds.from, bounds.to));
          const active = selection?.kind === 'call' && selection.id === call.id;
          return (
            <button
              key={call.id}
              title={`${t.task.callDetail} ${shortId(call.id)} · ${call.public_model || call.upstream_model} · ${call.lane}/${call.purpose}`}
              className={cn(
                'absolute top-1 h-3 rounded-sm border',
                call.lane === 'side'
                  ? active
                    ? 'border-warning bg-warning'
                    : 'border-warning/60 bg-warning/30 hover:bg-warning/60'
                  : active
                    ? 'border-accent bg-accent'
                    : 'border-accent/60 bg-accent/30 hover:bg-accent/60',
              )}
              style={{ left: `${left}%`, width: `${width}%` }}
              onClick={() => onSelect({ kind: 'call', id: call.id })}
            />
          );
        })}
        {tools.map((tool) => {
          const at = laneSeconds(tool.created_at);
          const left = leftPercent(at, bounds.from, bounds.to);
          const active = selection?.kind === 'tool' && selection.id === tool.id;
          const result = toolResults.get(tool.id);
          return (
            <button
              key={tool.id}
              title={`${t.task.toolDetail} ${tool.name || tool.tool_call_id}`}
              className={cn(
                'absolute bottom-1 size-2.5 rotate-45 border',
                tool.lifecycle === 'blocked'
                  ? 'border-danger bg-danger/40'
                  : active
                    ? 'border-warning bg-warning'
                    : 'border-warning/60 bg-warning/30 hover:bg-warning/60',
              )}
              style={{ left: `calc(${left}% - 4px)` }}
              onClick={() => onSelect({ kind: 'tool', id: tool.id })}
              data-result={result ? 'matched' : undefined}
            />
          );
        })}
      </div>
    </div>
  );
}

function NodeDetail({
  detail,
  selection,
  administrator,
  canApprove,
  canReadContent,
  grant,
  deny,
}: {
  detail: TaskDetail;
  selection: Selection;
  administrator: boolean;
  canApprove: boolean;
  canReadContent: boolean;
  grant: {
    isPending: boolean;
    mutate: (variables: { approvalId: string; taskId: string }) => void;
  };
  deny: { isPending: boolean; mutate: (variables: { approvalId: string; taskId: string }) => void };
}) {
  const { t, locale } = useLocale();
  switch (selection.kind) {
    case 'turn': {
      const turn = detail.turns.find((value) => value.id === selection.id);
      if (!turn) return null;
      return (
        <section className="flex flex-col gap-2">
          <h3 className="font-semibold">{t.task.turnDetail}</h3>
          <Row label={t.task.goal} value={turn.goal || '—'} />
          <Row label={t.task.state} value={turn.state} />
          {turn.duplicate_count > 0 && (
            <Row label={t.task.duplicates} value={String(turn.duplicate_count)} />
          )}
          <Row label={t.task.startedAt} value={formatDate(turn.started_at, locale)} />
          <Row
            label={t.task.endedAt}
            value={turn.ended_at ? formatDate(turn.ended_at, locale) : '—'}
          />
          <div className="flex flex-wrap gap-2">
            <Button
              size="sm"
              variant="ghost"
              onClick={() =>
                document
                  .getElementById(`turn-${turn.id}`)
                  ?.scrollIntoView({ behavior: 'smooth', block: 'center' })
              }
            >
              {t.task.timeline}
            </Button>
          </div>
        </section>
      );
    }
    case 'call': {
      const call = detail.calls.find((value) => value.id === selection.id);
      if (!call) return null;
      const assignment = detail.assignments.find((value) => value.call_id === call.id);
      return (
        <section className="flex flex-col gap-2">
          <h3 className="font-semibold">{t.task.callDetail}</h3>
          <Row label="ID" value={shortId(call.id)} mono />
          <Row label={t.task.model} value={call.public_model || call.upstream_model} />
          <Row label={t.task.kind} value={call.operation} />
          <Row label={t.calls.lane} value={t.lanes[call.lane]} />
          <Row label={t.calls.purpose} value={t.classify.purposes[call.purpose]} />
          <Row label={t.task.state} value={call.state} />
          <Row label={t.calls.outcome} value={call.outcome || '—'} />
          {call.error_code && <Row label={t.task.error} value={call.error_code} />}
          <Row label={t.task.duration} value={`${call.duration_ms} ms`} />
          <Row label={t.task.firstToken} value={`${call.first_token_ms} ms`} />
          <Row
            label={t.task.tokens}
            value={`${formatNumber(call.input_tokens)} in · ${formatNumber(call.output_tokens)} out`}
          />
          {call.cost_micros != null && (
            <Row
              label={t.task.cost}
              value={`${(call.cost_micros / 1_000_000).toFixed(4)} ${call.currency}`}
            />
          )}
          <div className="border-t pt-2">
            <h4 className="mb-1 text-[10px] uppercase tracking-wide text-faint">
              {t.task.assignment}
            </h4>
            {assignment ? (
              <AssignmentEvidence assignment={assignment} />
            ) : (
              <p className="text-muted">{t.task.noAssignment}</p>
            )}
          </div>
          <Link
            className="text-accent hover:underline"
            to="/projects/$projectId/calls"
            params={{ projectId: detail.summary.project_id }}
            search={{ task_id: detail.summary.id }}
          >
            {t.task.viewCalls}
          </Link>
        </section>
      );
    }
    case 'agent': {
      const agent = detail.agents.find((value) => value.id === selection.id);
      if (!agent) return null;
      return (
        <section className="flex flex-col gap-2">
          <h3 className="font-semibold">{t.task.agentDetail}</h3>
          <Row label="ID" value={shortId(agent.id)} mono />
          <Row label={t.task.kind} value={agent.kind} />
          <Row label={t.agent.state} value={agent.state} />
          <Row label={t.task.verdict} value={t.task.verdicts[agent.verdict]} />
          <Row label={t.task.coverage} value={`${Math.round(agent.coverage * 100)}%`} />
          <Row label={t.task.risk} value={agent.risk.toFixed(2)} />
          <Row label={t.agent.events} value={formatNumber(agent.event_count)} />
          {agent.parent_instance_id && (
            <Row label={t.task.parent} value={shortId(agent.parent_instance_id)} mono />
          )}
        </section>
      );
    }
    case 'tool': {
      const tool = detail.tool_calls.find((value) => value.id === selection.id);
      if (!tool) return null;
      const result = matchedResults(detail.tool_results).get(tool.id);
      const rows = detail.decisions.filter((value) => value.action_id === tool.id);
      return (
        <section className="flex flex-col gap-2">
          <h3 className="font-semibold">{t.task.toolDetail}</h3>
          <Row label={t.task.name} value={tool.name || '—'} />
          <Row label={t.task.kind} value={tool.kind} />
          <Row label={t.task.lifecycle} value={tool.lifecycle} />
          <Row label={t.task.execution} value={tool.execution} />
          <Row label={t.task.target} value={tool.target || '—'} />
          <Row label={t.task.sink} value={tool.sink || '—'} />
          {tool.delegation_instance_id && (
            <Row label={t.task.delegated} value={shortId(tool.delegation_instance_id)} mono />
          )}
          {tool.error_code && <Row label={t.task.error} value={tool.error_code} />}
          {result && (
            <>
              <Row label={t.task.toolResult} value={result.status} />
              <Row label={t.task.contentID} value={shortId(result.result_content)} mono />
              <Row label={t.task.isError} value={String(result.is_error)} />
            </>
          )}
          {rows.length > 0 && (
            <div className="border-t pt-2">
              <h4 className="mb-1 text-[10px] uppercase tracking-wide text-faint">
                {t.task.decisions}
              </h4>
              <ul className="flex flex-col gap-1">
                {rows.map((decision) => (
                  <li key={decision.id} className="flex flex-wrap items-center gap-1">
                    <Badge tone={decision.blocked ? 'danger' : 'neutral'}>{decision.gate}</Badge>
                    <span className="font-mono">{decision.code || '—'}</span>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </section>
      );
    }
    case 'event': {
      const event = detail.events.find((value) => value.id === selection.id);
      if (!event) return null;
      return (
        <section className="flex flex-col gap-2">
          <h3 className="font-semibold">{t.task.eventDetail}</h3>
          <Row label={t.task.kind} value={event.kind} />
          <Row label={t.task.boundary} value={event.boundary} />
          <Row label={t.task.actor} value={event.actor} />
          <Row label={t.task.seq} value={`#${event.seq}`} />
          <Row label={t.task.time} value={formatDate(event.occurred_at, locale)} />
          {event.match_reason && <Row label={t.task.reason} value={event.match_reason} />}
          {event.value_index_partial && <p className="text-warning">{t.task.partialIndex}</p>}
          {event.result_overflow && <p className="text-warning">{t.task.tooManyResults}</p>}
          <TaskSlice detail={detail} anchor={event.id} backward />
          {administrator && event.payload ? (
            <JsonView summary={event.kind} value={event.payload} />
          ) : null}
        </section>
      );
    }
    case 'finding': {
      const finding = detail.findings.find((value) => value.id === selection.id);
      if (!finding) return null;
      return (
        <section className="flex flex-col gap-2">
          <h3 className="font-semibold">{t.task.findingDetail}</h3>
          <Row label={t.task.code} value={finding.code} mono />
          <Row label={t.task.verdict} value={finding.severity} />
          <Row label={t.task.invariant} value={finding.invariant} />
          <Row label={t.task.transfer} value={finding.transfer} />
          <Row label={t.task.control} value={finding.control} />
          {finding.origin && <Row label={t.task.origin} value={finding.origin} />}
          {finding.event_id && <TaskSlice detail={detail} anchor={finding.event_id} backward />}
        </section>
      );
    }
    case 'decision': {
      const decision = detail.decisions.find((value) => value.id === selection.id);
      if (!decision) return null;
      return (
        <section className="flex flex-col gap-2">
          <h3 className="font-semibold">{t.task.decisionDetail}</h3>
          <Row label={t.task.gate} value={decision.gate} />
          <Row label={t.task.blocked} value={String(decision.blocked)} />
          <Row label={t.task.code} value={decision.code || '—'} />
          <Row label={t.task.reason} value={decision.reason || '—'} />
          <JsonView summary={t.task.checks} value={decision.checks} />
        </section>
      );
    }
    case 'content': {
      return (
        <>
          <ContentDetail detail={detail} contentId={selection.id} canReadContent={canReadContent} />
          <TaskSlice detail={detail} anchor={selection.id} backward={false} />
        </>
      );
    }
    case 'approval': {
      const approval = detail.approvals.find((value) => value.id === selection.id);
      if (!approval) return null;
      return (
        <section className="flex flex-col gap-2">
          <h3 className="font-semibold">{t.task.approvalDetail}</h3>
          <Row label={t.task.state} value={approval.state} />
          <Row label={t.task.hash} value={shortId(approval.invocation_hash)} mono />
          <Row label={t.task.approver} value={approval.approver || '—'} />
          <Row label={t.task.expires} value={approval.expires_at || '—'} />
          {approvalDecidable(canApprove, approval.state, grant.isPending || deny.isPending) && (
            <div className="flex gap-2">
              <Button
                size="sm"
                variant="primary"
                disabled={grant.isPending || deny.isPending}
                onClick={() => grant.mutate({ approvalId: approval.id, taskId: approval.task_id })}
              >
                {t.task.grant}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                disabled={grant.isPending || deny.isPending}
                onClick={() => deny.mutate({ approvalId: approval.id, taskId: approval.task_id })}
              >
                {t.task.deny}
              </Button>
            </div>
          )}
        </section>
      );
    }
  }
}

function AssignmentEvidence({ assignment }: { assignment: TaskDetail['assignments'][number] }) {
  const { t } = useLocale();
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={assignment.unresolved ? 'warning' : 'accent'}>{assignment.origin}</Badge>
        <span>
          {t.task.score}: {assignment.score.toFixed(2)}
        </span>
        {assignment.delegation && <Badge>{t.task.delegated}</Badge>}
        <span className="font-mono text-faint">{assignment.rule_version}</span>
        <span className="text-faint">
          {t.task.duration}: {(assignment.duration_micros / 1000).toFixed(2)} ms
        </span>
      </div>
      {assignment.reasons ? <JsonView summary={t.task.reasons} value={assignment.reasons} /> : null}
      {assignment.candidates ? (
        <JsonView summary={t.task.candidates} value={assignment.candidates} />
      ) : null}
    </div>
  );
}

function ContentDetail({
  detail,
  contentId,
  canReadContent,
}: {
  detail: TaskDetail;
  contentId: string;
  canReadContent: boolean;
}) {
  const { t } = useLocale();
  const query = useGetTaskContent(detail.summary.project_id, detail.summary.id, contentId, {
    query: { enabled: canReadContent },
  });
  if (!canReadContent) {
    return <p className="text-muted">{t.task.contentAdminOnly}</p>;
  }
  return (
    <section className="flex flex-col gap-2">
      <h3 className="font-semibold">{t.task.contentBody}</h3>
      <Row label="ID" value={shortId(contentId)} mono />
      <QueryState query={query} loading={<Skeleton className="h-20" />}>
        {(value) => (
          <>
            <Row label={t.task.mediaType} value={value.media_type} />
            <pre className="max-h-80 overflow-auto whitespace-pre-wrap rounded bg-sunken p-2 font-mono text-[11px]">
              {value.content}
            </pre>
          </>
        )}
      </QueryState>
    </section>
  );
}

function AnnotationForm({
  taskId,
  selection,
  targets,
  annotate,
}: {
  taskId: string;
  selection: Selection;
  targets: { id: string; goal: string }[];
  annotate: AnnotationMutation;
}) {
  const { t } = useLocale();
  const [kind, setKind] = useState<AnnotationKind>('reassign');
  const [target, setTarget] = useState('');
  const [reason, setReason] = useState('');
  const subjectType =
    kind === 'merge' ? 'task' : selection.kind === 'agent' ? 'agent_instance' : selection.kind;
  const subjectId = kind === 'merge' ? taskId : selection.id;
  const ready = target !== '' && reason.trim() !== '' && !annotate.isPending;
  return (
    <div className="flex flex-col gap-2 border-t pt-3">
      <h3 className="text-[10px] uppercase tracking-wide text-faint">{t.task.annotation}</h3>
      <p className="text-muted">{t.task.annotationHint}</p>
      <Select
        aria-label={t.task.annotation}
        value={kind}
        onValueChange={(value) => setKind(value as AnnotationKind)}
        options={[
          { value: 'reassign', label: t.task.annotationKinds.reassign },
          { value: 'split', label: t.task.annotationKinds.split },
          { value: 'merge', label: t.task.annotationKinds.merge },
        ]}
      />
      <Select
        aria-label={t.task.targetTask}
        value={target}
        onValueChange={setTarget}
        placeholder={t.task.targetTask}
        options={targets.map((task) => ({
          value: task.id,
          label: `${task.goal || shortId(task.id)} · ${shortId(task.id)}`,
        }))}
      />
      <Input aria-label={t.task.subject} value={subjectId} readOnly className="font-mono" />
      <Input
        aria-label={t.task.reason}
        placeholder={t.task.reasonPlaceholder}
        value={reason}
        maxLength={500}
        onChange={(event) => setReason(event.target.value)}
      />
      <Button
        size="sm"
        variant="primary"
        disabled={!ready}
        loading={annotate.isPending}
        onClick={() =>
          annotate.mutate({
            kind,
            subject_type: subjectType as ConsoleAnnotationInput['subject_type'],
            subject_id: subjectId,
            target_id: target,
            reason: reason.trim(),
          })
        }
      >
        {t.task.apply}
      </Button>
      {targets.length === 0 && <p className="text-muted">{t.task.noTargets}</p>}
    </div>
  );
}

function Row({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex items-start justify-between gap-3">
      <span className="text-faint">{label}</span>
      <span className={cn('text-right break-all', mono && 'font-mono')}>{value}</span>
    </div>
  );
}

function leftPercent(start: number, from: number, to: number): number {
  if (to <= from) return 0;
  return Math.max(0, Math.min(100, ((start - from) / (to - from)) * 100));
}
