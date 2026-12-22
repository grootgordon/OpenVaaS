package com.openvaas.smoke;

import com.openvaas.core.Json;
import com.openvaas.core.ApiException;
import com.openvaas.core.Upload;
import com.openvaas.admin.AdminClient;
import com.openvaas.identity.IdentityClient;
import com.openvaas.vod.GetVideoInfosRequest;
import com.openvaas.vod.DeleteVideoRequest;
import com.openvaas.vod.GetPlayInfoRequest;
import java.nio.file.Path;
import com.openvaas.core.OpenVaaSClient;
import com.openvaas.mps.AddPipelineRequest;
import com.openvaas.mps.Input;
import com.openvaas.mps.Job;
import com.openvaas.mps.MpsClient;
import com.openvaas.mps.NotifyConfig;
import com.openvaas.mps.PipelineInfo;
import com.openvaas.mps.SubmitMediaInfoJobRequest;
import com.openvaas.vod.CreateUploadVideoRequest;
import com.openvaas.vod.GetVideoInfoRequest;
import com.openvaas.vod.VodClient;
import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * SDK smoke test for Java: create a pipeline with a callback, submit a
 * media information job, wait for the signed callback (verified with the
 * SDK) and poll the job.
 *
 * <pre>
 * OPENVAAS_MPS_ENDPOINT=http://127.0.0.1:8090 \
 * OPENVAAS_ACCESS_KEY_ID=openvaas-demo OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret \
 * java -cp out com.openvaas.smoke.Smoke
 * </pre>
 */
public final class Smoke {
    private static final String SECRET = "smoke-secret";
    private static final Object LOCK = new Object();
    private static String delivered;

