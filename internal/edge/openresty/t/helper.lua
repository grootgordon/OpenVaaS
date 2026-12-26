-- Tiny harness for the pure Lua edge module tests: t.eq counts
-- assertions, t.run runs one named case, t.finish prints one summary
-- line per file and exits non-zero on any failure.

local M = {
    total = 0,
    failed = 0,
    errors = {},
}

local function show(v)
    if type(v) == "string" then return string.format("%q", v) end
    if type(v) == "table" then return string.format("table(%d)", #v) end
    return tostring(v)
end

-- eq asserts deep equality for plain values (numbers, strings,
-- booleans, nil); label names the case in the failure line.
function M.eq(got, want, label)
    M.total = M.total + 1
    if got ~= want then
        M.failed = M.failed + 1
        M.errors[#M.errors + 1] = string.format(
            "%s: got %s, want %s", label or "(unnamed)", show(got), show(want))
    end
end

-- run executes one named case; a panic counts as a failure.
function M.run(name, fn)
    local before_total, before_failed = M.total, M.failed
    local ok, err = pcall(fn)
    if not ok then
        M.failed = M.failed + 1
        M.errors[#M.errors + 1] = name .. ": panicked: " .. tostring(err)
    end
    return M.total - before_total, M.failed - before_failed
end

-- finish prints one line per file with the assertion count.
function M.finish(name)
    if M.failed > 0 then
        for _, msg in ipairs(M.errors) do
            io.write("  FAIL " .. msg .. "\n")
        end
    end
    io.write(string.format("%s: %d assertions, %d failures\n", name, M.total, M.failed))
    io.stdout:flush()
    if M.failed > 0 then
        os.exit(1)
    end
end

return M
