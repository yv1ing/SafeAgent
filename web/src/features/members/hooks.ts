import {
  addMember,
  getListMembersQueryKey,
  removeMember,
  updateMemberRole,
} from '../../api/generated/members/members';
import type {
  ConsoleAddMemberInputRole,
  ConsoleUpdateMemberInputRole,
} from '../../api/generated/models';
import { useLocale } from '../../i18n';
import { useConsoleMutation } from '../../lib/mutation';

export function useMemberMutations(projectId: string) {
  const { t } = useLocale();
  const invalidates = [getListMembersQueryKey(projectId)];
  return {
    add: useConsoleMutation({
      mutationFn: ({ userId, role }: { userId: string; role: string }) =>
        addMember(projectId, { user_id: userId, role: role as ConsoleAddMemberInputRole }),
      invalidates,
      success: t.common.saved,
    }),
    updateRole: useConsoleMutation({
      mutationFn: ({ userId, role }: { userId: string; role: string }) =>
        updateMemberRole(projectId, userId, { role: role as ConsoleUpdateMemberInputRole }),
      invalidates,
      success: t.members.roleSaved,
    }),
    remove: useConsoleMutation({
      mutationFn: (userId: string) => removeMember(projectId, userId),
      invalidates,
      success: t.common.saved,
    }),
  };
}
