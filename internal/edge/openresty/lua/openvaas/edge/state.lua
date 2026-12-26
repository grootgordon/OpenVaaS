-- State mirror: the Go manager pushes the domain configuration and the
-- purge generations into the ov_state shared dictionary; every worker
-- keeps a compiled local copy and rebuilds it whenever the shared
-- version changes (03a-LUA-CONTRACT.md 3). Nothing is read from disk.

local cjson = require "cjson.safe"
local path = require "openvaas.edge.path"
local referer = require "openvaas.edge.referer"

local M = {
    version = -1,
    raw = { domains = "", generations = "" },
    domains_by_host = {},
    generations = {},
    count = 0,
    last_error_version = nil,
}

-- JSON null is a truthy value in Lua (cjson.null), so every optional
-- object or array goes through istable before it is indexed or
-- iterated.
local function istable(v)
    return type(v) == "table"
end

-- compile_domain builds the record of one Domain as delivered by the
-- control plane. Missing fields take the zero value of their JSON type,
-- as Go does.
local function compile_domain(d, name)
    local tenant = tonumber(d.TenantId) or 0
    local status = tostring(d.Status or "")
    local rec = {
        name = name,
        tenant_id = tenant,
        status = status,
        enabled = status:lower() == "enabled",
        bucket = tostring(d.Bucket or ""),
        store = tostring(d.Store or ""),
        origin_type = tostring(d.OriginType or ""):lower(),
        origin_address = tostring(d.OriginAddress or ""),
        ignore_query_string = d.IgnoreQueryString == true,
        cors = d.Cors == true,
        response_headers = {},
        cache_expired = {},
        -- name \0 tenant id \0 store \0 bucket \0 origin type \0 origin
        -- address, the namespace that survives moves between accounts
        -- and origins.
        scope = name .. "\0" .. tostring(tenant) .. "\0" .. tostring(d.Store or "")
            .. "\0" .. tostring(d.Bucket or "") .. "\0" .. tostring(d.OriginType or "")
            .. "\0" .. tostring(d.OriginAddress or ""),
    }
    -- Self origins: the parsed origin address rides in the record; a
    -- parse failure makes every request fail closed with 502, exactly
    -- like Go originBad (internal/edge/domain.go parseOriginAddress).
    if rec.origin_type == "self" then
        local originmod = require "openvaas.edge.origin"
        local base, bad = originmod.parse(d.OriginAddress)
        if not bad and base ~= nil then
            rec.origin_base = base
        end
    end
    if istable(d.ResponseHeaders) then
        for k, v in pairs(d.ResponseHeaders) do
            -- The configured spelling is kept for the response; the
            -- skip guards of headers.lua (Content-Length,
            -- Transfer-Encoding, Connection) are decided here once per
            -- configuration version instead of per request, on the
            -- lower cased name exactly as headers.lua compared it.
            local lname = tostring(k):lower()
            rec.response_headers[#rec.response_headers + 1] = {
                name = tostring(k),
                value = tostring(v),
                skip = lname == "content-length"
                    or lname == "transfer-encoding"
                    or lname == "connection",
            }
        end
    end
    if istable(d.CacheExpired) then
        for _, r in ipairs(d.CacheExpired) do
            local content = tostring(r.Content or "")
            rec.cache_expired[#rec.cache_expired + 1] = {
                -- Pre-normalized once per configuration version so the
                -- decision can use path.ttl_compiled without paying the
                -- trim/lower per request: type lower cased, content as
                -- delivered, want the suffix without the leading dot.
                type = path.trim(tostring(r.Type or "")):lower(),
                content = content,
                want = path.trim(content):lower():gsub("^%.", ""),
                ttl = tonumber(r.TTL) or 0,
            }
        end
    end
    local ua = d.UrlAuth
    if istable(ua) and ua.Enabled == true then
        rec.url_auth = {
            enabled = true,
            type = path.trim(tostring(ua.Type or "")):lower(),
            key = tostring(ua.Key or ""),
            timeout = tonumber(ua.Timeout) or 0,
        }
    end
    local ref = d.Referer
    local white, black, allow_empty = {}, {}, false
    if istable(ref) then
        white = referer.compile_patterns(istable(ref.WhiteList) and ref.WhiteList or nil)
        black = referer.compile_patterns(istable(ref.BlackList) and ref.BlackList or nil)
        allow_empty = ref.AllowEmpty == true
    end
    if #white > 0 or #black > 0 then
        rec.referer = {
            white = white,
            black = black,
            allow_empty = allow_empty,
        }
    end
    -- Compile time results the request flow reads instead of computing
    -- them per request: storage.ValidateBucket, the three CORS headers
    -- the decision and the header filter repeat, and the Cache-Control
    -- variant that is fixed for the domain ("public, max-age=<ttl>"
    -- stays per request because it carries the request TTL).
    rec.bucket_valid = path.valid_bucket(rec.bucket)
    -- Prebuilt key fragments of the log phase (03a-LUA-CONTRACT 2):
    -- the usage bucket key is "<hour>|<tenant>|<domain>" and the metric
    -- keys are "req|<domain>|<status>" and "bytes|<domain>", so the
    -- middle parts, which are constant for the domain, are joined once
    -- per configuration version and a request only appends the hour and
    -- the status.
    rec.usage_mid = tostring(tenant) .. "|" .. name
    rec.req_prefix = "req|" .. name .. "|"
    rec.bytes_key = "bytes|" .. name
    if rec.cors then
        rec.cors_headers = {
            { name = "Access-Control-Allow-Origin", value = "*" },
            { name = "Access-Control-Allow-Methods", value = "GET, HEAD, OPTIONS" },
            { name = "Access-Control-Expose-Headers",
              value = "ETag, Content-Length, Content-Range, X-Cache, X-Request-Id" },
        }
    end
    if rec.url_auth ~= nil or rec.referer ~= nil then
        rec.cache_control = "private, no-store"
    end
    return rec
