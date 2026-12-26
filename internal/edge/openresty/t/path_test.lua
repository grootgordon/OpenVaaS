-- Unit tests for openvaas.edge.path. Expected values ported from
-- internal/edge/edge_test.go (TestURLHelpers, TestCacheKeyAndTTLRules).
package.path = "../lua/?.lua;./?.lua;" .. package.path

local path = require "openvaas.edge.path"
local t = require "helper"

t.run("unescape", function()
    t.eq(path.unescape("/video/1/a.ts"), "/video/1/a.ts", "plain path")
    t.eq(path.unescape("%2Fvideo%2F1%2Fa.ts"), "/video/1/a.ts", "escaped path")
    t.eq(path.unescape("a+b.ts"), "a b.ts", "plus is a space")
    t.eq(path.unescape("100%25.ts"), "100%.ts", "percent escape")
    t.eq(path.unescape("%e4%b8%ad.ts"), "\xE4\xB8\xAD.ts", "raw bytes kept")
    t.eq(path.unescape("%zz.ts"), "%zz.ts", "invalid escape kept")
    t.eq(path.unescape("%2.ts"), "%2.ts", "truncated escape kept")
    t.eq(path.unescape("%"), "%", "lone percent kept")
    t.eq(path.unescape(""), "", "empty")
end)

t.run("clean and object_key", function()
    t.eq(path.clean("/video/1/a.ts"), "/video/1/a.ts", "plain")
    t.eq(path.clean("/"), "/", "root")
    t.eq(path.clean("/a/b/../c"), "/a/c", "dotdot")
    t.eq(path.clean("/a//b/./c/"), "/a/b/c", "empty and dot elements")
    t.eq(path.clean("/a/../../c"), "/c", "climbing past the root")
    t.eq(path.clean("/.."), "/", "dotdot at the root")
    t.eq(path.clean("a/b/../c"), "a/c", "unrooted")
    t.eq(path.clean("a/../.."), "..", "unrooted keeps climbing")
    t.eq(path.clean("/\xE4\xB8\xAD/x.ts"), "/\xE4\xB8\xAD/x.ts", "raw bytes")
    t.eq(path.object_key("/video/1/a.ts"), "video/1/a.ts", "key")
    t.eq(path.object_key("/video//1/./a.ts"), "video/1/a.ts", "key normalized")
    t.eq(path.object_key("/video/1/../../a.ts"), "a.ts", "key traversing")
    t.eq(path.object_key("/v/../../etc/passwd"), "etc/passwd", "never leaves the bucket")
    t.eq(path.object_key("/"), "", "root is the empty key")
    t.eq(path.object_key(""), "", "empty path")
end)

t.run("host_only", function()
    t.eq(path.host_only("VOD.Example.com:8080"), "vod.example.com", "port stripped")
    t.eq(path.host_only("[::1]:8080"), "::1", "ipv6 brackets")
    t.eq(path.host_only("[::1]"), "::1", "ipv6 without port")
    t.eq(path.host_only("[::1"), "[::1", "unclosed brackets kept")
    t.eq(path.host_only("vod.example.com"), "vod.example.com", "plain host")
    t.eq(path.host_only("  spaced.example.com "), "spaced.example.com", "trimmed")
    t.eq(path.host_only("a:b:c"), "a:b", "Go strips after the last colon")
    t.eq(path.host_only(""), "", "empty")
end)

t.run("canonical_query", function()
    t.eq(path.canonical_query("b=2&a=1&auth_key=x&auth_path=%2Fy"), "a=1&b=2", "sorted, auth dropped")
    t.eq(path.canonical_query(""), "", "empty")
    t.eq(path.canonical_query("a=1;b=2&auth_key=x"), "a=1;b=2", "semicolon is unparsable, kept verbatim")
    t.eq(path.canonical_query("a=1;b=2&auth_key=x&auth_path=%2Fy"), "a=1;b=2", "fallback drops both auth parameters")
    t.eq(path.canonical_query("a=2&a=1&a=3"), "a=2&a=1&a=3", "values keep their raw order")
    t.eq(path.canonical_query("b=2&a=1&a=0"), "a=1&a=0&b=2", "keys sorted, values raw")
    t.eq(path.canonical_query("a+b=1"), "a+b=1", "plus decodes to a space and back")
    t.eq(path.canonical_query("a=1&&b=2"), "a=1&b=2", "empty pairs skipped")
    t.eq(path.canonical_query("x%zz=1&auth_key=k"), "x%zz=1", "bad escape: raw fallback")
    t.eq(path.canonical_query("=v&a=1"), "=v&a=1", "empty key kept")
    t.eq(path.canonical_query("a=1/2"), "a=1%2F2", "slash is QueryEscaped")
    t.eq(path.canonical_query("k=%2F"), "k=%2F", "escaped slash round trips")
end)

