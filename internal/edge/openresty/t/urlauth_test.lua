-- Unit tests for openvaas.edge.urlauth. Expected values ported from
-- internal/edge/auth_test.go (TestURLAuthTypes, TestURLAuthEdgeCases,
-- TestAuthPathScope, the pure parts of each).
package.path = "../lua/?.lua;./?.lua;" .. package.path

local urlauth = require "openvaas.edge.urlauth"
local path = require "openvaas.edge.path"
local t = require "helper"
local md5 = require "resty.md5"
local str = require "resty.string"

local PLAY_KEY = "play-key"
local NOW = 1767000000

local function md5hex(s)
    local d = md5.new()
    d:update(s)
    return str.to_hex(d:final())
end

-- auth_key_for mirrors authKeyFor in internal/edge/auth_test.go: the
-- key is built the way the VOD control plane does, independently of the
-- module under test.
local function auth_key_for(typ, signed_path, ts)
    local lower = typ:lower()
    local ts_str = string.format("%d", ts)
    if lower == "c" then ts_str = string.format("%x", ts) end
    local signed
    if lower == "b" then
        signed = signed_path .. ts_str .. "rand123" .. "1001" .. PLAY_KEY
    else
        signed = signed_path .. "-" .. ts_str .. "-rand123-1001-" .. PLAY_KEY
    end
    return ts_str .. "-rand123-1001-" .. md5hex(signed)
end

local function auth(typ, timeout)
    return { type = typ, key = PLAY_KEY, timeout = timeout }
end

t.run("types a b c accept and reject", function()
    for _, typ in ipairs({ "a", "b", "c", "A", "C" }) do
        local p = "/video/1/a.ts"
        local ak = auth_key_for(typ, p, NOW)
        local cfg = auth(typ, 3600)
        t.eq(urlauth.verify(p, ak, "", NOW, cfg), true, typ .. " valid at now")
        -- the md5 hex is compared case-insensitively
        local parts = path.split(ak, "-")
        local upper = parts[1] .. "-" .. parts[2] .. "-" .. parts[3] .. "-" .. parts[4]:upper()
        t.eq(urlauth.verify(p, upper, "", NOW, cfg), true, typ .. " upper case signature")
        -- tampered path
        t.eq(urlauth.verify("/video/1/b.ts", ak, "", NOW, cfg), false, typ .. " other path")
        t.eq(urlauth.verify("/video/1/a.ts/../b.ts", ak, "", NOW, cfg), false, typ .. " traversing path")
        t.eq(urlauth.verify("/video/10/a.ts", ak, "", NOW, cfg), false, typ .. " other number")
        -- tampered signature
        local zeros = parts[1] .. "-" .. parts[2] .. "-" .. parts[3] .. "-" .. string.rep("0", 32)
        t.eq(urlauth.verify(p, zeros, "", NOW, cfg), false, typ .. " zero signature")
        -- bumped timestamp with the old signature
        local ts2 = NOW + 1
        local ts2_str = string.format("%d", ts2)
        if typ:lower() == "c" then ts2_str = string.format("%x", ts2) end
        t.eq(urlauth.verify(p, ts2_str .. "-" .. parts[2] .. "-" .. parts[3] .. "-" .. parts[4],
            "", NOW, cfg), false, typ .. " bumped ts, old sig")
        -- the other type's formula does not validate (a and c share one
        -- formula and differ only in the timestamp radix)
        if typ:lower() == "a" then
            t.eq(urlauth.verify(p, auth_key_for("b", p, NOW), "", NOW, cfg), false, "a rejects a b key")
        elseif typ:lower() == "b" then
            t.eq(urlauth.verify(p, auth_key_for("a", p, NOW), "", NOW, cfg), false, "b rejects an a key")
        end
        -- missing or malformed
        t.eq(urlauth.verify(p, "", "", NOW, cfg), false, typ .. " empty auth_key")
        t.eq(urlauth.verify(p, "garbage", "", NOW, cfg), false, typ .. " garbage")
        t.eq(urlauth.verify(p, "1-2-3", "", NOW, cfg), false, typ .. " three parts")
        t.eq(urlauth.verify(p, "1-2-3-4-5", "", NOW, cfg), false, typ .. " five parts")
        t.eq(urlauth.verify(p, "x-rand123-1001-" .. parts[4], "", NOW, cfg), false, typ .. " bad ts")
        -- an empty uid part is structurally legal when the signature matches
        local ets = string.format("%d", NOW)
        if typ:lower() == "c" then ets = string.format("%x", NOW) end
        local esigned
        if typ:lower() == "b" then
            esigned = p .. ets .. "r" .. PLAY_KEY
        else
            esigned = p .. "-" .. ets .. "-r--" .. PLAY_KEY
        end
        t.eq(urlauth.verify(p, ets .. "-r--" .. md5hex(esigned), "", NOW, cfg), true,
            typ .. " empty uid with a matching signature")
        -- expiry: now > ts + timeout is rejected, equal is not
        t.eq(urlauth.verify(p, auth_key_for(typ, p, NOW - 3601), "", NOW, cfg), false, typ .. " expired")
        t.eq(urlauth.verify(p, auth_key_for(typ, p, NOW - 3600), "", NOW, cfg), true, typ .. " at the limit")
        t.eq(urlauth.verify(p, auth_key_for(typ, p, NOW - 3599), "", NOW, cfg), true, typ .. " fresh")
        -- a future timestamp is not expired
        t.eq(urlauth.verify(p, auth_key_for(typ, p, NOW + 3600), "", NOW, cfg), true, typ .. " future ts")
    end
