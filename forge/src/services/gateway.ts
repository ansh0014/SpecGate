import { createHmac } from 'node:crypto';
import { fetch } from '@forge/api';

export function isGatewayConfigured(): boolean {
  return Boolean(process.env.SPECGATE_API_URL && process.env.SPECGATE_HMAC_SECRET);
}

export async function gatewayPost<T>(path: string, payload: unknown): Promise<T> {
  const base = process.env.SPECGATE_API_URL;
  const secret = process.env.SPECGATE_HMAC_SECRET;
  if (!base || !secret) throw new Error('SpecGate gateway configuration is missing');

  const body = JSON.stringify(payload);
  const timestamp = String(Math.floor(Date.now() / 1000));
  const signature = createHmac('sha256', secret).update(`${timestamp}.${body}`).digest('hex');

  const response = await fetch(`${base.replace(/\/$/, '')}${path}`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-SpecGate-Timestamp': timestamp,
      'X-SpecGate-Signature': signature,
    },
    body,
  });

  if (!response.ok) {
    const detail = await response.text().catch(() => '');
    throw new Error(`SpecGate gateway returned ${response.status}${detail ? `: ${detail.slice(0, 200)}` : ''}`);
  }
  return (await response.json()) as T;
}
