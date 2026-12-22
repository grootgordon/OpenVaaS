// Core of the OpenVaaS TypeScript SDK: credentials, V1 signing, retries,
// errors, parameter flattening and callback verification. The generated
// MpsClient (mps.ts) adds one typed method per action; types.ts holds the
// contract types.
//
//   const client = new MpsClient({ accessKeyId, accessKeySecret, mpsEndpoint: 'https://mps.example.com' });
//   const job = await client.submitMediaInfoJob({ Input: { Bucket: 'media', Object: 'src/movie.mp4' } });
//   await client.waitJob(job.Job.JobId);
//
// Use signing credentials on trusted servers. Never ship an SK to a browser.

import type { Job } from './types.ts';

export interface ClientOptions {
  /** Defaults to OPENVAAS_ACCESS_KEY_ID. */
  accessKeyId?: string;
  /** Defaults to OPENVAAS_ACCESS_KEY_SECRET. */
  accessKeySecret?: string;
  /** Defaults to OPENVAAS_MPS_ENDPOINT, then http://127.0.0.1:8090. */
  mpsEndpoint?: string;
  /** Defaults to OPENVAAS_VOD_ENDPOINT, then http://127.0.0.1:8080. */
  vodEndpoint?: string;
  version?: string;
  timeoutMs?: number;
  maxRetries?: number;
  fetch?: typeof fetch;
}

export class ApiError extends Error {
  code: string;
  requestId: string;
  httpStatus: number;
  retryAfter: number;

  constructor(code: string, message: string, requestId = '', httpStatus = 0, retryAfter = 0) {
    super(`${code}: ${message} (request ${requestId}, http ${httpStatus})`);
    this.name = 'ApiError';
    this.code = code;
    this.requestId = requestId;
    this.httpStatus = httpStatus;
    this.retryAfter = retryAfter;
  }

  get throttled(): boolean {
    return this.httpStatus === 429;
  }
}

/** Alibaba Cloud percentEncode: RFC 3986, space as %20, '*' as %2A, '~' as is. */
export function percentEncode(s: string): string {
  return encodeURIComponent(s).replace(/[!'()*]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase());
}

/** V1 signature: base64(HMAC-SHA1(secret + '&', string to sign)). */
export async function sign(method: string, params: Record<string, string>, secret: string): Promise<string> {
  const canonical = Object.keys(params)
    .filter((k) => k !== 'Signature')
    .sort()
    .map((k) => `${percentEncode(k)}=${percentEncode(params[k])}`)
    .join('&');
  const stringToSign = `${method}&${percentEncode('/')}&${percentEncode(canonical)}`;
  const key = await crypto.subtle.importKey('raw', new TextEncoder().encode(secret + '&'), { name: 'HMAC', hash: 'SHA-1' }, false, ['sign']);
  const signature = new Uint8Array(await crypto.subtle.sign('HMAC', key, new TextEncoder().encode(stringToSign)));
  let binary = '';
  for (const byte of signature) binary += String.fromCharCode(byte);
  return btoa(binary);
}

function scalar(value: unknown): string {
  if (typeof value === 'object') return JSON.stringify(value);
  if (typeof value === 'boolean') return value ? 'true' : 'false';
  return String(value);
}

/** Turns request parameters into form fields: objects and arrays are sent
 * as JSON strings, parameters named in `indexed` as Name.1, Name.2, ...,
 * and undefined / null values are left out. */
export function flatten(params: Record<string, unknown>, indexed: string[] = []): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null) continue;
    if (indexed.includes(key) && Array.isArray(value)) {
      value.forEach((item, i) => {
        out[`${key}.${i + 1}`] = scalar(item);
      });
      continue;
    }
    out[key] = scalar(value);
  }
  return out;
}

