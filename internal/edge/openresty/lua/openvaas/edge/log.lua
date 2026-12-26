-- Usage and metric counters (03a-LUA-CONTRACT.md 2). Every worker
-- accumulates deltas in local tables and flushes them to the shared
-- dictionaries once per second, so the request hot path stays free of
-- shared memory locks. Counters are cumulative since the start of this
-- OpenResty process.

local M = {
    usage = {},   -- "<hour>|<tenant>|<domain>" -> {r =, t =, h =}
    metrics = {}, -- shared dict key -> pending delta
}

-- Buckets of the upstream latency histogram in seconds; the counters
-- are per bucket, /metrics renders them cumulative. The bucket counter
-- keys are built once instead of per upstream fetch.
local UPSTREAM_BUCKETS = { 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 10, 30 }
local UPSTREAM_KEYS = {}
for i in ipairs(UPSTREAM_BUCKETS) do UPSTREAM_KEYS[i] = "upstream|" .. i end

-- sanitize keeps the scheme, host and path of a Referer; the query may
-- carry tokens and the user information is dropped. Only http and
-- https are kept, like Go logReferer. Plain finds replace the pattern
-- substitutions: the user information is the first run of characters
-- without a slash that ends in @, and the query or fragment starts at
-- the first ? or #.
local function sanitize(referer)
    if referer == nil or referer == "" then return "" end
    local scheme, rest = referer:match("^(https?)://(.+)$")
    if not scheme then return "" end
    local s, e = rest:find("[^/]*@")
    if s then
        -- The user information is the first run of non slash characters
        -- that ends in @, the same span [^/]*@ matched first.
        rest = rest:sub(1, s - 1) .. rest:sub(e + 1)
    end
    local q = rest:find("?", 1, true)
    local f = rest:find("#", 1, true)
    if q ~= nil or f ~= nil then
        local cut = q
        if f ~= nil and (cut == nil or f < cut) then cut = f end
        rest = rest:sub(1, cut - 1)
    end
    return scheme .. "://" .. rest
end

local function metric(key, delta)
    M.metrics[key] = (M.metrics[key] or 0) + delta
end

-- The usage hour bucket changes once an hour per worker; its string is
-- kept here so a request concatenates it instead of rebuilding it with
-- tostring. The lower cased cache statuses are remembered in the same
-- spirit: the set of statuses is a handful of fixed names.
local hour_cached, hour_str = nil, ""
local lower_cache = {}

local function usage_hour()
    local now = ngx.time()
    local hour = now - (now % 3600)
    if hour_cached ~= hour then
        hour_cached = hour
        hour_str = tostring(hour)
    end
    return hour_str
end

-- upstream_observed counts one upstream fetch in the histogram, the
-- sum and the count series. A multi upstream value ("0.01, 0.02") sums
-- its parts; unresolvable values count as zero. The comma split runs on
-- plain finds and yields the same parts as gmatch("[^,]+"): empty runs
-- contribute nothing to the sum.
local function upstream_observed()
    local raw = ngx.var.upstream_addr
    if raw == nil or raw == "" then return end
    local total = 0
    local rt = ngx.var.upstream_response_time or ""
    local pos = 1
    while true do
        local comma = string.find(rt, ",", pos, true)
        local last = comma
        if last == nil then last = #rt + 1 end
        total = total + (tonumber(string.sub(rt, pos, last - 1)) or 0)
        if comma == nil then break end
        pos = comma + 1
    end
    metric("upstream_count", 1)
    metric("upstream_sum", total)
    for i, b in ipairs(UPSTREAM_BUCKETS) do
        if total <= b then
            metric(UPSTREAM_KEYS[i], 1)
            return
        end
    end
    metric("upstream_inf", 1)
end

