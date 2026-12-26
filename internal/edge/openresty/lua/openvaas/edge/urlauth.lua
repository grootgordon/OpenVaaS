-- URL authentication types A/B/C and the auth_path playlist scope.
-- Exact port of internal/edge/domain.go (md5hex, withinScope,
-- URLAuth.verify). Pure: no nginx API, testable with the resty command.

local md5 = require "resty.md5"
local str = require "resty.string"
local path = require "openvaas.edge.path"

local M = {}

local function md5hex(s)
    local d = md5.new()
    d:update(s)
    return str.to_hex(d:final())
end

-- Constant time string equality (Go hmac.Equal): the loop never stops
-- early, so a wrong signature does not leak how many leading characters
-- matched. Four bytes are fetched per step with one string.byte call;
-- the digest is 32 characters, so eight steps cover it. Bytes past the
-- end of a string come back nil and count as zero, exactly like the
-- per-byte form.
function M.constant_time_eq(a, b)
    if type(a) ~= "string" or type(b) ~= "string" then return false end
    local la, lb = #a, #b
    local diff = la == lb and 0 or 1
    local n = la > lb and la or lb
    for i = 1, n, 4 do
        local x1, x2, x3, x4 = a:byte(i, i + 3)
        local y1, y2, y3, y4 = b:byte(i, i + 3)
        if (x1 or 0) ~= (y1 or 0) or (x2 or 0) ~= (y2 or 0)
            or (x3 or 0) ~= (y3 or 0) or (x4 or 0) ~= (y4 or 0) then
            diff = 1
        end
    end
    return diff == 0
end

-- within_scope reports whether req_path is auth_path itself or lives
-- under the directory of auth_path.
function M.within_scope(req_path, auth_path)
    if path.ext(auth_path):lower() ~= ".m3u8"
        or not path.starts_with(auth_path, "/")
        or path.clean(auth_path) ~= auth_path then
        return false
    end
    local clean = path.clean(req_path)
    if clean == auth_path then return true end
    -- Playlist delegation applies to HLS resources only. In particular,
    -- never let it turn a playlist URL into access to an original upload.
    if path.starts_with(path.base(clean):lower(), "source.") then return false end
    local dir = path.dir(auth_path)
    if dir == "/" then
        return path.starts_with(clean, "/")
    end
    return path.starts_with(clean, dir .. "/")
end

-- verify checks an auth_key ("ts-rand-uid-sig") for a request path.
-- auth_path is the optional HLS scope: when set, the request must be
-- inside it and the signature is verified over auth_path instead of the
-- request path. now_unix is the current time in seconds; auth is
-- {type =, key =, timeout =}. Anything unexpected fails closed.
function M.verify(req_path, auth_key, auth_path, now_unix, auth)
    if auth_key == nil or auth_key == "" then return false end
    local key = auth and auth.key or ""
    if key == nil or key == "" then return false end
    -- Split "ts-rand-uid-sig" with plain finds: exactly four fields,
    -- so a fourth dash anywhere makes the key malformed.
    local s = tostring(auth_key)
    local p1 = s:find("-", 1, true)
    if p1 == nil then return false end
    local p2 = s:find("-", p1 + 1, true)
    if p2 == nil then return false end
    local p3 = s:find("-", p2 + 1, true)
    if p3 == nil then return false end
    if s:find("-", p3 + 1, true) ~= nil then return false end
    local ts_raw = s:sub(1, p1 - 1)
    local rand = s:sub(p1 + 1, p2 - 1)
    local uid = s:sub(p2 + 1, p3 - 1)
    local sig = s:sub(p3 + 1)
    if ts_raw == "" or sig == "" then return false end
    local typ = path.trim(tostring(auth and auth.type or "")):lower()
    local ts
    if typ == "a" or typ == "b" then
        ts = path.parse_int(ts_raw, 10)
    elseif typ == "c" then
        ts = path.parse_int(ts_raw, 16)
    else
        return false
    end
    if ts == nil then return false end
    local signed = req_path
    if auth_path ~= nil and auth_path ~= "" then
        if not M.within_scope(req_path, auth_path) then return false end
        signed = auth_path
    end
    local want
    if typ == "a" or typ == "c" then
        want = md5hex(signed .. "-" .. ts_raw .. "-" .. rand .. "-" .. uid .. "-" .. key)
    else
        want = md5hex(signed .. ts_raw .. rand .. uid .. key)
    end
    if not M.constant_time_eq(sig:lower(), want) then return false end
    local timeout = tonumber(auth and auth.timeout or 0) or 0
    if timeout > 0 and now_unix > ts + timeout then return false end
    return true
end

return M
