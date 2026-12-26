-- The per request decision, run in the rewrite phase of the caching
-- locations (02-SPEC-DATAPLANE.md 3). Port of internal/edge/server.go
-- handleObject with the origin routing of item B (fs, s3 and self
-- origins), the public address guard of item D, the empty key and
-- bucket validation of review fix J6 and the double decoding fix J5.

local pathmod = require "openvaas.edge.path"
local urlauth = require "openvaas.edge.urlauth"
local referer = require "openvaas.edge.referer"
local originmod = require "openvaas.edge.origin"
local playlistmod = require "openvaas.edge.playlist"
local state = require "openvaas.edge.state"
local initcfg = require "openvaas.edge.init"
local headers = require "openvaas.edge.headers"

local M = {}

-- The playlist handover slot. playlist_content stores the decision
-- context of the parent request here right before ngx.location.capture
-- runs the /__fetch/ subrequest; the subrequest's decision finds it,
-- takes it and routes without running the whole decision a second
-- time. This is safe because a capture runs the rewrite phase of its
-- subrequest synchronously, before the capture call returns and before
-- the worker runs any other request's Lua; the consumer clears the slot
-- the moment it takes it and the parent clears it again after the
-- capture, so it can never leak into another request. The header filter
-- of the subrequest writes the cache status and the origin content
-- type flag back into the same table.
local handover = nil

local FAIL_LOCATIONS = {
    ["edge is starting"] = "@not_ready",
    ["domain not found"] = "@no_domain",
    ["domain disabled"] = "@disabled",
    ["referer not allowed"] = "@referer",
    ["url auth failed"] = "@auth_failed",
    ["object not found"] = "@not_found",
    ["origin fetch failed"] = "@origin_failed",
}

-- cfgv reads a value of the rendered configuration.
local function cfgv(name, default)
    local v = initcfg.cfg and initcfg.cfg[name]
    if v == nil then return default end
    return v
end

-- The values of the rendered configuration never change at runtime
-- (the manager renders them once per start, before the workers accept
-- requests): read them once per worker instead of once per request.
local cfg_once = {}
local function default_ttl()
    local v = cfg_once.default_ttl
    if v == nil then
        v = tonumber(cfgv("default_ttl", 86400)) or 86400
        cfg_once.default_ttl = v
    end
    return v
end
local function max_object_bytes()
    local v = cfg_once.max_object_bytes
    if v == nil then
        v = tonumber(cfgv("max_object_bytes", 0)) or 0
        cfg_once.max_object_bytes = v
    end
    return v
end
local function allow_private_origins()
    local v = cfg_once.allow_private_origins
    if v == nil then
        v = cfgv("allow_private_origins", false)
        cfg_once.allow_private_origins = v
    end
    return v
end
local function resolvers()
    local v = cfg_once.resolvers
    if v == nil then
        v = cfgv("resolvers", {})
        cfg_once.resolvers = v
    end
    return v
end
local function stores()
    local v = cfg_once.stores
    if v == nil then
        v = (initcfg.cfg and initcfg.cfg.stores) or {}
        cfg_once.stores = v
    end
    return v
end

-- reject answers a data plane error with a plain text body. Main
-- requests redirect to a named location (a body cannot be written in
-- the rewrite phase); subrequests cannot exec, so they exit with the
-- status and no body.
local function reject(status, body)
    ngx.header.content_type = "text/plain; charset=utf-8"
    if ngx.is_subrequest then
        ngx.status = status
        return ngx.exit(status)
    end
    local loc = FAIL_LOCATIONS[body]
    if loc == nil then
        ngx.status = status
        return ngx.exit(status)
    end
    return ngx.exec(loc)
end

-- UPSTREAM_BODIES are the error bodies reached through an error_page
-- redirect of an intercepted upstream answer.
local UPSTREAM_BODIES = {
    ["object not found"] = true,
    ["origin fetch failed"] = true,
}

