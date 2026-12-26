-- Pure path, query, range and cache-key helpers ported from the Go edge
-- (internal/edge/origin.go, internal/edge/domain.go,
-- pkg/storage/storage.go). Plain Lua 5.1 / LuaJIT: no nginx API, no I/O,
-- no globals, so the module runs under the plain resty command.

local M = {}

-- ------------------------------------------------------------ Go strings

-- Go strings.TrimSpace (ASCII whitespace is enough for our inputs).
function M.trim(s)
    s = tostring(s or ""):gsub("^%s+", "")
    s = s:gsub("%s+$", "")
    return s
end

-- Go strings.Split with a literal separator; empty fields are kept, so
-- Split("", sep) is one empty field.
function M.split(s, sep)
    if s == "" then return { "" } end
    local out = {}
    local pos = 1
    while true do
        local i = s:find(sep, pos, true)
        if not i then
            out[#out + 1] = s:sub(pos)
            return out
        end
        out[#out + 1] = s:sub(pos, i - 1)
        pos = i + 1
    end
end

-- Go strings.Cut: everything before the first separator and everything
-- after it; the after part is "" when the separator is absent.
function M.cut(s, sep)
    local i = s:find(sep, 1, true)
    if not i then return s, "" end
    return s:sub(1, i - 1), s:sub(i + #sep)
end

-- Go strings.HasPrefix.
function M.starts_with(s, prefix)
    -- A plain find at position 1 avoids the substring copy of sub.
    return s:find(prefix, 1, true) == 1
end

-- ------------------------------------------------------- Go path package

-- Go path.Ext: the suffix from the final dot of the final element.
function M.ext(p)
    for i = #p, 1, -1 do
        local c = p:sub(i, i)
        if c == "/" then return "" end
        if c == "." then return p:sub(i) end
    end
    return ""
end

-- Go path.Base: the final element with trailing slashes removed.
function M.base(p)
    if p == "" then return "." end
    while p ~= "" and p:sub(-1) == "/" do
        p = p:sub(1, -2)
    end
    if p == "" then return "/" end
    p = p:match("[^/]+$") or ""
    if p == "" then return "/" end
    return p
end

-- Go path.Dir: everything before the final element, cleaned.
function M.dir(p)
    local last = 0
    for i = 1, #p do
        if p:sub(i, i) == "/" then last = i end
    end
    return M.clean(p:sub(1, last))
end

-- Go path.Clean, byte exact: removes . and .. elements lexically. A
-- rooted input can never climb above "/", so a request path stays
-- inside its bucket.
function M.clean(p)
    if p == "" then return "." end
    local rooted = p:sub(1, 1) == "/"
    local n = #p
    local buf = {}
    local w = 0
    -- r is the 1-based read position; dotdot is the backtrack limit,
    -- compared against w as a count (Go path.Clean uses 0-based
    -- positions and out.w as a count, buf[w + 1] is Go out.index(out.w)).
    local r, dotdot = 1, 0
    if rooted then
        w = 1
        buf[1] = "/"
        r, dotdot = 2, 1
    end
    while r <= n do
        local c = p:sub(r, r)
        if c == "/" then
            -- empty path element
            r = r + 1
        elseif c == "." and (r + 1 > n or p:sub(r + 1, r + 1) == "/") then
            -- . element
            r = r + 1
        elseif c == "." and p:sub(r + 1, r + 1) == "."
            and (r + 2 > n or p:sub(r + 2, r + 2) == "/") then
            -- .. element: remove to the last slash
            r = r + 2
            if w > dotdot then
                w = w - 1
                while w > dotdot and buf[w + 1] ~= "/" do
                    w = w - 1
                end
            elseif not rooted then
                -- cannot backtrack: keep the .. element
                if w > 0 then
                    w = w + 1
                    buf[w] = "/"
                end
                buf[w + 1] = "."
                buf[w + 2] = "."
                w = w + 2
                dotdot = w
            end
        else
            -- real path element
            if (rooted and w ~= 1) or (not rooted and w ~= 0) then
                w = w + 1
                buf[w] = "/"
            end
            while r <= n and p:sub(r, r) ~= "/" do
                w = w + 1
                buf[w] = p:sub(r, r)
                r = r + 1
            end
        end
    end
    if w == 0 then return "." end
    return table.concat(buf, "", 1, w)
end

-- ------------------------------------------------------------- Go strconv

-- Go strconv.ParseInt(s, base, 64) for base 10 and 16 (the radixes the
-- edge uses). The 64 bit range check runs on the digit string because
-- Lua numbers are doubles; a value within range is exact enough for
-- range and expiry comparisons.
function M.parse_int(s, base)
    local digits = tostring(s)
    local neg = false
    local head = digits:sub(1, 1)
    if head == "+" or head == "-" then
        neg = head == "-"
        digits = digits:sub(2)
    end
    if digits == "" then return nil end
    if base == 16 then
        if digits:match("^%x+$") == nil then return nil end
        if #digits > 16 then return nil end
        if #digits == 16 and digits:upper() > "7FFFFFFFFFFFFFFF" then return nil end
    else
        if digits:match("^%d+$") == nil then return nil end
        if #digits > 19 then return nil end
        if #digits == 19 and digits > "9223372036854775807" then return nil end
    end
    local v = tonumber(digits, base)
    if neg then v = -v end
    return v
end

local function is_digits(s)
    return s ~= "" and s:match("^%d+$") ~= nil
end

-- -------------------------------------------------------------- unescape

-- Decodes a request path: percent escapes plus "+" as a space (the way
-- nginx's URI variables behave). Invalid escapes are left as they are:
-- nginx does not reject them, the object key simply does not resolve.
function M.unescape(s)
    -- Fast path: the loop only transforms "+" and valid "%XX" escapes,
    -- so a string containing neither is returned unchanged (the
    -- overwhelmingly common request path and auth parameters).
    if s:find("+", 1, true) == nil and s:find("%", 1, true) == nil then
        return s
    end
    local out = {}
    local i, n = 1, #s
    while i <= n do
        local c = s:sub(i, i)
        if c == "+" then
            out[#out + 1] = " "
            i = i + 1
        elseif c == "%" and i + 2 <= n and s:sub(i + 1, i + 2):match("^%x%x$") then
            out[#out + 1] = string.char(tonumber(s:sub(i + 1, i + 2), 16))
            i = i + 3
        else
            out[#out + 1] = c
            i = i + 1
        end
    end
    return table.concat(out)
end

-- objectKey maps a URL path to an object key: path.Clean("/" .. p)
-- without the leading slash.
function M.object_key(url_path)
    local p = tostring(url_path or "")
    -- Fast path: a rooted path with no empty element ("//") and no
    -- "/." element (which covers "./", "../", a trailing "/." and a
    -- trailing "/..") is already clean for path.Clean: only the leading
    -- slash and at most one trailing slash have to go. Every other
    -- shape goes through clean below.
    if p:sub(1, 1) == "/"
        and p:find("//", 1, true) == nil
        and p:find("/.", 1, true) == nil then
        if p:sub(-1) == "/" then p = p:sub(1, -2) end
        return p:sub(2)
    end
    return M.clean("/" .. p):sub(2)
end

-- hostOnly: lower-cased host without port; bracketed IPv6 loses the
-- brackets. Go strips after the last colon whenever one exists.
function M.host_only(host)
    host = M.trim(host)
    if host == "" then return "" end
    if host:sub(1, 1) == "[" then
        local i = host:find("]", 1, true)
        if i and i > 1 then
            return host:sub(2, i - 1):lower()
        end
        return host:lower()
    end
    local i = host:match(".*():")  -- last colon, or nil
    if i then
        host = host:sub(1, i - 1)
    end
    return host:lower()
end

-- ------------------------------------------------------------ query canon

-- AWS URI encoding and nginx escape_uri mode 0: unreserved characters
-- (A-Za-z0-9-._~) stay as they are, everything else becomes %XX with
-- upper case hex over the raw UTF-8 bytes. This is the encoding of
-- every object key segment sent to the origin tier and of the S3
-- canonical URI, so nginx's own decoding reproduces the exact key.
function M.escape_segment(s)
    -- Fast path: a string of unreserved bytes only is its own encoding.
    if s:find("[^0-9A-Za-z._~%-]") == nil then return s end
    local out = {}
    for i = 1, #s do
        local b = s:byte(i)
        local c = s:sub(i, i)
        if (b >= 48 and b <= 57) or (b >= 65 and b <= 90) or (b >= 97 and b <= 122)
            or c == "-" or c == "." or c == "_" or c == "~" then
            out[#out + 1] = c
        else
            out[#out + 1] = string.format("%%%02X", b)
        end
    end
    return table.concat(out)
end

-- escape_segments percent encodes every segment of an object key, so
-- the "/" separators stay separators and no "." or ".." element can
-- appear on the wire (a segment spelled "." or ".." is escaped even
-- though a cleaned key can never contain one).
function M.escape_segments(key)
    key = tostring(key or "")
    -- Fast path: without a "/" there is exactly one segment, and a
    -- single unreserved segment that is not "." or ".." is its own
    -- encoding (the loop would escape it and join it back unchanged).
    if key:find("[^0-9A-Za-z._~%-]") == nil
        and key:find("/", 1, true) == nil
        and key ~= "." and key ~= ".." then
        return key
    end
    local out = {}
    for _, seg in ipairs(M.split(tostring(key or ""), "/")) do
        if seg == "." then
            out[#out + 1] = "%2E"
        elseif seg == ".." then
            out[#out + 1] = "%2E%2E"
        else
            out[#out + 1] = M.escape_segment(seg)
        end
    end
    return table.concat(out, "/")
end

-- valid_bucket ports storage.ValidateBucket: 3 to 63 characters of
-- [a-z0-9.-], first and last character a letter or digit.
function M.valid_bucket(bucket)
    bucket = tostring(bucket or "")
    if #bucket < 3 or #bucket > 63 then return false end
    if bucket:match("^[a-z0-9][a-z0-9.-]*[a-z0-9]$") == nil then return false end
    return true
end

-- Go url.QueryEscape: unreserved bytes stay, space becomes "+", all
-- others become %XX with upper case hex.
function M.query_escape(s)
    -- Fast paths: unreserved bytes pass through unchanged; when the
    -- only other byte classes are the space and the slash (the shape of
    -- an auth_path value), the encoding is two plain substitutions.
    if s:find("[^0-9A-Za-z._~%-]") == nil then return s end
    if s:find("[^0-9A-Za-z._~%- /]") == nil then
        if s:find(" ", 1, true) == nil then
            -- paths rarely carry spaces: one substitution
            return (s:gsub("/", "%%2F"))
        end
        return (s:gsub(" ", "+"):gsub("/", "%%2F"))
    end
    local out = {}
    for i = 1, #s do
        local b = s:byte(i)
        local c = s:sub(i, i)
        if (b >= 48 and b <= 57) or (b >= 65 and b <= 90) or (b >= 97 and b <= 122)
            or c == "-" or c == "." or c == "_" or c == "~" then
            out[#out + 1] = c
        elseif c == " " then
            out[#out + 1] = "+"
        else
            out[#out + 1] = string.format("%%%02X", b)
        end
    end
    return table.concat(out)
end

-- A "%"-escape is well formed when two hex digits follow. Used for the
-- auth pairs of the canonical_query fast path: they are dropped before
-- any decoding, so only a malformed escape can still change the result
-- by flipping the whole query into the unparsable fallback.
local function has_bad_escape(s)
    local i = s:find("%", 1, true)
    while i ~= nil do
        local hex = s:sub(i + 1, i + 2)
        if #hex < 2 or hex:match("^%x%x$") == nil then return true end
        i = s:find("%", i + 3, true)
    end
    return false
end

-- Go url.QueryUnescape: "+" is a space, %XX decodes; nil on an invalid
-- escape.
local function query_unescape(s)
    local out = {}
    local i, n = 1, #s
    while i <= n do
        local c = s:sub(i, i)
        if c == "+" then
            out[#out + 1] = " "
            i = i + 1
        elseif c == "%" then
            if i + 2 > n or s:sub(i + 1, i + 2):match("^%x%x$") == nil then
                return nil
            end
            out[#out + 1] = string.char(tonumber(s:sub(i + 1, i + 2), 16))
            i = i + 3
        else
            out[#out + 1] = c
            i = i + 1
        end
    end
    return table.concat(out)
end

-- Go url.ParseQuery: pairs split on "&", key and value unescaped; a
-- pair containing ";" or an invalid escape sets the error flag (Go
-- then keeps only the raw pairs).
local function parse_query(raw)
    local m = {}
    local err = false
    local rest = raw
    while rest ~= "" do
        local pair
        pair, rest = M.cut(rest, "&")
        if pair:find(";", 1, true) then
            err = true
        elseif pair ~= "" then
            local key, value = M.cut(pair, "=")
            key = query_unescape(key)
            if key == nil then
                err = true
            else
                value = query_unescape(value)
                if value == nil then
                    err = true
                else
                    local vals = m[key]
                    if vals == nil then
                        vals = {}
                        m[key] = vals
                    end
                    vals[#vals + 1] = value
                end
            end
        end
    end
    return m, err
end

-- Go url.Values.Encode: keys sorted, values in their raw order, both
-- QueryEscaped.
local function encode_query(m)
    local keys = {}
    for k in pairs(m) do keys[#keys + 1] = k end
    table.sort(keys)
    local parts = {}
    for _, k in ipairs(keys) do
        for _, v in ipairs(m[k]) do
            parts[#parts + 1] = M.query_escape(k) .. "=" .. M.query_escape(v)
        end
    end
    return table.concat(parts, "&")
end

-- canonicalQuery returns the query string used in a cache key: parsed,
-- auth parameters removed, keys sorted. When the query cannot be parsed
-- the raw pairs are kept verbatim, minus the auth ones.
function M.canonical_query(raw)
    raw = tostring(raw or "")
    if raw == "" then return "" end
    -- Fast path: the auth pairs are dropped by their raw key text as
    -- long as they parse cleanly (no ";", no malformed escape, which is
    -- all the parse would do with them); every remaining pair is a
    -- key, one "=" and a value of unreserved bytes only (a bare key is
    -- emitted as "key="), where decoding and re-encoding are the
    -- identity, so the canonical form is the pairs sorted by key with
    -- the values of one key kept in request order. Any other shape
    -- (escapes, "+", ";", "=" in a value) falls through to the parse
    -- below, which stays byte for byte.
    local list = {}
    local count = 0
    local slow = false
    local pos = 1
    while true do
        local amp = raw:find("&", pos, true)
        local piece
        if amp == nil then
            piece = raw:sub(pos)
        else
            piece = raw:sub(pos, amp - 1)
        end
        if piece ~= "" then
            local eq = piece:find("=", 1, true)
            local key, value
            if eq == nil then
                key = piece
            else
                key = piece:sub(1, eq - 1)
                value = piece:sub(eq + 1)
            end
            if key == "auth_key" or key == "auth_path" then
                -- The parse drops this pair after decoding it, so it
                -- can leave the query here, but only when it parses
                -- cleanly: a ";" or a malformed escape would flip the
                -- whole query into the verbatim fallback, which the
                -- slow path below reproduces byte for byte.
                if piece:find(";", 1, true) ~= nil or has_bad_escape(piece) then
                    slow = true
                    break
                end
            else
                -- a byte outside the unreserved set cannot survive the
                -- decode/encode round trip unchanged, and a second "="
                -- in a value would come back escaped ("=" -> %3D)
                if key:find("[^0-9A-Za-z._~%-]") ~= nil
                    or (eq ~= nil and (value:find("[^0-9A-Za-z._~%-]") ~= nil
                        or value:find("=", 1, true) ~= nil)) then
                    slow = true
                    break
                end
                count = count + 1
                list[count] = {
                    k = key,
                    pos = count,
                    text = eq ~= nil and piece or key .. "=",
                }
            end
        end
        if amp == nil then break end
        pos = amp + 1
    end
    if not slow then
        if count == 0 then return "" end
        if count == 1 then return list[1].text end
        if count <= 8 then
            -- insertion sort: stable, so equal keys keep request order
            for i = 2, count do
                local p = list[i]
                local j = i - 1
                while j >= 1 and list[j].k > p.k do
                    list[j + 1] = list[j]
                    j = j - 1
                end
                list[j + 1] = p
            end
        else
            table.sort(list, function(a, b)
                if a.k ~= b.k then return a.k < b.k end
                return a.pos < b.pos
            end)
        end
        local parts = {}
        for i = 1, count do parts[i] = list[i].text end
        return table.concat(parts, "&")
    end
    local values, err = parse_query(raw)
    if err then
        local kept = {}
        for _, part in ipairs(M.split(raw, "&")) do
            if part ~= ""
                and not M.starts_with(part, "auth_key=")
                and not M.starts_with(part, "auth_path=") then
                kept[#kept + 1] = part
            end
        end
        return table.concat(kept, "&")
    end
    values.auth_key = nil
    values.auth_path = nil
    return encode_query(values)
end

-- ----------------------------------------------------------------- ranges

-- The zero spec Go returns alongside present=false; resolving it gives
-- bytes 0-0 of a non-empty object, exactly like Go's zero rangeSpec.
local function absent()
    return { start = 0, ["end"] = 0, suffix = false }, false
end

-- parseRangeHeader parses a Range header. present is false when the
-- header is absent or must be ignored (other units, multi-range
-- requests and invalid syntax all fall back to the full
-- representation). The spec table is {start, ["end"], suffix}.
function M.parse_range(header)
    header = M.trim(header or "")
    if header == "" then return absent() end
    local eq = header:find("=", 1, true)
    if not eq or M.trim(header:sub(1, eq - 1)):lower() ~= "bytes" then
        return absent()
    end
    local v = M.trim(header:sub(eq + 1))
    if v == "" or v:find(",", 1, true) then return absent() end
    local dash = v:find("-", 1, true)
    if not dash then return absent() end
    local start_s = M.trim(v:sub(1, dash - 1))
    local end_s = M.trim(v:sub(dash + 1))
    if start_s == "" then
        -- suffix form: the last n bytes
        if not is_digits(end_s) then return absent() end
        local n = M.parse_int(end_s, 10)
        if n == nil then return absent() end
        return { start = -n, ["end"] = -1, suffix = true }, true
    end
    if not is_digits(start_s) or (end_s ~= "" and not is_digits(end_s)) then
        return absent()
    end
    local start = M.parse_int(start_s, 10)
    if start == nil then return absent() end
    local stop = -1
    if end_s ~= "" then
        stop = M.parse_int(end_s, 10)
        if stop == nil or stop < start then return absent() end
    end
    return { start = start, ["end"] = stop, suffix = false }, true
end

-- resolve clamps a parsed range against an object size and returns
-- start, end, ok ("bytes=-0" and start past the size are not
-- satisfiable; nginx answers 416 for them).
function M.resolve(spec, size)
    if spec == nil then return 0, 0, false end
    if size <= 0 then return 0, 0, false end
    if spec.suffix then
        local n = -spec.start
        if n <= 0 then return 0, 0, false end
        if n > size then n = size end
        return size - n, size - 1, true
    end
    if spec.start >= size then return 0, 0, false end
    local stop = spec["end"]
    if stop < 0 or stop > size - 1 then
        stop = size - 1
    end
    return spec.start, stop, true
end

-- ----------------------------------------------------------- content type

local CONTENT_TYPES = {
    m3u8 = "application/vnd.apple.mpegurl",
    ts = "video/mp2t",
    m4s = "video/mp4",
    mp4 = "video/mp4",
    m4v = "video/mp4",
    m4a = "video/mp4",
    flv = "video/x-flv",
    mp3 = "audio/mpeg",
    aac = "audio/aac",
    webm = "video/webm",
    mkv = "video/x-matroska",
    jpg = "image/jpeg",
    jpeg = "image/jpeg",
    png = "image/png",
    webp = "image/webp",
    gif = "image/gif",
    vtt = "text/vtt; charset=utf-8",
    srt = "application/x-subrip; charset=utf-8",
    json = "application/json; charset=utf-8",
    key = "application/octet-stream",
}

-- Go storage.ContentTypeFor: a content type guessed from the key.
function M.content_type_for(key)
    local ext = M.ext(tostring(key or "")):lower():gsub("^%.", "")
    return CONTENT_TYPES[ext] or "application/octet-stream"
end

-- -------------------------------------------------------------------- ttl

-- Normalized TTL rules are memoized per rule table (weak keys, so a
-- replaced configuration does not pin the old tables). The rule tables
-- are compiled once per configuration version by state.lua and never
-- mutated afterwards, so the first normalization of a table is the
-- normalization of every call that sees it; the unit tests pass fresh
-- literal tables and are unaffected.
local RULE_CACHE = setmetatable({}, { __mode = "k" })

local function compile_rule(rule)
    local typ = M.trim(tostring(rule.type or "")):lower()
    local content = tostring(rule.content or "")
    local compiled = { typ = typ, content = content }
    if typ == "suffix" then
        compiled.want = M.trim(content):lower():gsub("^%.", "")
    end
    RULE_CACHE[rule] = compiled
    return compiled
end

-- Go (*domain).ttl: the first matching rule wins, otherwise the
-- configured default. url_path is the raw request path; suffix rules
-- compare the lower-cased extension without the leading dot, path
-- rules are prefix matches, all always matches.
function M.ttl(url_path, rules, default)
    local ext = M.ext(tostring(url_path or "")):lower():gsub("^%.", "")
    for _, rule in ipairs(rules or {}) do
        local compiled = RULE_CACHE[rule] or compile_rule(rule)
        local typ = compiled.typ
        if typ == "suffix" then
            local want = compiled.want
            if want ~= "" and want == ext then
                return rule.ttl
            end
        elseif typ == "path" then
            local content = compiled.content
            if content ~= "" and M.starts_with(url_path, content) then
                return rule.ttl
            end
        elseif typ == "all" then
            return rule.ttl
        end
    end
    return default
end

-- ttl_compiled is ttl for rules that state.lua already normalized once
-- per configuration version: { type = <lower case>, content = <as
-- delivered>, want = <lower case suffix without the leading dot>,
-- ttl = }. Same result as ttl on the original rule tables; the
-- differential test pins the two together.
function M.ttl_compiled(url_path, rules, default)
    local ext = M.ext(tostring(url_path or "")):lower():gsub("^%.", "")
    for _, rule in ipairs(rules or {}) do
        local typ = rule.type
        if typ == "suffix" then
            local want = rule.want
            if want ~= "" and want == ext then
                return rule.ttl
            end
        elseif typ == "path" then
            local content = rule.content
            if content ~= "" and M.starts_with(url_path, content) then
                return rule.ttl
            end
        elseif typ == "all" then
            return rule.ttl
        end
    end
    return default
end

-- ------------------------------------------------------------- has scheme

-- hasScheme reports whether a URI is absolute (scheme or protocol
-- relative); such URIs are never rewritten.
function M.has_scheme(uri)
    if uri:sub(1, 2) == "//" then return true end
    -- Fast path: a scheme is a leading letter, scheme characters
    -- (letters, digits, "+", "-", ".") and a colon; the loop above
    -- returns true exactly for such a run and false for everything
    -- else (a non letter first byte, a foreign character before the
    -- colon, a colon at position one, no colon at all).
    return uri:match("^[A-Za-z][A-Za-z0-9+%.%-]*:") ~= nil
end

-- --------------------------------------------------------------- etags

-- Go normalizeETag (internal/edge/origin.go): trim, drop the weakness
-- marker, drop the quotes.
function M.normalize_etag(v)
    v = M.trim(tostring(v or ""))
    if M.starts_with(v, "W/") then
        v = v:sub(3)
    end
    return (v:gsub('^"', ""):gsub('"$', ""))
end

-- Go etagMatches: weak comparison (the weakness marker and the quotes
-- are stripped on both sides), any element of a comma separated list
-- matches, "*" matches everything.
function M.etag_matches(header, etag)
    header = tostring(header or "")
    etag = M.normalize_etag(etag)
    if header == "" or etag == "" then
        return false
    end
    for part in header:gmatch("[^,]+") do
        part = M.trim(part)
        if part == "*" or M.normalize_etag(part) == etag then
            return true
        end
    end
    return false
end

-- -------------------------------------------------------------- cache key

-- The nginx proxy_cache_key: domain scope, purge generation chain,
-- object path and canonical query (02-SPEC-DATAPLANE.md 3.8). The
-- scope itself is \x00-joined by the caller.
function M.cache_key(scope, generations, key_path, query)
    return scope .. "\x00" .. tostring(generations or "")
        .. "\n" .. tostring(key_path or "") .. "\n" .. tostring(query or "")
end

return M
