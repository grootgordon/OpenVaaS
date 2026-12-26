-- Admin API on the admin unix socket, used only by the Go manager
-- (02-SPEC-DATAPLANE.md 10). JSON bodies; all numbers are JSON numbers.

local cjson = require "cjson"
local cjson_safe = require "cjson.safe"
local state = require "openvaas.edge.state"
local initcfg = require "openvaas.edge.init"

local M = {}

local function json_ok(body)
    ngx.header.content_type = "application/json"
    ngx.print(cjson.encode(body) .. "\n")
end

local function json_error(status, message)
    ngx.status = status
    ngx.header.content_type = "application/json"
    ngx.print(cjson.encode({ error = message }) .. "\n")
end

local function read_body()
    ngx.req.read_body()
    return ngx.req.get_body_data()
end

-- handle dispatches on "<method> <uri>".
function M.handle()
    state.refresh()
    local key = ngx.req.get_method() .. " " .. ngx.var.uri
    if key == "GET /state" then
        return M.get_state()
    elseif key == "PUT /state/domains" then
        return M.put_domains()
    elseif key == "PUT /state/generations" then
        return M.put_generations()
    elseif key == "POST /preload" then
        return M.preload()
    elseif key == "GET /usage" then
        return M.usage()
    elseif key == "GET /stats" then
        return M.stats()
    elseif key == "PUT /stats/cache_bytes" then
        return M.put_cache_bytes()
    elseif key == "POST /flush" then
        return M.flush()
    end
    return json_error(404, "not found")
end

function M.get_state()
    json_ok({
        StateVersion = ngx.shared.ov_state:get("version") or 0,
        Domains = state.domain_count(),
        OpenResty = (initcfg.cfg and initcfg.cfg.resty_version) or "",
        Started = ngx.shared.ov_runtime:get("started_at") or 0,
    })
end

-- put_domains stores the domainsResponse JSON as delivered by the VOD
-- control plane and bumps the state version.
function M.put_domains()
    local body = read_body()
    local resp = cjson_safe.decode(body or "")
    if resp == nil or resp.Domains == nil then
        return json_error(400, "invalid domains JSON")
    end
    ngx.shared.ov_state:set("domains", body, 0)
    ngx.shared.ov_state:incr("version", 1, 0)
    json_ok({ Stored = true })
end

-- put_generations stores the purge generations and bumps the state
-- version. The task type hint of the manager feeds the tasks metric
-- (one push per acknowledged page).
function M.put_generations()
    local body = read_body()
    local gens = cjson_safe.decode(body or "")
    if gens == nil then
        return json_error(400, "invalid generations JSON")
    end
    ngx.shared.ov_state:set("generations", body, 0)
    ngx.shared.ov_state:incr("version", 1, 0)
    local task = ngx.var.arg_task
    if task ~= nil and task ~= "" then
        ngx.shared.ov_metrics:incr("task|" .. tostring(task), 1, 0)
    end
    json_ok({ Stored = true })
end

-- preload warms one object through the /__warm/ subrequest of this
-- server (subrequests cannot cross server boundaries). The target rides
-- in the URI: the capture's vars option cannot assign the geo declared
-- warm variables (nginx refuses the assignment: "failed to adjust the
-- subrequest"), and a set directive would reset itself in the
-- subrequest's rewrite phase. The domain never contains a slash and the
-- object path always starts with one, so "/__warm/<domain><path>"
-- splits at the first slash (see decide.warm).
function M.preload()
    local body = read_body()
    local req = cjson_safe.decode(body or "")
    if req == nil or req.DomainName == nil or req.ObjectPath == nil then
        return json_error(400, "DomainName and ObjectPath are required")
    end
    local res = ngx.location.capture("/__warm/" .. tostring(req.DomainName) .. tostring(req.ObjectPath))
    json_ok({ Status = res.status, Cache = res.header["X-Cache"] or "" })
end

-- usage returns the cumulative counters of the last 48 hours.
function M.usage()
    require("openvaas.edge.log").flush()
    local cutoff = ngx.time() - 48 * 3600
    local rows = {}
    local index = {}
    local dict = ngx.shared.ov_usage
    for _, key in ipairs(dict:get_keys(0)) do
        local kind, hour, tenant, name = key:match("^([rth])|(%d+)|(%d+)|(.+)$")
        if kind and tonumber(hour) >= cutoff then
            local rk = tenant .. "|" .. hour .. "|" .. name
            local row = index[rk]
            if row == nil then
                row = { TenantId = tonumber(tenant), DomainName = name, HourTs = tonumber(hour),
                    Requests = 0, TrafficBytes = 0, HitBytes = 0 }
                index[rk] = row
                rows[#rows + 1] = row
            end
            local v = dict:get(key) or 0
            if kind == "r" then row.Requests = v
            elseif kind == "t" then row.TrafficBytes = v
            else row.HitBytes = v end
        end
    end
    table.sort(rows, function(a, b)
        if a.HourTs ~= b.HourTs then return a.HourTs < b.HourTs end
        return a.DomainName < b.DomainName
    end)
    json_ok(rows)
end

function M.stats()
    require("openvaas.edge.log").flush()
    local requests = 0
    for _, key in ipairs(ngx.shared.ov_metrics:get_keys(0)) do
        if key:match("^req|") then
            requests = requests + (ngx.shared.ov_metrics:get(key) or 0)
        end
    end
    json_ok({
        CacheBytes = ngx.shared.ov_runtime:get("cache_bytes") or 0,
        Domains = state.domain_count(),
        Requests = requests,
    })
end

-- flush asks every worker to copy its local counters to shared memory
-- within 100 ms and flushes the counters of this worker immediately.
function M.flush()
    ngx.shared.ov_runtime:set("flush_requested", ngx.time())
    require("openvaas.edge.log").flush()
    json_ok({ Flushed = true })
end

-- put_cache_bytes stores the cache size the manager measured (review
-- fix J8): OpenResty has no file system API of its own and must never
-- walk the cache directory from a timer.
function M.put_cache_bytes()
    local body = read_body()
    local req = cjson_safe.decode(body or "")
    local n = req and tonumber(req.CacheBytes)
    if n == nil or n < 0 then
        return json_error(400, "CacheBytes must be a non negative number")
    end
    ngx.shared.ov_runtime:set("cache_bytes", math.floor(n), 0)
    json_ok({ Stored = true })
end

return M
