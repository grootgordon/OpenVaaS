package com.openvaas.core;

import java.io.IOException;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.time.Duration;
import java.time.Instant;
import java.time.ZoneOffset;
import java.time.format.DateTimeFormatter;
import java.util.Map;
import java.util.TreeMap;
import java.util.UUID;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/**
 * Core of the OpenVaaS Java SDK: credentials, V1 signing, retries, errors
 * and callback verification. The generated MpsClient adds one method per
 * action. Needs Java 11 or newer and no third-party library.
 *
 * <pre>
 * MpsClient client = new MpsClient(); // reads OPENVAAS_* from the environment
 * SubmitMediaInfoJobResponse job = client.submitMediaInfoJob(
 *         new SubmitMediaInfoJobRequest().input(new Input().bucket("media").object("src/movie.mp4")));
 * Job done = client.waitJob(job.Job.JobId);
 * </pre>
 */
public class OpenVaaSClient {
    public static final String DEFAULT_VERSION = "2014-06-18";
    private static final DateTimeFormatter TIMESTAMP =
            DateTimeFormatter.ofPattern("yyyy-MM-dd'T'HH:mm:ss'Z'").withZone(ZoneOffset.UTC);

    private final String endpoint;
    private final String accessKeyId;
    private final String accessKeySecret;
    private final String version;
    private final Duration timeout;
    private final int maxRetries;
    private final HttpClient http;

    /** Reads OPENVAAS_MPS_ENDPOINT, OPENVAAS_ACCESS_KEY_ID and OPENVAAS_ACCESS_KEY_SECRET. */
    public OpenVaaSClient() {
        this(envOr("OPENVAAS_MPS_ENDPOINT", "http://127.0.0.1:8090"),
                envOr("OPENVAAS_ACCESS_KEY_ID", ""),
                envOr("OPENVAAS_ACCESS_KEY_SECRET", ""));
    }

    public OpenVaaSClient(String endpoint, String accessKeyId, String accessKeySecret) {
        this(endpoint, accessKeyId, accessKeySecret, DEFAULT_VERSION, Duration.ofSeconds(30), 3);
    }

