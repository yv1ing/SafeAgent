import {
  ConsoleCallViewLane,
  type ConsoleCallViewLane as CallLane,
} from '../../api/generated/models/consoleCallViewLane.ts';
import {
  ConsoleCallViewOperation,
  type ConsoleCallViewOperation as CallOperation,
} from '../../api/generated/models/consoleCallViewOperation.ts';
import {
  ConsoleCallViewOutcome,
  type ConsoleCallViewOutcome as CallOutcome,
} from '../../api/generated/models/consoleCallViewOutcome.ts';
import {
  ConsoleCallViewPurpose,
  type ConsoleCallViewPurpose as CallPurpose,
} from '../../api/generated/models/consoleCallViewPurpose.ts';
import {
  ConsoleCallViewState,
  type ConsoleCallViewState as CallState,
} from '../../api/generated/models/consoleCallViewState.ts';

export type { CallLane, CallOperation, CallOutcome, CallPurpose, CallState };
export type CallSeverity = 'info' | 'medium' | 'high';

export interface CallsSearch {
  state?: CallState;
  min_severity?: CallSeverity;
  model?: string;
  agent_key_id?: string;
  task_id?: string;
  agent_instance_id?: string;
  lane?: CallLane;
  operation?: CallOperation;
  purpose?: CallPurpose;
  outcome?: CallOutcome;
  include_auxiliary?: boolean;
  call?: string;
}

export type CallFilters = Omit<CallsSearch, 'call'>;

export const CallStates = Object.values(ConsoleCallViewState);
const severities: CallSeverity[] = ['info', 'medium', 'high'];
export const CallLanes = Object.values(ConsoleCallViewLane);
export const CallOperations = Object.values(ConsoleCallViewOperation);
export const CallPurposes = Object.values(ConsoleCallViewPurpose);
export const CallOutcomes = Object.values(ConsoleCallViewOutcome);

function text(value: unknown) {
  return typeof value === 'string' && value !== '' ? value : undefined;
}

function flag(value: unknown) {
  return value === true || value === 'true' ? true : undefined;
}

function oneOf<T extends string>(value: unknown, allowed: readonly T[]): T | undefined {
  return allowed.find((option) => option === value);
}

export function validateCallsSearch(search: Record<string, unknown>): CallsSearch {
  return {
    state: oneOf(search.state, CallStates),
    min_severity: oneOf(search.min_severity, severities),
    model: text(search.model),
    agent_key_id: text(search.agent_key_id),
    task_id: text(search.task_id),
    agent_instance_id: text(search.agent_instance_id),
    lane: oneOf(search.lane, CallLanes),
    operation: oneOf(search.operation, CallOperations),
    purpose: oneOf(search.purpose, CallPurposes),
    outcome: oneOf(search.outcome, CallOutcomes),
    include_auxiliary: flag(search.include_auxiliary),
    call: text(search.call),
  };
}

export function filtersOf({ call: _selected, ...filters }: CallsSearch): CallFilters {
  return filters;
}

export function hasFilters(filters: CallFilters) {
  return Object.values(filters).some((value) => value !== undefined);
}

export function listParams(filters: CallFilters) {
  if (filters.lane) return { ...filters, include_auxiliary: undefined };
  return filters;
}
