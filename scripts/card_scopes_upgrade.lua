-- Index communities with retained cases in bounded, restartable batches.
-- Home is always shown to Home staff and needs no index entry.
local p,call = ARGV[1],redis.call
local key = p..'card-scopes:upgrade:v1'
local last = tonumber(call('GET',p..'card-seq') or 0)
local cursor = tonumber(call('GET',key) or 0)
if cursor >= last then return 'done' end
local stop = math.min(cursor+64,last)
for id=cursor+1,stop do
    local c = cardRead(p,id)
    if c then cardIndexScope(p,c) end
end
call('SET',key,stop)
return stop == last and 'done' or 'more'
