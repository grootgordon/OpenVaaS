-- URL authentication types A/B/C and the auth_path playlist scope.
-- Exact port of internal/edge/domain.go (md5hex, withinScope,
-- URLAuth.verify). Pure: no nginx API, testable with the resty command.

local md5 = require "resty.md5"
local str = require "resty.string"
local path = require "oracle.path"

local M = {}

local function md5hex(s)
    local d = md5.new()
    d:update(s)
    return str.to_hex(d:final())
end

-- Constant time string equality (Go hmac.Equal): the loop never stops
-- early, so a wrong signature does not leak how many leading characters
-- matched.
function M.constant_time_eq(a, b)
    if type(a) ~= "string" or type(b) ~= "string" then return false end
    local diff = #a == #b and 0 or 1
    local n = #a > #b and #a or #b
    for i = 1, n do
        local x = a:byte(i) or 0
        local y = b:byte(i) or 0
        if x ~= y then diff = 1 end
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
    local parts = path.split(tostring(auth_key), "-")
    if #parts ~= 4 then return false end
    local ts_raw, rand, uid, sig = parts[1], parts[2], parts[3], parts[4]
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