    public OpenVaaSClient(String endpoint, String accessKeyId, String accessKeySecret,
                          String version, Duration timeout, int maxRetries) {
        this.endpoint = endpoint.endsWith("/") ? endpoint.substring(0, endpoint.length() - 1) : endpoint;
        this.accessKeyId = accessKeyId;
        this.accessKeySecret = accessKeySecret;
        this.version = version;
        this.timeout = timeout;
        this.maxRetries = maxRetries;
        this.http = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(10)).build();
    }

    protected static String envOr(String name, String fallback) {
        String v = System.getenv(name);
        return v == null || v.isEmpty() ? fallback : v;
    }

    /** Invokes one action: the request object's fields become form parameters. */
    public <T> T call(String action, Object request, Class<T> responseType) throws ApiException {
        Map<String, String> params = Params.flatten(request);
        boolean safe = action.matches("^(List|Get|Search|Query|Describe).*")
                || (DEFAULT_VERSION.equals(version) && action.startsWith("Submit")
                    && !params.getOrDefault("ClientRequestId", "").isEmpty());
        for (int attempt = 0; ; attempt++) {
            Map<String, String> values = new TreeMap<>(params);
            values.put("Action", action);
            values.put("Version", version);
            values.put("Format", "JSON");
            values.put("AccessKeyId", accessKeyId);
            values.put("SignatureMethod", "HMAC-SHA1");
            values.put("SignatureVersion", "1.0");
            values.put("SignatureNonce", UUID.randomUUID().toString().replace("-", ""));
            values.put("Timestamp", TIMESTAMP.format(Instant.now()));
            values.put("Signature", sign("POST", values, accessKeySecret));

            HttpRequest httpRequest = HttpRequest.newBuilder(URI.create(endpoint + "/"))
                    .timeout(timeout)
                    .header("Content-Type", "application/x-www-form-urlencoded")
                    .header("Accept", "application/json")
                    .header("User-Agent", "openvaas-sdk-java/1.0")
                    .POST(HttpRequest.BodyPublishers.ofString(form(values)))
                    .build();

            HttpResponse<String> response;
            try {
                response = http.send(httpRequest, HttpResponse.BodyHandlers.ofString());
            } catch (IOException e) {
                if (!safe || attempt >= maxRetries) {
                    throw new ApiException("ServiceUnavailable", String.valueOf(e.getMessage()), "", 503, 0);
                }
                sleep(200L * (1L << attempt));
                continue;
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new ApiException("Interrupted", String.valueOf(e.getMessage()), "", 0, 0);
            }

            String body = response.body();
            if (response.statusCode() >= 300) {
                String code = "InternalError";
                String message = "Unexpected HTTP response";
                String requestId = "";
                try {
                    Map<?, ?> payload = (Map<?, ?>) Json.parse(body);
                    code = text(payload.get("Code"), code);
                    message = text(payload.get("Message"), message);
                    requestId = text(payload.get("RequestId"), "");
                } catch (RuntimeException ignored) {
                    // Keep the generic message when a gateway returns a non-JSON body.
                }
                int retryAfter = response.headers().firstValue("Retry-After")
                        .filter(s -> s.matches("[0-9]{1,9}")).map(Integer::parseInt).orElse(0);
                ApiException error = new ApiException(code, message, requestId, response.statusCode(), retryAfter);
                boolean retryable = response.statusCode() == 429 || (safe && response.statusCode() >= 500);
                if (!retryable || attempt >= maxRetries) {
                    throw error;
                }
                sleep(retryAfter > 0 ? retryAfter * 1000L : 200L * (1L << attempt));
                continue;
            }
            return Json.bind(Json.parse(body == null || body.isEmpty() ? "{}" : body), responseType);
        }
    }

    private static String text(Object value, String fallback) {
        return value == null ? fallback : String.valueOf(value);
    }

    private static void sleep(long millis) throws ApiException {
        try {
            Thread.sleep(millis);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new ApiException("Interrupted", "interrupted while waiting to retry", "", 0, 0);
        }
    }

    private static String form(Map<String, String> values) {
        StringBuilder b = new StringBuilder();
        for (Map.Entry<String, String> e : values.entrySet()) {
            if (b.length() > 0) {
                b.append('&');
            }
            b.append(URLEncoder.encode(e.getKey(), StandardCharsets.UTF_8)).append('=')
                    .append(URLEncoder.encode(e.getValue(), StandardCharsets.UTF_8));
        }
        return b.toString();
    }

    /** Alibaba Cloud percentEncode: RFC 3986, space as %20, '*' as %2A, '~' as is. */
    public static String percentEncode(String s) {
        return URLEncoder.encode(s, StandardCharsets.UTF_8).replace("+", "%20").replace("*", "%2A").replace("%7E", "~");
    }

    /** V1 signature: base64(HMAC-SHA1(secret + "&", string to sign)). */
    public static String sign(String method, Map<String, String> params, String secret) {
        StringBuilder canonical = new StringBuilder();
        for (Map.Entry<String, String> e : new TreeMap<>(params).entrySet()) {
            if ("Signature".equals(e.getKey())) {
                continue;
            }
            if (canonical.length() > 0) {
                canonical.append('&');
            }
            canonical.append(percentEncode(e.getKey())).append('=').append(percentEncode(e.getValue()));
        }
        String stringToSign = method + "&" + percentEncode("/") + "&" + percentEncode(canonical.toString());
        try {
            Mac mac = Mac.getInstance("HmacSHA1");
            mac.init(new SecretKeySpec((secret + "&").getBytes(StandardCharsets.UTF_8), "HmacSHA1"));
            return java.util.Base64.getEncoder().encodeToString(mac.doFinal(stringToSign.getBytes(StandardCharsets.UTF_8)));
        } catch (java.security.GeneralSecurityException e) {
            throw new IllegalStateException("HMAC-SHA1 is not available", e);
        }
    }

    /** Verifies an OpenMPS or OpenVOD callback: hex(HMAC-SHA1(secret, timestamp + "\n" + body)),
     * with a five minute tolerance on the timestamp. Header names are matched
     * case-insensitively. */
    public static boolean verifyCallback(Map<String, String> headers, byte[] body, String secret) {
        return verifyCallback(headers, body, secret, System.currentTimeMillis() / 1000L, 300);
    }

    public static boolean verifyCallback(Map<String, String> headers, byte[] body, String secret,
                                         long nowEpochSeconds, long maxSkewSeconds) {
        if (secret == null || secret.isEmpty()) return false;
        String timestamp = header(headers, "X-OpenVaaS-Timestamp");
        String signature = header(headers, "X-OpenVaaS-Signature");
        long seconds;
        try {
            seconds = Long.parseLong(timestamp);
        } catch (NumberFormatException e) {
            return false;
        }
        if (Math.abs(nowEpochSeconds - seconds) > maxSkewSeconds) {
            return false;
        }
        try {
            Mac mac = Mac.getInstance("HmacSHA1");
            mac.init(new SecretKeySpec(secret.getBytes(StandardCharsets.UTF_8), "HmacSHA1"));
            mac.update(timestamp.getBytes(StandardCharsets.UTF_8));
            mac.update((byte) '\n');
            StringBuilder hex = new StringBuilder();
            for (byte b : mac.doFinal(body)) {
                hex.append(String.format("%02x", b));
            }
            return MessageDigest.isEqual(hex.toString().getBytes(StandardCharsets.UTF_8),
                    signature.toLowerCase().getBytes(StandardCharsets.UTF_8));
        } catch (java.security.GeneralSecurityException e) {
            throw new IllegalStateException("HMAC-SHA1 is not available", e);
        }
    }

    private static String header(Map<String, String> headers, String name) {
        String v = headers.get(name);
        if (v != null) {
            return v;
        }
        for (Map.Entry<String, String> e : headers.entrySet()) {
            if (e.getKey().equalsIgnoreCase(name)) {
                return e.getValue();
            }
        }
        return "";
    }
}