end)

t.run("edge cases", function()
    -- timeout 0 never expires
    local old = NOW - 20 * 365 * 86400
    t.eq(urlauth.verify("/a.ts", auth_key_for("a", "/a.ts", old), "", NOW, auth("a", 0)), true,
        "no timeout accepts a 20 year old key")
    -- unknown type fails closed
    t.eq(urlauth.verify("/a.ts", auth_key_for("a", "/a.ts", NOW), "", NOW, auth("d", 3600)), false,
        "unknown type")
    -- empty key fails closed
    t.eq(urlauth.verify("/a.ts", auth_key_for("a", "/a.ts", NOW), "", NOW,
        { type = "a", key = "", timeout = 3600 }), false, "empty key")
    -- nil auth and nil auth_key fail closed
    t.eq(urlauth.verify("/a.ts", auth_key_for("a", "/a.ts", NOW), "", NOW, nil), false, "nil auth")
    t.eq(urlauth.verify("/a.ts", nil, "", NOW, auth("a", 3600)), false, "nil auth_key")
    -- empty ts or sig part
    t.eq(urlauth.verify("/a.ts", "-rand123-1001-" .. string.rep("0", 32), "", NOW, auth("a", 3600)), false,
        "empty ts part")
    t.eq(urlauth.verify("/a.ts", NOW .. "-rand123-1001-", "", NOW, auth("a", 3600)), false,
        "empty sig part")
end)

t.run("type c hexadecimal timestamp", function()
    local ts = 1734912000
    local ak = auth_key_for("c", "/a.ts", ts)
    t.eq(path.starts_with(ak, string.format("%x", ts) .. "-"), true, "hex ts prefix")
    t.eq(urlauth.verify("/a.ts", ak, "", ts + 60, auth("c", 60)), true, "valid at ts+timeout")
    t.eq(urlauth.verify("/a.ts", ak, "", ts + 61, auth("c", 60)), false, "expired at ts+timeout+1")
end)