    public static void main(String[] args) throws Exception {
        if (!envOr("OPENVAAS_VOD_ENDPOINT", "").isEmpty()) {
            VodClient vod = new VodClient();
            var ticket = vod.createUploadVideo(new CreateUploadVideoRequest().fileName("java.mp4"));
            if (ticket.RequestId == null || ticket.RequestId.isEmpty()) throw new AssertionError("missing RequestId");
            String id = ticket.VideoId;
            if (System.getenv("OPENVAAS_SMOKE_VIDEO") != null) {
                Upload.putFile(ticket.UploadAddress, ticket.UploadAuth, Path.of(System.getenv("OPENVAAS_SMOKE_VIDEO")));
                for (String service : List.of("MPS", "VOD")) {
                    String endpoint = System.getenv("OPENVAAS_" + service + "_ENDPOINT");
                    var identity = new IdentityClient(endpoint, System.getenv("OPENVAAS_ACCESS_KEY_ID"),
                            System.getenv("OPENVAAS_ACCESS_KEY_SECRET"));
                    var admin = new AdminClient(endpoint, System.getenv("OPENVAAS_SMOKE_ADMIN_ID"),
                            System.getenv("OPENVAAS_SMOKE_ADMIN_SECRET"));
                    var key = identity.createAccessKey(new com.openvaas.identity.CreateAccessKeyRequest()
                            .name("java-smoke").scope("readonly")).AccessKey;
                    var keys = admin.listAccessKeys(new com.openvaas.admin.ListAccessKeysRequest().userId(key.UserId)).AccessKeys;
                    if (keys.size() < 2 || keys.stream().anyMatch(k -> k.AccessKeySecret != null)) {
                        throw new AssertionError("bad key listing");
                    }
                    var reader = new VodClient(System.getenv("OPENVAAS_VOD_ENDPOINT"), key.AccessKeyId, key.AccessKeySecret);
                    reader.getVideoInfo(new GetVideoInfoRequest().videoId(id));
                    try {
                        reader.deleteVideo(new DeleteVideoRequest().videoId(id));
                        throw new AssertionError("readonly key allowed delete");
                    } catch (ApiException e) {
                        if (e.httpStatus != 403) throw e;
                    }
                    identity.deleteAccessKey(new com.openvaas.identity.DeleteAccessKeyRequest().targetAccessKeyId(key.AccessKeyId));
                }
                if (vod.getPlayInfo(new GetPlayInfoRequest().videoId(id)).PlayInfoList.get(0).PlayURL.isEmpty()) {
                    throw new AssertionError("no playback URL");
                }
            }
            if (!id.equals(vod.getVideoInfos(new GetVideoInfosRequest().videoIds(List.of(id))).VideoList.get(0).VideoId)) {
                throw new AssertionError("VOD batch mismatch");
            }
            vod.deleteVideo(new DeleteVideoRequest().videoId(id));
        }
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/callback", exchange -> {
            byte[] body = exchange.getRequestBody().readAllBytes();
            Map<String, String> headers = new HashMap<>();
            exchange.getRequestHeaders().forEach((k, v) -> headers.put(k, v.isEmpty() ? "" : v.get(0)));
            boolean ok = OpenVaaSClient.verifyCallback(headers, body, SECRET);
            if (ok) {
                synchronized (LOCK) {
                    delivered = new String(body, StandardCharsets.UTF_8);
                    LOCK.notifyAll();
                }
            }
            exchange.sendResponseHeaders(ok ? 200 : 403, -1);
            exchange.close();
        });
        server.start();

        String bucket = envOr("OPENVAAS_SMOKE_BUCKET", "mps-1001");
        String object = envOr("OPENVAAS_SMOKE_OBJECT", "input/sample.mp4");
        MpsClient client = new MpsClient();

        PipelineInfo pipeline = client.addPipeline(new AddPipelineRequest()
                .name("sdk-smoke-java-" + System.nanoTime())
                .notifyConfig(new NotifyConfig()
                        .type("Webhook")
                        .url("http://127.0.0.1:" + server.getAddress().getPort() + "/callback")
                        .secret(SECRET)
                        .events(List.of("MediaInfoComplete")))).Pipeline;

        String jobId = client.submitMediaInfoJob(new SubmitMediaInfoJobRequest()
                .input(new Input().bucket(bucket).object(object))
                .pipelineId(Long.parseLong(pipeline.PipelineId))).Job.JobId;

        String body = awaitCallback();
        Map<?, ?> event = firstEvent(body);
        if (!"MediaInfoComplete".equals(event.get("EventType")) || !jobId.equals(event.get("JobId"))
                || !"Success".equals(event.get("State"))) {
            fail("unexpected callback event: " + event);
        }

        Job job = client.waitJob(jobId, 200L, 60000L);
        if (!"Success".equals(job.State) || job.MediaInfo == null) {
            fail("job " + jobId + ": state " + job.State);
        }
        server.stop(0);
        System.out.println("OK: submit -> query -> callback (signature verified)");
    }

    private static String awaitCallback() throws InterruptedException {
        long deadline = System.currentTimeMillis() + 60000L;
        synchronized (LOCK) {
            while (delivered == null) {
                long left = deadline - System.currentTimeMillis();
                if (left <= 0) {
                    fail("no callback within 60 seconds");
                }
                LOCK.wait(left);
            }
            return delivered;
        }
    }

    @SuppressWarnings("unchecked")
    private static Map<?, ?> firstEvent(String body) {
        Map<String, Object> payload = (Map<String, Object>) Json.parse(body);
        List<Object> events = (List<Object>) payload.get("Events");
        if (events == null || events.isEmpty()) {
            fail("unexpected callback payload: " + body);
        }
        return (Map<?, ?>) events.get(0);
    }

    private static String envOr(String name, String fallback) {
        String v = System.getenv(name);
        return v == null || v.isEmpty() ? fallback : v;
    }

    private static void fail(String message) {
        System.err.println("FAIL: " + message);
        System.exit(1);
    }

    private Smoke() {
    }

    static {
        // Keep javac from warning about the unused import in older toolchains.
        if (IOException.class == null) {
            throw new IllegalStateException();
        }
    }
}
