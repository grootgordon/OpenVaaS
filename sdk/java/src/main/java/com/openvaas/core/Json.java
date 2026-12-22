package com.openvaas.core;

import java.lang.reflect.Field;
import java.lang.reflect.ParameterizedType;
import java.lang.reflect.Type;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * A minimal JSON reader and writer for the SDK's data classes (public
 * fields), so that the SDK needs no third-party library.
 */
public final class Json {
    private Json() {
    }

    // ------------------------------------------------------------ write

    /** Encodes a value: a data class, map, list, string, number, boolean or null. */
    public static String encode(Object value) {
        StringBuilder b = new StringBuilder();
        write(b, value);
        return b.toString();
    }

    private static void write(StringBuilder b, Object v) {
        if (v == null) {
            b.append("null");
        } else if (v instanceof String) {
            writeString(b, (String) v);
        } else if (v instanceof Number || v instanceof Boolean) {
            b.append(v.toString());
        } else if (v instanceof Map) {
            b.append('{');
            boolean first = true;
            for (Map.Entry<?, ?> e : ((Map<?, ?>) v).entrySet()) {
                if (!first) {
                    b.append(',');
                }
                first = false;
                writeString(b, String.valueOf(e.getKey()));
                b.append(':');
                write(b, e.getValue());
            }
            b.append('}');
        } else if (v instanceof Iterable) {
            b.append('[');
            boolean first = true;
            for (Object e : (Iterable<?>) v) {
                if (!first) {
                    b.append(',');
                }
                first = false;
                write(b, e);
            }
            b.append(']');
        } else {
            // A data class: its public fields, in declaration order.
            b.append('{');
            boolean first = true;
            for (Field f : v.getClass().getFields()) {
                Object fv;
                try {
                    fv = f.get(v);
                } catch (IllegalAccessException e) {
                    continue;
                }
                if (fv == null) {
                    continue;
                }
                if (!first) {
                    b.append(',');
                }
                first = false;
                writeString(b, f.getName());
                b.append(':');
                write(b, fv);
            }
            b.append('}');
        }
    }

