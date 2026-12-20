import { createHash } from 'node:crypto';
import type { Contract, Scorecard, Violation } from '../types/contract';

type AddedLine = { file: string; line: number; text: string };
type ParsedDiff = { files: string[]; deletedFiles: Set<string>; addedLines: AddedLine[] };

const HUNK_RE = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/;
const IMPORT_RE = /(?:\bfrom\s*|\bimport\s*\(|\brequire\s*\(|\bimport\s+|^\s*)["']([^"']+)["']/;

function globToRegex(pattern: string): RegExp {
  const normalized = pattern.trim().replace(/\\/g, '/');
  let out = '^';
  for (let i = 0; i < normalized.length; i++) {
    const ch = normalized[i];
    if (ch === '*') {
      if (normalized[i + 1] === '*') {
        i++;
        if (normalized[i + 1] === '/') {
          i++;
          out += '(?:.*/)?';
        } else {
          out += '.*';
        }
      } else {
        out += '[^/]*';
      }
    } else if (ch === '?') {
      out += '[^/]';
    } else if ('.+(){}^$|\\'.includes(ch)) {
      out += `\\${ch}`;
    } else {
      out += ch;
    }
  }
  return new RegExp(`${out}$`);
}

function isConfigFile(file: string): boolean {
  const base = file.split('/').pop()?.toLowerCase() ?? '';
  if (base.startsWith('.env') || base.startsWith('config')) return true;
  return /\.(yaml|yml|json|toml|ini)$/.test(base);
}

export function parseUnifiedDiff(raw: string): ParsedDiff {
  const files: string[] = [];
  const seen = new Set<string>();
  const deletedFiles = new Set<string>();
  const addedLines: AddedLine[] = [];

  const addFile = (p: string) => {
    if (p && p !== '/dev/null' && !seen.has(p)) {
      seen.add(p);
      files.push(p);
    }
  };

  let oldPath = '';
  let file = '';
  let newLine = 0;
  let oldRem = 0;
  let newRem = 0;
  let inHunk = false;

  for (const line of raw.replace(/\r\n/g, '\n').split('\n')) {
    if (inHunk) {
      if (oldRem === 0 && newRem === 0) {
        inHunk = false;
      } else if (line.startsWith('\\ No newline at end of file')) {
        continue;
      } else if (line.startsWith('+')) {
        addedLines.push({ file, line: newLine, text: line.slice(1) });
        newLine++;
        newRem = Math.max(0, newRem - 1);
        continue;
      } else if (line.startsWith('-')) {
        oldRem = Math.max(0, oldRem - 1);
        continue;
      } else if (line.startsWith(' ')) {
        newLine++;
        oldRem = Math.max(0, oldRem - 1);
        newRem = Math.max(0, newRem - 1);
        continue;
      } else {
        inHunk = false;
      }
    }

    if (line.startsWith('diff --git ')) {
      const parts = line.slice(11).trim().split(/\s+/);
      if (parts.length >= 2) {
        oldPath = parts[0].replace(/^a\//, '');
        file = parts[1].replace(/^b\//, '');
        addFile(file);
      }
    } else if (line.startsWith('--- ')) {
      oldPath = line.slice(4).trim().split(/\s+/)[0].replace(/^a\//, '');
    } else if (line.startsWith('+++ ')) {
      const next = line.slice(4).trim().split(/\s+/)[0].replace(/^b\//, '');
      if (next === '/dev/null') {
        file = oldPath;
        if (file) deletedFiles.add(file);
      } else {
        file = next;
      }
      addFile(file);
    } else if (line.startsWith('@@ ')) {
      const m = HUNK_RE.exec(line);
      if (m && file) {
        newLine = Number(m[3]);
        oldRem = m[2] !== undefined ? Number(m[2]) : 1;
        newRem = m[4] !== undefined ? Number(m[4]) : 1;
        inHunk = true;
      }
    }
  }

  return { files, deletedFiles, addedLines };
}

export function evaluateDiffFallback(
  contract: Contract,
  unifiedDiff: string,
  commitSha: string,
  prUrl?: string,
  maxViolations = 50,
): Scorecard {
  const parsed = parseUnifiedDiff(unifiedDiff);
  if (parsed.files.length === 0) {
    throw new Error('Diff has no changed files');
  }

  const violations: Violation[] = [];
  const push = (v: Violation): boolean => {
    if (violations.length >= maxViolations) {
      violations[maxViolations - 1] = {
        ruleId: 'VIOLATION_CAP',
        severity: 'CRITICAL',
        file: '',
        message: 'violation cap reached; verification failed closed',
      };
      return false;
    }
    violations.push(v);
    return true;
  };

  for (const rule of contract.guardrails) {
    if (rule.type === 'FORBID_IMPORT') {
      const prefix = `${rule.pattern.replace(/\/$/, '')}/`;
      for (const added of parsed.addedLines) {
        const trimmed = added.text.trim();
        if (trimmed.startsWith('//') || trimmed.startsWith('#')) continue;
        const m = IMPORT_RE.exec(trimmed);
        if (m && (m[1] === rule.pattern || m[1].startsWith(prefix))) {
          if (!push({ ruleId: rule.id, severity: rule.severity, file: added.file, line: added.line, message: `forbidden import: ${m[1]}` })) break;
        }
      }
    } else if (rule.type === 'FORBID_PATTERN' || rule.type === 'FORBID_CONFIG') {
      const re = new RegExp(rule.pattern);
      for (const added of parsed.addedLines) {
        if (rule.type === 'FORBID_CONFIG' && !isConfigFile(added.file)) continue;
        if (re.test(added.text)) {
          if (!push({ ruleId: rule.id, severity: rule.severity, file: added.file, line: added.line, message: `forbidden pattern: ${rule.pattern}` })) break;
        }
      }
    } else if (rule.type === 'REQUIRE_PATH' || rule.type === 'REQUIRE_TEST') {
      const re = globToRegex(rule.pattern);
      const found = parsed.files.some(f => !parsed.deletedFiles.has(f) && re.test(f));
      if (!found) {
        push({ ruleId: rule.id, severity: rule.severity, file: '', message: `required path missing: ${rule.pattern}` });
      }
    } else if (rule.type === 'ALLOWED_DIRS') {
      const matchers = rule.pattern.split(',').map(globToRegex);
      for (const f of parsed.files) {
        if (!matchers.some(re => re.test(f))) {
          if (!push({ ruleId: rule.id, severity: rule.severity, file: f, message: 'file is outside allowed directories' })) break;
        }
      }
    }
  }

  const criticalFailures = violations.filter(v => v.severity === 'CRITICAL').length;
  const warnings = violations.length - criticalFailures;
  const diffHash = createHash('sha256').update(unifiedDiff, 'utf8').digest('hex');

  return {
    issueKey: contract.issueKey,
    verdict: criticalFailures > 0 ? 'FAIL' : 'PASS',
    contractHash: contract.contractHash,
    commitSha,
    ...(prUrl ? { prUrl } : {}),
    diffHash,
    engine: 'forge-fallback',
    rulesEvaluated: contract.guardrails.length,
    criticalFailures,
    warnings,
    violations,
    acEvidence: [],
    verifiedAt: new Date().toISOString(),
  };
}