-- fail is the handler of the named error locations. Via and
-- X-Request-Id go on every answer (review fix J9); the CORS headers
-- are repeated exactly when the decision had set them before the
-- failure, which is what Go does (server.go sets them after the
-- referer check and before the URL auth check).
function M.fail(status, body)
    local ov = ngx.ctx.ov
    if ov == nil or ov.domain == nil then
        -- The error_page redirect of an intercepted upstream answer
        -- starts with a fresh ngx.ctx: restore the decision context so
        -- the log phase accounts the answer under its domain, like the
        -- accessLog middleware of the Go edge did. Go set the CORS
        -- headers before fetching, so they ride on these answers; the
        -- early decision errors keep their empty context (Go answered
        -- them before setCORS).
        local rec = state.domain(ngx.var.host)
        ngx.ctx.ov = {
            domain = rec,
            cors = UPSTREAM_BODIES[body] == true and rec ~= nil and rec.cors or false,
        }
        ov = ngx.ctx.ov
    end
    ngx.status = status
    ngx.header["Via"] = "openvaas-edge"
    ngx.header["X-Request-Id"] = ngx.var.request_id
    ngx.header["X-Content-Type-Options"] = "nosniff"
    if ov.cors then
        ngx.header["Access-Control-Allow-Origin"] = "*"
        ngx.header["Access-Control-Allow-Methods"] = "GET, HEAD, OPTIONS"
        ngx.header["Access-Control-Expose-Headers"] =
            "ETag, Content-Length, Content-Range, X-Cache, X-Request-Id"
    end
    ngx.header.content_type = "text/plain; charset=utf-8"
    ngx.print(body .. "\n")
end

-- --------------------------------------------------------------- routing

-- route_origin builds the origin tier URI for the request and sets the
-- $ov_origin_* variables. It runs before any origin is contacted (the
-- size probe depends on it), so a bad bucket, an empty key, an unknown
-- store and a rejected origin address all fail here, exactly like the
-- Go edge fails inside openOrigin.
local function route_origin(ov, rec, key_path)
    if rec.origin_type == "self" then
        local base = ov.origin_base
        if base == nil then
            -- parseOriginAddress failed at compile time: Go answers 502
            -- "origin fetch failed" for every request.
            return reject(502, "origin fetch failed")
        end
        local connect = base.host
        if not allow_private_origins() then
            -- Public address guard (item D): the address list of the
            -- host must be public, and the connection goes to the
            -- checked IP so a later DNS change cannot redirect it.
            local checked, why = originmod.resolve_checked(base.host, resolvers())
            if checked == nil then
                ngx.log(ngx.WARN, "edge: origin address rejected: ", tostring(why))
                return reject(502, "origin fetch failed")
            end
            connect = checked
        end
        local payload = base.scheme .. "://" .. originmod.authority(connect, base.port)
            .. base.path .. ngx.escape_uri(ov.raw_path, 0)
        if ov.origin_query ~= "" then
            payload = payload .. "?" .. ov.origin_query
        end
        -- Double query escape: nginx decodes the internal URI once on
        -- the way in, the origin tier decodes once more, so the bytes
        -- round trip exactly.
        ngx.var.ov_origin_uri = "/_origin/self/"
            .. pathmod.query_escape(pathmod.query_escape(payload))
        ngx.var.ov_origin_host = base.hostport
        ngx.var.ov_origin_sni = base.host
        return
    end
    -- oss origins: the object key must be non empty (Go answers 404
    -- before contacting an origin) and the bucket must pass
    -- storage.ValidateBucket (review fix J6). The verdict is constant
    -- for the domain, so state.lua computed it once per configuration
    -- version (rec.bucket_valid).
    if key_path == "" then
        return reject(404, "object not found")
    end
    if not rec.bucket_valid then
        return reject(502, "origin fetch failed")
    end
    local st = stores()[rec.store]
    if st == nil then
        return reject(502, "origin fetch failed")
    end
    if st.kind == "fs" then
        ngx.var.ov_origin_uri = "/_origin/fs/" .. rec.store .. "/"
            .. rec.bucket .. "/" .. pathmod.escape_segments(key_path)
    elseif st.kind == "s3" then
        ngx.var.ov_origin_uri = "/_origin/s3/" .. rec.store .. "/"
            .. pathmod.escape_segments(key_path)
    else
        return reject(502, "origin fetch failed")
    end
