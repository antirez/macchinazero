-- A story belongs to exactly one pair of ranked and chronological feeds.
local function feedKey(kind, sub)
    if not sub or sub == '' then return kind end
    return kind..':'..sub
end

-- Change the revision in the same script as the public content. RSS and
-- HTML share revisions. Keep the edit lock ('version') independent.
local function invalidateFeed(p, feed)
    redis.call('HINCRBY',p..'feed-revisions',feed,1)
end

local function invalidateThread(p, root)
    redis.call('HINCRBY',p..'i:'..root,'rev',1)
end

local function invalidateStories(p, sub)
    if sub == '' then invalidateFeed(p,'chat') end
    invalidateFeed(p,feedKey('top',sub))
    invalidateFeed(p,feedKey('new',sub))
end

-- A story's title also appears in Comments. A reply changes only the
-- discussion and Comments. Story counts can wait for the short expiry.
local function invalidateItem(p, sub, root, story)
    invalidateThread(p,root)
    invalidateFeed(p,feedKey('comments',sub))
    if story then invalidateStories(p,sub) end
end

-- Readers can visit either community between batches. A moved comment
-- acquires a different source link even within the same community.
local function invalidateMerge(p, id, sub, target, destination)
    invalidateItem(p,sub,id,true)
    if sub == destination then
        invalidateThread(p,target)
    else
        invalidateItem(p,destination,target,true)
    end
end

-- Order by weight / (age + padding)^3. Limit the advantage of youth
-- until a story has some support: each of the first eight net votes
-- removes three hours of padding, leaving five hours for popular stories.
local function storyRank(posted, score, now)
    local step, full = 3*3600, 8
    local span = math.max(0,now-posted) + 5*3600 + full*step
    local earned = math.min(full,math.max(0,score)) * step
    local weight = 1 + 4*math.abs(score)
    local factor = weight ^ (score < 0 and 1/3 or -1/3)
    -- Subtract the inverse cube root from a common time origin.
    -- Zero scores reduce to 'posted' and require no refresh writes.
    return posted + span - (span-earned)*factor
end

-- Refresh each active feed at most once every 30 seconds.
-- Revisit both leaders and recent submissions. Sweep one more batch
-- in publication order so older contenders also get another chance.
-- A score may change positions, but never its publication sequence.
local function refreshRanks(p, feed, now)
    local call, clock, interval = redis.call, p..'ranked:'..feed, 30
    if now < tonumber(call('GET',clock) or 0) + interval then return false end
    local key, latest = p..feed, p..'new'..string.sub(feed,4)
    local limit, seen, updates = 100, {}, {}
    local function consider(id)
        if seen[id] then return end
        seen[id] = true
        local item = p..'i:'..id
        local score = tonumber(call('HGET',item,'score') or 0)
        if score == 0 then return end
        local posted = tonumber(call('HGET',item,'time'))
        updates[#updates+1] = storyRank(posted,score,now)
        updates[#updates+1] = id
    end
    for _,id in ipairs(call('ZREVRANGE',key,0,limit-1)) do consider(id) end
    local recent = call('ZREVRANGE',latest,0,limit-1,'WITHSCORES')
    for i=1,#recent,2 do consider(recent[i]) end
    if #recent == 2*limit then
        local cursor = p..'sweep:'..feed
        local before = call('GET',cursor) or recent[#recent]
        local older = call('ZREVRANGEBYSCORE',latest,'('..before,'-inf','WITHSCORES','LIMIT',0,limit)
        for i=1,#older,2 do consider(older[i]) end
        if #older == 2*limit then
            call('SET',cursor,older[#older])
        else
            call('DEL',cursor)
        end
    end
    -- Never bring an unlisted story back into Top.
    if #updates > 0 then call('ZADD',key,'XX',unpack(updates)) end
    call('SET',clock,now,'EX',interval)
    return true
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
-- the bottom edge. A bulk refresh or backfill must check every slot.
-- The marker survives eviction from the bounded feed and is per ranking.
local function recordFront(p, feed, changed, now)
    if now then
        if refreshRanks(p,feed,now) then
            changed = nil
        elseif not changed then
            return false -- A read inside the refresh interval.
        end
    end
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
                if now and feed == 'top' then
                    -- Only IDs on the site database. Startup seeding has no now.
                    local key = p..'chat:news'
                    local old = call('ZRANGEBYSCORE',key,'-inf',now-3600,'LIMIT',0,32)
                    if #old > 0 then call('ZREM',key,unpack(old)) end
                    call('ZADD',key,now,id)
                    call('EXPIRE',key,3600)
                    invalidateFeed(p,'chat')
                end
                added = true
            end
        end
    end
    if added then call('ZREMRANGEBYRANK',p..marker,0,-feedLimit-1) end
    return added
end

-- New determines both eligibility and total posts. Removing the latest
-- story can move the activity date backwards or leave no stories at all.
local function updateDirectory(p,sub,cutoff)
    if not sub or sub == '' then return end
    local call, key = redis.call, p..'new:'..sub
    local latest = call('ZREVRANGE',key,0,0)[1]
    local posted = latest and tonumber(call('HGET',p..'i:'..latest,'time'))
    if posted and posted > cutoff then
        call('ZADD',p..'directory',posted,sub)
        -- Negative counts sort larger communities first, then names alphabetically.
        call('ZADD',p..'directory:posts',-call('ZCARD',key),sub)
    else
        call('ZREM',p..'directory',sub)
        call('ZREM',p..'directory:posts',sub)
    end
end

-- The submitted URL is immutable, even when the title changes.
local function indexDomain(p, id, seq, host)
    if host == '' then return end
    local key = p..'domain:'..host
    redis.call('HSET',p..'i:'..id,'domain',host)
    redis.call('ZADD',key,seq,id)
    redis.call('ZREMRANGEBYRANK',key,0,-501)
end

-- A deleted account can leave a discussion behind. Its story must still
-- disappear from rankings, search and syndication just like a removed story.
local function unlistStory(p, sub, id, now)
    local call, top = redis.call, feedKey('top',sub)
    local host = call('HGET',p..'i:'..id,'domain')
    if host then
        call('ZREM',p..'domain:'..host,id)
        call('HDEL',p..'i:'..id,'domain')
    end
    if call('HGET',p..'pins',top) == id then call('HDEL',p..'pins',top) end
    call('ZREM',p..top,id)
    call('ZREM',p..'rss:'..top,id)
    call('ZREM',p..feedKey('new',sub),id)
    invalidateFeed(p,'sitemap')
    updateDirectory(p,sub,now-directoryLifetime)
    recordFront(p,top,id,now)
end
