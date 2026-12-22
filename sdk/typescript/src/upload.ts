import { ApiError } from './core.ts';

interface Ticket { UploadAddress: string; UploadAuth: string }
interface UploadResult { Id: string; Kind: string; Size: number; Status: string; ETag: string; RequestId: string }

/** Stream a Blob or buffer using a trusted CreateUpload* or RefreshUploadVideo ticket. */
export async function uploadFile(ticket: Ticket, body: Blob | ArrayBuffer, signal?: AbortSignal): Promise<UploadResult> {
  const decode = (value: string) => JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(value), c => c.charCodeAt(0))));
  const dst = decode(ticket.UploadAddress);
  const cred = decode(ticket.UploadAuth);
  const endpoint = new URL(dst.Endpoint);
  if (!['https:', 'http:'].includes(endpoint.protocol) || endpoint.username || endpoint.password ||
      endpoint.search || endpoint.hash || !cred.UploadToken || !dst.Id || dst.Id !== cred.Id ||
      dst.Kind !== cred.Kind || !['video', 'image', 'attached'].includes(dst.Kind)) {
    throw new Error('invalid upload ticket');
  }
  endpoint.pathname = endpoint.pathname.replace(/\/$/, '') + '/' + dst.Kind + '/' + encodeURIComponent(dst.Id);
  const res = await fetch(endpoint, {
    method: 'PUT', redirect: 'error', credentials: 'omit', body, signal,
    headers: { 'Content-Type': 'application/octet-stream', 'X-Upload-Token': cred.UploadToken },
  });
  const out = await res.json().catch(() => ({})) as UploadResult & { Code?: string; Message?: string };
  if (!res.ok || out.Status !== 'Completed' || out.Id !== dst.Id) {
    throw new ApiError(out.Code || 'UploadFailed', out.Message || 'incomplete upload', out.RequestId, res.status);
  }
  return out;
}
