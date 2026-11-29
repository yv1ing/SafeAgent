import { useState } from 'react';
import { discoverChannelModels, useListChannels } from '../../../api/generated/channels/channels';
import { useListProviders } from '../../../api/generated/providers/providers';
import type {
  ConsoleCatalogModelInputKind,
  ConsoleDiscoveryView,
} from '../../../api/generated/models';
import { Callout } from '../../../components/feedback/Callout';
import { FormDialog } from '../../../components/form/FormDialog';
import { Badge } from '../../../components/ui/badge';
import { Button } from '../../../components/ui/button';
import { Select } from '../../../components/ui/select';
import { Switch } from '../../../components/ui/switch';
import { Textarea } from '../../../components/ui/textarea';
import { errorMessage, interpolate, useLocale } from '../../../i18n';
import { currencies } from '../../../lib/currency';
import { useConsoleMutation } from '../../../lib/mutation';
import { discoveryFormats, parseEndpointCatalog } from '../../providers/endpoints';
import { useCreateModelBatch, useModels } from '../hooks';
import { modelBatchInputs } from '../models';
import { splitNames } from '../../../lib/names';

const kinds: ConsoleCatalogModelInputKind[] = ['generation', 'embedding', 'moderation'];

export function ImportModelsDialog({ onClose }: { onClose: () => void }) {
  const { t } = useLocale();
  const providers = useListProviders();
  const channels = useListChannels();
  const providerRows = providers.data ?? [];
  const [providerId, setProviderId] = useState('');
  const [channelId, setChannelId] = useState('');
  const [format, setFormat] = useState('');
  const [discovered, setDiscovered] = useState<string[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [manual, setManual] = useState('');
  const [kind, setKind] = useState<ConsoleCatalogModelInputKind>('generation');
  const [currency, setCurrency] = useState('USD');
  const [enabled, setEnabled] = useState(true);
  const [discoveryError, setDiscoveryError] = useState<unknown>(null);
  const createModels = useCreateModelBatch();
  const discover = useConsoleMutation<{ channelId: string; format: string }, ConsoleDiscoveryView>({
    mutationFn: ({ channelId: target, format: entry }) =>
      discoverChannelModels(target, { format: entry }),
    invalidates: [],
  });
  const effectiveProviderId = providerRows.some((entry) => entry.id === providerId)
    ? providerId
    : (providerRows[0]?.id ?? '');
  const catalogModels = useModels({ providerId: effectiveProviderId || undefined });
  const existingNames = new Set((catalogModels.data ?? []).map((model) => model.upstream_name));
  const provider = providerRows.find((entry) => entry.id === effectiveProviderId);
  const endpoints = parseEndpointCatalog(provider?.endpoints);
  const formats = endpoints ? discoveryFormats(endpoints) : [];
  const channelRows = (channels.data ?? []).filter(
    (channel) => channel.provider_id === effectiveProviderId && !channel.deleted_at,
  );
  const effectiveChannel = channelRows.some((channel) => channel.id === channelId)
    ? channelId
    : (channelRows[0]?.id ?? '');
  const effectiveFormat = formats.includes(format) ? format : (formats[0] ?? '');
  const candidates = Array.from(new Set([...discovered, ...splitNames(manual)]));
  const available = candidates.filter((name) => !existingNames.has(name));
  const skipped = candidates.length - available.length;
  const selectedNames = available.filter((name) => selected.includes(name));
  const toggle = (name: string) =>
    setSelected(
      selected.includes(name) ? selected.filter((entry) => entry !== name) : [...selected, name],
    );
  const runDiscovery = () => {
    if (effectiveChannel === '' || effectiveFormat === '') return;
    setDiscoveryError(null);
    discover.mutate(
      { channelId: effectiveChannel, format: effectiveFormat },
      {
        onSuccess: (view) => {
          const names = view.models ?? [];
          setDiscovered(names);
          setSelected(names);
        },
        onError: (error) => setDiscoveryError(error),
      },
    );
  };
  return (
    <FormDialog
      open
      wide
      onOpenChange={(open) => !open && onClose()}
      title={t.models.importTitle}
      description={t.models.importHint}
      submitLabel={t.models.importSelected}
      pending={createModels.isPending}
      disabled={selectedNames.length === 0}
      onSubmit={() =>
        createModels.mutate(
          {
            models: modelBatchInputs(effectiveProviderId, selectedNames, {
              kind,
              currency,
              enabled,
            }),
          },
          { onSuccess: onClose },
        )
      }
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Select
          aria-label={t.models.provider}
          value={effectiveProviderId}
          options={providerRows.map((entry) => ({ value: entry.id, label: entry.label }))}
          onValueChange={(value) => {
            setProviderId(value);
            setDiscovered([]);
            setSelected([]);
          }}
        />
        <Select
          aria-label={t.models.importChannel}
          value={effectiveChannel}
          options={channelRows.map((channel) => ({ value: channel.id, label: channel.name }))}
          onValueChange={setChannelId}
        />
        <Select
          aria-label={t.models.formats}
          value={effectiveFormat}
          options={formats.map((entry) => ({ value: entry, label: entry }))}
          onValueChange={setFormat}
        />
        <Button
          loading={discover.isPending}
          disabled={effectiveChannel === '' || formats.length === 0}
          onClick={runDiscovery}
        >
          {t.models.importDiscover}
        </Button>
      </div>
      {channelRows.length === 0 && <Callout tone="warning">{t.models.importNoChannels}</Callout>}
      {discoveryError !== null && (
        <Callout tone="danger">{errorMessage(t, discoveryError)}</Callout>
      )}
      {skipped > 0 && (
        <p className="text-xs text-faint">
          {interpolate(t.models.importSkipped, { count: skipped })}
        </p>
      )}
      {available.length > 0 ? (
        <ul className="scroll-thin flex max-h-56 flex-col gap-1 overflow-y-auto rounded-md border p-2">
          {available.map((name) => (
            <li key={name}>
              <label className="flex cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-sm hover:bg-sunken">
                <input
                  type="checkbox"
                  className="size-3.5 accent-accent"
                  checked={selected.includes(name)}
                  onChange={() => toggle(name)}
                />
                <span className="font-mono">{name}</span>
              </label>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-sm text-muted">{t.models.importEmpty}</p>
      )}
      <Textarea
        aria-label={t.models.importManual}
        spellCheck={false}
        className="min-h-16 font-mono text-xs"
        placeholder={t.models.importManualHint}
        value={manual}
        onChange={(event) => setManual(event.target.value)}
      />
      <div className="grid gap-3 sm:grid-cols-2">
        <Select
          aria-label={t.models.kind}
          value={kind}
          options={kinds.map((entry) => ({ value: entry, label: t.models.kinds[entry] }))}
          onValueChange={(value) => setKind(value as ConsoleCatalogModelInputKind)}
        />
        <Select
          aria-label={t.models.currency}
          value={currency}
          options={currencies.map((entry) => ({ value: entry, label: entry }))}
          onValueChange={setCurrency}
        />
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-xs text-faint">
          {interpolate(t.models.importCount, { count: selectedNames.length })}
        </span>
        <div className="flex flex-wrap items-center gap-2">
          <Badge>{t.models.kinds[kind]}</Badge>
          <label className="flex items-center gap-2 text-sm">
            <Switch checked={enabled} onCheckedChange={setEnabled} />
            {t.common.enabled}
          </label>
        </div>
      </div>
    </FormDialog>
  );
}
