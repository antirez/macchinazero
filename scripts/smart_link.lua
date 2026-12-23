-- Register only the bare URLs of a committed, still-visible version. The
-- caller may have obtained them from a different Redis shard during backfill.
local p, id, version, data, limit = ARGV[1], ARGV[2], ARGV[3], ARGV[4], tonumber(ARGV[5])
local key = p..'i:'..id
local function field(name) return redis.call('HGET',key,name) end
if not visible(p,key) then return 'skip' end
if (field('version') or '0') ~= version then return 'stale' end
local links = cjson.decode(field('smart_links') or '{}')
local count, changed = 0, false
for _ in pairs(links) do count = count + 1 end
for url,link in pairs(cjson.decode(data)) do
    local old = links[url]
    if (not old and count < limit) or (old and old.title and not old.ref) then
        if not old then count = count + 1 end
        if link.ref then
            retainPreview(p,link.ref)
            -- Preserve the old per-post title until the first revalidation.
            if old then redis.call('SET',p..'preview:'..link.ref,cjson.encode({value=old.title}),'NX') end
        end
        links[url] = link
        changed = true
    end
end
if not changed then return 'skip' end
redis.call('HSET',key,'smart_links',cjson.encode(links))
local root = field('root')
invalidateItem(p,field('sub'),root,root == id)
return 'saved'