t.run("auth_path scope", function()
    local scope = "/video/1/index.m3u8"
    local ak = auth_key_for("a", scope, NOW)
    local cfg = auth("a", 3600)
    -- the playlist itself and everything under its directory
    t.eq(urlauth.verify(scope, ak, scope, NOW, cfg), true, "the playlist")
    t.eq(urlauth.verify("/video/1/seg/0001.ts", ak, scope, NOW, cfg), true, "a segment")
    t.eq(urlauth.verify("/video/1/v/720p.m3u8", ak, scope, NOW, cfg), true, "a variant playlist")
    -- the directory itself is neither the playlist nor a file below it
    t.eq(urlauth.verify("/video/1", ak, scope, NOW, cfg), false, "the directory")
    t.eq(urlauth.verify("/video/2/seg/0001.ts", ak, scope, NOW, cfg), false, "another video")
    t.eq(urlauth.verify("/video/10/seg.ts", ak, scope, NOW, cfg), false, "prefix confusion 10")
    t.eq(urlauth.verify("/video/1x/a.ts", ak, scope, NOW, cfg), false, "prefix confusion 1x")
    t.eq(urlauth.verify("/video/1/../2/seg/0001.ts", ak, scope, NOW, cfg), false, "traversal out")
    t.eq(urlauth.verify("/video/11/index.m3u8", ak, scope, NOW, cfg), false, "prefix confusion 11")
    -- the scope is checked on the cleaned path
    t.eq(urlauth.verify("/video/1/a/../b.ts", ak, scope, NOW, cfg), true, "traversal inside")
    t.eq(urlauth.verify("/video/1x/../1/seg/0001.ts", ak, scope, NOW, cfg), true, "traversal into scope")
    -- without auth_path the same signature only covers the playlist
    t.eq(urlauth.verify(scope, ak, "", NOW, cfg), true, "playlist without auth_path")
    t.eq(urlauth.verify("/video/1/seg/0001.ts", ak, "", NOW, cfg), false, "segment without auth_path")
    -- auth_path must be the path that was signed
    t.eq(urlauth.verify("/video/2/seg/0001.ts", ak, "/video/2/index.m3u8", NOW, cfg), false,
        "signed elsewhere")
    -- a relative or traversing auth_path is rejected
    t.eq(urlauth.verify("/video/1/seg/0001.ts", ak, "video/1/index.m3u8", NOW, cfg), false,
        "relative auth_path")
    t.eq(urlauth.verify("/video/1/seg/0001.ts", ak, "/video/1/../1/index.m3u8", NOW, cfg), false,
        "traversing auth_path")
    -- a playlist at the root covers the whole site
    local rk = auth_key_for("a", "/index.m3u8", NOW)
    t.eq(urlauth.verify("/index.m3u8", rk, "/index.m3u8", NOW, cfg), true, "root playlist itself")
    t.eq(urlauth.verify("/a/b.ts", rk, "/index.m3u8", NOW, cfg), true, "root covers the site")
    t.eq(urlauth.verify("/video/1/index.m3u8", rk, "/index.m3u8", NOW, cfg), true, "root covers playlists")
end)

t.run("within_scope", function()
    t.eq(urlauth.within_scope("/a.ts", "/a.ts"), false, "not an m3u8 scope")
    t.eq(urlauth.within_scope("/a/b.ts", "v/index.m3u8"), false, "not absolute")
    t.eq(urlauth.within_scope("/x.ts", "/video/1/../1/index.m3u8"), false, "not clean")
    t.eq(urlauth.within_scope("/images/other.jpg", "/images/cover.jpg"), false, "not the scope dir")
    t.eq(urlauth.within_scope("/video/123/source.mp4", "/video/123/hls.m3u8"), false,
        "source. upload never in scope")
    t.eq(urlauth.within_scope("/video/123/source.m3u8", "/video/123/hls.m3u8"), false,
        "source. prefix is case insensitive")
    t.eq(urlauth.within_scope("/video/1/index.m3u8", "/video/1/index.m3u8"), true, "the scope itself")
    t.eq(urlauth.within_scope("/a/b.ts", "/index.m3u8"), true, "root covers everything")
    t.eq(urlauth.within_scope("/b.ts", "/index.m3u8"), true, "root covers the top level")
end)

t.run("constant_time_eq", function()
    t.eq(urlauth.constant_time_eq("abc", "abc"), true, "equal")
    t.eq(urlauth.constant_time_eq("abc", "abd"), false, "different last byte")
    t.eq(urlauth.constant_time_eq("abc", "ab"), false, "different length")
    t.eq(urlauth.constant_time_eq("", ""), true, "empty")
    t.eq(urlauth.constant_time_eq(nil, "x"), false, "non string")
end)

t.finish("urlauth_test.lua")
