import Resolver from '@forge/resolver';
import { compileForIssue, resolveConflictForIssue, verifyForIssue } from './mcp';
import { getConflicts, getContract, getScorecard } from '../storage/props';

const resolver = new Resolver();

resolver.define('getState', async ({ payload }) => {
  const issueKey = String((payload as { issueKey?: string })?.issueKey ?? '').trim();
  if (!issueKey) throw new Error('issueKey is required');
  const [contract, scorecard, conflicts] = await Promise.all([
    getContract(issueKey),
    getScorecard(issueKey),
    getConflicts(issueKey),
  ]);
  return { contract, scorecard, conflicts: conflicts ?? [] };
});

resolver.define('compile', async ({ payload }) => {
  const issueKey = String((payload as { issueKey?: string })?.issueKey ?? '').trim();
  const contract = await compileForIssue(issueKey);
  const scorecard = await getScorecard(issueKey);
  return { contract, scorecard };
});

resolver.define('verify', async ({ payload }) => {
  const input = payload as { issueKey: string; unifiedDiff: string; commitSha: string; prUrl?: string };
  return verifyForIssue(input.issueKey, input.unifiedDiff, input.commitSha, input.prUrl);
});

resolver.define('resolveConflict', async ({ payload }) => {
  const input = payload as { issueKey: string; conflictId: string; resolution: string };
  const conflicts = await resolveConflictForIssue(input.issueKey, input.conflictId, input.resolution);
  const contract = await getContract(input.issueKey);
  return { conflicts, contract };
});

export const panelResolver = resolver.getDefinitions();
