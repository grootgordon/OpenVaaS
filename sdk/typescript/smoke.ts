// SDK smoke test for TypeScript: create a pipeline with a callback, submit
// a media information job, wait for the signed callback (verified with the
// SDK) and poll the job.
//
//   OPENVAAS_MPS_ENDPOINT=http://127.0.0.1:8090 \
//   OPENVAAS_ACCESS_KEY_ID=openvaas-demo OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret \
//   node --experimental-strip-types smoke.ts

import { createServer } from 'node:http';
import { openAsBlob } from 'node:fs';
import { AdminClient, IdentityClient, ApiError, MpsClient, VodClient, verifyCallback, uploadFile } from './src/index.ts';

if (process.env.OPENVAAS_VOD_ENDPOINT) {
  const vod = new VodClient();
  const ticket = await vod.createUploadVideo({ FileName: 'typescript.mp4' });
  if (!ticket.RequestId) throw new Error('missing RequestId');
  const { VideoId } = ticket;
  if (process.env.OPENVAAS_SMOKE_VIDEO) {
    await uploadFile(ticket, await openAsBlob(process.env.OPENVAAS_SMOKE_VIDEO));
    for (const endpoint of [{ mpsEndpoint: process.env.OPENVAAS_MPS_ENDPOINT }, { vodEndpoint: process.env.OPENVAAS_VOD_ENDPOINT }]) {
      const identity = new IdentityClient(endpoint);
      const admin = new AdminClient({ ...endpoint, accessKeyId: process.env.OPENVAAS_SMOKE_ADMIN_ID, accessKeySecret: process.env.OPENVAAS_SMOKE_ADMIN_SECRET });
      const { AccessKey } = await identity.createAccessKey({ Name: 'typescript-smoke', Scope: 'readonly' });
      const { AccessKeys } = await admin.listAccessKeys({ UserId: AccessKey.UserId });
      if (!AccessKey.AccessKeySecret || !AccessKeys || AccessKeys.length < 2 || AccessKeys.some(k => k.AccessKeySecret)) {
        throw new Error('bad key listing');
      }
      const reader = new VodClient({ accessKeyId: AccessKey.AccessKeyId, accessKeySecret: AccessKey.AccessKeySecret });
      await reader.getVideoInfo({ VideoId });
      try {
        await reader.deleteVideo({ VideoId });
        throw new Error('readonly key allowed delete');
      } catch (e) {
        if (!(e instanceof ApiError && e.httpStatus === 403)) throw e;
      }
      await identity.deleteAccessKey({ TargetAccessKeyId: AccessKey.AccessKeyId });
    }
    if (!(await vod.getPlayInfo({ VideoId })).PlayInfoList?.[0].PlayURL) throw new Error('no playback URL');
  }
  if ((await vod.getVideoInfos({ VideoIds: [VideoId] })).VideoList?.[0].VideoId !== VideoId) throw new Error('VOD batch mismatch');
  await vod.deleteVideo({ VideoId });
}

const SECRET = 'smoke-secret';
const bucket = process.env.OPENVAAS_SMOKE_BUCKET ?? 'mps-1001';
const object = process.env.OPENVAAS_SMOKE_OBJECT ?? 'input/sample.mp4';

let deliver: (body: string) => void = () => {};
const delivered = new Promise<string>((resolve) => {
  deliver = resolve;
});

const server = createServer((req, res) => {
  const chunks: Buffer[] = [];
  req.on('data', (chunk: Buffer) => chunks.push(chunk));
  req.on('end', async () => {
    const body = Buffer.concat(chunks).toString();
    if (!(await verifyCallback(req.headers as Record<string, string>, body, SECRET))) {
      res.writeHead(403).end();
      return;
    }
    deliver(body);
    res.writeHead(200).end();
  });
});
await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
const address = server.address();
const port = typeof address === 'object' && address ? address.port : 0;

const client = new MpsClient();
const pipeline = (
  await client.addPipeline({
    Name: `sdk-smoke-ts-${Date.now()}`,
    NotifyConfig: { Type: 'Webhook', URL: `http://127.0.0.1:${port}/callback`, Secret: SECRET, Events: ['MediaInfoComplete'] },
  })
).Pipeline;

const jobId = (
  await client.submitMediaInfoJob({ Input: { Bucket: bucket, Object: object }, PipelineId: Number(pipeline.PipelineId) })
).Job.JobId;

const body = await Promise.race([
  delivered,
  new Promise<never>((_, reject) => setTimeout(() => reject(new Error(`no callback for job ${jobId}`)), 60000).unref()),
]);
const event = JSON.parse(body).Events[0];
if (event.EventType !== 'MediaInfoComplete' || event.JobId !== jobId || event.State !== 'Success') {
  throw new Error(`unexpected callback event: ${JSON.stringify(event)}`);
}

const job = await client.waitJob(jobId, { intervalMs: 200 });
if (job.State !== 'Success' || !job.MediaInfo) {
  throw new Error(`job ${jobId}: state ${job.State}`);
}
server.close();
console.log('OK: submit -> query -> callback (signature verified)');
