import api, { route } from '@forge/api';
import type { Conflict, Contract, Scorecard } from '../types/contract';

type Actor = 'user' | 'app';
const MAX_PROPERTY_BYTES = 24_000;
const client = (actor: Actor) => (actor === 'user' ? api.asUser() : api.asApp());

async function get<T>(issueKey: string, key: string, actor: Actor): Promise<T | null> {
  const response = await client(actor).requestJira(route`/rest/api/3/issue/${issueKey}/properties/${key}`);
  if (response.status === 404) return null;
  if (!response.ok) throw new Error(`Jira property read failed: ${response.status}`);
  return ((await response.json()) as { value: T }).value;
}

async function put<T>(issueKey: string, key: string, value: T, actor: Actor): Promise<void> {
  const body = JSON.stringify(value);
  if (Buffer.byteLength(body, 'utf8') > MAX_PROPERTY_BYTES) {
    throw new Error(`${key} exceeds 24 KB property budget`);
  }
  const response = await client(actor).requestJira(route`/rest/api/3/issue/${issueKey}/properties/${key}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body,
  });
  if (!response.ok) throw new Error(`Jira property write failed: ${response.status}`);
}

export const getContract = (issueKey: string, actor: Actor = 'user') =>
  get<Contract>(issueKey, 'specgate.contract', actor);

export const putContract = (issueKey: string, value: Contract, actor: Actor = 'user') =>
  put(issueKey, 'specgate.contract', value, actor);

export const getScorecard = (issueKey: string, actor: Actor = 'user') =>
  get<Scorecard>(issueKey, 'specgate.scorecard', actor);

export const putScorecard = (issueKey: string, value: Scorecard, actor: Actor = 'user') => {
  const bounded: Scorecard = {
    ...value,
    violations: value.violations.slice(0, 50),
  };
  return put(issueKey, 'specgate.scorecard', bounded, actor);
};

export const getConflicts = (issueKey: string, actor: Actor = 'user') =>
  get<Conflict[]>(issueKey, 'specgate.conflicts', actor);

export const putConflicts = (issueKey: string, value: Conflict[], actor: Actor = 'user') => {
  const bounded = value.slice(-25);
  return put(issueKey, 'specgate.conflicts', bounded, actor);
};
