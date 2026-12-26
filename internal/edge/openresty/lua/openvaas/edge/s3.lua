-- AWS Signature Version 4, header based, for the S3 origin tier. Pure:
-- no nginx API and no I/O, so the module runs under the plain resty
-- command. The HMAC-SHA256 function is an argument (the brief's rule),
-- which keeps even the signing chain free of ngx: the caller passes
-- ngx.hmac_sha256 at request time.
--
-- The signed headers are exactly host;x-amz-content-sha256;x-amz-date,
-- the payload hash is UNSIGNED-PAYLOAD (bodies are never read into
-- Lua), the service is s3 and the region comes from the store.

local sha = require "resty.sha256"
local str = require "resty.string"

local M = {}

-- The SHA-256 primitive of resty.sha256 digests to raw bytes.
local function sha_bytes(s)
    local d = sha.new()
    d:update(s)
    return d:final()
end

-- bxorb is one byte of XOR (Lua 5.1 has no bitwise operators).
local function bxorb(a, b)
    local r, p = 0, 1
    for _ = 1, 8 do
        if (a % (p + p) >= p) ~= (b % (p + p) >= p) then r = r + p end
        p = p + p
    end
    return r
end

-- hmac_sha256 is RFC 2104 over the SHA-256 of resty.sha256. This
-- OpenResty build does not expose ngx.hmac_sha256 (no lua-resty-core
-- FFI), so it is the default HMAC of the signer; the caller may pass
-- ngx.hmac_sha256 instead (the argument keeps the module free of ngx).
function M.hmac_sha256(key, msg)
    if #key > 64 then key = sha_bytes(key) end
    local k = {}
    for i = 1, #key do k[i] = key:byte(i) end
    while #k < 64 do k[#k + 1] = 0 end
    local ipad, opad = {}, {}
    for i = 1, 64 do
        ipad[i] = string.char(bxorb(k[i], 0x36))
        opad[i] = string.char(bxorb(k[i], 0x5c))
    end
    return sha_bytes(table.concat(opad) .. sha_bytes(table.concat(ipad) .. msg))
end

-- amz_datetime renders a unix timestamp as the x-amz-date header value
-- (20150830T123600Z) and its date part (20150830) for the credential
-- scope. os.date with "!" formats in UTC.
function M.amz_datetime(unix)
    local d = os.date("!%Y%m%dT%H%M%SZ", unix)
    return d, string.sub(d, 1, 8)
end

-- hex_sha256 is the lower case hex SHA-256 of a string.
function M.hex_sha256(s)
    local d = sha.new()
    d:update(s)
    return str.to_hex(d:final())
end

-- canonical_request is the fixed shape of the edge: one host header,
-- UNSIGNED-PAYLOAD and the query line empty (queries are never signed;
-- MinIO and S3 accept unsigned query parameters with this form).
function M.canonical_request(method, canonical_uri, host, amz_date)
    return method .. "\n" .. canonical_uri .. "\n\n" ..
        "host:" .. host .. "\n" ..
        "x-amz-content-sha256:UNSIGNED-PAYLOAD\n" ..
        "x-amz-date:" .. amz_date .. "\n" ..
        "\n" ..
        "host;x-amz-content-sha256;x-amz-date\n" ..
        "UNSIGNED-PAYLOAD"
end

-- signature derives the signing key and signs the string to sign. hmac
-- is function(key, message) returning raw 32 bytes; nil selects the
-- built in M.hmac_sha256.
function M.signature(secret_key, date, region, string_to_sign, hmac)
    hmac = hmac or M.hmac_sha256
    local k = hmac("AWS4" .. secret_key, date)
    k = hmac(k, region)
    k = hmac(k, "s3")
    k = hmac(k, "aws4_request")
    return str.to_hex(hmac(k, string_to_sign))
end

-- authorization returns the Authorization header value and the
-- x-amz-date value used. canonical_uri is the AWS URI encoded request
-- path (path.escape_segment per segment), host the Host header value of
-- the upstream request (path style endpoint or bucket.endpoint). hmac
-- is optional and defaults to M.hmac_sha256.
function M.authorization(method, canonical_uri, host, region,
                         access_key, secret_key, amz_date, hmac)
    local date = string.sub(amz_date, 1, 8)
    local scope = date .. "/" .. region .. "/s3/aws4_request"
    local creq = M.canonical_request(method, canonical_uri, host, amz_date)
    local sts = "AWS4-HMAC-SHA256\n" .. amz_date .. "\n" .. scope .. "\n"
        .. M.hex_sha256(creq)
    local sig = M.signature(secret_key, date, region, sts, hmac)
    local auth = "AWS4-HMAC-SHA256 Credential=" .. access_key .. "/" .. scope
        .. ", SignedHeaders=host;x-amz-content-sha256;x-amz-date"
        .. ", Signature=" .. sig
    return auth, amz_date
end

return M
