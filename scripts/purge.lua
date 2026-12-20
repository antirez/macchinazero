-- Once a story is removed its thread is frozen. Clear outstanding alerts
-- in bounded batches, preserving the existing thread positions for audit.
local p, id = ARGV[1], ARGV[2]
local call = redis.call
local story = p..'i:'..id
if not call('ZSCORE',p..'purge',id) then return 'done' end
local offset = tonumber(call('HGET',story,'purged') or 0)
local batch = call('ZRANGE',p..'thread:'..id,offset,offset+127)
local sub = call('HGET',story,'sub')
for _,cid in ipairs(batch) do
    local parent = call('HGET',p..'i:'..cid,'parent')
    if call('ZREM',p..'check',cid) == 1 then
        call('ZREM',p..'check:'..sub,cid)
        call('ZREM',p..'screen',cid)
    end
    -- A removed discussion hides its surviving replies. Comments already
    -- hidden or deleted were subtracted when they left the Comments feed.
    if call('ZSCORE',p..feedKey('comments',sub),cid) then
        local author = call('HGET',p..'i:'..cid,'author')
        if author and call('HGET',p..'u:'..author,'created') then
            call('ZREM',p..'by-comments:'..author,cid)
            call('HINCRBY',p..'u:'..author,'accepted',-1)
        end
    end
    removeReply(p,sub,parent,cid)
    dropMentions(p,cid,false)
end
-- The story is already hidden, but removing its rows can bring older
-- comments back onto the first page.
if #batch > 0 then invalidateFeed(p,feedKey('comments',sub)) end
if #batch == 128 then
    call('HSET',story,'purged',offset+#batch)
    return 'more'
end
call('HDEL',story,'purged')
call('ZREM',p..'purge',id)
return 'done'
