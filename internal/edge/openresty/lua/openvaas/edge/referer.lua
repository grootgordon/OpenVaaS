-- Referer white/black list matching. Port of internal/edge/domain.go
-- (compilePatterns, matchAny, refererHost, refererAllowed). Pure: no
-- nginx API, testable with the resty command.

local path = require "openvaas.edge.path"

local M = {}

-- Go regexp.QuoteMeta for the Lua pattern dialect: escape every magic
-- character; "*" is handled separately below.
local function quote_meta(s)
    return (s:gsub("[%^%$%(%)%%%.%[%]%*%+%-%?]", "%%%1"))
end

-- compilePatterns turns the configured patterns ("*" matches any
-- characters, case insensitive, anchored at both ends) into Lua
-- patterns. The pattern is lower-cased at compile time; referer_host
-- lower-cases the subject, which is the (?i) of the Go regexp.
function M.compile_patterns(list)
    local out = {}
    for _, p in ipairs(list or {}) do
        p = path.trim(p)
        if p ~= "" then
            local parts = path.split(p:lower(), "*")
            for i, s in ipairs(parts) do
                parts[i] = quote_meta(s)
            end
            out[#out + 1] = "^" .. table.concat(parts, ".*") .. "$"
        end
    end
    return out
end

-- Go matchAny.
local function match_any(patterns, s)
    for _, pat in ipairs(patterns) do
        if s:match(pat) then return true end
    end
    return false
end

-- Go unescape(host, encodeHost): a host may only contain the host
-- allow-list, and %-escapes must be valid and may only encode non-ASCII
-- bytes. Returns nil when Go would fail the parse.
local DISALLOWED = "[%z\1-\31\127 #/@\\^`{|}]"

local function unescape_host(s)
    -- Fast path: no percent escape, no raw non-ASCII byte and none of
    -- the host characters Go rejects, so every byte is allowed and
    -- passes through unchanged; anything else takes the full loop
    -- below, which keeps the exact escape validation.
    if s:find("%", 1, true) == nil
        and s:find("[\128-\255]") == nil
        and s:find(DISALLOWED) == nil then
        return s
    end
    local out = {}
    local i, n = 1, #s
    while i <= n do
        local b = s:byte(i)
        local c = s:sub(i, i)
        if c == "%" then
            local hex = s:sub(i + 1, i + 2)
            if #hex < 2 or hex:match("^%x%x$") == nil then return nil end
            local v = tonumber(hex, 16)
            if v < 0x80 then return nil end
            out[#out + 1] = string.char(v)
            i = i + 3
        elseif b >= 0x80 then
            -- raw non-ASCII bytes pass through (multi-byte UTF-8 hosts)
            out[#out + 1] = c
            i = i + 1
        else
            -- Go shouldEscape(encodeHost): unreserved, sub-delims, and
            -- : [ ] < > " are allowed in a host
            local allowed = (b >= 48 and b <= 57) or (b >= 65 and b <= 90) or (b >= 97 and b <= 122)
                or c == "-" or c == "_" or c == "." or c == "~"
                or c == "!" or c == "$" or c == "&" or c == "'" or c == "(" or c == ")"
                or c == "*" or c == "+" or c == "," or c == ";" or c == "="
                or c == ":" or c == "[" or c == "]" or c == "<" or c == ">" or c == '"'
            if not allowed then return nil end
            out[#out + 1] = c
            i = i + 1
        end
    end
    return table.concat(out)
end

-- refererHost extracts the lower-cased host (no port) of a Referer
-- header, the way Go url.Parse plus URL.Hostname would. An unparsable
-- Referer gives "", which passes when there is no white list or
-- AllowEmpty is set.
function M.referer_host(header)
    header = path.trim(header or "")
    if header == "" then return "" end
    -- Go url.Parse rejects control characters outright: bytes 0-31 and
    -- 127. One pattern scan over the header instead of a byte loop.
    if header:find("[%z\1-\31\127]") ~= nil then return "" end
    -- A host exists only after "scheme://" or the protocol relative "//".
    local rest
    local scheme_at = header:find("://", 1, true)
    if scheme_at then
        rest = header:sub(scheme_at + 3)
    elseif path.starts_with(header, "//") then
        rest = header:sub(3)
    else
        return ""
    end
    local stop = rest:find("[/?#]")
    local authority = stop and rest:sub(1, stop - 1) or rest
    -- Go drops the userinfo up to the last "@".
    authority = authority:match("[^@]+$") or authority
    -- Go parseHost: the port is everything from the first colon and may
    -- only be empty or all digits; anything else fails the parse, like
    -- Go's invalid port error.
    if authority:sub(1, 1) == "[" then
        local close = authority:find("]", 1, true)
        if not close then return "" end
        local after = authority:sub(close + 1)
        if after ~= "" and (after:sub(1, 1) ~= ":" or after:sub(2):match("^%d*$") == nil) then
            return ""
        end
        local decoded = unescape_host(authority)
        if decoded == nil then return "" end
        -- Go URL.Hostname drops the brackets of a literal IPv6 address.
        close = decoded:find("]", 1, true) or 2
        return decoded:sub(2, close - 1):lower()
    end
    local colon = authority:find(":", 1, true)
    if colon then
        if authority:sub(colon + 1):match("^%d*$") == nil then return "" end
        authority = authority:sub(1, colon - 1)
    end
    authority = unescape_host(authority)
    if authority == nil then return "" end
    return authority:lower()
end

-- refererAllowed applies the white/black list. With no lists everything
-- passes. The black list wins over the white list.
function M.referer_allowed(rule, header)
    local white = (rule and rule.white) or {}
    local black = (rule and rule.black) or {}
    if #white == 0 and #black == 0 then return true end
    local host = M.referer_host(header)
    if host == "" then
        return #white == 0 or (rule.allow_empty and true or false)
    end
    if match_any(black, host) then return false end
    if #white > 0 and not match_any(white, host) then return false end
    return true
end

return M
