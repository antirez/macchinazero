local p, feed, start = ARGV[1], ARGV[2], tonumber(ARGV[3])
if feed == 'seed' then
    if redis.call('GET',p..'rss:seeded') then return 'done' end
    if start == 0 then recordFront(p,'top') end
    local subs = redis.call('ZRANGE',p..'subs',start,start+31)
    for _,sub in ipairs(subs) do recordFront(p,'top:'..sub) end
    if #subs == 32 then return 'more' end
    redis.call('SET',p..'rss:seeded',1)
    return 'done'
end
-- Refresh before slicing the page, so stories can cross its boundaries.
if recordFront(p,feed,nil,tonumber(ARGV[4])) then invalidateFeed(p,feed) end
if ARGV[3] == 'refresh' then return 'ok' end
local ids, pin = topPage(p,feed,start)
-- Ranked stories are not ordered by publication. Snapshot the boundary
-- in this read so a returning app can count only subsequent stories.
table.insert(ids,1,redis.call('GET',p..'published') or '0')
table.insert(ids,1,pin)
return ids
