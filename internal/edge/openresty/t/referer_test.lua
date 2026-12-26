-- Unit tests for openvaas.edge.referer. Expected values ported from
-- internal/edge/auth_test.go (TestRefererRules) and edge_test.go
-- (the refererHost cases of TestURLHelpers).
package.path = "../lua/?.lua;./?.lua;" .. package.path

local referer = require "openvaas.edge.referer"
local t = require "helper"

t.run("referer_host", function()
    t.eq(referer.referer_host("http://WWW.Example.com:8080/p"), "www.example.com", "lower, no port")
    t.eq(referer.referer_host(""), "", "empty")
    t.eq(referer.referer_host("garbage"), "", "no scheme")
    t.eq(referer.referer_host("not a url"), "", "no scheme, spaces")
    t.eq(referer.referer_host("https://WWW.Example.COM:8443/page"), "www.example.com", "https and case")
    t.eq(referer.referer_host("//cdn.other/abs2.ts"), "cdn.other", "protocol relative")
    t.eq(referer.referer_host("http://user:pw@Host.example.com/x"), "host.example.com", "userinfo dropped")
    t.eq(referer.referer_host("http://host:abc/"), "", "invalid port fails the parse")
    t.eq(referer.referer_host("http://host:/"), "host", "empty port is fine")
    t.eq(referer.referer_host("http://host"), "host", "no path")
    t.eq(referer.referer_host("http://host?x=1"), "host", "query without path")
    t.eq(referer.referer_host("http://[::1]:8443/p"), "::1", "ipv6 brackets dropped like Go")
end)

t.run("compile_patterns", function()
    local pats = referer.compile_patterns({ "*.example.com", "  ", "exact.Test" })
    t.eq(#pats, 2, "empty patterns dropped")
    t.eq(pats[1], "^.*%.example%.com$", "wildcard and quoted dot")
    t.eq(pats[2], "^exact%.test$", "lower cased and anchored")
    t.eq(#referer.compile_patterns(nil), 0, "nil list")
    t.eq(#referer.compile_patterns({}), 0, "empty list")
    local star = referer.compile_patterns({ "cdn.*.com" })[1]
    t.eq(star, "^cdn%..*%.com$", "wildcard in the middle")
end)

t.run("referer_allowed port of TestRefererRules", function()
    local white = {
        white = referer.compile_patterns({ "*.example.com" }),
        black = referer.compile_patterns({ "bad.example.com" }),
        allow_empty = true,
    }
    local strict = {
        white = referer.compile_patterns({ "*.example.com", "exact.test" }),
        black = {},
        allow_empty = false,
    }
    local black = {
        white = {},
        black = referer.compile_patterns({ "*.evil.com", "spam.test" }),
    }
    local none = { white = {}, black = {} }
    local cases = {
        { white, "", true },
        { white, "http://www.example.com/page", true },
        { white, "https://WWW.Example.COM:8443/page", true },
        { white, "http://example.com/", false },
        { white, "http://evil.com/", false },
        { white, "http://bad.example.com/", false },
        { white, "not a url", true },
        { strict, "", false },
        { strict, "http://www.example.com/", true },
        { strict, "http://exact.test/", true },
        { strict, "http://other.test/", false },
        { black, "", true },
        { black, "http://a.evil.com/", false },
        { black, "http://evil.com/", true },
        { black, "http://spam.test:81/", false },
        { black, "http://good.test/", true },
        { none, "http://anything.test/", true },
        { none, "", true },
    }
    for i, c in ipairs(cases) do
        t.eq(referer.referer_allowed(c[1], c[2]), c[3], "case " .. i)
    end
end)

t.run("anchoring and wildcards", function()
    local mid = {
        white = referer.compile_patterns({ "cdn.*.com" }),
        black = {},
    }
    t.eq(referer.referer_allowed(mid, "http://cdn.Foo.Com/a"), true, "wildcard in the middle")
    t.eq(referer.referer_allowed(mid, "http://xcdn.foo.com/"), false, "anchored at the start")
    t.eq(referer.referer_allowed(mid, "http://cdn.foo.org/"), false, "anchored at the end")
    local suffix = {
        white = referer.compile_patterns({ "*example.com" }),
        black = {},
    }
    t.eq(referer.referer_allowed(suffix, "http://good-example.com/"), true, "leading wildcard")
    t.eq(referer.referer_allowed(suffix, "http://xexample.org/"), false, "suffix anchored")
    -- magic characters in a pattern are literal
    local dots = {
        white = referer.compile_patterns({ "a.b+c.com" }),
        black = {},
    }
    t.eq(referer.referer_allowed(dots, "http://a.b+c.com/"), true, "plus is literal")
    t.eq(referer.referer_allowed(dots, "http://axb+cccom/"), false, "dot does not match any character")
end)

t.finish("referer_test.lua")