end

-- ------------------------------------------------------------- decision

-- decision runs steps 1 to 9 of the spec plus the origin routing, and
-- fills ngx.ctx.ov. It returns the ov table, or nil when the request
-- was answered (405) or redirected to an error location.
local function decision()
    local ctx = ngx.ctx
    ctx.ov = ctx.ov or {}

    -- 1. Method.
    local method = ngx.req.get_method()
    if method ~= "GET" and method ~= "HEAD" and method ~= "OPTIONS" then
        ngx.header["Allow"] = "GET, HEAD, OPTIONS"
        ngx.header["Via"] = "openvaas-edge"
        ngx.header["X-Request-Id"] = ngx.var.request_id
        -- The request must end here. Setting the status and returning
        -- lets the rewrite phase finish, after which nginx runs the
        -- content phase and proxies the request to the origin tier: a
        -- POST to a tenant supplied origin was forwarded to that origin.
        return ngx.exit(ngx.HTTP_NOT_ALLOWED)
    end

    -- 2. Readiness. A freshly started OpenResty accepts connections before
    -- the manager has pushed the domain configuration (and again after a
    -- supervised restart). Until this worker has loaded state once, the
    -- answer is 503, not the 404 of an unknown domain.
    if not state.ready() then
        return reject(503, "edge is starting")
    end

    -- 3. Host and status. ngx.var.host is already lower case without a
    -- port.
    local host = ngx.var.host
    local rec = state.domain(host)
    if rec == nil then
        return reject(404, "domain not found")
    end
    if not rec.enabled then
        return reject(403, "domain disabled")
    end

    -- 3. Referer.
    if not referer.referer_allowed(rec.referer, ngx.var.http_referer) then
        return reject(403, "referer not allowed")
    end

    -- 4. CORS. The flags ride in ngx.ctx.ov so the error locations can
    -- repeat them exactly when Go would. The three headers are
    -- constant for the domain; state.lua compiled them once per
    -- configuration version (rec.cors_headers).
    local cors = rec.cors == true
    if cors then
        for _, h in ipairs(rec.cors_headers or {}) do
            ngx.header[h.name] = h.value
        end
    end
    -- The header filter runs for the early exits below as well and
    -- needs the decision context to re-apply the CORS headers.
    ctx.ov.domain = rec
    ctx.ov.cors = cors
    if method == "OPTIONS" then
        ngx.header["Allow"] = "GET, HEAD, OPTIONS"
        if rec.cors then
            ngx.header["Access-Control-Allow-Headers"] = "If-None-Match, Range"
            ngx.header["Access-Control-Max-Age"] = "86400"
        end
        ngx.exit(ngx.HTTP_NO_CONTENT)
    end

    -- 5. Paths. Main requests decode the raw request URI (decoded, not
    -- normalized); the internal fetch location receives the path in a
    -- variable or, for exec'd requests, in the rewritten URI.
    local raw
    if ngx.var.ov_internal == "fetch" then
        raw = ngx.var.ov_internal_path
        if raw == nil or raw == "" then raw = ngx.var.uri end
        if raw == nil or raw == "" then
            return reject(404, "object not found")
        end
    else
        local request_uri = ngx.var.request_uri or ngx.var.uri
        local q = string.find(request_uri, "?", 1, true)
        if q then request_uri = string.sub(request_uri, 1, q - 1) end
        raw = pathmod.unescape(request_uri)
    end
    local signed = raw
    local key_path = pathmod.object_key(raw)

    -- 6. URL auth. nginx hands the query parameters out raw ($arg_*
    -- is not percent decoded), while Go reads them through
    -- url.Query (decoded once): exactly one unescape here is the
    -- parity behavior. The review fix J5 asked to remove the decode on
    -- the premise that nginx pre-decodes the variables; the playlist
    -- test (auth_path=%2F...) proves they arrive raw, so the decode
    -- stays (see the task report). The parameters are decoded only
    -- when the domain verifies them; ov.auth_key stays empty
    -- otherwise (only a signed playlist rewrite reads it).
    local auth_key = ""
    if rec.url_auth then
        auth_key = pathmod.unescape(ngx.var.arg_auth_key or "")
        local auth_path = pathmod.unescape(ngx.var.arg_auth_path or "")
        if not urlauth.verify(raw, auth_key, auth_path, ngx.time(), rec.url_auth) then
            return reject(403, "url auth failed")
        end
        if auth_path ~= "" then
            signed = auth_path
        end
    end

    -- The query the origin sees: raw, minus the auth parameters and re
    -- encoded when URL auth is on (Go origin.go openSelfOrigin). Only
    -- a self origin sees a query, so the canonical form is needed only
    -- for one; the cache key below needs the same canonicalization of
    -- the same args, so it is computed at most once per request and
    -- only when one of the two uses needs it.
    local args = ngx.var.args or ""
    local canonical = nil
    local origin_query = args
    if rec.url_auth ~= nil and rec.origin_type == "self" then
        canonical = pathmod.canonical_query(args)
        origin_query = canonical
    end

    -- 7. TTL (raw path, first matching rule wins). The rules are
    -- normalized once per configuration version by state.lua, so the
    -- compiled variant of path.ttl runs without trimming and lower
    -- casing them again per request.
    local ttl = pathmod.ttl_compiled(raw, rec.cache_expired, default_ttl())

    -- 8. Cache key: scope, generation chain, key path, canonical query.
    local query = ""
    if not rec.ignore_query_string then
        if canonical == nil then canonical = pathmod.canonical_query(args) end
        query = canonical
    end
    local chain = state.generation_chain(rec.name, key_path)
    local cache_key = pathmod.cache_key(rec.scope, chain, key_path, query)

    -- 9. Range: exactly one valid bytes range is forwarded; anything
    -- else is removed so nginx falls back to the whole object.
    local range_hdr = ngx.var.http_range
    local range_valid = ""
    if range_hdr ~= nil and range_hdr ~= "" then
        if select(2, pathmod.parse_range(range_hdr)) then
            range_valid = range_hdr
        else
            ngx.req.set_header("Range", nil)
        end
    end

    local ov = {
        domain = rec,
        ttl = ttl,
        cache_key = cache_key,
        key_path = key_path,
        raw_path = raw,
        signed_path = signed,
        auth_key = auth_key,
        playlist = rec.url_auth ~= nil and pathmod.ext(raw):lower() == ".m3u8",
        range = range_valid,
        cors = cors,
        origin_query = origin_query,
        origin_base = rec.origin_base,
    }
    ctx.ov = ov

    -- Origin routing before anything else touches an origin.
    route_origin(ov, rec, key_path)
    ov.origin_uri = ngx.var.ov_origin_uri
    ov.origin_host = ngx.var.ov_origin_host
    ov.origin_sni = ngx.var.ov_origin_sni
    return ov
