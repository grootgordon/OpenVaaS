-- Unit tests for openvaas.edge.s3 (AWS Signature Version 4). The
-- expected Authorization values were computed by an independent Go
-- implementation of the AWS SigV4 documentation (see the task report);
-- that implementation reproduces the published get-vanilla signature of
-- the aws-sig-v4-test-suite
-- (5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31)
-- before producing these vectors.
package.path = "../lua/?.lua;./?.lua;" .. package.path

local s3 = require "openvaas.edge.s3"
local path = require "openvaas.edge.path"
local t = require "helper"
local pure = require "sha256"

-- The HMAC primitive is injected so the signer module itself stays
-- free of the nginx API. This test uses the pure Lua implementation
-- (RFC 2104) because the plain resty CLI of this machine has no
-- ngx.hmac_sha256; the runtime path passes ngx.hmac_sha256, which the
-- real MinIO run proves interoperable.
local function hmac(key, msg) return pure.hmac_sha256(key, msg) end

t.run("pure sha256 sanity (RFC 6234)", function()
    t.eq(pure.tohex(pure.sha256("")), "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", "empty")
    t.eq(pure.tohex(pure.sha256("abc")), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", "abc")
    t.eq(pure.tohex(pure.sha256("abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq")),
        "248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1",
        "56 byte message (value from Go crypto/sha256)")
    t.eq(pure.tohex(pure.hmac_sha256("key", "The quick brown fox jumps over the lazy dog")),
        "f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8", "RFC 2104 style vector")
end)

t.run("amz_datetime", function()
    local d, date = s3.amz_datetime(1440938160) -- 2015-08-30T12:36:00Z
    t.eq(d, "20150830T123600Z", "iso8601 basic format")
    t.eq(date, "20150830", "date part")
    local d2, date2 = s3.amz_datetime(0)
    t.eq(d2, "19700101T000000Z", "epoch")
    t.eq(date2, "19700101", "epoch date")
end)

t.run("canonical_request", function()
    local got = s3.canonical_request("GET", "/ovod-1001/a.ts", "127.0.0.1:9000", "20150830T123600Z")
    t.eq(got, "GET\n/ovod-1001/a.ts\n\n" ..
        "host:127.0.0.1:9000\n" ..
        "x-amz-content-sha256:UNSIGNED-PAYLOAD\n" ..
        "x-amz-date:20150830T123600Z\n" ..
        "\n" ..
        "host;x-amz-content-sha256;x-amz-date\n" ..
        "UNSIGNED-PAYLOAD", "exact canonical request shape")
end)

t.run("authorization vectors", function()
    local want_1 = "AWS4-HMAC-SHA256 Credential=test-ak/20150830/us-east-1/s3/aws4_request, " ..
        "SignedHeaders=host;x-amz-content-sha256;x-amz-date, " ..
        "Signature=99408097bd8f7b97fec98e00a285785a5883c022c8091002f3bd1480cf2b76cd"

    -- Vector 1: plain key (computed by the Go reference program).
    local auth = s3.authorization("GET", "/ovod-1001/a.ts", "127.0.0.1:9000", "us-east-1",
        "test-ak", "test-sk", "20150830T123600Z", hmac)
    t.eq(auth, want_1, "plain key vector")

    -- Vector 2: escaped key with spaces and non-ASCII bytes.
    auth = s3.authorization("GET", "/ovod-1001/dir%20with%20space/a%20b%20%E4%B8%AD.ts",
        "127.0.0.1:9000", "us-east-1", "test-ak", "test-sk", "20150830T123600Z", hmac)
    t.eq(auth, "AWS4-HMAC-SHA256 Credential=test-ak/20150830/us-east-1/s3/aws4_request, " ..
        "SignedHeaders=host;x-amz-content-sha256;x-amz-date, " ..
        "Signature=48e7c777b1d5860a6216b5b336614745dea0417938f9670bcd28296bbeb8b344",
        "escaped key vector")

    -- A different date changes the credential scope and the signature
    -- (the signing key is date scoped).
    local other = s3.authorization("GET", "/ovod-1001/a.ts", "127.0.0.1:9000", "us-east-1",
        "test-ak", "test-sk", "20150831T123600Z", hmac)
    t.eq(other:sub(1, 57), "AWS4-HMAC-SHA256 Credential=test-ak/20150831/us-east-1/s3",
        "scope carries the new date")
    t.eq(other ~= want_1, true, "a new date yields a new signature")
end)

t.run("key escaping for the canonical uri", function()
    t.eq(path.escape_segments("dir with space/a b\xE4\xB8\xAD.ts"),
        "dir%20with%20space/a%20b%E4%B8%AD.ts", "aws uri encoding")
    t.eq(path.escape_segments("ovod/v1/x.mp4"), "ovod/v1/x.mp4", "unreserved kept")
    t.eq(path.escape_segments("v/../x.ts"), "v/%2E%2E/x.ts", "dotdot never survives on the wire")
end)

t.run("built in hmac equals the pure hmac", function()
    -- The runtime signer uses the built in M.hmac_sha256 (this
    -- OpenResty build has no ngx.hmac_sha256); it must agree with the
    -- independent pure Lua implementation of the test helper.
    for _, c in ipairs({
        { "key", "The quick brown fox jumps over the lazy dog" },
        { "test-sk", "AWS420150830" },
        { string.rep("k", 100), "long key block" },
        { "p", "" },
    }) do
        t.eq(pure.tohex(s3.hmac_sha256(c[1], c[2])),
            pure.tohex(pure.hmac_sha256(c[1], c[2])), "hmac agreement")
    end
end)

t.finish("s3_test.lua")
