import { useMutation, useQueryClient, type Query, type QueryKey } from '@tanstack/react-query';
import { toast } from 'sonner';
import { errorMessage, useLocale } from '../i18n';

type Invalidation = QueryKey | ((query: Query) => boolean);

// A generated query key is one path segment, so a parent prefix never matches its children. Filters
// such as list plus detail queries therefore match on the whole first key instead.
export function keyPattern(pattern: RegExp): (query: Query) => boolean {
  return (query) => {
    const [key] = query.queryKey;
    return typeof key === 'string' && pattern.test(key);
  };
}

export function useConsoleMutation<TVariables, TResult>({
  mutationFn,
  invalidates,
  success,
}: {
  mutationFn: (variables: TVariables) => Promise<TResult>;
  invalidates: Invalidation[];
  success?: string;
}) {
  const queryClient = useQueryClient();
  const { t } = useLocale();
  return useMutation({
    mutationFn,
    onSuccess: async () => {
      await Promise.all(
        invalidates.map((target) =>
          typeof target === 'function'
            ? queryClient.invalidateQueries({ predicate: target })
            : queryClient.invalidateQueries({ queryKey: target }),
        ),
      );
      if (success) toast.success(success);
    },
    onError: (error) => toast.error(errorMessage(t, error)),
  });
}
