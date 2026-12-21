local p = ARGV[1]
local queue = p..'subscription-events'
local event = redis.call('LINDEX',queue,0)
if not event then return 'done' end
local job = cjson.decode(event)
if subscriptionBatch(p,job,true) then
    redis.call('LSET',queue,0,cjson.encode(job))
else
    redis.call('LPOP',queue)
end
return redis.call('LLEN',queue) == 0 and 'done' or 'more'
