package com.openvaas.core;

/** An error returned by the API (or a transport failure). */
public class ApiException extends Exception {
    private static final long serialVersionUID = 1L;

    public final String code;
    public final String requestId;
    public final int httpStatus;
    /** The Retry-After header of a throttled call, in seconds (0 when absent). */
    public final int retryAfter;

    public ApiException(String code, String message, String requestId, int httpStatus, int retryAfter) {
        super(code + ": " + message + " (request " + requestId + ", http " + httpStatus + ")");
        this.code = code;
        this.requestId = requestId;
        this.httpStatus = httpStatus;
        this.retryAfter = retryAfter;
    }

    public boolean isThrottled() {
        return httpStatus == 429;
    }
}
