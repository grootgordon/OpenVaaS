-- Response headers of the caching locations (02-SPEC-DATAPLANE 7).
-- Port of setObjectHeaders with the upstream header allowlist of item E.
-- final_headers computes the complete answer header set from a table of
-- upstream headers, the decision context and the cache status; apply
-- writes such a set onto ngx.header. The header filter of the caching
-- locations runs both on the live response; the playlist parent runs
-- them on the captured subrequest headers, so the answer headers are
-- produced exactly once (decide.playlist_content). It is declared
-- inside the caching locations only: the playlist location computes its
-- own headers and a server level filter would overwrite X-Cache. The
-- error answers of the named locations get their headers from
-- decide.fail instead.

local pathmod = require "openvaas.edge.path"

local lower = string.lower

local M = {}

-- The "public, max-age=<ttl>" text depends only on the TTL number, so
-- the rendered strings are cached per worker, keyed by the number. The
-- TTLs come from the TTL rules, so the set is small; the cache is
-- dropped whole when it grows past a few dozen entries (a pathological
-- configuration with a distinct TTL per request never accumulates).
local CC_MAX = 64
local cc_cache, cc_n = {}, 0
local function public_cache_control(ttl)
    local s = cc_cache[ttl]
    if s == nil then
        s = "public, max-age=" .. tostring(ttl)
        if cc_n >= CC_MAX then
            cc_cache, cc_n = {}, 0
        end
        cc_cache[ttl] = s
        cc_n = cc_n + 1
    end
    return s
end

-- Upstream headers re-exported to the client; everything else the
-- origin sent is dropped (Set-Cookie, X-Accel-*, hop by hop headers,
-- whatever else a tenant origin tries to inject).
local KEEP = {
    ["content-type"] = true,
    ["content-length"] = true,
    ["etag"] = true,
    ["last-modified"] = true,
    ["content-range"] = true,
    ["date"] = true,
}

-- Kept upstream headers the filter leaves exactly as nginx produced
-- them. Rewriting them on the live response would re-emit them under
-- the lower case names ngx.resp.get_headers reports, where nginx
-- itself sends the canonical spelling (Content-Length, Last-Modified).
-- The playlist parent has none of them yet and writes the whole set.
local UNTOUCHED = {
    ["content-length"] = true,
    ["content-range"] = true,
    ["date"] = true,
    ["last-modified"] = true,
}

-- final_headers computes the final response headers. headers is the
-- table of upstream headers the answer is built from (for the filter
-- the live response, for the playlist parent the raw capture result);
-- ov is the decision context, cache_status the upstream cache status
-- with the empty value already resolved to BYPASS, and upstream_ct the
-- raw Content-Type the origin sent itself (ngx.var.upstream_http_
-- content_type for the filter, the recorded value of the subrequest for
-- the playlist parent). OPTIONS and 405 answers carry their decision
-- headers only. ETag, Content-Type and Content-Length are handled by
-- name here so the upstream spelling cannot produce a duplicate entry.
function M.final_headers(headers, ov, cache_status, upstream_ct)
    local rec = ov.domain
    local final = {}
    local etag, ct
    for k, v in pairs(headers) do
        local lk = lower(k)
        if lk == "etag" then
            etag = v
        elseif lk == "content-type" then
            ct = v
        elseif KEEP[lk] then
            final[k] = v
        end
    end

    -- The removal also took the headers the decision phase set; Go
    -- responses carry them (setCORS runs before the object path), so
    -- they are applied again here from the decision record, never from
    -- the upstream.
    if rec ~= nil and rec.cors then
        for _, h in ipairs(rec.cors_headers or {}) do
            final[h.name] = h.value
        end
    end

    -- OPTIONS and 405 never touch an origin: Go answers them with the
    -- decision headers only (no X-Cache, no Cache-Control, no length,
    -- no content type).
    local method = ngx.req.get_method()
    if method == "OPTIONS" or ngx.status == 405 then
        final["Via"] = "openvaas-edge"
        final["X-Request-Id"] = ngx.var.request_id
        final["Allow"] = "GET, HEAD, OPTIONS"
        if method == "OPTIONS" and rec ~= nil and rec.cors then
            final["Access-Control-Allow-Headers"] = "If-None-Match, Range"
            final["Access-Control-Max-Age"] = "86400"
        end
        return final
    end

    -- 2. Normalize and re-quote the ETag the way Go does (strip the
    -- weakness marker and the quotes, then quote). Plain sub/find/byte
    -- steps do what the four pattern substitutions did: drop a leading
    -- weakness marker, trim the spaces (%s is space, \t, \n, \v, \f,
    -- \r), drop one quote on each side.
    if type(etag) == "table" then etag = table.concat(etag, ", ") end
    if etag ~= nil and etag ~= "" then
        local v = tostring(etag)
        if string.sub(v, 1, 2) == "W/" then v = string.sub(v, 3) end
        local first = string.find(v, "%S")
        if first == nil then
            v = ""
        else
            local last = #v
            while last > first do
                local c = string.byte(v, last)
                if c == 32 or (c >= 9 and c <= 13) then
                    last = last - 1
                else
                    break
                end
            end
            v = string.sub(v, first, last)
        end
        if string.sub(v, 1, 1) == '"' then v = string.sub(v, 2) end
        if string.sub(v, -1) == '"' then v = string.sub(v, 1, -2) end
        final["ETag"] = '"' .. v .. '"'
    elseif etag ~= nil then
        -- An empty validator stays in the allowlisted set (it is
        -- copied as it is, like every kept header).
        final["ETag"] = etag
    end

    -- 3. Content-Type fallback from the object key when the origin
    -- sent none (nginx then applied the default type).
    local key = ov.raw_path or ov.key_path or ""
    if type(ct) == "table" then ct = table.concat(ct, ", ") end
    if ct == nil or ct == "" then
        final["Content-Type"] = pathmod.content_type_for(key)
    elseif ct == "application/octet-stream"
        and cache_status ~= "HIT" and (upstream_ct or "") == "" then
        local want = pathmod.content_type_for(key)
        if want ~= ct then ct = want end
        final["Content-Type"] = ct
    else
        final["Content-Type"] = ct
    end

    -- 4. The fixed edge headers.
    final["Accept-Ranges"] = "bytes"
    final["X-Cache"] = cache_status
    final["Via"] = "openvaas-edge"
    final["X-Request-Id"] = ngx.var.request_id
    final["X-Content-Type-Options"] = "nosniff"

    -- 5. Cache-Control: shared caches must not continue to serve a
    -- signed URL after its permission expires. The text depends only on
    -- the TTL number, so the rendered form comes from the per worker
    -- cache (public_cache_control).
    final["Cache-Control"] = public_cache_control(tonumber(ov.ttl) or 0)

    -- 6. Custom domain response headers; they may override everything
    -- set above, except the guards that follow (order of Go
    -- setObjectHeaders). The guard names (Content-Length,
    -- Transfer-Encoding, Connection) were lower cased and matched once
    -- per configuration version in state.lua (h.skip).
    if rec ~= nil and rec.response_headers ~= nil then
        for _, h in ipairs(rec.response_headers) do
            if not h.skip then
                final[h.name] = h.value
            end
        end
    end
    if cache_status == "STALE" then
        final["Cache-Control"] = "no-store"
    elseif rec ~= nil and rec.cache_control ~= nil then
        -- rec.cache_control is "private, no-store", compiled once per
        -- configuration version for the domains with URL auth or a
        -- Referer rule (state.lua).
        final["Cache-Control"] = rec.cache_control
    end
    return final
