-- Count earlier awards on rollout day once. Never replay a payment. If
-- an interrupted upgrade resumes on another site day, begin that day anew.
local call, p, day, now = redis.call, ARGV[1], siteDay, tonumber(ARGV[2])
local progress = p..'upgrade:earnings'
local cursor = call('GET',progress) or ''
if cursor == 'done' then return cursor end
local last = string.match(cursor,'^'..day..':(%d+)$') or '0'
local members = call('ZRANGEBYSCORE',p..'members','('..last,'+inf','WITHSCORES','LIMIT',0,8)
for i=1,#members,2 do
    local name, total = members[i], 0
    local rows = call('LRANGE',p..'transactions:'..name,0,-1)
    for _,row in ipairs(rows) do
        local stamp,amount,reason = string.match(row,'^%d+:(%d+):(%d+):%d+:([a-z]+):')
        if (reason == 'mined' or reason == 'reward')
            and tonumber(stamp) >= dayStart and tonumber(stamp) <= now then
            total = total + tonumber(amount)
        end
    end
    if total > 0 then call('HSET',p..'u:'..name,'earned_day',day,'earned',total) end
end
cursor = #members == 16 and day..':'..members[#members] or 'done'
call('SET',progress,cursor)
return cursor
