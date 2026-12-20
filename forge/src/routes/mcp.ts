import api, { route } from '@forge/api';
import { randomUUID } from 'node:crypto';
import { evaluateDiffFallback } from '../services/fallback';
import { gatewayPost, isGatewayConfigured } from '../services/gateway';
import { getConflicts, getContract, getScorecard, putConflicts, putContract, putScorecard } from '../storage/props';
import type { Conflict, Contract, Scorecard } from '../types/contract';

type Source = { ref: string; tier: number; updatedAt: string; content: string | object };

function requireIssueKey(raw: unknown): string {
  const key = typeof raw === 'string' ? raw.trim() : '';
  if (!key) throw new Error('issueKey is required');
  return key;
}

async function collectSources(issueKey: string): Promise<Source[]> {
  const response = await api.asUser().requestJira(route`/rest/api/3/issue/${issueKey}?fields=description,updated`);
  if (!response.ok) throw new Error(`Cannot read Jira issue ${issueKey}: ${response.status}`);
  const issue = (await response.json()) as { fields: { description?: object; updated?: string } };
  const sources: Source[] = [
    {
      ref: `${issueKey}:description`,
      tier: 3,
      updatedAt: issue.fields.updated ?? new Date().toISOString(),
      content: issue.fields.description ?? '',
    },
  ];

  // Fetch Jira comments (Tier 3, ordered by timestamp against description)
  let startAt = 0;
  while (true) {
    const commentsResponse = await api
      .asUser()
      .requestJira(route`/rest/api/3/issue/${issueKey}/comment?startAt=${startAt}&maxResults=100`);
    if (!commentsResponse.ok) throw new Error(`Cannot read Jira comments: ${commentsResponse.status}`);
    const page = (await commentsResponse.json()) as {
      comments: { id: string; updated?: string; created: string; body: object }[];
      total: number;
    };
    for (const comment of page.comments) {
      sources.push({
        ref: `${issueKey}:comment:${comment.id}`,
        tier: 3,
        updatedAt: comment.updated ?? comment.created,
        content: comment.body,
      });
    }
    startAt += page.comments.length;
    if (startAt >= page.total || page.comments.length === 0) break;
  }

  // Fetch linked Confluence pages via Jira remote links (Tier 4 baseline ADRs)
  try {
    const linksRes = await api.asUser().requestJira(route`/rest/api/3/issue/${issueKey}/remotelink`);
    if (linksRes.ok) {
      const links = (await linksRes.json()) as { object?: { url?: string; title?: string } }[];
      for (const link of links) {
        const match = link.object?.url?.match(/\/pages\/(\d+)/);
        if (!match) continue;
        const pageId = match[1];
        const confRes = await api
          .asUser()
          .requestConfluence(route`/wiki/api/v2/pages/${pageId}?body-format=atlas_doc_format`);
        if (!confRes.ok) continue;
        const page = (await confRes.json()) as {
          id: string;
          version?: { createdAt?: string };
          body?: { atlas_doc_format?: { value?: string } };
        };
        const rawAdf = page.body?.atlas_doc_format?.value;
        if (rawAdf) {
          sources.push({
            ref: `confluence:page:${page.id}`,
            tier: 4,
            updatedAt: page.version?.createdAt ?? new Date(0).toISOString(),
            content: JSON.parse(rawAdf),
          });
        }
      }
    }
  } catch {
    // Confluence links are optional; continue if Confluence is not linked or inaccessible.
  }

  return sources;
}

export async function compileForIssue(issueKey: string): Promise<Contract> {
  const key = requireIssueKey(issueKey);
  const contract = await gatewayPost<Contract>('/api/v1/compile', {
    issueKey: key,
    sources: await collectSources(key),
  });
  await putContract(key, contract);
  const previous = await getScorecard(key);
  if (previous?.verdict === 'PASS') {
    await putScorecard(key, { ...previous, verdict: 'INVALIDATED' });
  }
  return contract;
}

export async function mcpGetContract(payload: { issueKey: string }): Promise<Contract> {
  const key = requireIssueKey(payload?.issueKey);
  const existing = await getContract(key);
  if (!existing || existing.status === 'STALE') {
    return compileForIssue(key);
  }
  return existing;
}

export async function verifyForIssue(
  issueKey: string,
  unifiedDiff: string,
  commitSha: string,
  prUrl?: string,
): Promise<Scorecard> {
  const key = requireIssueKey(issueKey);
  if (!unifiedDiff?.trim()) throw new Error('unifiedDiff is required');
  if (!commitSha?.trim()) throw new Error('commitSha is required');

  const contract = await getContract(key);
  if (!contract || contract.status !== 'READY') {
    throw new Error('A READY context contract is required');
  }

  let card: Scorecard;
  if (isGatewayConfigured()) {
    try {
      card = await gatewayPost<Scorecard>('/api/v1/verify', { contract, unifiedDiff, commitSha, prUrl });
    } catch {
      card = evaluateDiffFallback(contract, unifiedDiff, commitSha, prUrl);
    }
  } else {
    card = evaluateDiffFallback(contract, unifiedDiff, commitSha, prUrl);
  }

  await putScorecard(key, card);
  return card;
}

export async function mcpVerifyDiff(payload: {
  issueKey: string;
  unifiedDiff: string;
  commitSha: string;
  prUrl?: string;
}) {
  return verifyForIssue(payload?.issueKey, payload?.unifiedDiff, payload?.commitSha, payload?.prUrl);
}

export async function mcpFlagConflict(payload: { issueKey: string; details: string; sourceRefs?: string[] }) {
  const key = requireIssueKey(payload?.issueKey);
  if (!payload?.details?.trim()) throw new Error('Conflict details are required');

  const conflicts = (await getConflicts(key)) ?? [];
  const conflict: Conflict = {
    id: randomUUID(),
    issueKey: key,
    details: payload.details.trim(),
    status: 'OPEN',
    sourceRefs: payload.sourceRefs ?? [],
    createdAt: new Date().toISOString(),
  };
  await putConflicts(key, [...conflicts, conflict]);

  const contract = await getContract(key);
  if (contract) await putContract(key, { ...contract, status: 'CONFLICT_PENDING' });
  const previous = await getScorecard(key);
  if (previous?.verdict === 'PASS') {
    await putScorecard(key, { ...previous, verdict: 'INVALIDATED' });
  }
  return conflict;
}

export async function resolveConflictForIssue(issueKey: string, conflictId: string, resolution: string): Promise<Conflict[]> {
  const key = requireIssueKey(issueKey);
  const existing = (await getConflicts(key)) ?? [];
  const now = new Date().toISOString();
  const updated: Conflict[] = existing.map(c =>
    c.id === conflictId ? { ...c, status: 'RESOLVED', resolution: resolution.trim() || 'Resolved in Jira panel', resolvedAt: now } : c,
  );
  await putConflicts(key, updated);
  const hasOpen = updated.some(c => c.status === 'OPEN');
  const contract = await getContract(key);
  if (contract && !hasOpen && contract.status === 'CONFLICT_PENDING') {
    await putContract(key, { ...contract, status: 'READY' });
  }
  return updated;
}
