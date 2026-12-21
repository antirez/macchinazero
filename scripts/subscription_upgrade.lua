-- Enable future alerts without turning existing history into unread mail.
local p,call = ARGV[1],redis.call
local key = p..'subscription-upgrade'
local last = call('GET',key) or '0'
if last == 'done' then return last end
local members = call('ZRANGEBYSCORE',p..'members','('..last,'+inf','WITHSCORES','LIMIT',0,16)
for i=1,#members,2 do
    local name = members[i]
    for _,root in ipairs(call('ZRANGE',p..'subscriptions:'..name,0,-1)) do
        call('ZADD',p..'watchers:'..root,0,name)
    end
end
local next = #members == 32 and members[#members] or 'done'
call('SET',key,next)
return next
