package com.openvaas.core;

import java.lang.reflect.Field;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/** Turns a request object into form parameters. */
public final class Params {
    private Params() {
    }

    /**
     * Flattens the public fields of a request object: strings, numbers and
     * booleans are sent as they are, data classes, maps and lists as JSON
     * strings, and fields marked {@link Indexed} as Name.1, Name.2, ...
     * Null fields are left out.
     */
    public static Map<String, String> flatten(Object request) {
        Map<String, String> out = new LinkedHashMap<>();
        if (request == null) {
            return out;
        }
        for (Field f : request.getClass().getFields()) {
            Object v;
            try {
                v = f.get(request);
            } catch (IllegalAccessException e) {
                continue;
            }
            if (v == null) {
                continue;
            }
            if (f.isAnnotationPresent(Indexed.class) && v instanceof List) {
                int i = 1;
                for (Object item : (List<?>) v) {
                    out.put(f.getName() + "." + (i++), scalar(item));
                }
                continue;
            }
            out.put(f.getName(), scalar(v));
        }
        return out;
    }

    private static String scalar(Object v) {
        if (v instanceof String || v instanceof Number || v instanceof Boolean) {
            return String.valueOf(v);
        }
        return Json.encode(v);
    }
}
