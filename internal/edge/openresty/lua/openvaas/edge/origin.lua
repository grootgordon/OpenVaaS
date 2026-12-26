-- Self origins: parse of the origin address (port of parseOriginAddress
-- in internal/edge/domain.go) and the public address guard (port of
-- publicAddress and OutboundURL in pkg/httpx/outbound.go). parse,
-- public, is_literal and the IP parser are pure; resolve talks to a DNS
-- resolver and is exercised by the integration tests.

local path = require "openvaas.edge.path"

local M = {}

-- ------------------------------------------------------- address parsing

-- parse ports Go parseOriginAddress: an address without a scheme gets
-- http, the scheme must be http or https, there must be a host, no
-- user information, no query and no fragment, and trailing slashes are
-- removed from the path. Returns the record
-- {scheme=, host=, port= (number or nil for the default), path=,
-- hostport=} or nil, bad (bad is true because Go also fails closed).
function M.parse(addr)
    addr = path.trim(addr or "")
    if addr == "" then return nil, true end
    if not addr:find("://", 1, true) then addr = "http://" .. addr end
    local scheme, rest = addr:match("^(%a[%w+.-]*)://(.+)$")
    if not scheme then return nil, true end
    scheme = scheme:lower()
    if scheme ~= "http" and scheme ~= "https" then return nil, true end
    for i = 1, #rest do
        local b = rest:byte(i)
        if b < 0x21 or b == 0x7f then return nil, true end
    end
    local authority = rest:match("^[^/?#]*")
    local tail = rest:sub(#authority + 1)
    if authority == "" then return nil, true end
    -- Go url.Parse: user information is u.User != nil, query and
    -- fragment are rejected by the caller.
    if authority:find("@", 1, true) then return nil, true end
    if tail:find("#", 1, true) then return nil, true end
    if tail:find("?", 1, true) then return nil, true end
    local host, port
    if authority:sub(1, 1) == "[" then
        local close = authority:find("]", 1, true)
        if not close then return nil, true end
        host = authority:sub(2, close - 1)
        local after = authority:sub(close + 1)
        if after ~= "" then
            if after:sub(1, 1) ~= ":" then return nil, true end
            local p = after:sub(2)
            if p ~= "" and p:match("^%d+$") == nil then return nil, true end
            port = tonumber(p)
        end
    else
        local colon = authority:find(":", 1, true)
        if colon then
            host = authority:sub(1, colon - 1)
            local p = authority:sub(colon + 1)
            if p ~= "" and p:match("^%d+$") == nil then return nil, true end
            port = tonumber(p)
        else
            host = authority
        end
    end
    if host == "" then return nil, true end
    local origin_path = tail
    while origin_path ~= "" and origin_path:sub(-1) == "/" do
        origin_path = origin_path:sub(1, -2)
    end
    local hostport = host
    if host:find(":", 1, true) then
        hostport = "[" .. host .. "]"
    end
    if port ~= nil then hostport = hostport .. ":" .. port end
    return {
        scheme = scheme,
        host = host,
        port = port,
        path = origin_path,
        hostport = hostport,
    }, false
end

-- ------------------------------------------------------------ IP parsing

-- ip_bytes parses a literal IPv4 (4 bytes, prefix "4") or IPv6 (16
-- bytes, prefix "6") address into a byte table, or returns nil. The
-- IPv6 parser understands "::", hex groups and an embedded IPv4 tail
-- (x:x::a.b.c.d, including ::ffff:192.168.0.1).
function M.ip_bytes(s)
    if s == nil or s == "" then return nil end
    if s:find(":", 1, true) then
        local head, tail = s:match("^(.-)::(.*)$")
        if head == nil then
            -- no compression marker
            if s:find("::", 1, true) then return nil end
            head, tail = s, nil
        end
        -- groups converts one colon separated half; a dotted quad may
        -- appear only as the last element and becomes two groups.
        -- Empty segments (a stray colon) are invalid here.
        local function groups(part)
            if part == "" then return {} end
            if part:find("::", 1, true) or part:find("^:", 1, false)
                or part:find(":$", 1, false) then
                return nil
            end
            local out = {}
            local i = 0
            local n = 1 + (part:len() - part:gsub(":", ""):len())
            for g in part:gmatch("[^:]+") do
                i = i + 1
                local quad = nil
                if g:find(".", 1, true) then
                    if i ~= n then return nil end -- dotted quad must be last
                    local a, b, c, d = g:match("^(%d+)%.(%d+)%.(%d+)%.(%d+)$")
                    if not a then return nil end
                    local q = { tonumber(a), tonumber(b), tonumber(c), tonumber(d) }
                    for _, v in ipairs(q) do
                        if v > 255 then return nil end
                    end
                    quad = { q[1] * 256 + q[2], q[3] * 256 + q[4] }
                elseif #g > 4 or g:match("^%x+$") == nil then
                    return nil
                end
                if quad then
                    for _, v in ipairs(quad) do out[#out + 1] = v end
                else
                    out[#out + 1] = tonumber(g, 16)
                end
            end
            return out
        end
        local gh = groups(head)
        local gt = {}
        if tail ~= nil then
            gt = groups(tail)
            if gt == nil then return nil end
        end
        if gh == nil then return nil end
        local missing = 8 - (#gh + #gt)
        if tail == nil and missing ~= 0 then return nil end
        if missing < 0 then return nil end
        local bytes = {}
        for _, v in ipairs(gh) do
            if v > 0xffff then return nil end
            bytes[#bytes + 1] = math.floor(v / 256)
            bytes[#bytes + 1] = v % 256
        end
        for _ = 1, missing do
            bytes[#bytes + 1] = 0
            bytes[#bytes + 1] = 0
        end
        for _, v in ipairs(gt) do
            if v > 0xffff then return nil end
            bytes[#bytes + 1] = math.floor(v / 256)
            bytes[#bytes + 1] = v % 256
        end
        if #bytes ~= 16 then return nil end
        return bytes, "6"
    end
    -- IPv4
    local a, b, c, d = s:match("^(%d+)%.(%d+)%.(%d+)%.(%d+)$")
    if not a then return nil end
    for _, v in ipairs({ tonumber(a), tonumber(b), tonumber(c), tonumber(d) }) do
        if v > 255 then return nil end
    end
    return { tonumber(a), tonumber(b), tonumber(c), tonumber(d) }, "4"
end

function M.is_literal(host)
    local _, kind = M.ip_bytes(host)
    return kind
end

-- ------------------------------------------------------- public address

local function prefix16(bytes, n, words)
    -- the first n 16 bit groups equal the words table (nil = 0)
    for i = 1, n do
        local want = words and words[i] or 0
        local got = bytes[2 * i - 1] * 256 + bytes[2 * i]
        if got ~= want then return false end
    end
    return true
end

local function prefix8(bytes, values)
    for i, v in ipairs(values) do
        if bytes[i] ~= v then return false end
    end
    return true
end

-- public_v4 ports the Go rule (publicAddress on an unmapped IPv4
-- address): global unicast outside the private, reserved and special
-- ranges.
local function public_v4(b)
    local a, b2, c = b[1], b[2], b[3]
    if a == 127 then return false end                          -- loopback
    if a == 10 then return false end                           -- RFC 1918
    if a == 172 and b2 >= 16 and b2 <= 31 then return false end
    if a == 192 and b2 == 168 then return false end
    if a == 169 and b2 == 254 then return false end            -- link local
    if a >= 224 and a <= 239 then return false end             -- multicast
    if a == 255 and b2 == 255 and c == 255 and b[4] == 255 then return false end
    if a == 0 then return false end                            -- 0.0.0.0/8 (this network)
    -- CGNAT 100.64.0.0/10
    if a == 100 and b2 >= 64 and b2 <= 127 then return false end
    if a == 192 and b2 == 0 and c == 0 then return false end   -- 192.0.0.0/24
    if a == 192 and b2 == 0 and c == 2 then return false end   -- TEST-NET-1
    if a == 198 and (b2 == 18 or b2 == 19) then return false end -- 198.18.0.0/15
    if a == 198 and b2 == 51 and c == 100 then return false end -- TEST-NET-2
    if a == 203 and b2 == 0 and c == 113 then return false end -- TEST-NET-3
    if a >= 240 then return false end                          -- 240.0.0.0/4 (reserved, broadcast)
    return true
end

-- public_v6 ports the Go rule for IPv6: global unicast, not private
-- (fc00::/7), plus the reserved prefixes of outbound.go. IPv4 mapped
-- addresses are unwrapped and judged as IPv4.
local function public_v6(b)
    -- IPv4 mapped: ::ffff:0:0/96 with the low 32 bits not all zero
    if prefix16(b, 5) and b[11] == 0xff and b[12] == 0xff then
        return public_v4({ b[13], b[14], b[15], b[16] })
    end
    local g1 = b[1] * 256 + b[2]
    local g2 = b[3] * 256 + b[4]
    -- unspecified and loopback
    if prefix16(b, 7) and b[15] == 0 and b[16] == 0 then return false end -- ::
    if prefix16(b, 7) and b[15] == 0 and b[16] == 1 then return false end -- ::1
    if b[1] == 0xff then return false end                                 -- ff00::/8 multicast
    if g1 >= 0xfe80 and g1 <= 0xfebf then return false end                -- fe80::/10 link local
    if g1 >= 0xfc00 and g1 <= 0xfdff then return false end                -- fc00::/7 private
    if g1 == 0x0064 and g2 == 0xff9b then return false end                -- 64:ff9b::/96
    if g1 == 0x0064 and g2 == 0xff9b and (b[5] * 256 + b[6]) == 0x0001 then
        return false                                                      -- 64:ff9b:1::/48
    end
    if g1 == 0x0100 and prefix8(b, { 0x01, 0x00, 0, 0, 0, 0, 0, 0 }) then return false end -- 100::/64
    if g1 == 0x2001 and g2 == 0x0db8 then return false end                -- documentation
    if g1 == 0x2002 then return false end                                 -- 6to4 2002::/16
    return true
end

-- public reports whether the literal IP address may be the target of a
-- tenant supplied origin when allow_private_origins is off.
function M.public(ip)
    local bytes, kind = M.ip_bytes(ip)
    if bytes == nil then return false end
    if kind == "4" then return public_v4(bytes) end
    return public_v6(bytes)
end

-- authority renders a host (literal or resolved, IPv6 without its
-- brackets) and an optional port as the authority of a URI.
function M.authority(host, port)
    local out = host
    if host:find(":", 1, true) then out = "[" .. host .. "]" end
    if port ~= nil then out = out .. ":" .. port end
    return out
end

-- ------------------------------------------------------------- resolver

-- resolve_checked returns the host to connect to (a checked literal IP
-- when the guard is on) or nil plus a reason. nameservers is the list
-- rendered by the manager ("addr" or "addr:port"). A literal IP is
-- judged without a resolver.
function M.resolve_checked(host, nameservers)
    local kind = M.is_literal(host)
    if kind then
        if M.public(host) then return host end
        return nil, "private or reserved address"
    end
    if nameservers == nil or #nameservers == 0 then
        return nil, "no DNS resolver configured"
    end
    local ok, resolver = pcall(require, "resty.dns.resolver")
    if not ok then return nil, "resolver unavailable" end
    local r, err = resolver:new({
        nameservers = nameservers,
        retrans = 2,
        timeout = 1500,
    })
    if not r then return nil, "resolver init failed: " .. tostring(err) end
    local checked = {}
    for _, qtype in ipairs({ r.TYPE_A, r.TYPE_AAAA }) do
        local answers, qerr = r:query(host, { qtype = qtype })
        if answers then
            for _, ans in ipairs(answers) do
                if ans.address then
                    checked[#checked + 1] = ans.address
                end
            end
        elseif qerr and tostring(qerr):find("server failed", 1, true) then
            -- a name server without AAAA support; the A answer decides
        end
    end
    if #checked == 0 then return nil, "destination host could not be resolved" end
    for _, addr in ipairs(checked) do
        if not M.public(addr) then
            return nil, "private or reserved address"
        end
    end
    return checked[1]
end

return M
