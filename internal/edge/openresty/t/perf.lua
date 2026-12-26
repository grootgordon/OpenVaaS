-- Micro benchmark of the hot path functions: microseconds per call for
-- the frozen oracle (the pre-optimization implementation in ./oracle/)
-- and the current implementation, on the inputs from the measurement
-- table. Run manually with resty, not by run.sh:
--
--   cd internal/edge/openresty/t
--   OPENRESTY_RESTY=/path/to/resty $OPENRESTY_RESTY perf.lua
package.path = "../lua/?.lua;./?.lua;./oracle/?.lua;" .. package.path

local path = require "openvaas.edge.path"
local opath = require "oracle.path"
local playlist = require "openvaas.edge.playlist"
local oplaylist = require "oracle.playlist"
local state = require "openvaas.edge.state"

local hex32 = "8f4b1c2d3e5a6b7c8d9e0f1a2b3c4d5e"
local auth_key = "1767000000-rand123-1001-" .. hex32
local auth_path = "/video/1/index.m3u8"
local signed_query = "auth_key=" .. auth_key
    .. "&auth_path=%2Fvideo%2F1%2Findex.m3u8"

-- Several variants per row and a rotating index: with one constant
-- input LuaJIT folds the whole benchmark loop away (it reported 0 us).
local unescape_paths = {}
for i = 1, 8 do
    unescape_paths[i] = "/video/2024/0" .. i % 8 .. "/seg-" .. i .. "-0001.ts"
end
local unescape_keys = {}
for i = 1, 8 do
    unescape_keys[i] = (1767000000 + i) .. "-rand12" .. i .. "-100" .. i
        .. "-" .. hex32:sub(1, 31) .. tostring(i % 10)
end
local object_paths = {}
for i = 1, 8 do
    object_paths[i] = "/video/" .. hex32:sub(1 + i % 8) .. hex32:sub(1, i % 8)
        .. "/hls/index.m3u8"
end
local signed_queries = { signed_query }
for i = 2, 8 do
    signed_queries[i] = "auth_key=" .. unescape_keys[i]
        .. "&auth_path=%2Fvideo%2F1%2Fseg-000" .. i .. ".ts"
end

local master_lines = {
    "#EXTM3U",
    "#EXT-X-VERSION:3",
    '#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",URI="audio/index.m3u8"',
    '#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100000,URI="iframe.m3u8"',
    "#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=1280x720",
    "v/720p.m3u8?x=1",
    "#EXT-X-STREAM-INF:BANDWIDTH=400000",
    "v/360p.m3u8",
    '#EXT-X-MAP:URI="init.mp4"',
    '#EXT-X-KEY:METHOD=AES-128,URI="key.bin?k=1",IV=0x1',
    "seg/0001.ts?auth_key=stale&keep=1",
    "",
}
local master = table.concat(master_lines, "\n")

