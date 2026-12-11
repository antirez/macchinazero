-- Populate local review queues once at startup, before accepting reports.
-- Do not remove entries from the source while walking it by rank.
local p, call = ARGV[1], redis.call
local key = p..'check:upgrade:v1'
local start = call('GET',key) or '0'
if start == 'done' then return start end
local rows = call('ZRANGE',p..'check',start,tonumber(start)+127,'WITHSCORES')
for i=1,#rows,2 do
    local sub = call('HGET',p..'i:'..rows[i],'sub')
    if sub then call('ZADD',p..'check:'..sub,rows[i+1],rows[i]) end
end
local next = #rows == 256 and tostring(tonumber(start)+128) or 'done'
call('SET',key,next)
return next
