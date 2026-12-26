-- S3 origin tier signing (02-SPEC-DATAPLANE 9). The rewrite phase of
-- an s3 store location loads the store definition from stores.lua,
-- takes the bucket from the X-OpenVaaS-Bucket header (which only the
-- public tier writes; the socket is 0600), builds the AWS escaped
-- request URI and sets the signing headers as nginx variables. The
-- signature always rides in the Authorization header, never in the
-- URL, so no credential can reach a log (01-PLAN D13).

local initcfg = require("openvaas.edge.init")
local s3 = require("openvaas.edge.s3")
local path = require("openvaas.edge.path")

local M = {}

local function fail()
    ngx.status = 502
    return ngx.exit(ngx.HTTP_BAD_GATEWAY)
end

-- sign is the rewrite_by_lua handler of one s3 store location. The
-- store name is rendered into the call by the template.
function M.sign(store_name)
    local stores = (initcfg.cfg and initcfg.cfg.stores) or {}
    local st = stores[store_name]
    if st == nil or st.kind ~= "s3" then
        return fail()
    end
    local bucket = ngx.var.http_x_openvaas_bucket or ""
    if not path.valid_bucket(bucket) then
        return fail()
    end
    -- The location captured the key from the decoded URI: the public
    -- tier percent encoded every segment, so this is the exact key.
    local key = ngx.var.ov_key or ""
    if key == "" then
        return fail()
    end
    local host = st.endpoint
    local canonical
    if st.path_style then
        canonical = "/" .. bucket .. "/" .. path.escape_segments(key)
    else
        canonical = "/" .. path.escape_segments(key)
        host = bucket .. "." .. st.endpoint
    end
    local amz_date = s3.amz_datetime(ngx.time())
    -- No explicit HMAC argument: the signer uses its built in
    -- implementation, which interops with real S3 servers (the MinIO
    -- run in the task report).
    local auth = s3.authorization(ngx.req.get_method(), canonical, host, st.region,
        st.access_key, st.secret_key, amz_date)
    ngx.var.ov_s3_uri = st.scheme .. "://" .. st.endpoint .. canonical
    ngx.var.ov_s3_host = host
    ngx.var.ov_s3_auth = auth
    ngx.var.ov_s3_date = amz_date
    ngx.var.ov_s3_sha = "UNSIGNED-PAYLOAD"
end

return M