t.run("parse_range resolves like the Go edge", function()
    local cases = {
        { "bytes=0-99", 1000, true, 0, 99 },
        { "bytes=-50", 1000, true, 950, 999 },
        { "bytes=-5000", 1000, true, 0, 999 },
        { "bytes=900-", 1000, true, 900, 999 },
        { "bytes=500-2000", 1000, true, 500, 999 },
        { "bytes=1000-", 1000, false, 0, 0 },
        { "bytes=-0", 1000, false, 0, 0 },
        { "bytes=0-0", 0, false, 0, 0 },
    }
    for i, c in ipairs(cases) do
        local spec, present = path.parse_range(c[1])
        t.eq(present, true, c[1] .. " present")
        local start, stop, ok = path.resolve(spec, c[2])
        t.eq(ok, c[3], c[1] .. " satisfiable")
        if ok then
            t.eq(start, c[4], c[1] .. " start")
            t.eq(stop, c[5], c[1] .. " end")
        end
    end
    for _, h in ipairs({
        "", "bytes=", "bytes=-", "bytes=abc", "bytes=5-1", "bytes=0-1,2-3",
        "items=0-1", "bytes=99999999999999999999-", "bytes=0-99999999999999999999",
        "bytes", "=0-1", "bytes=1-2-3", "bytes=+-1",
    }) do
        local _, present = path.parse_range(h)
        t.eq(present, false, h .. " absent")
    end
    t.eq(select(2, path.parse_range("BYTES=0-1")), true, "unit is case insensitive")
    t.eq(select(2, path.parse_range(" bytes=0-1 ")), true, "surrounding space trimmed")
end)

t.run("parse_range spec fields", function()
    local spec = path.parse_range("bytes=-50")
    t.eq(spec.start, -50, "suffix start is negative")
    t.eq(spec.suffix, true, "suffix flag")
    t.eq(spec["end"], -1, "open end")
    spec = path.parse_range("bytes=10-20")
    t.eq(spec.start, 10, "start")
    t.eq(spec["end"], 20, "end")
    t.eq(spec.suffix, false, "no suffix")
end)

t.run("content_type_for", function()
    t.eq(path.content_type_for("video/1/a.ts"), "video/mp2t", "ts")
    t.eq(path.content_type_for("a.m3u8"), "application/vnd.apple.mpegurl", "m3u8")
    t.eq(path.content_type_for("A.M3U8"), "application/vnd.apple.mpegurl", "upper case ext")
    t.eq(path.content_type_for("a.m4s"), "video/mp4", "m4s")
    t.eq(path.content_type_for("a.mp4"), "video/mp4", "mp4")
    t.eq(path.content_type_for("a.m4a"), "video/mp4", "m4a")
    t.eq(path.content_type_for("a.flv"), "video/x-flv", "flv")
    t.eq(path.content_type_for("a.mp3"), "audio/mpeg", "mp3")
    t.eq(path.content_type_for("a.aac"), "audio/aac", "aac")
    t.eq(path.content_type_for("a.mkv"), "video/x-matroska", "mkv")
    t.eq(path.content_type_for("a.jpeg"), "image/jpeg", "jpeg")
    t.eq(path.content_type_for("a.webp"), "image/webp", "webp")
    t.eq(path.content_type_for("a.vtt"), "text/vtt; charset=utf-8", "vtt")
    t.eq(path.content_type_for("a.srt"), "application/x-subrip; charset=utf-8", "srt")
    t.eq(path.content_type_for("a.json"), "application/json; charset=utf-8", "json")
    t.eq(path.content_type_for("a.key"), "application/octet-stream", "key")
    t.eq(path.content_type_for("a.txt"), "application/octet-stream", "unknown ext")
    t.eq(path.content_type_for("noext"), "application/octet-stream", "no ext")
    t.eq(path.content_type_for("dir.d/a"), "application/octet-stream", "dot in the directory")
end)

t.run("ttl", function()
    local rules = {
        { type = "suffix", content = ".TS", ttl = 10 },
        { type = "suffix", content = "m3u8", ttl = 0 },
        { type = "path", content = "/v/", ttl = 20 },
        { type = "all", ttl = 30 },
    }
    t.eq(path.ttl("/a.ts", rules, 60), 10, "suffix with a leading dot")
    t.eq(path.ttl("/A.ts", rules, 60), 10, "suffix matching is case insensitive")
    t.eq(path.ttl("/v/a.ts", rules, 60), 10, "first matching rule wins")
    t.eq(path.ttl("/v/a.mp4", rules, 60), 20, "path prefix on the raw path")
    t.eq(path.ttl("/x/a.mp4", rules, 60), 30, "all matches")
    t.eq(path.ttl("/x/a.m3u8", rules, 60), 0, "ttl 0 means bypass")
    t.eq(path.ttl("/x/a.mkv", rules, 60), 30, "all matches anything else too")
    t.eq(path.ttl("/v2/a.mp4", rules, 60), 30, "/v/ is a prefix, /v2/ is not")
    t.eq(path.ttl("/x/a.mp4", nil, 60), 60, "no rules: default")
    t.eq(path.ttl("/x/a.mp4", {}, 60), 60, "empty rules: default")
end)

