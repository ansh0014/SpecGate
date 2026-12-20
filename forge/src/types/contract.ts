export type Guardrail = {
  id: string;
  type: 'FORBID_IMPORT' | 'FORBID_PATTERN' | 'REQUIRE_PATH' | 'REQUIRE_TEST' | 'ALLOWED_DIRS' | 'FORBID_CONFIG';
  pattern: string;
  severity: 'CRITICAL' | 'WARNING';
  sourceTier: number;
  sourceRef: string;
  rationale?: string;
};

export type Contract = {
  issueKey: string;
  contractHash: string;
  sourceFingerprint: string;
  status: 'READY' | 'STALE' | 'CONFLICT_PENDING';
  guardrails: Guardrail[];
  acceptanceCriteria: { id: string; description: string; sourceRef?: string }[];
  compiledAt: string;
};

export type Violation = {
  ruleId: string;
  severity: 'CRITICAL' | 'WARNING';
  file: string;
  line?: number;
  message: string;
};

export type Scorecard = {
  issueKey: string;
  verdict: 'PASS' | 'FAIL' | 'INVALIDATED';
  contractHash: string;
  commitSha: string;
  diffHash: string;
  engine: 'go-verifier' | 'forge-fallback';
  rulesEvaluated: number;
  criticalFailures: number;
  warnings: number;
  violations: Violation[];
  acEvidence: { criterionId: string; evidence: string }[];
  verifiedAt: string;
  prUrl?: string;
};

export type Conflict = {
  id: string;
  issueKey: string;
  details: string;
  status: 'OPEN' | 'RESOLVED';
  sourceRefs: string[];
  resolution?: string;
  resolvedBy?: string;
  createdAt: string;
  resolvedAt?: string;
};
