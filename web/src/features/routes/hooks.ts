import { useQuery } from '@tanstack/react-query';
import {
  createRoute,
  deleteRoute,
  getGetRouteQueryKey,
  getListRoutesQueryKey,
  listRoutes,
  restoreRoute,
  updateRoute,
} from '../../api/generated/routes/routes';
import type {
  ConsoleCatalogModelView,
  ConsoleCreateRouteInput,
  ConsoleRouteView,
  ConsoleUpdateRouteInput,
} from '../../api/generated/models';
import { getGetProjectQueryKey } from '../../api/generated/projects/projects';
import { useLocale } from '../../i18n';
import { keyPattern, useConsoleMutation } from '../../lib/mutation';
import { manualAliases, routeTargetsInput } from './targets';

const channelKeys = keyPattern(/^\/console\/api\/channels(?:\/[^/]+)?$/);

function routeInvalidations(projectId: string, routeId?: string) {
  return [
    getListRoutesQueryKey(projectId),
    channelKeys,
    ...(routeId ? [getGetRouteQueryKey(projectId, routeId)] : []),
  ];
}

export function useRoutes(projectId: string, includeDeleted: boolean) {
  const params = includeDeleted ? { include_deleted: true } : undefined;
  return useQuery<ConsoleRouteView[]>({
    queryKey: getListRoutesQueryKey(projectId, params),
    queryFn: () => listRoutes(projectId, params),
  });
}

export function useRouteMutations(projectId: string) {
  const { t } = useLocale();
  return {
    create: useConsoleMutation<ConsoleCreateRouteInput, ConsoleRouteView>({
      mutationFn: (input) => createRoute(projectId, input),
      invalidates: routeInvalidations(projectId),
      success: t.common.created,
    }),
    update: useConsoleMutation<
      { routeId: string; input: ConsoleUpdateRouteInput },
      ConsoleRouteView
    >({
      mutationFn: ({ routeId, input }) => updateRoute(projectId, routeId, input),
      invalidates: routeInvalidations(projectId),
      success: t.common.saved,
    }),
    remove: useConsoleMutation<string, void>({
      mutationFn: (routeId) => deleteRoute(projectId, routeId),
      invalidates: [...routeInvalidations(projectId), getGetProjectQueryKey(projectId)],
      success: t.common.deleted,
    }),
    restore: useConsoleMutation<string, ConsoleRouteView>({
      mutationFn: (routeId) => restoreRoute(projectId, routeId),
      invalidates: routeInvalidations(projectId),
      success: t.routes.restored,
    }),
  };
}

export interface ToggleRouteVariables {
  route: ConsoleRouteView;
  enabled: boolean;
}

export function useToggleRoute(projectId: string) {
  const { t } = useLocale();
  return useConsoleMutation<ToggleRouteVariables, ConsoleRouteView>({
    mutationFn: ({ route, enabled }) =>
      updateRoute(projectId, route.id, {
        name: route.name,
        enabled,
        aliases: manualAliases(route),
        targets: routeTargetsInput(route),
        version: route.version,
      }),
    invalidates: routeInvalidations(projectId),
    success: t.common.saved,
  });
}

export interface RouteFromModel {
  model: ConsoleCatalogModelView;
  channelId: string;
}

export function useRoutesFromModels(projectId: string) {
  const { t } = useLocale();
  return useConsoleMutation<RouteFromModel[], number>({
    mutationFn: async (items) => {
      for (const item of items) {
        await createRoute(projectId, {
          name: item.model.upstream_name,
          targets: [{ channel_id: item.channelId, model_id: item.model.id, enabled: true }],
        });
      }
      return items.length;
    },
    invalidates: routeInvalidations(projectId),
    success: t.routes.fromModelsDone,
  });
}
