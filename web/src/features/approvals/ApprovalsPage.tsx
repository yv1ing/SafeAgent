import { Link } from '@tanstack/react-router';
import { useState } from 'react';
import type { ConsoleApprovalQueueItemView } from '../../api/generated/models';
import {
  denyProjectApproval,
  getListApprovalsQueryKey,
  grantProjectApproval,
  useListApprovals,
} from '../../api/generated/approvals/approvals';
import { denyApproval, grantApproval } from '../../api/generated/tasks/tasks';
import { useProjectId, useProjectPermissions } from '../../app/context';
import { Callout } from '../../components/feedback/Callout';
import { QueryState } from '../../components/feedback/QueryState';
import { Page } from '../../components/layout/Page';
import { PageHeader } from '../../components/layout/PageHeader';
import { Badge } from '../../components/ui/badge';
import { Button } from '../../components/ui/button';
import { Card } from '../../components/ui/card';
import { Empty } from '../../components/ui/empty';
import { Skeleton } from '../../components/ui/skeleton';
import { errorMessage, useLocale } from '../../i18n';
import { formatDate } from '../../lib/format';
import { useConsoleMutation } from '../../lib/mutation';

type Decision = { item: ConsoleApprovalQueueItemView; approve: boolean };

export function ApprovalsPage() {
  const { t, locale } = useLocale();
  const projectId = useProjectId();
  const { canApprove } = useProjectPermissions();
  const query = useListApprovals(projectId, { query: { enabled: canApprove } });
  const [pendingID, setPendingID] = useState('');

  const decide = useConsoleMutation({
    mutationFn: async ({ item, approve }: Decision) => {
      const action = () => {
        if (item.task_id) {
          return approve
            ? grantApproval(projectId, item.task_id, item.id)
            : denyApproval(projectId, item.task_id, item.id);
        }
        return approve
          ? grantProjectApproval(projectId, item.id)
          : denyProjectApproval(projectId, item.id);
      };
      setPendingID(item.id);
      try {
        await action();
      } finally {
        setPendingID('');
      }
    },
    invalidates: [getListApprovalsQueryKey(projectId)],
    success: t.common.saved,
  });

  if (!canApprove) {
    return (
      <Page>
        <PageHeader title={t.approvals.title} description={t.approvals.description} />
        <Callout tone="info">{t.approvals.noAccess}</Callout>
      </Page>
    );
  }

  return (
    <Page>
      <PageHeader title={t.approvals.title} description={t.approvals.description} />
      <Card>
        <QueryState query={query} loading={<Skeleton className="h-48" />}>
          {(items) =>
            items.length === 0 ? (
              <Empty title={t.approvals.emptyTitle} description={t.approvals.emptyHint} />
            ) : (
              <ul className="divide-y text-xs">
                {items.map((item) => (
                  <li key={item.id} className="flex flex-col gap-2 p-3">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge tone={item.kind === 'policy.change' ? 'warning' : 'accent'}>
                        {t.approvals.kinds[item.kind as 'task.action' | 'policy.change']}
                      </Badge>
                      <span className="font-mono">{item.id}</span>
                      {item.policy_version ? (
                        <span className="text-muted">
                          {t.approvals.policyVersion.replace(
                            '{version}',
                            String(item.policy_version),
                          )}
                        </span>
                      ) : null}
                      {item.task_id && (
                        <Link
                          className="text-accent hover:underline"
                          to="/projects/$projectId/tasks/$taskId"
                          params={{ projectId, taskId: item.task_id }}
                        >
                          {t.approvals.openTask}
                        </Link>
                      )}
                      <span className="ml-auto text-faint">
                        {formatDate(item.created_at, locale)}
                      </span>
                    </div>
                    <div className="flex flex-wrap items-center gap-2 text-muted">
                      <span>
                        {t.approvals.requestedBy}: {item.requested_by || '—'}
                      </span>
                      <span className="font-mono text-faint">{item.invocation_hash}</span>
                    </div>
                    <div className="flex gap-2">
                      <Button
                        size="sm"
                        variant="primary"
                        loading={pendingID === item.id}
                        onClick={() => decide.mutate({ item, approve: true })}
                      >
                        {t.approvals.approve}
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={pendingID === item.id}
                        onClick={() => decide.mutate({ item, approve: false })}
                      >
                        {t.approvals.deny}
                      </Button>
                    </div>
                  </li>
                ))}
              </ul>
            )
          }
        </QueryState>
        {decide.isError && (
          <p className="border-t px-4 py-3 text-sm text-danger">{errorMessage(t, decide.error)}</p>
        )}
      </Card>
    </Page>
  );
}