end

-- bypass streams the origin response through without caching it.
local function bypass(ov)
    ngx.var.ov_bypass = "1"
    ngx.var.ov_ttl = "0"
    ngx.var.ov_range = ov.range or ""
    ngx.var.ov_bucket = ov.domain.bucket
    ngx.var.ov_origin_uri = ov.origin_uri
    ngx.var.ov_origin_host = ov.origin_host or ""
    ngx.var.ov_origin_sni = ov.origin_sni or ""
end

-- cacheable sets the variables of the normal caching path: the whole
-- object is fetched once and served from the cache afterwards.
local function cacheable(ov)
    ngx.var.ov_bypass = "0"
    ngx.var.ov_ttl = tostring(ov.ttl)
    ngx.var.ov_cache_key = ov.cache_key
    ngx.var.ov_range = ""
    ngx.var.ov_bucket = ov.domain.bucket
end

-- known_size returns the remembered size of a cache key, or nil.
local function known_size(cache_key)
    return ngx.shared.ov_sizes:get(cache_key)
end

-- probe_size runs the size probe of a key never seen: a HEAD through the
-- internal location. ngx.location.capture gives a subrequest a fresh
-- variable array by default, so copy_all_vars brings the routed origin
-- URI and its host along; the copy also keeps the probe's own writes out
-- of the parent request. Returns the size when the probe learned it.
local function probe_size(ov)
    local res = ngx.location.capture("/__head/probe", {
        method = ngx.HTTP_HEAD,
        copy_all_vars = true,
    })
    if res.status == 200 then
        local len = tonumber(res.header["Content-Length"])
        if len then
            ngx.shared.ov_sizes:set(ov.cache_key, len, 3600)
            return len
        end
    end
    return nil