end

-- apply writes a computed header set onto ngx.header, replacing the
-- values of its names. keep, when given, is filled with the lower cased
-- names as they are written, so the caller can drop the response
-- headers the set does not reuse without walking the set a second time.
function M.apply(final, keep, skip)
    for k, v in pairs(final) do
        if skip == nil or not skip[lower(k)] then
            ngx.header[k] = v
        end
        if keep ~= nil then keep[lower(k)] = true end
    end
end

-- run is the header filter of the caching locations.
function M.run()
    -- A handed over playlist subrequest computes no headers: the parent
    -- produces the final answer once. Only the two inputs the parent
    -- cannot read itself ride back through the handover slot: the
    -- cache status of the subrequest and whether the origin sent a
    -- Content-Type of its own.
    local ho = ngx.ctx.ov_handover
    if ho ~= nil then
        ho.cache_status = ngx.var.upstream_cache_status or ""
        ho.upstream_ct = ngx.var.upstream_http_content_type or ""
        return
    end

    -- 1. Allowlist. ngx.resp.get_headers (lua-resty-core) is the only
    -- way to enumerate the response in the header filter: pairs over
    -- ngx.header sees nothing there.
    local rh, rerr = ngx.resp.get_headers(1000)
    if type(rh) ~= "table" then
        ngx.log(ngx.ERR, "edge: response headers unavailable: ", tostring(rerr))
        rh = {}
    end
    -- The allowlist comes first: everything the response carried that
    -- is not kept is dropped (the upstream junk and the decision
    -- headers, which the computed set applies again from the record).
    -- Deleting after writing is not equivalent for the names nginx
    -- keeps in special fields (Cache-Control is one): writing such a
    -- field does not replace the line the origin sent.
    --
    -- Accept-Ranges is not deleted: nginx's range filter decides by an
    -- internal pointer at that header, and hiding the line here (or with
    -- proxy_hide_header) switched byte ranges off. The line is left to
    -- the origin tier, see below.
    local names = {}
    for k in pairs(rh) do
        if lower(k) ~= "accept-ranges" then names[#names + 1] = k end
    end
    for _, k in ipairs(names) do
        if not KEEP[lower(k)] then ngx.header[k] = nil end
    end

    local ov = ngx.ctx.ov or {}
    local status = ngx.var.upstream_cache_status
    if status == nil or status == "" then
        status = "BYPASS"
    end
    local final = M.final_headers(rh, ov, status, ngx.var.upstream_http_content_type or "")

    -- A response that already carries Accept-Ranges keeps that line:
    -- the origin registered it the way the range filter needs, and a
    -- line written from here is a second one on the wire. The origin
    -- tier makes sure every origin answer carries it; a response
    -- without one (it should not happen) still gets ours.
    -- The variable sees the upstream line even though
    -- ngx.resp.get_headers() does not list it: the origin registered
    -- it the way the range filter needs.
    local upstream_ar = ngx.var.upstream_http_accept_ranges
    if upstream_ar ~= nil and upstream_ar ~= "" then
        final["Accept-Ranges"] = nil
    end
    M.apply(final, nil, UNTOUCHED)
end

return M
