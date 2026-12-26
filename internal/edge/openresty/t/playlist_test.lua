-- Unit tests for openvaas.edge.playlist. The exact expected strings are
-- ported from internal/edge/auth_test.go (TestPlaylistRewrite), with the
-- signature computed independently like authKeyFor does.
package.path = "../lua/?.lua;./?.lua;" .. package.path

local playlist = require "openvaas.edge.playlist"
local path = require "openvaas.edge.path"
local t = require "helper"
local md5 = require "resty.md5"
local str = require "resty.string"

local PLAY_KEY = "play-key"
local NOW = 1767000000
local SCOPE = "/video/1/index.m3u8"

local function md5hex(s)
    local d = md5.new()
    d:update(s)
    return str.to_hex(d:final())
end

local function auth_key_for(typ, signed_path, ts)
    local ts_str = string.format("%d", ts)
    if typ:lower() == "c" then ts_str = string.format("%x", ts) end
    local signed
    if typ:lower() == "b" then
        signed = signed_path .. ts_str .. "rand123" .. "1001" .. PLAY_KEY
    else
        signed = signed_path .. "-" .. ts_str .. "-rand123-1001-" .. PLAY_KEY
    end
    return ts_str .. "-rand123-1001-" .. md5hex(signed)
end

local master = table.concat({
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
    "https://other.example/abs.ts",
    "//cdn.other/abs2.ts",
    "",
}, "\n")

local media = table.concat({
    "#EXTM3U",
    "#EXT-X-TARGETDURATION:6",
    "#EXTINF:6.0,",
    "seg/0001.ts",
    "#EXTINF:6.0,",
    "seg/0002.ts?token=abc",
    "#EXT-X-ENDLIST",
    "",
}, "\n")

t.run("master playlist, exact Go expectation", function()
    local ak = auth_key_for("a", SCOPE, NOW)
    local suffix = "?auth_key=" .. ak .. "&auth_path=%2Fvideo%2F1%2Findex.m3u8"
    local want = table.concat({
        "#EXTM3U",
        "#EXT-X-VERSION:3",
        '#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",URI="audio/index.m3u8' .. suffix .. '"',
        '#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100000,URI="iframe.m3u8' .. suffix .. '"',
        "#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=1280x720",
        "v/720p.m3u8?x=1&auth_key=" .. ak .. "&auth_path=%2Fvideo%2F1%2Findex.m3u8",
        "#EXT-X-STREAM-INF:BANDWIDTH=400000",
        "v/360p.m3u8" .. suffix,
        '#EXT-X-MAP:URI="init.mp4' .. suffix .. '"',
        '#EXT-X-KEY:METHOD=AES-128,URI="key.bin?k=1&auth_key=' .. ak
            .. '&auth_path=%2Fvideo%2F1%2Findex.m3u8",IV=0x1',
        "seg/0001.ts?keep=1&auth_key=" .. ak .. "&auth_path=%2Fvideo%2F1%2Findex.m3u8",
        "https://other.example/abs.ts",
        "//cdn.other/abs2.ts",
        "",
    }, "\n")
    t.eq(playlist.rewrite(master, ak, SCOPE), want, "rewritten")
    -- the cache holds the origin bytes; rewriting again from a rewritten
    -- body is idempotent (stale parameters are replaced, not appended)
    t.eq(playlist.rewrite(want, ak, SCOPE), want, "idempotent")
end)

t.run("media playlist with the master scope", function()
    local ak = auth_key_for("a", SCOPE, NOW)
    local suffix = "?auth_key=" .. ak .. "&auth_path=%2Fvideo%2F1%2Findex.m3u8"
    local want = table.concat({
        "#EXTM3U",
        "#EXT-X-TARGETDURATION:6",
        "#EXTINF:6.0,",
        "seg/0001.ts" .. suffix,
        "#EXTINF:6.0,",
        "seg/0002.ts?token=abc&auth_key=" .. ak .. "&auth_path=%2Fvideo%2F1%2Findex.m3u8",
        "#EXT-X-ENDLIST",
        "",
    }, "\n")
    t.eq(playlist.rewrite(media, ak, SCOPE), want, "rewritten with the verified path")
end)

t.run("without auth_path the request path propagates", function()
    local ak = auth_key_for("a", "/video/1/v/360p.m3u8", NOW)
    local want = "seg/0001.ts?auth_key=" .. ak .. "&auth_path=%2Fvideo%2F1%2Fv%2F360p.m3u8\n"
    t.eq(playlist.rewrite("seg/0001.ts\n", ak, "/video/1/v/360p.m3u8"), want, "self scope")
end)

t.run("structure is preserved", function()
    local ak = auth_key_for("a", SCOPE, NOW)
    local suffix = "?auth_key=" .. ak .. "&auth_path=%2Fvideo%2F1%2Findex.m3u8"
    -- CRLF line endings and the trailing empty line survive both passes
    t.eq(playlist.rewrite((master:gsub("\n", "\r\n")), ak, SCOPE),
        (playlist.rewrite(master, ak, SCOPE):gsub("\n", "\r\n")),
        "crlf preserved")
    -- a fragment is preserved
    t.eq(playlist.rewrite("seg.ts?x=1#frag\n", ak, SCOPE),
        "seg.ts?x=1&auth_key=" .. ak .. "&auth_path=%2Fvideo%2F1%2Findex.m3u8#frag\n",
        "fragment kept")
    -- empty query: the parameters start after "?"
    t.eq(playlist.rewrite("seg/0001.ts\n", ak, SCOPE), "seg/0001.ts" .. suffix .. "\n", "no query")
    -- an empty line and a comment line pass through untouched
    t.eq(playlist.rewrite("\n#EXTM3U\n# a comment\n", ak, SCOPE),
        "\n#EXTM3U\n# a comment\n", "non URI lines")
    -- lines with surrounding whitespace behave like the Go edge: the
    -- trimmed URI is rewritten
    t.eq(playlist.rewrite("  seg.ts  \n", ak, SCOPE), "seg.ts" .. suffix .. "\n", "trimmed uri")
end)

t.run("absolute URIs are untouched", function()
    local ak = auth_key_for("a", SCOPE, NOW)
    t.eq(playlist.rewrite('https://other.example/abs.ts\n', ak, SCOPE),
        "https://other.example/abs.ts\n", "https")
    t.eq(playlist.rewrite('//cdn.other/abs2.ts\n', ak, SCOPE),
        "//cdn.other/abs2.ts\n", "protocol relative")
    t.eq(playlist.rewrite('#EXT-X-KEY:METHOD=AES-128,URI="https://other/k.bin"\n', ak, SCOPE),
        '#EXT-X-KEY:METHOD=AES-128,URI="https://other/k.bin"\n', "absolute in a tag")
    t.eq(playlist.rewrite('#EXT-X-MEDIA:TYPE=AUDIO,URI="data:text/plain,x"\n', ak, SCOPE),
        '#EXT-X-MEDIA:TYPE=AUDIO,URI="data:text/plain,x"\n', "data uri in an extra tag")
end)

t.finish("playlist_test.lua")
