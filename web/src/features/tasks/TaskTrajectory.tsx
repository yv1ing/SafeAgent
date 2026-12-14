import { Link } from '@tanstack/react-router';
import type { ConsoleTaskDetailView } from '../../api/generated/models';
import {
  useGetTaskTrajectory,
  useGetTaskWhy,
  useGetTaskBlast,
} from '../../api/generated/tasks/tasks';
import { QueryState } from '../../components/feedback/QueryState';
import { Badge } from '../../components/ui/badge';
import { Card, CardHeader } from '../../components/ui/card';
import { Skeleton } from '../../components/ui/skeleton';
import { useLocale } from '../../i18n';
import { formatDate, shortId } from '../../lib/format';

export function TaskTrajectory({
  projectId,
  taskId,
  onEvent,
}: {
  projectId: string;
  taskId: string;
  onEvent: (id?: string) => void;
}) {
  const { t, locale } = useLocale();
  const query = useGetTaskTrajectory(projectId, taskId);
  function endpoint(owner: string, id: string, name?: string, event?: string) {
    const label = (
      <span title={id} className="break-all font-mono">
        {name || shortId(id.replace(/^act_model_/, ''))} · {shortId(owner)}
      </span>
    );
    if (owner === taskId)
      return event ? (
        <button
          type="button"
          title={event}
          className="text-accent hover:underline"
          onClick={() => onEvent(event)}
        >
          {label}
        </button>
      ) : (
        label
      );
    return (
      <Link
        className="text-accent hover:underline"
        to="/projects/$projectId/tasks/$taskId"
        params={{ projectId, taskId: owner }}
        onClick={() => onEvent()}
      >
        {label}
      </Link>
    );
  }
  return (
    <QueryState query={query} loading={<Skeleton className="h-20" />}>
      {({ items, truncated }) => (
        <Card>
          <CardHeader title={t.task.trajectory} description={t.task.trajectoryHint} />
          {truncated && (
            <p role="status" className="px-4 py-2 text-xs text-warning">
              {t.task.trajectoryLimit}
            </p>
          )}
          {!items.length && <p className="p-4 text-xs text-muted">{t.task.trajectoryEmpty}</p>}
          <ol className="scroll-thin max-h-80 divide-y overflow-y-auto text-xs">
            {items.map((link) => (
              <li key={link.event_id + link.source_id} className="flex flex-col gap-2 p-4">
                <div className="flex flex-wrap items-center gap-2">
                  <time className="text-muted" dateTime={link.created_at}>
                    {formatDate(link.created_at, locale)}
                  </time>
                  <Badge tone="neutral">
                    {link.relation === 'prior_result_match'
                      ? t.task.valueMatch
                      : t.task.continuation}
                  </Badge>
                  <span className="text-muted">{link.origin}</span>
                  {link.lifecycle && <Badge tone="neutral">{link.lifecycle}</Badge>}
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  {endpoint(
                    link.source_task_id,
                    link.source_id,
                    link.source_tool,
                    link.source_event_id,
                  )}
                  <span aria-hidden>→</span>
                  {endpoint(link.task_id, link.target_id, link.target_tool, link.event_id)}
                </div>
              </li>
            ))}
          </ol>
        </Card>
      )}
    </QueryState>
  );
}

export function TaskSlice({
  detail,
  anchor,
  backward,
}: {
  detail: ConsoleTaskDetailView;
  anchor: string;
  backward: boolean;
}) {
  const { t } = useLocale();
  const { project_id: projectId, id: taskId } = detail.summary;
  const why = useGetTaskWhy(projectId, taskId, anchor, { query: { enabled: backward } });
  const blast = useGetTaskBlast(projectId, taskId, anchor, { query: { enabled: !backward } });
  const nodes = new Map<string, string>();
  for (const ref of detail.content) nodes.set(ref.id, ref.role);
  for (const tool of detail.tool_calls) nodes.set(tool.id, tool.name);
  for (const event of detail.events) nodes.set(event.id, event.kind);
  function node(id: string) {
    return (
      <span className="break-all" title={id}>
        {nodes.get(id)}{' '}
        <span className="font-mono text-faint">
          {shortId(id.replace(/^act_(tool|model)_/, ''))}
        </span>
      </span>
    );
  }
  return (
    <div className="border-t pt-3">
      <h4 className="mb-1 font-semibold">{backward ? t.task.why : t.task.blast}</h4>
      <QueryState query={backward ? why : blast} loading={<Skeleton className="h-10" />}>
        {({ items }) =>
          items.length === 0 ? (
            <p className="text-muted">{t.task.noLinks}</p>
          ) : (
            <ol className="max-h-72 overflow-y-auto divide-y">
              {items.map((edge) => (
                <li className="py-2" key={[edge.src, edge.dst, edge.relation].join('/')}>
                  <Badge>{edge.relation}</Badge>
                  <div>
                    {node(edge.src)} → {node(edge.dst)}
                  </div>
                  {edge.source_task_id && edge.source_task_id !== taskId && (
                    <Link
                      to="/projects/$projectId/tasks/$taskId"
                      params={{ projectId, taskId: edge.source_task_id }}
                      className="font-mono text-accent"
                    >
                      {shortId(edge.source_task_id)}
                    </Link>
                  )}
                </li>
              ))}
            </ol>
          )
        }
      </QueryState>
    </div>
  );
}