t.run("has_scheme", function()
    t.eq(path.has_scheme("https://a/b.ts"), true, "https")
    t.eq(path.has_scheme("//a/b.ts"), true, "protocol relative")
    t.eq(path.has_scheme("data:text/plain,x"), true, "data uri")
    t.eq(path.has_scheme("seg/0001.ts"), false, "relative")
    t.eq(path.has_scheme("0001.ts"), false, "digit first")
    t.eq(path.has_scheme("/abs/0001.ts"), false, "absolute path")
    t.eq(path.has_scheme("./a:b.ts"), false, "dot first, colon later")
    t.eq(path.has_scheme("a+b:c.ts"), true, "plus in the scheme")
    t.eq(path.has_scheme(""), false, "empty")
end)

t.run("cache_key", function()
    t.eq(path.cache_key("scope", "7|3|0", "video/1/a.ts", "a=1&b=2"),
        "scope\x007|3|0\nvideo/1/a.ts\na=1&b=2", "scope, generations, path, query")
    t.eq(path.cache_key("scope", "0", "a.ts", ""),
        "scope\x000\na.ts\n", "empty query")
    t.eq(path.cache_key("s", "g", "k", "q"), "s\x00g\nk\nq", "one separator each")
end)

t.run("parse_int", function()
    t.eq(path.parse_int("123", 10), 123, "decimal")
    t.eq(path.parse_int("+123", 10), 123, "sign")
    t.eq(path.parse_int("-5", 10), -5, "negative")
    t.eq(path.parse_int("9223372036854775807", 10) == 2 ^ 63, true, "max int64 rounds to 2^63")
    t.eq(path.parse_int("9999999999999999999", 10), nil, "one over max int64")
    t.eq(path.parse_int("99999999999999999999", 10), nil, "twenty digits")
    t.eq(path.parse_int("12x", 10), nil, "not a digit")
    t.eq(path.parse_int("", 10), nil, "empty")
    t.eq(path.parse_int("ff", 16), 255, "hex")
    t.eq(path.parse_int("FF", 16), 255, "hex upper")
    t.eq(path.parse_int("8000000000000000", 16), nil, "hex over the int64 range")
    t.eq(path.parse_int("7fffffffffffffff", 16) == 2 ^ 63, true, "hex max int64 rounds to 2^63")
    t.eq(path.parse_int("6768a800", 16), 1734912000, "hex ts")
    t.eq(path.parse_int("xyz", 16), nil, "not hex")
end)

t.run("escape_segment", function()
    t.eq(path.escape_segment("a-z_9.ts"), "a-z_9.ts", "unreserved stay")
    t.eq(path.escape_segment("a b"), "a%20b", "space")
    t.eq(path.escape_segment("\xE4\xB8\xAD"), "%E4%B8%AD", "utf-8 bytes, upper case hex")
    t.eq(path.escape_segment("100%.ts"), "100%25.ts", "percent")
    t.eq(path.escape_segment("a+b"), "a%2Bb", "plus")
    t.eq(path.escape_segment("a/b"), "a%2Fb", "slash inside a segment")
    t.eq(path.escape_segment(""), "", "empty")
    t.eq(path.escape_segments("video/1/a b.ts"), "video/1/a%20b.ts", "segments joined")
    t.eq(path.escape_segments("v/../x.ts"), "v/%2E%2E/x.ts", "no dotdot survives")
    t.eq(path.escape_segments("v/./x.ts"), "v/%2E/x.ts", "no dot segment survives")
    t.eq(path.escape_segments(""), "", "empty key")
end)

t.run("valid_bucket", function()
    t.eq(path.valid_bucket("ovod-1001"), true, "plain name")
    t.eq(path.valid_bucket("a.b-c_d"), false, "underscore is not allowed")
    t.eq(path.valid_bucket("ab"), false, "too short")
    t.eq(path.valid_bucket(string.rep("a", 64)), false, "too long")
    t.eq(path.valid_bucket(string.rep("a", 63)), true, "63 characters")
    t.eq(path.valid_bucket("-abc"), false, "dash first")
    t.eq(path.valid_bucket("abc-"), false, "dash last")
    t.eq(path.valid_bucket(".abc"), false, "dot first")
    t.eq(path.valid_bucket("9abc9"), true, "digits at the ends")
    t.eq(path.valid_bucket("A"), false, "upper case is not allowed")
    t.eq(path.valid_bucket(""), false, "empty")
end)

t.finish("path_test.lua")
