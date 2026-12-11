-- New used to include every community. Its unique publication sequences
-- let us remove old duplicates in bounded batches, even across a restart.
local call, p = redis.call, ARGV[1]
local progress = p..'home:upgrade'
local before = call('GET',progress) or '+inf'
if before == 'done' then return 'done' end
local batch = call('ZREVRANGEBYSCORE',p..'new',before,'-inf','WITHSCORES','LIMIT',0,128)
local pin = call('HGET',p..'pins','top')
for i=1,#batch,2 do
    local id = batch[i]
    local item = p..'i:'..id
    local sub = call('HGET',item,'sub')
    if sub and sub ~= '' then
        call('ZREM',p..'new',id)
        call('ZREM',p..'top',id)
        call('ZREM',p..'rss:top',id)
        call('HDEL',item,'rss:top')
        if pin == id then call('HDEL',p..'pins','top') end
    end
end
local next = #batch == 256 and '('..batch[#batch] or 'done'
if next == 'done' then
    -- Fill any newly exposed positions without resyndicating old entries.
    recordFront(p,'top')
    call('INCR',p..'revision')
end
call('SET',progress,next)
return next
