import { getContract, getScorecard, putContract, putScorecard } from '../storage/props';

const SPEC_FIELDS = new Set(['description', 'summary', 'issuelinks', 'attachment']);

type DriftEvent = {
  eventType?: string;
  selfGenerated?: boolean;
  issue?: { key?: string };
  changelog?: { items?: { field?: string }[] };
};

export async function driftTrigger(event: DriftEvent) {
  if (event.selfGenerated || !event.issue?.key) return;

  if (event.eventType === 'avi:jira:updated:issue') {
    const items = event.changelog?.items ?? [];
    const touchedSpecField = items.some(item => item.field && SPEC_FIELDS.has(item.field.toLowerCase()));
    if (!touchedSpecField) return;
  }

  const key = event.issue.key;
  const contract = await getContract(key, 'app');
  if (!contract || contract.status === 'STALE') return;

  await putContract(key, { ...contract, status: 'STALE' }, 'app');
  const card = await getScorecard(key, 'app');
  if (card?.verdict === 'PASS') {
    await putScorecard(key, { ...card, verdict: 'INVALIDATED' }, 'app');
  }
}
