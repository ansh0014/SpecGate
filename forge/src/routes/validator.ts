import { getContract, getScorecard } from '../storage/props';

export async function workflowValidator(event: { issue?: { key?: string } }) {
  const key = event.issue?.key;
  if (!key) return { result: false, errorMessage: 'SpecGate: missing Jira issue key.' };
  try {
    const [contract, card] = await Promise.all([getContract(key, 'app'), getScorecard(key, 'app')]);
    if (!contract) return { result: false, errorMessage: 'SpecGate: compile a context contract first.' };
    if (contract.status !== 'READY') return { result: false, errorMessage: `SpecGate: contract is ${contract.status}.` };
    if (!card || card.verdict !== 'PASS') return { result: false, errorMessage: 'SpecGate: passing scorecard required.' };
    if (card.contractHash !== contract.contractHash) {
      return { result: false, errorMessage: 'SpecGate: scorecard contract hash is stale.' };
    }
    return { result: true };
  } catch (error) {
    return {
      result: false,
      errorMessage: `SpecGate: verification check failed (${error instanceof Error ? error.message : String(error)}).`,
    };
  }
}