end

-- compile_domains builds the host table: empty names skipped, the first
-- occurrence of a duplicated host wins, exactly like Go compileTable.
-- A pushed JSON null (the zero value of a state the manager has not
-- persisted yet) is an empty list, like Go's nil slice.
local function compile_domains(resp)
    local out = {}
    local n = 0
    local list = (istable(resp) and istable(resp.Domains)) and resp.Domains or {}
    for _, d in ipairs(list) do
        local name = path.trim(tostring(d.DomainName or "")):lower()
        if name ~= "" and out[name] == nil then
            out[name] = compile_domain(d, name)
            n = n + 1
        end
    end
    return out, n
end

-- refresh re-reads the shared version and rebuilds the local tables on
-- change. A decode failure keeps the previous tables and is logged once
-- per version, without the JSON content (it holds signing keys).
function M.refresh()
    local dict = ngx.shared.ov_state
    local v = dict:get("version")
    if v == nil then v = 0 end
    if v == M.version then return end
    local raw_domains = dict:get("domains") or ""
    local raw_gens = dict:get("generations") or ""
    local domains = cjson.decode(raw_domains)
    -- The manager pushes the domains first and the generations right
    -- after: between the two pushes the generations were never written.
    -- That is the empty set, not a decode failure (it used to be logged
    -- as one on every start).
    local gens = {}
    if raw_gens ~= "" then gens = cjson.decode(raw_gens) end
    if domains == nil or gens == nil then
        -- decode failed
        if v ~= M.last_error_version then
            ngx.log(ngx.ERR, "edge: state push decode failed, keeping the previous configuration")
            M.last_error_version = v
        end
        return
    end
    M.raw.domains, M.raw.generations = raw_domains, raw_gens
    local by_host, n = compile_domains(domains)
    M.domains_by_host = by_host
    M.count = n
    -- A null generations object ({"Generations":null} of the zero
    -- state) is an empty table, like Go's nil map.
    M.generations = istable(gens) and gens or {}
    M.version = v
end

-- domain returns the compiled record of a host, or nil.
function M.domain(host)
    M.refresh()
    if host == nil or host == "" then return nil end
    return M.domains_by_host[tostring(host):lower()]
end

-- generation_chain renders the purge generation chain of a cleaned key
-- path: g("") | g("/a") | g("/a/b") | ... for "a/b", the nodes of the
-- path from the root down.
function M.generation_chain(domain_name, key_path)
    local dm = M.generations[tostring(domain_name or "")]
    local function g(p)
        if dm == nil then return 0 end
        return dm[p] or 0
    end
    key_path = tostring(key_path or "")
    local parts = { tostring(g("")) }
    if key_path ~= "" then
        -- Successive plain finds of "[^/]+" walk the same nodes gmatch
        -- did, empty runs of slashes included, and the accumulated
        -- prefix is built the same way, so the lookup keys and the
        -- result string are identical.
        local acc = ""
        local pos = 1
        while true do
            local s, e = string.find(key_path, "[^/]+", pos)
            if s == nil then break end
            acc = acc .. "/" .. string.sub(key_path, s, e)
            parts[#parts + 1] = tostring(g(acc))
            pos = e + 1
        end
    end
    return table.concat(parts, "|")
end

-- domain_count is the number of compiled domains (for /healthz).
function M.domain_count()
    return M.count
end

-- ready reports whether this worker has loaded pushed state at least
-- once. Version -1 means nothing was pushed yet: the manager pushes the
-- persisted domains and generations right after every start.
function M.ready()
    M.refresh()
    return M.version >= 1
end

return M
