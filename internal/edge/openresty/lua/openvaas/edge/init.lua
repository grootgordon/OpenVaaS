-- Boot hooks. init() runs in init_by_lua (master): it stores the
-- rendered configuration and creates the empty state tables, which the
-- workers inherit through the fork. worker() runs in
-- init_worker_by_lua in every worker and starts the bookkeeping timers
-- (03a-LUA-CONTRACT.md 4): never request work.

local M = { cfg = {} }

function M.init(cfg)
    M.cfg = cfg or {}
    -- The store definitions (with the S3 credentials) live in the
    -- sibling stores.lua, written 0600 by the manager; nginx.conf only
    -- names its path so it can be shown in bug reports.
    if cfg ~= nil and cfg.stores_file ~= nil and cfg.stores_file ~= "" then
        local ok, stores = pcall(dofile, cfg.stores_file)
        if ok and type(stores) == "table" then
            M.cfg.stores = stores
        else
            ngx.log(ngx.ERR, "edge: stores.lua could not be loaded, no store is available")
            M.cfg.stores = {}
        end
    end
    local state = require("openvaas.edge.state")
    state.version = -1
    state.raw = { domains = "", generations = "" }
    state.domains_by_host = {}
    state.generations = {}
    state.count = 0
end

-- safe wraps a timer body: panics are logged, not fatal, and a worker
-- that is shutting down stops arming new work.
local function safe(fn)
    return function()
        if ngx.worker.exiting() then return end
        local ok, err = pcall(fn)
        if not ok then
            ngx.log(ngx.ERR, "edge: timer failed: ", tostring(err))
        end
    end
end

function M.worker()
    ngx.shared.ov_runtime:set("started_at", ngx.time())
    ngx.timer.every(1, safe(function()
        require("openvaas.edge.log").flush()
    end))
    -- Workers notice POST /flush within 100 ms.
    ngx.timer.every(0.1, safe(function()
        require("openvaas.edge.log").flush_if_requested()
    end))
    -- The cache size is measured by the manager and pushed through
    -- PUT /stats/cache_bytes (review fix J8): a du walk in a timer
    -- would block the worker.
    ngx.timer.every(60, safe(function()
        require("openvaas.edge.log").prune()
    end))
end

return M
