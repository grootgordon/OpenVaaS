-- Differential test of the optimized hot path modules against the
-- frozen oracle copies in ./oracle/. The oracle is the implementation
-- as it was before the optimization and is never edited; any difference
-- reported here is a bug in the optimized code, never a reason to
-- touch the oracle. Inputs come from a seeded xorshift32 PRNG, so a
-- reported input (#index, seed is fixed below) reproduces exactly by
-- rerunning this file.
package.path = "../lua/?.lua;./?.lua;" .. package.path

local path = require "openvaas.edge.path"
local opath = require "oracle.path"
local playlist = require "openvaas.edge.playlist"
local oplaylist = require "oracle.playlist"
local urlauth = require "openvaas.edge.urlauth"
local ourlauth = require "oracle.urlauth"
local referer = require "openvaas.edge.referer"
local oreferer = require "oracle.referer"
local t = require "helper"
local md5 = require "resty.md5"
local str = require "resty.string"
local bit = require "bit"

-- Inputs per function. The brief demands at least 50,000.
local N = 50000

-- ----------------------------------------------------------------- rng

local seed = 0x315eed
local function next_r()
    seed = bit.band(bit.bxor(seed, bit.lshift(seed, 13)), 0xffffffff)
    seed = bit.band(bit.bxor(seed, bit.rshift(seed, 17)), 0xffffffff)
    seed = bit.band(bit.bxor(seed, bit.lshift(seed, 5)), 0xffffffff)
    return seed
end
local function rand(n) return next_r() % n end
local function pick(list) return list[rand(#list) + 1] end

-- ------------------------------------------------------- diff harness

local total = 0
local failures = 0
local shown = 0

local function show(v)
    if type(v) == "string" then return string.format("%q", v) end
    return tostring(v)
end

local function report(name, i, detail, got, want)
    failures = failures + 1
    if shown < 5 then
        shown = shown + 1
        io.write(string.format(
            "  DIFF %s #%d %s\n    new    = %s\n    oracle = %s\n",
            name, i, detail, show(got), show(want)))
    end
end

local function section(name, fn)
    local before = failures
    local ok, err = pcall(fn)
    if not ok then
        failures = failures + 1
        io.write("  PANIC in " .. name .. ": " .. tostring(err) .. "\n")
    end
    io.write(string.format("%s: %d differences\n", name, failures - before))
end

-- Join n random pieces, occasionally a long repetition of one piece.
local function joined(pieces, maxn, long_at)
    local n = rand(maxn + 1)
    if long_at and rand(long_at) == 0 then
        return "/" .. string.rep("a/", rand(120) + 1) .. "b.ts"
    end
    local parts = {}
    for i = 1, n do parts[i] = pieces[rand(#pieces) + 1] end
    return table.concat(parts)
end

-- A byte pool that contains every byte, biased towards the unreserved
-- set and "=" so the common shapes dominate without losing coverage.
local BYTE_POOL = {}
do
    local plain = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~=/ "
    for i = 1, #plain do
        local c = plain:sub(i, i)
        BYTE_POOL[#BYTE_POOL + 1] = c
        BYTE_POOL[#BYTE_POOL + 1] = c
        BYTE_POOL[#BYTE_POOL + 1] = c
    end
    for b = 0, 255 do BYTE_POOL[#BYTE_POOL + 1] = string.char(b) end
end

local function rand_string(maxlen)
    local len = rand(maxlen + 1)
    local parts = {}
    for i = 1, len do parts[i] = BYTE_POOL[rand(#BYTE_POOL) + 1] end
    return table.concat(parts)
end

-- ------------------------------------------------------------ unescape

local UNESC_PIECES = {
    "a", "b.ts", "/video/1", "\xE4\xB8\xAD", "%41", "%2f", "%2F", "%zz",
    "%", "%a", "%1g", "%00", "%e4%b8%ad", "+", "++", "100%25", "a+b.ts",
    "%C", "7", "%Ab", "x%", " ",
}

section("unescape", function()
    for i = 1, N do
        local s = joined(UNESC_PIECES, 8)
        total = total + 1
        local a, b = path.unescape(s), opath.unescape(s)
        if a ~= b then report("unescape", i, show(s), a, b) end
    end
end)

-- ------------------------------------------------- clean and object_key

local CLEAN_PIECES = {
    "a", "b.ts", "video", "1", "..", ".", "/", "//", "/./", "/../",
    "a/../../b", ".hidden", "a..b", "\\", " ", "\xE4\xB8\xAD", "x/", "trailing/", "",
}
local CLEAN_SPECIALS = {
    "", "/", "//", "/./", "/../", "a/../../b", "a/b/", "/a/b/", "a/b//",
    "/a//b/", "a/./b/./c", "/..", "..", ".", "/a/b/..", "a/../..",
    "/a/b/c/", "///", "/a/.../b", "/a/b/./", "\\", "/\\", "/\xE4\xB8\xAD/.",
    "/a/.", "/a/../b/../c", "relative/path", "/a/", "/a./b", "/..x", "/x..",
}

local function clean_corpus(n)
    for i = 1, n do
        local s
        local r = rand(20)
        if r == 0 then
            s = CLEAN_SPECIALS[rand(#CLEAN_SPECIALS) + 1]
        elseif r == 1 then
            s = "/" .. string.rep("a/", rand(120) + 1) .. "b"
        else
            s = joined(CLEAN_PIECES, 8)
        end
        total = total + 1
        local a, b = path.clean(s), opath.clean(s)
        if a ~= b then report("clean", i, show(s), a, b) end
    end
end

section("clean", function() clean_corpus(N) end)

section("object_key", function()
    for i = 1, N do
        local s
        local r = rand(20)
        if r == 0 then
            s = CLEAN_SPECIALS[rand(#CLEAN_SPECIALS) + 1]
        elseif r == 1 then
            s = "/" .. string.rep("v/", rand(80) + 1) .. "a.ts"
        else
            s = joined(CLEAN_PIECES, 8)
        end
        total = total + 1
        local a, b = path.object_key(s), opath.object_key(s)
        if a ~= b then report("object_key", i, show(s), a, b) end
    end
end)

-- ------------------------------------------------------------------ ext

local EXT_PIECES = {
    "a.ts", "b", ".", "..", "/", "/dir.d/a", "x.M3U8", ".hidden", "a..b",
    "\xE4\xB8\xAD.ts", "a.", "noext", " ", "a/b/c.mp4", "/", "y/",
}

section("ext", function()
    for i = 1, N do
        local s = joined(EXT_PIECES, 6)
        total = total + 1
        local a, b = path.ext(s), opath.ext(s)
        if a ~= b then report("ext", i, show(s), a, b) end
    end
end)

-- ------------------------------------------------------ canonical_query

local QUERY_PIECES = {
    "a=1", "b=2", "a=2", "a=0", "auth_key=x", "auth_key=abc-123", "auth_key",
    "auth_path=%2Fvideo%2F1%2Findex.m3u8", "auth_path=/x", "auth_path",
    "key", "key=", "=v", "=", "%41%3D1", "x%zz=1", "k=%2F", "a=1;b=2", ";",
    "%3B", "%E4%B8%AD=%E4%B8%AD", "a=b=c", "a==", "sp%20ace=1", "plus+plus=2",
    "longkeyname=longvaluename", "%26=1", "tilde~key=1", "dot.key=1",
    "dash-key=1", "n=1&n=2", "tail=", "=head", "m", "%2B=1", "q=%E4%B8%AD",
}

section("canonical_query", function()
    for i = 1, N do
        local s = joined(QUERY_PIECES, 6)
        if rand(15) == 0 then s = s .. "&" end
        total = total + 1
        local a, b = path.canonical_query(s), opath.canonical_query(s)
        if a ~= b then report("canonical_query", i, show(s), a, b) end
    end
end)

-- ------------------------------------------------- string encoders

local ESC_SPECIALS = {
    "", " ", "a b", "ovod-1001", "\xE4\xB8\xAD", "%", "+", "/", "~",
    "\x00", "\xFF", "a~b.c-d_e", "play-key", "100%", "a=b", "x;y", "q?r",
    "a#b", "&", "\r\n", "\t",
}

local function esc_corpus(n, name, fn)
    for i = 1, n do
        local s
        if rand(6) == 0 then
            s = ESC_SPECIALS[rand(#ESC_SPECIALS) + 1]
        else
            s = rand_string(24)
        end
        total = total + 1
        local a, b = fn(path, s), fn(opath, s)
        if a ~= b then report(name, i, show(s), a, b) end
    end
end

section("query_escape", function()
    esc_corpus(N, "query_escape", function(m, s) return m.query_escape(s) end)
end)

section("escape_segment", function()
    esc_corpus(N, "escape_segment", function(m, s) return m.escape_segment(s) end)
end)

local SEG_PIECES = {
    "a", "b.ts", "video 1", "\xE4\xB8\xAD", "x=y", "q?r", "100%", "a#b",
    ".", "..", "...", "-", "_", "~", "sp ace", "%2F", "+",
}

section("escape_segments", function()
    for i = 1, N do
        local s
        if rand(8) == 0 then
            s = rand_string(20)
        else
            local nseg = rand(5)
            local parts = {}
            for j = 1, nseg do parts[j] = SEG_PIECES[rand(#SEG_PIECES) + 1] end
            s = table.concat(parts, "/")
        end
        total = total + 1
        local a, b = path.escape_segments(s), opath.escape_segments(s)
        if a ~= b then report("escape_segments", i, show(s), a, b) end
    end
end)

-- ------------------------------------------------------------- ttl rules

local TTL_PATHS = {
    "/a.ts", "/A.TS", "/v/index.m3u8", "/x/y.mp4", "/noext", "/dir.d/a",
    "/", "", "/a.", ".", "/a.b/c.ts", "/\xE4\xB8\xAD.ts", "/a.ts/", "/v2/a.mp4",
    "/b.M3U8", "relative/x.ts", "/x/y.mkv", "/v/a.m3u8",
}
local RULE_TYPES = {
    "suffix", "path", "all", "SUFFIX", "Path", "ALL", " suffix", "suffix ",
    "unknown", "", "suffix", "suffix",
}
local RULE_CONTENTS = {
    ".ts", "TS", ".m3u8", "m3u8", ".M3U8", "/v/", "/video", "", " ", ".",
    "..ts", "\xE4\xB8\xAD", "ts",
}

local function rand_rules()
    local n = rand(5)
    local rules = {}
    for i = 1, n do
        local r = {}
        if rand(10) ~= 0 then r.type = RULE_TYPES[rand(#RULE_TYPES) + 1] end
        if rand(10) ~= 0 then r.content = RULE_CONTENTS[rand(#RULE_CONTENTS) + 1] end
        r.ttl = rand(6)
        rules[i] = r
    end
    return rules
end

-- Mirrors exactly what state.lua compiles per configuration version:
-- type trimmed and lower cased, content as delivered, want the lower
-- cased suffix without the leading dot.
local function normalize_rules(rules)
    local out = {}
    for i, r in ipairs(rules or {}) do
        local typ = tostring(r.type or "")
        local content = tostring(r.content or "")
        local trimmed_type = (typ:gsub("^%s+", ""))
        trimmed_type = (trimmed_type:gsub("%s+$", ""))
        local want = (content:gsub("^%s+", ""))
        want = (want:gsub("%s+$", ""))
        out[i] = {
            type = trimmed_type:lower(),
            content = content,
            want = want:lower():gsub("^%.", ""),
            ttl = r.ttl,
        }
    end
    return out
end

section("ttl and ttl_compiled", function()
    for i = 1, N do
        local p
        if rand(4) == 0 then p = joined(CLEAN_PIECES, 5)
        else p = pick(TTL_PATHS) end
        local rules = rand_rules()
        local default = pick({ 60, 0, 3600, -1, 86400 })
        total = total + 1
        local a = path.ttl(p, rules, default)
        local b = opath.ttl(p, rules, default)
        if a ~= b then
            report("ttl", i, show(p) .. " rules=" .. tostring(#rules), a, b)
        end
        local c = path.ttl_compiled(p, normalize_rules(rules), default)
        if c ~= b then
            report("ttl_compiled", i, show(p) .. " rules=" .. tostring(#rules), c, b)
        end
    end
end)

-- --------------------------------------------------------- ranges

local RANGE_SPECIALS = {
    "bytes=0-99", "bytes=-50", "bytes=-0", "bytes=900-", "bytes=5-1",
    "bytes=0-1,2-3", "items=0-1", "bytes", "=0-1", "bytes=1-2-3", "bytes=+-1",
    "bytes=99999999999999999999-", "bytes=0-99999999999999999999",
    "BYTES=0-1", " bytes=0-1 ", "bytes=", "bytes=-", "bytes=abc", "",
    "bytes=0-", "bytes=18446744073709551615-", "bytes=9223372036854775807-",
    "bytes= 0 - 1 ", "bytes=+0-1", "bytes=0-01", "bytes=007-08", "bytes=-00",
    "bytes=0-0", "bytes=1-", "bytes=-1", "bytes=2-1",
}
local DIGITS = { "0", "1", "2", "3", "4", "5", "6", "7", "8", "9" }

local function rand_range()
    local unit = pick({ "bytes", "BYTES", "items", "bytes", "bytes" })
    local n1, n2 = "", ""
    for _ = 1, rand(22) do n1 = n1 .. pick(DIGITS) end
    for _ = 1, rand(22) do n2 = n2 .. pick(DIGITS) end
    local v = n1 .. "-" .. n2
    if rand(8) == 0 then v = v .. "," .. n1 end
    return unit .. "=" .. v
end

local function spec_equal(a, b)
    if a == nil or b == nil then return a == b end
    return a.start == b.start and a["end"] == b["end"] and a.suffix == b.suffix
end

section("parse_range and resolve", function()
    for i = 1, N do
        local h
        if rand(3) == 0 then h = RANGE_SPECIALS[rand(#RANGE_SPECIALS) + 1]
        else h = rand_range() end
        local size = pick({ 0, 1, 2, 1000, 70368744177664, rand(100000) })
        total = total + 1
        local sa, pa = path.parse_range(h)
        local sb, pb = opath.parse_range(h)
        local ok = pa == pb and spec_equal(sa, sb)
        local r1a, r2a, ka = path.resolve(sa, size)
        local r1b, r2b, kb = opath.resolve(sb, size)
        ok = ok and ka == kb and r1a == r1b and r2a == r2b
        if not ok then
            report("parse_range", i, show(h) .. " size=" .. tostring(size),
                "present=" .. tostring(pa) .. " start=" .. tostring(r1a)
                .. " end=" .. tostring(r2a) .. " ok=" .. tostring(ka),
                "present=" .. tostring(pb) .. " start=" .. tostring(r1b)
                .. " end=" .. tostring(r2b) .. " ok=" .. tostring(kb))
        end
    end
    -- resolve with raw spec tables that never came out of parse_range
    for i = 1, N do
        local spec = {
            start = rand(20001) - 10000,
            ["end"] = rand(20001) - 10000,
            suffix = rand(2) == 0,
        }
        local size = rand(1000)
        total = total + 1
        local r1a, r2a, ka = path.resolve(spec, size)
        local r1b, r2b, kb = opath.resolve(spec, size)
        if ka ~= kb or r1a ~= r1b or r2a ~= r2b then
            report("resolve", i, show(spec.start) .. ".." .. show(spec["end"])
                .. " suffix=" .. tostring(spec.suffix) .. " size=" .. tostring(size),
                "start=" .. tostring(r1a) .. " end=" .. tostring(r2a)
                .. " ok=" .. tostring(ka),
                "start=" .. tostring(r1b) .. " end=" .. tostring(r2b)
                .. " ok=" .. tostring(kb))
        end
    end
end)

-- ------------------------------------------------------------ has_scheme

local SCHEME_PIECES = {
    "https://a/b.ts", "//a/b.ts", "data:text/plain,x", "seg/0001.ts",
    "0001.ts", "/abs/0001.ts", "./a:b.ts", "a+b:c.ts", "", "a:", ":", "::",
    "1a:", "-x:", ".x:", "Zx9-.://y", "a;b:", "\xE4\xB8\xAD:x", "http://x",
    "a.-", "a..b", "x/y:z", "a1.", "a-", "a+", "a.:b", "x:", "0:", ":a",
}

section("has_scheme", function()
    for i = 1, N do
        local s
        if rand(3) == 0 then s = SCHEME_PIECES[rand(#SCHEME_PIECES) + 1]
        else s = rand_string(12) end
        total = total + 1
        local a, b = path.has_scheme(s), opath.has_scheme(s)
        if a ~= b then report("has_scheme", i, show(s), a, b) end
    end
end)

-- ----------------------------------------------------------- starts_with

section("starts_with", function()
    local prefixes = { "", "a", "/", "auth_key=", "auth_path=", "#EXT-X-KEY:",
        "http://", "https://", "//", "\xE4\xB8\xAD", "%", "x" }
    for i = 1, N do
        local s = rand_string(10)
        local p
        if rand(2) == 0 then p = pick(prefixes) else p = rand_string(4) end
        total = total + 1
        local a, b = path.starts_with(s, p), opath.starts_with(s, p)
        if a ~= b then report("starts_with", i, show(s) .. " prefix=" .. show(p), a, b) end
    end
end)

-- ------------------------------------------------------ playlist rewrite

local URI_LINES = {
    "seg/0001.ts", "seg/0002.ts", "v/720p.m3u8?x=1", "v/360p.m3u8",
    "seg/0003.ts?auth_key=stale&keep=1", "seg/0004.ts?auth_path=%2Fold&z=1",
    "seg.ts#frag", "seg2.ts?q=1#f", "https://other.example/abs.ts",
    "//cdn.other/abs2.ts", "data:text/plain,x", "a:b:c", "seg?",
    "9:10.ts", "seg?a=b&auth_key=old#c", "seg#", "seg?auth_key",
    "seg?x=auth_key=1", "seg?a=1&", "seg?&", "padded-no-space.ts",
}
local TAG_LINES = {
    '#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",URI="audio/index.m3u8"',
    '#EXT-X-MEDIA:TYPE=AUDIO,URI="https://other/k"',
    '#EXT-X-MEDIA:URI="a",URI="b"',
    '#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=1,URI="iframe.m3u8?auth_key=old"',
    '#EXT-X-MAP:URI="init.mp4"',
    '#EXT-X-KEY:METHOD=AES-128,URI="key.bin?k=1",IV=0x1',
    '#EXT-X-KEY:URI=""',
    '#EXT-X-MAP:URI="init.mp4',
    '#EXT-X-MEDIA:URI=data:text/plain,x',
    '#EXT-X-STREAM-INF:BANDWIDTH=800000',
    '#EXT-X-MEDIA:URI="x#y?z"',
    '#EXT-X-MEDIA:URI="seg.ts?auth_key=stale&x=1#f"',
}
local OTHER_LINES = {
    "#EXTM3U", "# a comment", "", "   ", "#EXT-X-ENDLIST", "#EXT-X-VERSION:3",
    "#EXT-X-TARGETDURATION:6", "#EXTINF:6.0,", "#EXT-X-DISCONTINUITY",
}

local AUTH_PATH_PICKS = {
    "", "/video/1/index.m3u8", "/a/b/c.m3u8", "/index.m3u8", "/x y/z.ts",
    "/\xE4\xB8\xAD/x.m3u8", "/a~b/c-d_e.m3u8", "/v/720p.m3u8",
}
local KEY_CHARS = {}
do
    local kc = "abcdefABCDEF0123456789-"
    for j = 1, #kc do KEY_CHARS[j] = kc:sub(j, j) end
end

local function rand_auth_key()
    local len = rand(41)
    local parts = {}
    for i = 1, len do parts[i] = KEY_CHARS[rand(#KEY_CHARS) + 1] end
    return table.concat(parts)
end

local function playlist_body()
    local n = rand(10) + 2
    local lines = {}
    for i = 1, n do
        local r = rand(10)
        local line
        if r < 4 then line = URI_LINES[rand(#URI_LINES) + 1]
        elseif r < 7 then line = TAG_LINES[rand(#TAG_LINES) + 1]
        else line = OTHER_LINES[rand(#OTHER_LINES) + 1] end
        if rand(8) == 0 then line = "  " .. line end
        lines[i] = line
    end
    local sep_mode = rand(3)
    local parts = {}
    for i = 1, n do
        local sep
        if sep_mode == 0 then sep = "\n"
        elseif sep_mode == 1 then sep = "\r\n"
        else sep = rand(2) == 0 and "\n" or "\r\n" end
        parts[#parts + 1] = lines[i]
        if i < n or rand(2) == 0 then parts[#parts + 1] = sep end
    end
    return table.concat(parts)
end

section("playlist.rewrite", function()
    for i = 1, N do
        local body = playlist_body()
        local ak = rand_auth_key()
        local ap
        if rand(3) == 0 then ap = AUTH_PATH_PICKS[rand(#AUTH_PATH_PICKS) + 1]
        else ap = rand_auth_key() end
        total = total + 1
        local a = playlist.rewrite(body, ak, ap)
        local b = oplaylist.rewrite(body, ak, ap)
        if a ~= b then
            report("playlist.rewrite", i,
                "body=" .. show(body) .. " key=" .. show(ak) .. " path=" .. show(ap), a, b)
        end
    end
end)

-- ------------------------------------------------------- urlauth

local function md5hex(s)
    local d = md5.new()
    d:update(s)
    return str.to_hex(d:final())
end

local KEY_STRING = "play-key"
local NOW = 1767000000

-- Mirrors authKeyFor of the Go tests: the key is built independently of
-- the module under test.
local function auth_key_for(typ, signed_path, ts)
    local lower = typ:lower()
    local ts_str = string.format("%d", ts)
    if lower == "c" then ts_str = string.format("%x", ts) end
    local signed
    if lower == "b" then
        signed = signed_path .. ts_str .. "rand123" .. "1001" .. KEY_STRING
    else
        signed = signed_path .. "-" .. ts_str .. "-rand123-1001-" .. KEY_STRING
    end
    return ts_str .. "-rand123-1001-" .. md5hex(signed)
end

local VERIFY_PATHS = {
    "/video/1/a.ts", "/video/1/index.m3u8", "/a.ts", "", "/video/1/seg/0001.ts",
    "/video/2/seg/0001.ts", "/index.m3u8", "/video/1x/a.ts",
    "/video/1/../2/x.ts", "video/1/index.m3u8", "/video/1/../1/index.m3u8",
    "/video/123/source.mp4", "/video/123/source.m3u8", "/x.ts", "/b.ts",
    "/images/other.jpg", "/video/1/v/720p.m3u8", "/video/10/seg.ts",
    "/video/11/index.m3u8", "/video/1", "/video/1/a/../b.ts",
}
local VERIFY_SCOPES = {
    "/video/1/index.m3u8", "/index.m3u8", "/a.ts", "/v/x.m3u8",
    "video/1/i.m3u8", "/a/../b.m3u8", "/b.ts", "/x.m3u8", "",
    "/d/source.m3u8", "/video/1/hls.m3u8",
}
local JUNK_PARTS = {
    "", "0", string.rep("0", 32), "xyz", "deadbeef", "12",
    string.rep("f", 32), string.rep("F", 32), string.rep("a", 40),
}
local HEXALPHA = "0123456789abcdefABCDEF"

section("urlauth.verify", function()
    for i = 1, N do
        local typ = pick({ "a", "b", "c", "A", "C", "a", "b", "c" })
        local signed_path = pick(VERIFY_PATHS)
        local ts = NOW + rand(40001) - 20000
        local timeout = pick({ 0, 60, 3600, 86400 })
        local now = ts + rand(timeout * 2 + 3) - timeout - 1
        local scope = pick(VERIFY_SCOPES)
        local ap = pick({ "", scope, scope, "" })
        local cfg = { type = typ, key = KEY_STRING, timeout = timeout }
        if rand(12) == 0 then
            cfg.type = pick({ " a", "A ", "d", "", "ab", "c", nil })
        end
        local ak
        local mode = rand(10)
        if mode < 5 then
            ak = auth_key_for(typ:lower(), signed_path, ts)
        elseif mode < 7 then
            -- valid structure, one part wrong: wrong digests in every
            -- position, case flips of the digest, empty parts
            ak = auth_key_for(typ:lower(), signed_path, ts)
            local p1 = string.sub(ak, 1, string.find(ak, "-", 1, true) - 1)
            local rest = string.sub(ak, string.find(ak, "-", 1, true) + 1)
            local p2 = string.sub(rest, 1, string.find(rest, "-", 1, true) - 1)
            rest = string.sub(rest, string.find(rest, "-", 1, true) + 1)
            local p3 = string.sub(rest, 1, string.find(rest, "-", 1, true) - 1)
            local p4 = string.sub(rest, string.find(rest, "-", 1, true) + 1)
            local which = rand(4) + 1
            if which == 1 then p1 = pick(JUNK_PARTS)
            elseif which == 2 then p2 = pick(JUNK_PARTS)
            elseif which == 3 then p3 = pick(JUNK_PARTS)
            else
                if rand(3) == 0 then
                    p4 = p4:upper()
                elseif #p4 > 0 then
                    local pos = rand(#p4) + 1
                    local repl = HEXALPHA:sub(rand(#HEXALPHA) + 1, rand(#HEXALPHA) + 1)
                    p4 = string.sub(p4, 1, pos - 1) .. repl .. string.sub(p4, pos + 1)
                end
            end
            ak = p1 .. "-" .. p2 .. "-" .. p3 .. "-" .. p4
        elseif mode < 8 then
            ak = auth_key_for(pick({ "a", "b", "c" }), signed_path, ts)
            if rand(2) == 0 then
                ak = ak .. "-extra"
            else
                ak = rand_auth_key() .. "-" .. rand_auth_key()
            end
        else
            local function rp()
                local len = rand(13)
                local parts = {}
                for j = 1, len do parts[j] = KEY_CHARS[rand(#KEY_CHARS) + 1] end
                return table.concat(parts)
            end
            ak = rp() .. "-" .. rp() .. "-" .. rp() .. "-" .. rp()
        end
        if rand(20) == 0 then ak = nil end
        local req = signed_path
        if rand(5) == 0 then req = pick(VERIFY_PATHS) end
        if rand(30) == 0 then cfg.key = pick({ "", nil, "other-key" }) end
        total = total + 1
        local a = urlauth.verify(req, ak, ap, now, cfg)
        local b = ourlauth.verify(req, ak, ap, now, cfg)
        if a ~= b then
            report("urlauth.verify", i, "req=" .. show(req) .. " key=" .. show(ak)
                .. " scope=" .. show(ap) .. " now=" .. tostring(now)
                .. " type=" .. show(cfg.type) .. " cfgkey=" .. show(cfg.key)
                .. " timeout=" .. tostring(cfg.timeout), a, b)
        end
    end
end)

section("within_scope", function()
    for i = 1, N do
        local req
        if rand(3) == 0 then req = joined(CLEAN_PIECES, 5)
        else req = pick(VERIFY_PATHS) end
        local scope
        if rand(3) == 0 then scope = joined(CLEAN_PIECES, 5)
        else scope = pick(VERIFY_SCOPES) end
        total = total + 1
        local a, b = urlauth.within_scope(req, scope), ourlauth.within_scope(req, scope)
        if a ~= b then
            report("within_scope", i, "req=" .. show(req) .. " scope=" .. show(scope), a, b)
        end
    end
end)

section("constant_time_eq", function()
    for i = 1, N do
        local a = rand_string(40)
        local b
        local m = rand(7)
        if m == 0 then b = a
        elseif m == 1 then b = a .. string.char(rand(256))
        elseif m == 2 then b = string.sub(a, 2)
        elseif m == 3 then
            b = a
            if #b > 0 then
                local pos = rand(#b) + 1
                b = string.sub(b, 1, pos - 1) .. string.char(rand(256))
                    .. string.sub(b, pos + 1)
            end
        elseif m == 4 then b = rand_string(40)
        elseif m == 5 then b = pick({ "", string.rep("a", 32), string.rep("0", 32) })
        else b = rand_string(rand(4))
        end
        if rand(20) == 0 then a = pick({ nil, 5, true }) end
        if rand(20) == 0 then b = pick({ nil, {}, "0" }) end
        total = total + 1
        local ra, rb = urlauth.constant_time_eq(a, b), ourlauth.constant_time_eq(a, b)
        if ra ~= rb then
            report("constant_time_eq", i, show(a) .. " vs " .. show(b), ra, rb)
        end
    end
end)

-- ------------------------------------------------------- referer

local PATTERN_PIECES = {
    "*.example.com", "exact.Test", "", "  ", "cdn.*.com", "a.b+c.com",
    "a(b", "x*y*z", "*", "+", ".", "(.", "$^", "%d", "test", "*EVIL*",
    "a*b*c*d*e", "-", "**", "a*", "*a", "a?b", "[x]", "%%", "trail ",
    " lead", "\xE4\xB8\xAD*.com", "a.b.c", "*.*",
}

section("referer.compile_patterns", function()
    for i = 1, N do
        local list = {}
        local n = rand(5)
        for j = 1, n do list[j] = PATTERN_PIECES[rand(#PATTERN_PIECES) + 1] end
        total = total + 1
        local a = referer.compile_patterns(list)
        local b = oreferer.compile_patterns(list)
        local same = #a == #b
        if same then
            for j = 1, #a do
                if a[j] ~= b[j] then same = false break end
            end
        end
        if not same then
            report("compile_patterns", i, show(table.concat(list, "|")),
                show(table.concat(a, "|")), show(table.concat(b, "|")))
        end
    end
end)

local REF_HEADERS = {
    "http://WWW.Example.com:8080/p", "https://a.b.c/x?y#z",
    "//cdn.other/abs2.ts", "garbage", "", "not a url",
    "http://user:pw@Host.example.com/x", "http://host:abc/", "http://host:/",
    "http://host", "http://host?x=1", "http://[::1]:8443/p", "http://[::1/x",
    "http://host]", "http://%E4%B8%AD.example/", "http://a%2Fb/",
    "http://a b/", "http://host/#", "ftp://x:22/y", "HTTP://X/",
    "http://host:0/", "http://host:99999/", "http://[v1.x]:1/",
    "  http://pad.example/  ", "\rhttp://x/", "http://x\ty/",
    "http://a@b@c/", "http://@host/", "http://host%2Fx/", "http://[::1]:x/",
    "http://host:1a/", "//host.no.scheme/q", "/no/host", "http://", "://x",
    "a://b", "http://xn--mnchen-3ya.com/p", "http://m\xC3\xBCnchen.de/",
    "http://[::ffff:1.2.3.4]/", "http://a%B/", "http://a%00b/",
    "http://x#y:z", "http://x:1:2/", "https://sub.host.example:443/a/b?c#d",
}

section("referer.referer_host", function()
    for i = 1, N do
        local s
        if rand(4) == 0 then s = rand_string(24)
        else s = REF_HEADERS[rand(#REF_HEADERS) + 1] end
        total = total + 1
        local a, b = referer.referer_host(s), oreferer.referer_host(s)
        if a ~= b then report("referer_host", i, show(s), a, b) end
    end
end)

section("referer.referer_allowed", function()
    for i = 1, N do
        local wl, bl = {}, {}
        for _ = 1, rand(4) do wl[#wl + 1] = PATTERN_PIECES[rand(#PATTERN_PIECES) + 1] end
        for _ = 1, rand(3) do bl[#bl + 1] = PATTERN_PIECES[rand(#PATTERN_PIECES) + 1] end
        if rand(8) == 0 then wl = nil end
        if rand(8) == 0 then bl = nil end
        local ae = rand(2) == 0
        local rec_n = {
            white = referer.compile_patterns(wl),
            black = referer.compile_patterns(bl),
            allow_empty = ae,
        }
        local rec_o = {
            white = oreferer.compile_patterns(wl),
            black = oreferer.compile_patterns(bl),
            allow_empty = ae,
        }
        local hdr
        if rand(4) == 0 then hdr = rand_string(30)
        else hdr = REF_HEADERS[rand(#REF_HEADERS) + 1] end
        total = total + 1
        local a = referer.referer_allowed(rec_n, hdr)
        local b = oreferer.referer_allowed(rec_o, hdr)
        if a ~= b then
            report("referer_allowed", i, "header=" .. show(hdr)
                .. " white=" .. show(table.concat(rec_n.white, "|"))
                .. " black=" .. show(table.concat(rec_n.black, "|"))
                .. " allow_empty=" .. tostring(ae), a, b)
        end
    end
end)

-- ---------------------------------------------------------------- verdict

io.write(string.format(
    "diff_test.lua: %d comparisons over %d sections, %d differences (seed 0x315eed)\n",
    total, 17, failures))
t.eq(failures, 0, "no differences against the oracle")
t.finish("diff_test.lua")
