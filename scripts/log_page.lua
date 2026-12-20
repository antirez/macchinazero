-- Resolve names at read time. Account deletion removes the member from
-- this index immediately, even before background cleanup starts.
local p,sub,start,count = ARGV[1],ARGV[2],tonumber(ARGV[3]),tonumber(ARGV[4])
local call = redis.call
local function member(serial)
    return call('ZRANGEBYSCORE',p..'members',serial,serial,'LIMIT',0,1)[1] or ''
end
local rows = call('ZREVRANGE',p..'modlog:'..sub,start,start+count)
for i,row in ipairs(rows) do
    local at,actor,action,id,other = string.match(row,'^%d+:(%d+):(%d+):(%a+):([^:]+):(%d+)$')
    local target = ''
    if action == 'timezone' then target,id = id,'0' end
    if action == 'appoint' or action == 'dismiss' then target = member(id) end
    rows[i] = {at,member(actor),action,id,other,target}
end
return rows
