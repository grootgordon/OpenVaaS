-- HLS playlist rewriting for signed playback. Port of
-- internal/edge/playlist.go (rewriteURIs, rewriteTagURI) and
-- pkg/hlsutil/hlsutil.go (RewriteURIs and its tags). Pure: no nginx
-- API, testable with the resty command.

local path = require "oracle.path"

local M = {}

-- Tags carrying a URI attribute that hlsutil.RewriteURIs covers.
local URI_TAGS = {
    "#EXT-X-KEY:",                -- encryption key
    "#EXT-X-MAP:",                -- initialization segment
    "#EXT-X-MEDIA:",              -- alternative audio / subtitle renditions
    "#EXT-X-I-FRAME-STREAM-INF:", -- trick-play playlists
}

-- The extra tags rewritten by a second pass in the Go edge (the rewrite
-- is idempotent, so it does not matter which pass sees a line first).
local EXTRA_URI_TAGS = {
    "#EXT-X-MEDIA:",
    "#EXT-X-I-FRAME-STREAM-INF:",
}

local function starts_with_tag(line, tags)
    for _, tag in ipairs(tags) do
        if path.starts_with(line, tag) then return true end
    end
    return false
end

-- hlsutil.isAbsolute: the first pass leaves these alone outright.
local function is_absolute(uri)
    return path.starts_with(uri, "http://")
        or path.starts_with(uri, "https://")
        or path.starts_with(uri, "//")
end

local function trim(line)
    return ((line:gsub("^%s+", "")):gsub("%s+$", ""))
end

-- rewriteTagURI rewrites the URI="..." attribute of a tag line,
-- leaving absolute URIs untouched (first pass predicate).
local function rewrite_tag_uri(line, rewrite)
    local start = line:find('URI="', 1, true)
    if not start then return line end
    start = start + 5
    local finish = line:find('"', start, true)
    if not finish then return line end
    local uri = line:sub(start, finish - 1)
    if is_absolute(uri) then return line end
    return line:sub(1, start - 1) .. rewrite(uri) .. line:sub(finish)
end

-- hlsutil.RewriteURIs: segment and variant URIs plus the URI attribute
-- of the tags above. Tag lines, ordering, empty lines and CRLF line
-- endings are preserved.
local function rewrite_uris(body, rewrite)
    local crlf = body:find("\r\n", 1, true) ~= nil
    local text = (body:gsub("\r\n", "\n"))
    local lines = path.split(text, "\n")
    for i, raw in ipairs(lines) do
        local line = trim(raw)
        if line == "" then
            -- keep
        elseif starts_with_tag(line, URI_TAGS) then
            lines[i] = rewrite_tag_uri(raw, rewrite)
        elseif path.starts_with(line, "#") then
            -- keep
        else
            lines[i] = rewrite(line)
        end
    end
    local out = table.concat(lines, "\n")
    if crlf then
        out = (out:gsub("\n", "\r\n"))
    end
    return out
end

-- Go rewriteURIs: the extra tag second pass over #EXT-X-MEDIA and
-- #EXT-X-I-FRAME-STREAM-INF (predicate hasScheme here). Returns the
-- input unchanged when nothing matched.
local function rewrite_extra_tags(body, rewrite)
    local crlf = body:find("\r\n", 1, true) ~= nil
    local text = (body:gsub("\r\n", "\n"))
    local lines = path.split(text, "\n")
    local changed = false
    for i, line in ipairs(lines) do
        if starts_with_tag(trim(line), EXTRA_URI_TAGS) then
            local rewritten = rewrite_tag_uri(line, rewrite)
            if rewritten ~= line then
                lines[i] = rewritten
                changed = true
            end
        end
    end
    if not changed then return body end
    local joined = table.concat(lines, "\n")
    if crlf then
        joined = (joined:gsub("\n", "\r\n"))
    end
    return joined
end

-- rewrite appends auth_key and the percent-encoded auth_path to every
-- relative URI: segments, variants and the URI attribute of the tags.
-- Existing query strings are kept, stale auth parameters are replaced,
-- a fragment is preserved and absolute URIs are left alone. The cache
-- holds the origin bytes, so every answer is rewritten on its own.
function M.rewrite(body, auth_key, auth_path)
    -- Go url.Values{"auth_key": .., "auth_path": ..}.Encode(): keys
    -- sorted, values QueryEscaped ("/" becomes %2F).
    local extra = "auth_key=" .. path.query_escape(tostring(auth_key or ""))
        .. "&auth_path=" .. path.query_escape(tostring(auth_path or ""))
    local rewrite = function(uri)
        if uri == "" or path.has_scheme(uri) then return uri end
        local rest, fragment = path.cut(uri, "#")
        local base, raw_query = path.cut(rest, "?")
        local kept = {}
        for _, part in ipairs(path.split(raw_query, "&")) do
            if part ~= ""
                and not path.starts_with(part, "auth_key=")
                and not path.starts_with(part, "auth_path=") then
                kept[#kept + 1] = part
            end
        end
        kept[#kept + 1] = extra
        local out = base .. "?" .. table.concat(kept, "&")
        if fragment ~= "" then
            out = out .. "#" .. fragment
        end
        return out
    end
    return rewrite_extra_tags(rewrite_uris(body, rewrite), rewrite)
end

return M
