-- Existing accounts predate the username suggest index. Walk the member
-- sequence in bounded batches; new registrations update the index directly.
local call, p = redis.call, ARGV[1]
local progress = p..'usernames:upgrade'
local last = call('GET', progress) or '0'
if last == 'done' then return last end
local rows = call('ZRANGEBYSCORE', p..'members', '('..last, '+inf', 'WITHSCORES', 'LIMIT', 0, 128)
for i=1,#rows,2 do
    local name = rows[i]
    if call('HGET', p..'u:'..name, 'created') then
        call('ZADD', p..'usernames', 0, name)
    end
    last = rows[i+1]
end
local next = #rows == 256 and last or 'done'
call('SET', progress, next)
return next