local media_lines = { "#EXTM3U", "#EXT-X-VERSION:3", "#EXT-X-TARGETDURATION:6" }
for i = 1, 300 do
    media_lines[#media_lines + 1] = "#EXTINF:6.0,"
    media_lines[#media_lines + 1] = string.format("seg/%04d.ts", i)
end
media_lines[#media_lines + 1] = "#EXT-X-ENDLIST"
local media = table.concat(media_lines, "\n") .. "\n"

local ttl_rules = {
    { type = "suffix", content = ".ts", ttl = 3600 },
    { type = "path", content = "/video/", ttl = 60 },
    { type = "all", ttl = 10 },
}
-- Several rule tables, each seen once so the weak cache of path.ttl is
-- warm: in the server the same compiled table is passed on every
-- request. Rotating the tables keeps the JIT from folding the oracle's
-- constant normalization out of the benchmark loop.
local ttl_rule_sets = {}
local compiled_rule_sets = {}
for v = 1, 4 do
    local set = {
        { type = "suffix", content = "." .. (v % 2 == 0 and "TS" or "ts"), ttl = 3600 },
        { type = "path", content = "/video/", ttl = 60 },
        { type = "all", ttl = 10 },
    }
    ttl_rule_sets[v] = set
    local compiled = {}
    for i, r in ipairs(set) do
        local content = tostring(r.content or "")
        local want = (content:gsub("^%s+", ""))
        want = (want:gsub("%s+$", ""))
        compiled[i] = {
            type = r.type,
            content = content,
            want = want:lower():gsub("^%.", ""),
            ttl = r.ttl,
        }
    end
    compiled_rule_sets[v] = compiled
end
path.ttl("/x.ts", ttl_rule_sets[1], 86400)
path.ttl("/x.ts", ttl_rule_sets[2], 86400)
path.ttl("/x.ts", ttl_rule_sets[3], 86400)
path.ttl("/x.ts", ttl_rule_sets[4], 86400)

state.generations = { ["example.com"] = {
    [""] = 7, ["/video"] = 3, ["/video/1"] = 2,
    ["/video/1/hls"] = 1, ["/video/1/hls/index.m3u8"] = 5,
} }

-- bench cycles the input list and sinks the results, so every call
-- does real work; batches run until at least 150 ms of CPU time is
-- spent, so the clock granularity does not matter for the small
-- functions.
local sink = 0

local function make(fn, inputs)
    local i = 0
    local n = #inputs
    return function()
        i = i % n + 1
        local input = inputs[i]
        -- a table input is a list of arguments (path and rules), a
        -- string input is the single argument
        local v
        if type(input) == "table" then
            v = fn(input[1], input[2], input[3])
        else
            v = fn(input)
        end
        if type(v) == "string" then sink = sink + #v
        elseif type(v) == "number" then sink = sink + v end
    end
end

local function bench(fn)
    for _ = 1, 2000 do fn() end
    local n, done = 5000, 0
    local t0 = os.clock()
    local elapsed = 0
    repeat
        for _ = 1, n do fn() end
        done = done + n
        elapsed = os.clock() - t0
    until elapsed >= 0.15
    return elapsed / done * 1e6
end

local rows = {
    { "unescape, request path",
        make(opath.unescape, unescape_paths), make(path.unescape, unescape_paths) },
    { "unescape, auth_key",
        make(opath.unescape, unescape_keys), make(path.unescape, unescape_keys) },
    { "object_key, /video/<32hex>/hls/index.m3u8",
        make(opath.object_key, object_paths), make(path.object_key, object_paths) },
    { "query_escape, ovod-1001",
        make(opath.query_escape, { "ovod-1001", "ovod-1002", "ovod-1003" }),
        make(path.query_escape, { "ovod-1001", "ovod-1002", "ovod-1003" }) },
    { "query_escape, auth_path value",
        make(opath.query_escape, { auth_path, "/video/1/v/720p.m3u8" }),
        make(path.query_escape, { auth_path, "/video/1/v/720p.m3u8" }) },
    { "canonical_query, signed (auth_key + auth_path)",
        make(opath.canonical_query, signed_queries),
        make(path.canonical_query, signed_queries) },
    { "canonical_query, a=1&b=2&c=3",
        make(opath.canonical_query, { "a=1&b=2&c=3", "b=2&a=1&c=3", "a=1&c=3&b=2" }),
        make(path.canonical_query, { "a=1&b=2&c=3", "b=2&a=1&c=3", "a=1&c=3&b=2" }) },
    { "ttl, 4 rotating rule sets",
        make(function(p, r) return opath.ttl(p, r, 86400) end,
            { { "/video/1/a.ts", ttl_rule_sets[1] }, { "/video/1/a.mp4", ttl_rule_sets[2] },
                { "/video/2/b.ts", ttl_rule_sets[3] }, { "/video/2/b.mp4", ttl_rule_sets[4] } }),
        make(function(p, r) return path.ttl(p, r, 86400) end,
            { { "/video/1/a.ts", ttl_rule_sets[1] }, { "/video/1/a.mp4", ttl_rule_sets[2] },
                { "/video/2/b.ts", ttl_rule_sets[3] }, { "/video/2/b.mp4", ttl_rule_sets[4] } }) },
    { "ttl_compiled, 4 rotating rule sets",
        make(function(p, r) return path.ttl(p, r, 86400) end,
            { { "/video/1/a.ts", ttl_rule_sets[1] }, { "/video/1/a.mp4", ttl_rule_sets[2] },
                { "/video/2/b.ts", ttl_rule_sets[3] }, { "/video/2/b.mp4", ttl_rule_sets[4] } }),
        make(function(p, r) return path.ttl_compiled(p, r, 86400) end,
            { { "/video/1/a.ts", compiled_rule_sets[1] }, { "/video/1/a.mp4", compiled_rule_sets[2] },
                { "/video/2/b.ts", compiled_rule_sets[3] }, { "/video/2/b.mp4", compiled_rule_sets[4] } }) },
    { "generation_chain, video/1/hls/seg-0001.ts",
        make(function(p) return state.generation_chain("example.com", p) end,
            { "video/1/hls/seg-0001.ts", "video/1/hls/seg-0002.ts" }),
        make(function(p) return state.generation_chain("example.com", p) end,
            { "video/1/hls/seg-0001.ts", "video/1/hls/seg-0002.ts" }) },
    { "playlist.rewrite, master 2 variants + tags",
        make(function(body) return oplaylist.rewrite(body, auth_key, auth_path) end,
            { master }),
        make(function(body) return playlist.rewrite(body, auth_key, auth_path) end,
            { master }) },
    { "playlist.rewrite, media 300 segments",
        make(function(body) return oplaylist.rewrite(body, auth_key, auth_path) end,
            { media }),
        make(function(body) return playlist.rewrite(body, auth_key, auth_path) end,
            { media }) },
}

io.write(string.format("%-44s %10s %10s %8s\n", "function / input", "oracle", "new", "speedup"))
for _, row in ipairs(rows) do
    -- Bench each side twice and keep the better number: a background
    -- timer interrupt must not inflate a column.
    local o = math.min(bench(row[2]), bench(row[2]))
    local n = math.min(bench(row[3]), bench(row[3]))
    io.write(string.format("%-44s %8.2fus %8.2fus %7.2fx\n",
        row[1], o, n, o / n))
end
io.write(string.format("sink %d\n", sink))
