-- Read only existing indexes. No cursor per device, no stored counters.
local p, feed, after, viewer = ARGV[1], ARGV[2], '('..ARGV[3], ARGV[4]
local count, limited = 0, false
local function check(name)
    -- Allow for tombstones without scanning an unbounded thread. If the
    -- window is exhausted, only report a lower bound on visible updates.
    local ids = redis.call('ZREVRANGEBYSCORE',p..name,'+inf',after,'LIMIT',0,129)
    if #ids > 128 then limited = true end
    for i = 1,math.min(128,#ids) do
        if visible(p,p..'i:'..ids[i]) then count = count+1 end
        if count > 50 then return end
    end
end
if feed == 'following' then
    for _,sub in ipairs(redis.call('SMEMBERS',p..'following:'..viewer)) do
        check('new:'..sub)
        if count > 50 then break end
    end
else
    check(feed)
end
if count > 50 then return '50+' end
if limited and count > 0 then return tostring(count)..'+' end
return tostring(count)
