-- /healthz and /metrics of the public server.

local cjson = require "cjson"
local state = require "openvaas.edge.state"
local initcfg = require "openvaas.edge.init"

local M = {}

function M.health()
    ngx.header.content_type = "application/json"
    ngx.header["Via"] = "openvaas-edge"
    state.refresh()
    if not state.ready() then
        -- The listener is up before the manager has pushed the state.
        -- Readiness probes (container health checks, load balancers) must
        -- not see "ok" while every object request is still answered 503.
        ngx.status = ngx.HTTP_SERVICE_UNAVAILABLE
        ngx.print(cjson.encode({
            status = "starting",
            service = "edge",
            domains = 0,
            cache_bytes = 0,
        }) .. "\n")
        return
    end
    ngx.print(cjson.encode({
        status = "ok",
        service = "edge",
        domains = state.domain_count(),
        -- Measured by the manager and pushed through
        -- PUT /stats/cache_bytes (review fix J8): OpenResty never
        -- walks the file system.
        cache_bytes = ngx.shared.ov_runtime:get("cache_bytes") or 0,
    }) .. "\n")
end

-- escape_label escapes a Prometheus label value.
local function escape_label(v)
    v = tostring(v)
    v = v:gsub("\\", "\\\\"):gsub('"', '\\"'):gsub("\n", "\\n")
    return v
end

-- render renders one metric series: name{labels} value.
local function render(out, name, labels, value)
    local line = name
    if labels ~= nil and labels ~= "" then
        line = line .. "{" .. labels .. "}"
    end
    out[#out + 1] = line .. " " .. tostring(value)
end

-- metrics renders the Prometheus text of the edge counters. The sample
-- lines carry the metric name (the Go renderer omitted it; do not copy
-- that bug).
function M.metrics()
    ngx.header.content_type = "text/plain; charset=utf-8"
    ngx.header["Via"] = "openvaas-edge"
    -- Flush this worker's pending deltas first: with one worker the
    -- answer is then complete, with more it can only help.
    require("openvaas.edge.log").flush()
    local out = {}

    local dict = ngx.shared.ov_metrics
    local keys = dict:get_keys(0)

    out[#out + 1] = "# HELP openvaas_edge_requests_total Edge requests by domain and status."
    out[#out + 1] = "# TYPE openvaas_edge_requests_total counter"
    for _, key in ipairs(keys) do
        local domain, status = key:match("^req|(.+)|(.+)$")
        if domain then
            local v = dict:get(key)
            if v then
                render(out, "openvaas_edge_requests_total",
                    'domain="' .. escape_label(domain) .. '",status="' .. escape_label(status) .. '"', v)
            end
        end
    end

    out[#out + 1] = "# HELP openvaas_edge_bytes_total Body bytes sent to clients by domain."
    out[#out + 1] = "# TYPE openvaas_edge_bytes_total counter"
    for _, key in ipairs(keys) do
        local domain = key:match("^bytes|(.+)$")
        if domain then
            local v = dict:get(key)
            if v then
                render(out, "openvaas_edge_bytes_total", 'domain="' .. escape_label(domain) .. '"', v)
            end
        end
    end

    out[#out + 1] = "# HELP openvaas_edge_cache_lookups_total Cache lookups by result."
    out[#out + 1] = "# TYPE openvaas_edge_cache_lookups_total counter"
    for _, key in ipairs(keys) do
        local result = key:match("^cache|(.+)$")
        if result then
            local v = dict:get(key)
            if v then
                render(out, "openvaas_edge_cache_lookups_total", 'result="' .. escape_label(result) .. '"', v)
            end
        end
    end

    out[#out + 1] = "# HELP openvaas_edge_tasks_total Maintenance tasks executed."
    out[#out + 1] = "# TYPE openvaas_edge_tasks_total counter"
    for _, key in ipairs(keys) do
        local typ = key:match("^task|(.+)$")
        if typ then
            local v = dict:get(key)
            if v then
                render(out, "openvaas_edge_tasks_total", 'type="' .. escape_label(typ) .. '"', v)
            end
        end
    end

    -- Rejections of the request and connection limits (rate, conn).
    out[#out + 1] = "# HELP openvaas_edge_rejections_total Requests rejected by the request and connection limits."
    out[#out + 1] = "# TYPE openvaas_edge_rejections_total counter"
    for _, key in ipairs(keys) do
        local reason = key:match("^reject|(.+)$")
        if reason then
            local v = dict:get(key)
            if v then
                render(out, "openvaas_edge_rejections_total", 'reason="' .. escape_label(reason) .. '"', v)
            end
        end
    end

    out[#out + 1] = "# HELP openvaas_edge_cache_bytes Bytes currently stored in the disk cache."
    out[#out + 1] = "# TYPE openvaas_edge_cache_bytes gauge"
    render(out, "openvaas_edge_cache_bytes", nil, ngx.shared.ov_runtime:get("cache_bytes") or 0)

    -- Upstream latency histogram: the shared dict holds one counter per
    -- bucket, /metrics renders them cumulative the way Prometheus
    -- expects.
    local buckets = require("openvaas.edge.log").upstream_buckets()
    out[#out + 1] = "# HELP openvaas_edge_upstream_seconds Time spent fetching from origins."
    out[#out + 1] = "# TYPE openvaas_edge_upstream_seconds histogram"
    local cumulative = 0
    for i, b in ipairs(buckets) do
        cumulative = cumulative + (dict:get("upstream|" .. i) or 0)
        render(out, "openvaas_edge_upstream_seconds_bucket",
            'le="' .. tostring(b) .. '"', cumulative)
    end
    render(out, "openvaas_edge_upstream_seconds_bucket", 'le="+Inf"',
        cumulative + (dict:get("upstream_inf") or 0))
    render(out, "openvaas_edge_upstream_seconds_sum", nil, dict:get("upstream_sum") or 0)
    render(out, "openvaas_edge_upstream_seconds_count", nil, dict:get("upstream_count") or 0)

    ngx.print(table.concat(out, "\n") .. "\n")
end

return M
