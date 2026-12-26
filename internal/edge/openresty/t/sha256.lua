-- Test-only pure Lua SHA-256 and HMAC-SHA256 (RFC 6234 / RFC 2104),
-- so the SigV4 vectors can be checked without the nginx runtime: the
-- plain resty CLI of this machine exposes neither ngx.hmac_sha256 nor
-- resty.hmac. 32-bit arithmetic is emulated with doubles (Lua 5.1 has
-- no bitwise operators). Verified against RFC 6234 vectors in
-- s3_test.lua before it is trusted for the SigV4 chain.
local M = {}

local K = {
    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
    0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
    0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
    0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
    0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
    0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
    0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
}

-- bit helpers: band, bor, bxor over non-negative integers < 2^32.
local function band(x, y)
    local z, p = 0, 1
    for _ = 0, 31 do
        if x % (p + p) >= p and y % (p + p) >= p then z = z + p end
        p = p + p
    end
    return z
end

local function bxor(x, y)
    local z, p = 0, 1
    for _ = 0, 31 do
        local a = x % (p + p) >= p
        local b = y % (p + p) >= p
        if a ~= b then z = z + p end
        p = p + p
    end
    return z
end

local function bnot32(x) return 0xffffffff - x end

local function ror(x, n)
    return band(math.floor(x / 2 ^ n) + (x % 2 ^ n) * 2 ^ (32 - n), 0xffffffff)
end

local function shr(x, n) return math.floor(x / 2 ^ n) end

local function tobytes(s)
    local w = {}
    for i = 1, #s do w[i] = s:byte(i) end
    return w
end

local function word(bytes, i)
    return bytes[i] * 2 ^ 24 + bytes[i + 1] * 2 ^ 16 + bytes[i + 2] * 2 ^ 8 + bytes[i + 3]
end

-- digest_bytes takes a byte table and returns the 32 raw digest bytes.
function M.digest_bytes(bytes)
    local n = #bytes
    local msg = {}
    for i = 1, n do msg[i] = bytes[i] end
    msg[n + 1] = 0x80
    local pad = (56 - (n + 1) % 64) % 64
    for i = 1, pad do msg[n + 1 + i] = 0 end
    local bits = n * 8
    local base = n + 1 + pad
    for shift = 56, 0, -8 do
        msg[base + (56 - shift) / 8 + 1] = math.floor(bits / 2 ^ shift) % 256
    end
    local total = base + 8

    local h = { 0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a,
        0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19 }
    local w = {}
    local block = 1
    while block <= total do
        for i = 0, 15 do
            w[i] = word(msg, block + i * 4)
        end
        for i = 16, 63 do
            local s0 = bxor(bxor(ror(w[i - 15], 7), ror(w[i - 15], 18)), shr(w[i - 15], 3))
            local s1 = bxor(bxor(ror(w[i - 2], 17), ror(w[i - 2], 19)), shr(w[i - 2], 10))
            w[i] = band(w[i - 16] + s0 + w[i - 7] + s1, 0xffffffff)
        end
        local a, b, c, d = h[1], h[2], h[3], h[4]
        local e, f, g, hh = h[5], h[6], h[7], h[8]
        for i = 0, 63 do
            local S1 = bxor(bxor(ror(e, 6), ror(e, 11)), ror(e, 25))
            local ch = bxor(band(e, f), band(bnot32(e), g))
            local t1 = band(hh + S1 + ch + K[i + 1] + w[i], 0xffffffff)
            local S0 = bxor(bxor(ror(a, 2), ror(a, 13)), ror(a, 22))
            local maj = bxor(bxor(band(a, b), band(a, c)), band(b, c))
            local t2 = band(S0 + maj, 0xffffffff)
            hh, g, f, e = g, f, e, band(d + t1, 0xffffffff)
            d, c, b, a = c, b, a, band(t1 + t2, 0xffffffff)
        end
        h[1] = band(h[1] + a, 0xffffffff)
        h[2] = band(h[2] + b, 0xffffffff)
        h[3] = band(h[3] + c, 0xffffffff)
        h[4] = band(h[4] + d, 0xffffffff)
        h[5] = band(h[5] + e, 0xffffffff)
        h[6] = band(h[6] + f, 0xffffffff)
        h[7] = band(h[7] + g, 0xffffffff)
        h[8] = band(h[8] + hh, 0xffffffff)
        block = block + 64
    end
    local out = {}
    for _, v in ipairs(h) do
        for shift = 24, 0, -8 do
            out[#out + 1] = string.char(math.floor(v / 2 ^ shift) % 256)
        end
    end
    return table.concat(out)
end

function M.sha256(s) return M.digest_bytes(tobytes(s)) end

function M.tohex(raw)
    return (raw:gsub(".", function(c) return string.format("%02x", c:byte()) end))
end

-- hmac_sha256(key, msg) returns the raw 32 byte tag.
function M.hmac_sha256(key, msg)
    if #key > 64 then key = M.sha256(key) end
    local k = tobytes(key)
    while #k < 64 do k[#k + 1] = 0 end
    local ipad, opad = {}, {}
    for i = 1, 64 do
        ipad[i] = bxor(k[i], 0x36)
        opad[i] = bxor(k[i], 0x5c)
    end
    local inner = {}
    for i = 1, 64 do inner[i] = ipad[i] end
    local mb = tobytes(msg)
    for i = 1, #mb do inner[64 + i] = mb[i] end
    local ih = tobytes(M.digest_bytes(inner))
    local outer = {}
    for i = 1, 64 do outer[i] = opad[i] end
    for i = 1, 32 do outer[64 + i] = ih[i] end
    return M.digest_bytes(outer)
end

return M