    private static void writeString(StringBuilder b, String s) {
        b.append('"');
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"':
                    b.append("\\\"");
                    break;
                case '\\':
                    b.append("\\\\");
                    break;
                case '\n':
                    b.append("\\n");
                    break;
                case '\r':
                    b.append("\\r");
                    break;
                case '\t':
                    b.append("\\t");
                    break;
                default:
                    if (c < 0x20) {
                        b.append(String.format("\\u%04x", (int) c));
                    } else {
                        b.append(c);
                    }
            }
        }
        b.append('"');
    }

    // ------------------------------------------------------------ read

    /** Parses JSON into maps, lists, strings, longs, doubles, booleans and nulls. */
    public static Object parse(String json) {
        Parser p = new Parser(json);
        p.skipWhitespace();
        Object v = p.value();
        p.skipWhitespace();
        if (p.pos != json.length()) {
            throw new IllegalArgumentException("unexpected trailing data at " + p.pos);
        }
        return v;
    }

    private static final class Parser {
        private final String s;
        private int pos;

        Parser(String s) {
            this.s = s;
        }

        void skipWhitespace() {
            while (pos < s.length() && Character.isWhitespace(s.charAt(pos))) {
                pos++;
            }
        }

        Object value() {
            skipWhitespace();
            if (pos >= s.length()) {
                throw new IllegalArgumentException("unexpected end of JSON");
            }
            char c = s.charAt(pos);
            switch (c) {
                case '{': {
                    pos++;
                    Map<String, Object> map = new LinkedHashMap<>();
                    skipWhitespace();
                    if (peek() == '}') {
                        pos++;
                        return map;
                    }
                    while (true) {
                        skipWhitespace();
                        String key = string();
                        skipWhitespace();
                        expect(':');
                        map.put(key, value());
                        skipWhitespace();
                        char next = next();
                        if (next == '}') {
                            return map;
                        }
                        if (next != ',') {
                            throw new IllegalArgumentException("expected , or } at " + (pos - 1));
                        }
                    }
                }
                case '[': {
                    pos++;
                    List<Object> list = new ArrayList<>();
                    skipWhitespace();
                    if (peek() == ']') {
                        pos++;
                        return list;
                    }
                    while (true) {
                        list.add(value());
                        skipWhitespace();
                        char next = next();
                        if (next == ']') {
                            return list;
                        }
                        if (next != ',') {
                            throw new IllegalArgumentException("expected , or ] at " + (pos - 1));
                        }
                    }
                }
                case '"':
                    return string();
                case 't':
                    expectLiteral("true");
                    return Boolean.TRUE;
                case 'f':
                    expectLiteral("false");
                    return Boolean.FALSE;
                case 'n':
                    expectLiteral("null");
                    return null;
                default:
                    return number();
            }
        }

        private char peek() {
            return pos < s.length() ? s.charAt(pos) : '\0';
        }

        private char next() {
            if (pos >= s.length()) {
                throw new IllegalArgumentException("unexpected end of JSON");
            }
            return s.charAt(pos++);
        }

        private void expect(char c) {
            if (next() != c) {
                throw new IllegalArgumentException("expected " + c + " at " + (pos - 1));
            }
        }

        private void expectLiteral(String literal) {
            if (!s.startsWith(literal, pos)) {
                throw new IllegalArgumentException("expected " + literal + " at " + pos);
            }
            pos += literal.length();
        }

        private String string() {
            expect('"');
            StringBuilder b = new StringBuilder();
            while (true) {
                char c = next();
                if (c == '"') {
                    return b.toString();
                }
                if (c != '\\') {
                    b.append(c);
                    continue;
                }
                char esc = next();
                switch (esc) {
                    case '"':
                    case '\\':
                    case '/':
                        b.append(esc);
                        break;
                    case 'b':
                        b.append('\b');
                        break;
                    case 'f':
                        b.append('\f');
                        break;
                    case 'n':
                        b.append('\n');
                        break;
                    case 'r':
                        b.append('\r');
                        break;
                    case 't':
                        b.append('\t');
                        break;
                    case 'u':
                        b.append((char) Integer.parseInt(s.substring(pos, pos + 4), 16));
                        pos += 4;
                        break;
                    default:
                        throw new IllegalArgumentException("bad escape \\" + esc + " at " + (pos - 1));
                }
            }
        }

        private Object number() {
            int start = pos;
            if (peek() == '-') {
                pos++;
            }
            boolean floating = false;
            while (pos < s.length()) {
                char c = s.charAt(pos);
                if (c >= '0' && c <= '9') {
                    pos++;
                } else if (c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
                    floating = floating || c == '.' || c == 'e' || c == 'E';
                    pos++;
                } else {
                    break;
                }
            }
            String text = s.substring(start, pos);
            return floating ? (Object) Double.valueOf(text) : (Object) Long.valueOf(text);
        }
    }

    // ------------------------------------------------------------ bind

    /** Binds parsed JSON to a data class with public fields. */
    public static <T> T bind(Object source, Class<T> type) {
        Object v = convert(source, type);
        return type.cast(v);
    }

    private static Object convert(Object src, Type type) {
        if (src == null) {
            return null;
        }
        if (type instanceof ParameterizedType) {
            ParameterizedType pt = (ParameterizedType) type;
            Class<?> raw = (Class<?>) pt.getRawType();
            if (List.class.isAssignableFrom(raw)) {
                Type item = pt.getActualTypeArguments()[0];
                List<Object> out = new ArrayList<>();
                for (Object e : (List<?>) src) {
                    out.add(convert(e, item));
                }
                return out;
            }
            if (Map.class.isAssignableFrom(raw)) {
                Type item = pt.getActualTypeArguments()[1];
                Map<String, Object> out = new LinkedHashMap<>();
                for (Map.Entry<?, ?> e : ((Map<?, ?>) src).entrySet()) {
                    out.put(String.valueOf(e.getKey()), convert(e.getValue(), item));
                }
                return out;
            }
            return src;
        }
        if (!(type instanceof Class)) {
            return src;
        }
        Class<?> c = (Class<?>) type;
        if (c == String.class) {
            return src instanceof String ? src : String.valueOf(src);
        }
        if (c == long.class || c == Long.class) {
            return ((Number) src).longValue();
        }
        if (c == int.class || c == Integer.class) {
            return ((Number) src).intValue();
        }
        if (c == double.class || c == Double.class) {
            return ((Number) src).doubleValue();
        }
        if (c == boolean.class || c == Boolean.class) {
            return (Boolean) src;
        }
        if (c == Object.class || Map.class.isAssignableFrom(c) || List.class.isAssignableFrom(c)) {
            return src;
        }
        if (!(src instanceof Map)) {
            return src;
        }
        Map<?, ?> map = (Map<?, ?>) src;
        try {
            Object out = c.getDeclaredConstructor().newInstance();
            for (Field f : c.getFields()) {
                Object v = map.get(f.getName());
                if (v == null) {
                    continue;
                }
                f.set(out, convert(v, f.getGenericType()));
            }
            return out;
        } catch (ReflectiveOperationException e) {
            throw new IllegalArgumentException("cannot bind " + c.getName(), e);
        }
    }
}
