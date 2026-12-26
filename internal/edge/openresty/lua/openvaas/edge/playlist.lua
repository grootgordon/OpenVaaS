-- HLS playlist rewriting for signed playback. Port of
-- internal/edge/playlist.go (rewriteURIs, rewriteTagURI) and
-- pkg/hlsutil/hlsutil.go (RewriteURIs and its tags). Pure: no nginx
-- API, testable with the resty command.

local path = require "openvaas.edge.path"

local M = {}

-- Tags carrying a URI attribute that the rewrite covers: the union of
-- hlsutil.RewriteURIs and the Go edge's extra second pass over
-- #EXT-X-MEDIA and #EXT-X-I-FRAME-STREAM-INF.
local URI_TAGS = {
    "#EXT-X-KEY:",                -- encryption key
    "#EXT-X-MAP:",                -- initialization segment
    "#EXT-X-MEDIA:",              -- alternative audio / subtitle renditions
    "#EXT-X-I-FRAME-STREAM-INF:", -- trick-play playlists
}

local function starts_with_tag(line, tags)
    for _, tag in ipairs(tags) do
        if path.starts_with(line, tag) then return true end
    end
    return false
end

local function trim(line)
    return ((line:gsub("^%s+", "")):gsub("%s+$", ""))
end

-- rewriteTagURI rewrites the URI="..." attribute of a tag line,
-- leaving absolute URIs untouched.
local function rewrite_tag_uri(line, rewrite)
    local start = line:find('URI="', 1, true)
    if not start then return line end
    start = start + 5
    local finish = line:find('"', start, true)
    if not finish then return line end
    local uri = line:sub(start, finish - 1)
    if uri ~= "" and path.has_scheme(uri) then return line end
    return line:sub(1, start - 1) .. rewrite(uri) .. line:sub(finish)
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
        -- Fast path: no query and no fragment, so the parameters are
        -- simply appended.
        if uri:find("?", 1, true) == nil and uri:find("#", 1, true) == nil then
            return uri .. "?" .. extra
        end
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
    -- One pass over the lines. The Go original walked the body twice
    -- (segments and the tag URI attributes, then #EXT-X-MEDIA and
    -- #EXT-X-I-FRAME-STREAM-INF again); the rewrite is idempotent, so a
    -- single pass that handles segments and all four tag types together
    -- produces the same bytes. The differential test pins this on a
    -- corpus with repeated tags, stale auth parameters inside URI
    -- attributes and mixed line endings.
    local crlf = body:find("\r\n", 1, true) ~= nil
    local text = body
    if crlf then text = (body:gsub("\r\n", "\n")) end
    local lines = {}
    local pos = 1
    while true do
        local nl = text:find("\n", pos, true)
        if nl == nil then
            lines[#lines + 1] = text:sub(pos)
            break
        end
        lines[#lines + 1] = text:sub(pos, nl - 1)
        pos = nl + 1
    end
    for i = 1, #lines do
        local raw = lines[i]
        local first = raw:byte(1)
        if first == 35 then
            -- '#': a tag or comment line. Only the four URI tags are
            -- rewritten, on the raw line so leading whitespace and
            -- trailing attributes survive; every other tag line and
            -- comment is kept verbatim.
            local line = trim(raw)
            if line:find("#EXT-X-", 1, true) == 1 then
                for _, tag in ipairs(URI_TAGS) do
                    if line:sub(1, #tag) == tag then
                        lines[i] = rewrite_tag_uri(raw, rewrite)
                        break
                    end
                end
            end
        elseif first ~= nil and first ~= 32 and not (first >= 9 and first <= 13) then
            -- First byte is neither whitespace nor '#': the trimmed
            -- line cannot be empty and cannot start with '#', so it is
            -- a URI line and is rewritten from the trimmed text.
            lines[i] = rewrite(trim(raw))
        else
            -- An empty or whitespace-padded line: a blank line is kept
            -- verbatim, anything else falls back to the general shape.
            local line = trim(raw)
            if line ~= "" then
                if line:byte(1) == 35 then
                    if line:find("#EXT-X-", 1, true) == 1
                        and starts_with_tag(line, URI_TAGS) then
                        lines[i] = rewrite_tag_uri(raw, rewrite)
                    end
                else
                    lines[i] = rewrite(line)
                end
            end
        end
    end
    -- Joining with "\r\n" directly is the same as the join plus the
    -- "\n" -> "\r\n" pass of the old implementation: line contents
    -- never contain a "\n".
    return table.concat(lines, crlf and "\r\n" or "\n")
end

return M
