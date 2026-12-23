package com.openvaas.core;

import java.io.IOException;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.nio.file.Path;
import java.time.Duration;
import java.util.Base64;
import java.util.Map;

/** Direct uploads from a trusted CreateUpload* or RefreshUploadVideo response. */
public final class Upload {
    private static final HttpClient HTTP = HttpClient.newBuilder()
            .followRedirects(HttpClient.Redirect.NEVER).connectTimeout(Duration.ofSeconds(15)).build();

    private Upload() {}

    private static Map<?, ?> decode(String value) {
        return (Map<?, ?>) Json.parse(new String(Base64.getDecoder().decode(value), StandardCharsets.UTF_8));
    }

    /** Stream the file directly to the gateway. No access key is needed. */
    public static long putFile(String address, String auth, Path file)
            throws IOException, InterruptedException, ApiException {
        Map<?, ?> dst = decode(address);
        Map<?, ?> cred = decode(auth);
        String id = (String) dst.get("Id");
        String kind = (String) dst.get("Kind");
        String token = (String) cred.get("UploadToken");
        URI endpoint = URI.create((String) dst.get("Endpoint"));
        if (endpoint.getHost() == null || endpoint.getUserInfo() != null || endpoint.getQuery() != null
                || endpoint.getFragment() != null || id == null || !id.matches("[a-zA-Z0-9_-]+")
                || kind == null || !kind.matches("video|image|attached") || !id.equals(cred.get("Id"))
                || !kind.equals(cred.get("Kind")) || token == null || token.isEmpty()) {
            throw new IllegalArgumentException("invalid upload ticket");
        }
        HttpRequest request = HttpRequest.newBuilder(URI.create(endpoint + "/" + kind + "/" + id))
                .timeout(Duration.ofHours(2))
                .header("Content-Type", "application/octet-stream")
                .header("X-Upload-Token", token)
                .PUT(HttpRequest.BodyPublishers.ofFile(file)).build();
        HttpResponse<String> response = HTTP.send(request, HttpResponse.BodyHandlers.ofString());
        if (response.statusCode() != 200) {
            throw new ApiException("UploadFailed", "gateway rejected upload",
                    response.headers().firstValue("X-Request-Id").orElse(""), response.statusCode(), 0);
        }
        Map<?, ?> result = (Map<?, ?>) Json.parse(response.body());
        if (!id.equals(result.get("Id")) || !"Completed".equals(result.get("Status"))) {
            throw new IOException("incomplete upload");
        }
        return ((Number) result.get("Size")).longValue();
    }
}