-- run is the log phase hook of the public server.
function M.run()
    -- Subrequests are counted with their parent, which reports the same
    -- bytes.
    if ngx.is_subrequest then return end

    local ov = ngx.ctx.ov
    local rec = ov and ov.domain

    -- Log line variables: never the query string, never auth_key. The
    -- domain falls back to the Host for unknown domains, exactly like
    -- the old edge logged it (review fix J3). The variables start out
    -- empty (set $ov_log_* "" in the server rewrite phase), so an empty
    -- value needs no write at all.
    local ref = sanitize(ngx.var.http_referer)
    if ref ~= "" then ngx.var.ov_log_referer = ref end
    if rec ~= nil then
        ngx.var.ov_log_domain = rec.name
    else
        local host = ngx.var.host
        if host ~= nil and host ~= "" then ngx.var.ov_log_domain = host end
    end
    local path = (ov and ov.raw_path) or ngx.var.uri or ""
    if path ~= "" then ngx.var.ov_log_path = path end
    local cache = ngx.var.ov_log_cache
    if cache == nil or cache == "" then
        cache = ngx.var.upstream_cache_status or ""
        if cache ~= "" then ngx.var.ov_log_cache = cache end
    end
    -- A JSON number: milliseconds with three decimals. $request_time is
    -- in seconds; formatting it without the factor logged 0.000 for
    -- every request faster than half a millisecond.
    ngx.var.ov_log_duration = string.format("%.3f", (tonumber(ngx.var.request_time) or 0) * 1000)
    local range = ngx.var.http_range
    if range ~= nil and range ~= "" then ngx.var.ov_log_range = range end

    upstream_observed()

    -- Limit rejections (429): nginx answers them in the preaccess
    -- phase, before an origin is contacted. The reason comes from the
    -- per request status variables of the limit modules; an upstream
    -- 429 cannot produce this counter (the origin tier turns it 502).
    -- The status is read once for the counter and the metrics below.
    local status = ngx.var.status
    if status == "429" then
        local reason = nil
        if ngx.var.limit_conn_status == "REJECTED" then
            reason = "conn"
        elseif ngx.var.limit_req_status == "REJECTED" then
            reason = "rate"
        end
        if reason ~= nil then
            metric("reject|" .. reason, 1)
        end
    end

    if rec == nil then return end

    local sent = tonumber(ngx.var.body_bytes_sent) or 0

    -- The key is "<hour>|<tenant>|<domain>"; the hour string and the
    -- "<tenant>|<domain>" middle (rec.usage_mid, compiled in state.lua)
    -- are prebuilt, so a request joins two strings instead of four.
    local key = usage_hour() .. "|" .. rec.usage_mid
    local slot = M.usage[key]
    if slot == nil then
        slot = { r = 0, t = 0, h = 0 }
        M.usage[key] = slot
    end
    slot.r = slot.r + 1
    slot.t = slot.t + sent
    if cache == "HIT" or cache == "REVALIDATED" then
        slot.h = slot.h + sent
    end

    metric(rec.req_prefix .. (status or ""), 1)
    metric(rec.bytes_key, sent)
    if cache ~= "" then
        local lc = lower_cache[cache]
        if lc == nil then
            lc = cache:lower()
            lower_cache[cache] = lc
        end
        metric("cache|" .. lc, 1)
    end

    -- Remember the size of every complete 200 answer, whatever its
    -- source, so the size decision of the next request needs no probe.
    if status == "200" and ngx.var.sent_http_content_range == nil
        and ngx.var.sent_http_content_length ~= nil then
        local len = tonumber(ngx.var.sent_http_content_length)
        if len and ov.cache_key then
            ngx.shared.ov_sizes:set(ov.cache_key, len, 3600)
        end
    end
end

local function incr(dict, key, delta)
    if delta == nil or delta == 0 then return end
    local ok, err = dict:incr(key, delta, 0)
    if not ok then
        ngx.log(ngx.ERR, "edge: counter flush failed for ", key, ": ", tostring(err))
    end
end

-- flush copies the worker local deltas to shared memory.
function M.flush()
    for key, slot in pairs(M.usage) do
        incr(ngx.shared.ov_usage, "r|" .. key, slot.r)
        incr(ngx.shared.ov_usage, "t|" .. key, slot.t)
        incr(ngx.shared.ov_usage, "h|" .. key, slot.h)
        slot.r, slot.t, slot.h = 0, 0, 0
    end
    for key, delta in pairs(M.metrics) do
        incr(ngx.shared.ov_metrics, key, delta)
        M.metrics[key] = 0
    end
end

-- flush_if_requested answers POST /flush of the manager within 100 ms.
function M.flush_if_requested()
    if ngx.shared.ov_runtime:get("flush_requested") ~= nil then
        ngx.shared.ov_runtime:delete("flush_requested")
        M.flush()
    end
end

-- prune deletes usage buckets older than 48 hours.
function M.prune()
    local cutoff = ngx.time() - 48 * 3600
    local keys = ngx.shared.ov_usage:get_keys(0)
    for _, key in ipairs(keys) do
        local hour = tonumber(key:match("^.-|(%d+)|"))
        if hour ~= nil and hour < cutoff then
            ngx.shared.ov_usage:delete(key)
        end
    end
end

-- buckets exposes the histogram edges to /metrics.
function M.upstream_buckets() return UPSTREAM_BUCKETS end

return M
