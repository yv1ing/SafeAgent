import { useState } from 'react';
import type { ConsoleMemberView } from '../../../api/generated/models';
import { useListUsers } from '../../../api/generated/users/users';
import { Field } from '../../../components/form/Field';
import { FormDialog } from '../../../components/form/FormDialog';
import { Select } from '../../../components/ui/select';
import { useLocale } from '../../../i18n';

export function AddMemberDialog({
  members,
  pending,
  onSubmit,
  onClose,
}: {
  members: ConsoleMemberView[];
  pending: boolean;
  onSubmit: (input: { userId: string; role: string }) => void;
  onClose: () => void;
}) {
  const { t } = useLocale();
  const users = useListUsers();
  const [userId, setUserId] = useState('');
  const [role, setRole] = useState('viewer');
  const candidates = (users.data ?? []).filter(
    (user) => !user.disabled && !members.some((member) => member.user_id === user.id),
  );
  return (
    <FormDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={t.members.add}
      submitLabel={t.members.add}
      pending={pending}
      disabled={userId === ''}
      onSubmit={() => onSubmit({ userId, role })}
    >
      <Field
        label={t.members.user}
        hint={users.isSuccess && candidates.length === 0 ? t.members.allAdded : undefined}
      >
        {(id) => (
          <Select
            id={id}
            value={userId}
            onValueChange={setUserId}
            placeholder={t.members.user}
            options={candidates.map((user) => ({ value: user.id, label: user.username }))}
          />
        )}
      </Field>
      <Field label={t.members.role} hint={t.members.roleHint}>
        {(id) => (
          <Select
            id={id}
            value={role}
            onValueChange={setRole}
            options={[
              { value: 'viewer', label: t.members.roles.viewer },
              { value: 'approver', label: t.members.roles.approver },
              { value: 'admin', label: t.members.roles.admin },
            ]}
          />
        )}
      </Field>
    </FormDialog>
  );
}