function randomNonce(): string {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

export class RpcClient {
  protected accessKeyId: string;
  protected accessKeySecret: string;
  protected endpoint: string;
  protected version: string;
  protected timeoutMs: number;
  protected maxRetries: number;
  protected fetchImpl: typeof fetch;

  constructor(options: ClientOptions = {}, service: 'mps' | 'vod' = 'mps', version = '2014-06-18') {
    const env = (name: string): string | undefined =>
      typeof process !== 'undefined' && process.env ? process.env[name] : undefined;
    this.accessKeyId = options.accessKeyId ?? env('OPENVAAS_ACCESS_KEY_ID') ?? '';
    this.accessKeySecret = options.accessKeySecret ?? env('OPENVAAS_ACCESS_KEY_SECRET') ?? '';
    const endpoint = service === 'vod'
      ? options.vodEndpoint ?? env('OPENVAAS_VOD_ENDPOINT') ?? 'http://127.0.0.1:8080'
      : options.mpsEndpoint ?? env('OPENVAAS_MPS_ENDPOINT') ?? 'http://127.0.0.1:8090';
    this.endpoint = endpoint.replace(/\/+$/, '');
    this.version = options.version ?? version;
    this.timeoutMs = options.timeoutMs ?? 30000;
    this.maxRetries = options.maxRetries ?? 3;
    this.fetchImpl = options.fetch ?? fetch;
  }

  /** Invokes one action and returns the decoded JSON object. */
  async call<T>(action: string, params: Record<string, unknown> = {}, indexed: string[] = []): Promise<T> {
    const values = flatten(params, indexed);
    values.Action = action;
    values.Version = this.version;
    values.Format = 'JSON';
    values.AccessKeyId = this.accessKeyId;
    values.SignatureMethod = 'HMAC-SHA1';
    values.SignatureVersion = '1.0';
    const safe = /^(List|Get|Search|Query|Describe)/.test(action)
      || (this.version === '2014-06-18' && action.startsWith('Submit') && !!values.ClientRequestId);
    for (let attempt = 0; ; attempt++) {
      values.SignatureNonce = randomNonce();
      values.Timestamp = new Date().toISOString().replace(/\.\d{3}Z$/, 'Z');
      values.Signature = await sign('POST', values, this.accessKeySecret);
      const body = new URLSearchParams(values).toString();
      let response: Response;
      try {
        response = await this.fetchImpl(`${this.endpoint}/`, {
          method: 'POST',
          redirect: 'manual',
          headers: { 'Content-Type': 'application/x-www-form-urlencoded', Accept: 'application/json' },
          body,
          signal: AbortSignal.timeout(this.timeoutMs),
        });
      } catch (err) {
        const error = new ApiError('ServiceUnavailable', String(err), '', 503);
        if (!safe || attempt >= this.maxRetries) throw error;
        await sleep(200 * 2 ** attempt);
        continue;
      }
      const text = await response.text();
      if (!response.ok) {
        let payload: Record<string, unknown> = {};
        try {
          payload = JSON.parse(text) as Record<string, unknown>;
        } catch {
          payload = { Code: 'InternalError', Message: 'Unexpected HTTP response' };
        }
        const retryAfter = Number(response.headers.get('Retry-After') ?? 0);
        const error = new ApiError(
          String(payload.Code ?? 'InternalError'),
          String(payload.Message ?? ''),
          String(payload.RequestId ?? ''),
          response.status,
          Number.isFinite(retryAfter) ? retryAfter : 0,
        );
        const retryable = response.status === 429 || (safe && response.status >= 500);
        if (!retryable || attempt >= this.maxRetries) throw error;
        await sleep(retryAfter > 0 ? retryAfter * 1000 : 200 * 2 ** attempt);
        continue;
      }
      return (text ? JSON.parse(text) : {}) as T;
    }
  }
}

export class CoreClient extends RpcClient {
  constructor(options: ClientOptions = {}) {
    super(options);
  }

  /** Polls QueryJob until the job reaches a terminal state. */
  async waitJob(jobId: string, options: { intervalMs?: number; timeoutMs?: number } = {}): Promise<Job> {
    const interval = options.intervalMs ?? 2000;
    const deadline = Date.now() + (options.timeoutMs ?? 30 * 60 * 1000);
    for (;;) {
      const out = await this.call<{ Job: Job }>('QueryJob', { JobId: jobId });
      if (['Success', 'Fail', 'Canceled'].includes(out.Job.State)) return out.Job;
      if (Date.now() >= deadline) throw new ApiError('Timeout', `job ${jobId} did not finish in time`);
      await sleep(interval);
    }
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/** Verifies an OpenMPS or OpenVOD callback: hex(HMAC-SHA1(secret, timestamp + "\\n" + body)),
 * with a tolerance on the timestamp. `headers` is a Headers object or a
 * plain object with the exact header names. */
export async function verifyCallback(
  headers: Headers | Record<string, string>,
  body: string | Uint8Array,
  secret: string,
  maxSkewSeconds = 300,
): Promise<boolean> {
  const get = (name: string): string => {
    if (typeof (headers as Headers).get === 'function') return (headers as Headers).get(name) ?? '';
    // Node lower-cases incoming header names; look the name up case-insensitively.
    const lower = name.toLowerCase();
    for (const [key, value] of Object.entries(headers as Record<string, string>)) {
      if (key.toLowerCase() === lower) return value ?? '';
    }
    return '';
  };
  const timestamp = get('X-OpenVaaS-Timestamp');
  const signature = get('X-OpenVaaS-Signature');
  if (!secret || !/^[a-f0-9]{40}$/i.test(signature)) return false;
  const seconds = Number(timestamp);
  if (!Number.isFinite(seconds) || Math.abs(Date.now() / 1000 - seconds) > maxSkewSeconds) return false;
  const key = await crypto.subtle.importKey('raw', new TextEncoder().encode(secret), { name: 'HMAC', hash: 'SHA-1' }, false, ['verify']);
  const data = new TextEncoder().encode(timestamp + '\n');
  const message = typeof body === 'string' ? new TextEncoder().encode(body) : body;
  const full = new Uint8Array(data.length + message.length);
  full.set(data, 0);
  full.set(message, data.length);
  const bytes = Uint8Array.from(signature.match(/../g)!, pair => parseInt(pair, 16));
  return crypto.subtle.verify('HMAC', key, bytes, full);
}
