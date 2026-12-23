-- Walk stable member serials in bounded batches. The import time starts
-- the voting and discussion windows. The original drawing date is unknown.
local p,call = ARGV[1],redis.call
local key = p..'parade:stories:v1'
local cursor = call('GET',key) or '0'
if cursor == 'done' then return cursor end
local members = call('ZRANGEBYSCORE',p..'members','('..cursor,'+inf','WITHSCORES','LIMIT',0,32)
local now = tonumber(call('TIME')[1])
for i=1,#members,2 do
    local name = members[i]
    local user = p..'u:'..name
    local art,locked,post = unpack(call('HMGET',user,'avatar','avatar_locked','avatar_story'))
    if art and art ~= '' and not locked and not post then
        publishDrawing(p,name,now,art,'',true)
    end
end
local next = #members == 64 and members[#members] or 'done'
call('SET',key,next)
return next