end

-- run is the decision of the caching locations: / and /__fetch/.
function M.run()
    -- A captured /__fetch/ subrequest of a signed playlist takes the
    -- decision its parent left in the handover slot instead of running
    -- it again. Nothing else can be in the slot here: the capture runs
    -- this rewrite phase synchronously, before its capture call
    -- returns and before the worker runs any other request's Lua, and
    -- the slot is consumed (nil-ed) first thing. The size decision
    -- does not apply, as before: the parent cleared the client Range
    -- and a playlist is fetched whole, so the routing of
    -- cacheable/bypass is all the subrequest needs. The routed origin
    -- URI is written again because a capture starts with a fresh
    -- variable array.
    if ngx.is_subrequest and ngx.var.ov_internal == "fetch" and handover ~= nil then
        local slot = handover
        handover = nil
        local ov = slot.ov
        ngx.ctx.ov = ov
        ngx.ctx.ov_handover = slot
        ngx.var.ov_origin_uri = ov.origin_uri or ""
        ngx.var.ov_origin_host = ov.origin_host or ""
        ngx.var.ov_origin_sni = ov.origin_sni or ""
        if ov.ttl <= 0 then
            return bypass(ov)
        end
        return cacheable(ov)
    end

    local ov = decision()
    if ov == nil then return end

    -- 10. TTL 0 bypasses (and is never stored).
    if ov.ttl <= 0 then
        return bypass(ov)
    end

    -- 11. Size decision: oversized objects stream through with the
    -- client range, everything else is fetched whole once and cached.
    local max_bytes = max_object_bytes()
    if max_bytes > 0 and not ngx.is_subrequest then
        local size = known_size(ov.cache_key)
        if size == nil then
            -- A key never seen needs an origin HEAD. The request limits
            -- run in the preaccess phase, after this one, so the probe is
            -- deferred to probe_step: a flood of unknown keys is rejected
            -- by the limits before it can trigger one origin HEAD per
            -- request.
            ngx.ctx.ov_probe = { ov = ov, max_bytes = max_bytes }
            return cacheable(ov)
        end
        if size > max_bytes then
            return bypass(ov)
        end
    end
    cacheable(ov)
end

-- probe_step completes the size decision in the access phase, after the
-- request limits. Subrequests never carry a deferred probe and skip the
-- access phase anyway.
function M.probe_step()
    local p = ngx.ctx.ov_probe
    if p == nil then return end
    ngx.ctx.ov_probe = nil
    local size = known_size(p.ov.cache_key) or probe_size(p.ov)
    if size ~= nil and size > p.max_bytes then
        return bypass(p.ov)
    end
end

