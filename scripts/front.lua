-- A story belongs to exactly one pair of ranked and chronological feeds.
local function feedKey(kind, sub)
    if not sub or sub == '' then return kind end
    return kind..':'..sub
end

-- Shared by the HTML reader and all scripts that change a ranking.
-- Move the pin to the front, keeping one lookahead row for pagination.
local function topPage(p, feed, start)
    local call, key = redis.call, p..feed
    local pin = call('HGET',p..'pins',feed)
    local rank = pin and call('ZRANK',key,pin)
    local first = start
    if rank and start > 0 and call('ZCARD',key) - 1 - rank >= start then
        first = start - 1
    end
    local ids = call('ZREVRANGE',key,first,start+frontSize)
    if rank then
        for i,member in ipairs(ids) do
            if member == pin then
                table.remove(ids,i)
                break
            end
        end
        if start == 0 then table.insert(ids,1,pin) end
    end
    return ids, rank and start == 0 and pin or 0
end

-- One rank change can bring in the changed story or promote a story at
-- the bottom edge. Only the initial backfill needs to check every slot.
-- The marker survives eviction from the bounded feed and is per ranking.
local function recordFront(p, feed, changed, now)
    local call, marker = redis.call, 'rss:'..feed
    local ids = topPage(p,feed,0)
    local added = false
    for i=math.min(frontSize,#ids),1,-1 do
        local id = ids[i]
        if not changed or id == changed or i == frontSize then
            local item = p..'i:'..id
            if not call('HGET',item,marker) then
                -- The initial page predates tracking. Keep its original dates.
                call('HSET',item,marker,now or call('HGET',item,'time'))
                call('ZADD',p..marker,call('INCR',p..'rss:seq'),id)
                added = true
            end
        end
    end
    if added then call('ZREMRANGEBYRANK',p..marker,0,-feedLimit-1) end
    return added
end

-- A deleted account can leave a discussion behind. Its story must still
-- disappear from rankings and syndication just like a removed story.
local function unlistStory(p, sub, id, now)
    local call, top = redis.call, feedKey('top',sub)
    if call('HGET',p..'pins',top) == id then call('HDEL',p..'pins',top) end
    call('ZREM',p..top,id)
    call('ZREM',p..'rss:'..top,id)
    call('ZREM',p..feedKey('new',sub),id)
    recordFront(p,top,id,now)
end
