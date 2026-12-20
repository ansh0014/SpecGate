import React, { useEffect, useState } from 'react';
import ForgeReconciler, {
  Button,
  Heading,
  Inline,
  Label,
  Stack,
  Text,
  TextArea,
  Textfield,
  useProductContext,
} from '@forge/react';
import { invoke } from '@forge/bridge';
import type { Conflict, Contract, Scorecard } from '../types/contract';

const SAMPLE_FAIL_DIFF = [
  'diff --git a/src/client.ts b/src/client.ts',
  '--- a/src/client.ts',
  '+++ b/src/client.ts',
  '@@ -1,2 +1,3 @@',
  ' export function init() {}',
  '+import grpc from "@grpc/grpc-js";',
].join('\n');

const SAMPLE_PASS_DIFF = [
  'diff --git a/src/client.ts b/src/client.ts',
  '--- a/src/client.ts',
  '+++ b/src/client.ts',
  '@@ -1,2 +1,3 @@',
  ' export function init() {}',
  '+export async function fetchOrder(id: string) { return fetch(`/api/orders/${id}`); }',
  'diff --git a/src/client.test.ts b/src/client.test.ts',
  '--- /dev/null',
  '+++ b/src/client.test.ts',
  '@@ -0,0 +1,2 @@',
  '+import { fetchOrder } from "./client";',
  '+test("fetchOrder", () => expect(fetchOrder).toBeDefined());',
].join('\n');

function App() {
  const context = useProductContext();
  const issueKey = context?.extension?.issue?.key;
  const [contract, setContract] = useState<Contract | null>(null);
  const [scorecard, setScorecard] = useState<Scorecard | null>(null);
  const [conflicts, setConflicts] = useState<Conflict[]>([]);
  const [diff, setDiff] = useState('');
  const [commitSha, setCommitSha] = useState('');
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');

  useEffect(() => {
    if (!issueKey) return;
    invoke<{ contract: Contract | null; scorecard: Scorecard | null; conflicts: Conflict[] }>('getState', { issueKey })
      .then(state => {
        setContract(state.contract);
        setScorecard(state.scorecard);
        setConflicts(state.conflicts ?? []);
      })
      .catch(error => setMessage(String(error)));
  }, [issueKey]);

  async function compile() {
    if (!issueKey || busy) return;
    try {
      setBusy(true);
      setMessage('Compiling…');
      const res = await invoke<{ contract: Contract; scorecard: Scorecard | null }>('compile', { issueKey });
      setContract(res.contract);
      setScorecard(res.scorecard);
      setMessage('Contract compiled. Review its rules before coding.');
    } catch (error) {
      setMessage(String(error));
    } finally {
      setBusy(false);
    }
  }

  async function verify() {
    if (!issueKey || busy) return;
    try {
      setBusy(true);
      setMessage('Verifying…');
      const next = await invoke<Scorecard>('verify', { issueKey, unifiedDiff: diff, commitSha });
      setScorecard(next);
      setMessage(`Verification ${next.verdict} (${next.engine})`);
    } catch (error) {
      setMessage(String(error));
    } finally {
      setBusy(false);
    }
  }

  async function resolveConflict(conflictId: string) {
    if (!issueKey || busy) return;
    try {
      setBusy(true);
      const res = await invoke<{ conflicts: Conflict[]; contract: Contract | null }>('resolveConflict', {
        issueKey,
        conflictId,
        resolution: 'Resolved by engineer in Jira panel',
      });
      setConflicts(res.conflicts);
      if (res.contract) setContract(res.contract);
      setMessage('Conflict resolved.');
    } catch (error) {
      setMessage(String(error));
    } finally {
      setBusy(false);
    }
  }

  const openConflicts = conflicts.filter(c => c.status === 'OPEN');

  return (
    <Stack space="space.200">
      <Heading as="h2">SpecGate</Heading>
      <Text>{issueKey ?? 'Loading issue…'}</Text>
      <Text>Contract: {contract?.status ?? 'Not compiled'}</Text>
      <Button onClick={compile} isDisabled={busy}>Compile Context Contract</Button>

      {openConflicts.map(c => (
        <Stack key={c.id} space="space.100">
          <Text>CONFLICT: {c.details}</Text>
          <Button onClick={() => resolveConflict(c.id)} isDisabled={busy}>Mark Resolved</Button>
        </Stack>
      ))}

      {contract?.guardrails.map(rule => (
        <Text key={rule.id}>
          {rule.severity}: {rule.type} {rule.pattern} ({rule.sourceRef})
        </Text>
      ))}
      {contract?.acceptanceCriteria.map(criterion => (
        <Text key={criterion.id}>AC ({criterion.id}): {criterion.description}</Text>
      ))}

      <Inline space="space.100">
        <Button onClick={() => { setCommitSha('demo-fail-sha'); setDiff(SAMPLE_FAIL_DIFF); }} isDisabled={busy}>
          Load Failing Sample
        </Button>
        <Button onClick={() => { setCommitSha('demo-pass-sha'); setDiff(SAMPLE_PASS_DIFF); }} isDisabled={busy}>
          Load Passing Sample
        </Button>
      </Inline>

      <Label labelFor="specgate-commit">Commit SHA</Label>
      <Textfield
        id="specgate-commit"
        value={commitSha}
        onChange={(event: { target: { value: string } }) => setCommitSha(event.target.value)}
      />

      <Label labelFor="specgate-diff">Unified Git diff</Label>
      <TextArea
        id="specgate-diff"
        value={diff}
        onChange={(event: { target: { value: string } }) => setDiff(event.target.value)}
      />

      <Button onClick={verify} isDisabled={busy || contract?.status !== 'READY' || !commitSha || !diff}>
        Verify Diff
      </Button>

      <Text>
        Scorecard: {scorecard?.verdict ?? 'None'}
        {scorecard ? ` | Engine: ${scorecard.engine} | Rules: ${scorecard.rulesEvaluated} | Critical: ${scorecard.criticalFailures} | Warnings: ${scorecard.warnings}` : ''}
      </Text>
      {scorecard?.violations.map((v, index) => (
        <Text key={`${v.ruleId}-${index}`}>
          [{v.severity}] {v.file}:{v.line ?? '-'} {v.message}
        </Text>
      ))}
      <Text>{message}</Text>
    </Stack>
  );
}

ForgeReconciler.render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