-- playlist is the decision of the m3u8 location (item A). A domain
-- without URL auth execs straight into the caching location, so an
-- unsigned playlist is served with zero rewrite overhead. A signed
-- playlist falls through to the content phase, which captures,
-- rewrites and sends.
function M.playlist()
    local ov = decision()
    if ov == nil then return end
    if ov.domain.url_auth == nil then
        local args = ngx.var.args
        local target = "/__fetch" .. ov.raw_path
        if args ~= nil and args ~= "" then target = target .. "?" .. args end
        return ngx.exec(target)
    end
    -- The capture must see the whole object: a client Range would turn
    -- it partial and If-None-Match could make the subrequest answer
    -- 304 with no body. The parent itself never proxies, so clearing
    -- them here is safe. The client's If-None-Match rides in ngx.ctx
    -- and playlist_content answers 304 from the fetched ETag, exactly
    -- like Go serveFile did before rewriting (server.go).
    ngx.ctx.ov.client_inm = ngx.var.http_if_none_match
    ngx.req.clear_header("Range")
    ngx.req.clear_header("If-None-Match")
    ngx.req.clear_header("If-Modified-Since")
    ngx.req.clear_header("If-Range")
end

-- playlist_content is the content phase of the m3u8 location for
-- signed domains: fetch through the caching /__fetch/ location (so the
-- cache holds the origin bytes), produce the answer headers once from
-- the raw subrequest headers, rewrite the body with the request's auth
-- parameters and send it with the corrected Content-Length. The
-- decision itself is handed to the subrequest through the module level
-- slot, so it is not computed a second time, and the subrequest does
-- not run the header filter (the parent applies the computed headers
-- here). A client If-None-Match matching the fetched ETag is answered
-- 304 with the ETag and no body; HEAD is answered with the rewritten
-- length and no body, exactly like the Go edge.
function M.playlist_content()
    local ov = ngx.ctx.ov
    if ov == nil or ov.domain == nil then
        ngx.status = 500
        return ngx.exit(500)
    end
    local method = ngx.req.get_method()
    local args = ngx.var.args
    local target = "/__fetch" .. ov.raw_path
    if args ~= nil and args ~= "" then target = target .. "?" .. args end
    -- Hand the decision to the subrequest. The capture runs it
    -- synchronously, so the slot is taken by the subrequest's rewrite
    -- phase and free again by the time this line resumes; the parent
    -- clears it here anyway, also when the capture raised, so it can
    -- never leak to another request.
    local slot = { ov = ov }
    handover = slot
    local ok, res = pcall(ngx.location.capture, target, { vars = { ov_internal_path = ov.raw_path } })
    handover = nil
    if not ok then
        -- The capture itself failed: raise again, exactly like the
        -- unguarded call did.
        error(res, 0)
    end

    ngx.status = res.status
    if slot.cache_status == nil then
        -- The subrequest ended in an error_page redirect (@not_found
        -- or @origin_failed): the named location has no header filter
        -- and its headers are final, so they are copied as the parent
        -- always copied them (never Content-Length or
        -- Transfer-Encoding: the rewritten body gets its own length).
        for k, v in pairs(res.header) do
            if k ~= "Content-Length" and k ~= "Transfer-Encoding" then
                ngx.header[k] = v
            end
        end
        -- No X-Cache was produced for the client, so none is logged.
        ngx.var.ov_log_cache = ""
    else
        -- The parent produces the final headers once (CORS, custom
        -- domain headers, ETag normalization, the content type
        -- fallback, Cache-Control and the fixed edge headers included)
        -- from the raw subrequest headers. The recorded cache status
        -- and the flag whether the origin sent a Content-Type stand in
        -- for the request variables of the subrequest. The length of
        -- the subrequest is never forwarded, like the copy above.
        local status = slot.cache_status == "" and "BYPASS" or slot.cache_status
        headers.apply(headers.final_headers(res.header, ov, status, slot.upstream_ct))
        ngx.header["Content-Length"] = nil
        ngx.header["Transfer-Encoding"] = nil
        -- The cache status and the usage accounting follow the
        -- subrequest.
        ngx.var.ov_log_cache = status
    end

    if res.status ~= 200 then
        if method ~= "HEAD" and res.body ~= nil and #res.body > 0 then
            ngx.print(res.body)
        end
        return
    end
    -- Go answered a matching If-None-Match 304 before rewriting
    -- (server.go serveFile, etagMatches): weak comparison, lists and
    -- "*", the ETag of the fetched playlist, no body. The raw upstream
    -- ETag compares like the normalized one: etag_matches normalizes
    -- both sides.
    if pathmod.etag_matches(ov.client_inm, res.header["ETag"]) then
        ngx.status = ngx.HTTP_NOT_MODIFIED
        return
    end
    -- The rewritten length is sent for GET and HEAD alike; only GET
    -- carries the rewritten body.
    local out = playlistmod.rewrite(res.body, ov.auth_key, ov.signed_path)
    ngx.header["Content-Length"] = #out
    if method ~= "HEAD" then
        ngx.print(out)
    end
