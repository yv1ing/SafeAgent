import { errorCode } from '../api/client.ts';
import type { Messages } from './messages';

export function interpolate(template: string, values: Record<string, string | number>) {
  return template.replace(/\{(\w+)\}/g, (match, name: string) =>
    name in values ? String(values[name]) : match,
  );
}

export function errorMessage(t: Messages, error: unknown) {
  const code = errorCode(error);
  return code in t.errors ? t.errors[code as keyof Messages['errors']] : t.errors.internal_error;
}

export function findingLabel(t: Messages, code: string) {
  return code in t.findingCodes
    ? t.findingCodes[code as keyof Messages['findingCodes']]
    : t.findingCodes.unknown;
}
