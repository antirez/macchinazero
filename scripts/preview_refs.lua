-- Posts reference pages. Pages reference their candidate favicons. Release
-- a cached value only when its last reference is removed, including erasure.
local function retainPreview(p, ref)
    redis.call('HINCRBY',p..'preview-refs',ref,1)
end

local function releasePreview(p, ref)
    if not ref then return end
    local counts, key = p..'preview-refs', p..'preview:'..ref
    if redis.call('HINCRBY',counts,ref,-1) > 0 then return end
    redis.call('HDEL',counts,ref)
    local data = redis.call('GET',key)
    redis.call('DEL',key,p..'preview-lock:'..ref)
    if data and string.sub(ref,1,1) == 'p' then
        for _,icon in ipairs(cjson.decode(data).icons or {}) do
            releasePreview(p,icon.ref)
        end
    end
end

local function dropPreviews(p, item, removed)
    local saved = redis.call('HGET',item,'smart_links')
    if not saved then return end
    local links = cjson.decode(saved)
    if removed then
        for _,url in ipairs(cjson.decode(removed)) do
            if links[url] then releasePreview(p,links[url].ref) end
            links[url] = nil
        end
        if next(links) then
            redis.call('HSET',item,'smart_links',cjson.encode(links))
            return
        end
    else
        for _,link in pairs(links) do releasePreview(p,link.ref) end
    end
    redis.call('HDEL',item,'smart_links')
end