end

-- probe is the decision of /__head/: never cached, whole object
-- metadata. Subrequests run with their own ngx.ctx, so the probe must
-- not read ngx.ctx.ov; the routing variables are inherited through the
-- capture's copy_all_vars instead. The bypass flags are set here again
-- because they live in set variables, which the server rewrite phase
-- of the subrequest resets.
function M.probe()
    ngx.var.ov_bypass = "1"
    ngx.var.ov_ttl = "0"
    ngx.var.ov_range = ""
    if ngx.var.ov_origin_uri == nil or ngx.var.ov_origin_uri == "" then
        ngx.status = 404
        return ngx.exit(404)
    end
end

-- warm is the decision of /__warm/: preload without any client check
-- (steps 1 to 6 and the size probe of step 11 are skipped). The admin
-- server passes the target as "/__warm/<domain><object path>"; the
-- location rewrite above stripped the prefix, so $uri here is
-- "/<domain><path>" and the first slash separates the two (the domain
-- never contains a slash, the path always starts with one). Objects
-- with TTL 0 are not preloaded.
function M.warm()
    local target = ngx.var.uri or ""
    local slash = string.find(target, "/", 2, true)
    if slash == nil then
        ngx.status = 404
        ngx.header.content_type = "text/plain; charset=utf-8"
        return ngx.exit(404)
    end
    local rec = state.domain(string.sub(target, 2, slash - 1))
    if rec == nil then
        ngx.status = 404
        ngx.header.content_type = "text/plain; charset=utf-8"
        return ngx.exit(404)
    end
    local raw = string.sub(target, slash)
    local key_path = pathmod.object_key(raw)
    -- The rules are pre-normalized in the domain record, like in the
    -- per request decision.
    local ttl = pathmod.ttl_compiled(raw, rec.cache_expired, default_ttl())
    if ttl <= 0 then
        ngx.status = ngx.HTTP_NO_CONTENT
        return ngx.exit(ngx.HTTP_NO_CONTENT)
    end
    local chain = state.generation_chain(rec.name, key_path)
    local cache_key = pathmod.cache_key(rec.scope, chain, key_path, "")
    ngx.var.ov_bypass = "0"
    ngx.var.ov_ttl = tostring(ttl)
    ngx.var.ov_cache_key = cache_key
    ngx.var.ov_range = ""
    ngx.var.ov_bucket = rec.bucket
    local ov = {
        domain = rec,
        ttl = ttl,
        cache_key = cache_key,
        key_path = key_path,
        raw_path = raw,
        signed_path = raw,
        auth_key = "",
        playlist = false,
        range = "",
        cors = false,
        origin_query = "",
        origin_base = rec.origin_base,
    }
    route_origin(ov, rec, key_path)
    ov.origin_uri = ngx.var.ov_origin_uri
    ov.origin_host = ngx.var.ov_origin_host
    ov.origin_sni = ngx.var.ov_origin_sni
    ngx.var.ov_origin_uri = ov.origin_uri
    ngx.var.ov_origin_host = ov.origin_host or ""
    ngx.var.ov_origin_sni = ov.origin_sni or ""
    ngx.ctx.ov = ov
end

return M
